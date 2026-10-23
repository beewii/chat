package xolo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
)

const testToken = "secret-token"

func TestListModelsSendsTokenAndKeepsChatModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/models" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"acme/mistral-small","name":"mistral-small","architecture":{"output_modalities":["text"]}},
			{"id":"acme/text-embedding-3-small","name":"embeddings","architecture":{"output_modalities":["text","embeddings"]}},
			{"id":"acme/unnamed","architecture":{"output_modalities":["text"]}},
			{"id":"","name":"invalid"},
			{"id":"acme/` + strings.Repeat("l", 196) + `","name":"too long"}
		]}`))
	}))
	defer server.Close()

	models, err := New(server.URL+"/api/v1/", testToken, server.Client(), time.Second).ListModels(context.Background(), domain.GatewayAccess{})
	if err != nil {
		t.Fatalf("ListModels() error = %v", err)
	}
	want := []domain.Model{{ID: "acme/mistral-small", Name: "mistral-small"}, {ID: "acme/unnamed", Name: "acme/unnamed"}}
	if len(models) != len(want) || models[0] != want[0] || models[1] != want[1] {
		t.Fatalf("ListModels() = %+v, want %+v", models, want)
	}
}

func TestListModelsMapsFailures(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    error
	}{
		{name: "unauthorized", want: domain.ErrGatewayRejected, handler: func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"error":"invalid token"}`, http.StatusUnauthorized)
		}},
		{name: "forbidden", want: domain.ErrGatewayRejected, handler: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}},
		{name: "server error", want: domain.ErrGatewayUnavailable, handler: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}},
		{name: "redirect", want: domain.ErrGatewayUnavailable, handler: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		}},
		{name: "invalid JSON", want: domain.ErrGatewayUnavailable, handler: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[`))
		}},
		{name: "oversized body", want: domain.ErrGatewayUnavailable, handler: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"id":"` + strings.Repeat("a", maxModelsResponse) + `"}]}`))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			defer server.Close()
			client := server.Client()
			client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

			_, err := New(server.URL, testToken, client, time.Second).ListModels(context.Background(), domain.GatewayAccess{})
			if !errors.Is(err, tt.want) {
				t.Fatalf("ListModels() error = %v, want %v", err, tt.want)
			}
			if strings.Contains(err.Error(), testToken) {
				t.Fatal("error leaks the API token")
			}
		})
	}
}

func TestListModelsTimesOutWaitingForHeaders(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer server.Close()
	defer close(release)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 50 * time.Millisecond

	_, err := New(server.URL, testToken, &http.Client{Transport: transport}, time.Second).ListModels(context.Background(), domain.GatewayAccess{})
	if !errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("ListModels() error = %v, want ErrGatewayUnavailable", err)
	}
}

func TestListModelsUnreachableGateway(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	_, err := New(url, testToken, http.DefaultClient, time.Second).ListModels(context.Background(), domain.GatewayAccess{})
	if !errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("ListModels() error = %v, want ErrGatewayUnavailable", err)
	}
}

func TestStreamSendsHistoryAndDeliversDeltasInOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/chat/completions" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+testToken || r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("headers = %v", r.Header)
		}
		var payload completionRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		if payload.Model != "acme/mistral-small" || !payload.Stream || len(payload.Messages) != 3 || payload.Messages[2] != (chatMessage{Role: "user", Content: "Again"}) {
			t.Errorf("payload = %+v", payload)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": keep-alive\n\n"+
			`data: {"model":"mistral-small-2503","choices":[{"index":0,"delta":{"role":"assistant","content":"Sec"},"finish_reason":null}]}`+"\n\n"+
			`data: {"model":"mistral-small-2503","choices":[{"index":0,"delta":{"content":"ond\nline"},"finish_reason":null}]}`+"\n\n"+
			`data: {"model":"mistral-small-2503","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1240,"completion_tokens":380,"total_tokens":1620}}`+"\n\n"+
			"data: [DONE]\n\n")
	}))
	defer server.Close()

	turns := []domain.Turn{{Role: domain.RoleUser, Content: "Hi"}, {Role: domain.RoleAssistant, Content: "Hello"}, {Role: domain.RoleUser, Content: "Again"}}
	var deltas []string
	usage, err := New(server.URL+"/api/v1", testToken, server.Client(), time.Second).Stream(context.Background(), domain.GatewayAccess{}, "acme/mistral-small", turns, func(delta string) error {
		deltas = append(deltas, delta)
		return nil
	})
	if err != nil || strings.Join(deltas, "|") != "Sec|ond\nline" {
		t.Fatalf("Stream() deltas = %q, err = %v", deltas, err)
	}
	// The final chunk reports the tokens and every chunk the model that
	// answered, the provider's.
	if want := (domain.ReplyUsage{PromptTokens: 1240, CompletionTokens: 380, Model: "mistral-small-2503"}); usage != want {
		t.Fatalf("Stream() usage = %+v, want %+v", usage, want)
	}
}

func TestStreamIgnoresImplausibleUsage(t *testing.T) {
	for name, tt := range map[string]struct {
		chunk string
		want  domain.ReplyUsage
	}{
		"not reported":    {`{"choices":[{"delta":{"content":"Hi"}}]}`, domain.ReplyUsage{}},
		"tokens only":     {`{"choices":[{"delta":{"content":"Hi"}}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`, domain.ReplyUsage{PromptTokens: 12, CompletionTokens: 3}},
		"negative":        {`{"model":"m","choices":[{"delta":{"content":"Hi"}}],"usage":{"prompt_tokens":-1,"completion_tokens":200000000}}`, domain.ReplyUsage{Model: "m"}},
		"odd model name":  {`{"model":"<b>x</b> y","choices":[{"delta":{"content":"Hi"}}]}`, domain.ReplyUsage{}},
		"long model name": {`{"model":"` + strings.Repeat("a", 201) + `","choices":[{"delta":{"content":"Hi"}}]}`, domain.ReplyUsage{}},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "data: "+tt.chunk+"\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			usage, err := New(server.URL, testToken, server.Client(), time.Second).Stream(context.Background(), domain.GatewayAccess{}, "acme/a", nil, func(string) error { return nil })
			if err != nil || usage != tt.want {
				t.Fatalf("Stream() usage = %+v, %v, want %+v", usage, err, tt.want)
			}
		})
	}
}

func TestStreamMapsFailures(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		status  int
		want    error
		excerpt string
		deltas  int
	}{
		{name: "upstream key rejected", status: http.StatusUnauthorized, body: `{"error":{"type":"authentication_error","message":"Invalid API Key"}}`, want: domain.ErrGatewayRejected, excerpt: "status 401: authentication_error"},
		{name: "quota", status: http.StatusTooManyRequests, body: `{"error":{"message":"quota exceeded","code":"quota_exceeded"}}`, want: domain.ErrGatewayRateLimited, excerpt: "status 429: quota_exceeded"},
		{name: "unknown model", status: http.StatusNotFound, body: `{"error":{"message":"The model does not exist.","code":"model_not_found"}}`, want: domain.ErrModelUnavailable, excerpt: "status 404: model_not_found"},
		{name: "request too large", status: http.StatusRequestEntityTooLarge, body: `too large`, want: domain.ErrContextTooLong, excerpt: "status 413: unknown"},
		{name: "context length", status: http.StatusBadRequest, body: `{"error":{"message":"This model's maximum context length is 8192 tokens","code":"context_length_exceeded"}}`, want: domain.ErrContextTooLong, excerpt: "status 400: context_length_exceeded"},
		{name: "mid-stream context length", body: `data: {"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"too long"}}` + "\n\n", want: domain.ErrContextTooLong, excerpt: "stream error context_length_exceeded"},
		{name: "server error", status: http.StatusBadGateway, body: `upstream down`, want: domain.ErrGatewayUnavailable, excerpt: "status 502: unknown"},
		{name: "mid-stream error", body: `data: {"choices":[{"delta":{"content":"Half"}}]}` + "\n\n" + `data: {"error":{"type":"server_error","message":"upstream reset"}}` + "\n\n", want: domain.ErrGatewayUnavailable, excerpt: "stream error server_error", deltas: 1},
		{name: "cut before DONE", body: `data: {"choices":[{"delta":{"content":"Half"}}]}` + "\n\n", want: domain.ErrGatewayUnavailable, excerpt: "before [DONE]", deltas: 1},
		{name: "invalid chunk", body: "data: {not json\n\n", want: domain.ErrGatewayUnavailable, excerpt: "malformed stream chunk"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()
			deltas := 0
			_, err := New(server.URL, testToken, server.Client(), time.Second).Stream(context.Background(), domain.GatewayAccess{}, "acme/a", []domain.Turn{{Role: domain.RoleUser, Content: "Hi"}}, func(string) error {
				deltas++
				return nil
			})
			if !errors.Is(err, tt.want) || !strings.Contains(err.Error(), tt.excerpt) || strings.Contains(err.Error(), testToken) || deltas != tt.deltas {
				t.Fatalf("Stream() error = %v deltas = %d, want %v with %q after %d deltas", err, deltas, tt.want, tt.excerpt, tt.deltas)
			}
		})
	}
}

func TestStreamStopsOnDeltaErrorAndCancellation(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"one"}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		<-release
	}))
	// Deferred in reverse: release the handlers before closing the server.
	defer server.Close()
	defer close(release)
	client := New(server.URL, testToken, server.Client(), time.Second)

	stop := errors.New("client gone")
	if _, err := client.Stream(context.Background(), domain.GatewayAccess{}, "acme/a", nil, func(string) error { return stop }); !errors.Is(err, stop) || errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("delta error = %v, want it returned as is", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	_, err := client.Stream(ctx, domain.GatewayAccess{}, "acme/a", nil, func(string) error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled stream error = %v", err)
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if _, err := New(closed.URL, testToken, http.DefaultClient, time.Second).Stream(context.Background(), domain.GatewayAccess{}, "acme/a", nil, func(string) error { return nil }); !errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("unreachable gateway error = %v", err)
	}
}

// Gateway error messages may quote the request, so errors, which are logged,
// keep the status and a well-formed error code only.
func TestGatewayErrorsNeverCarryTheirMessage(t *testing.T) {
	const secret = "Mon numéro de sécurité sociale"
	for name, handler := range map[string]http.HandlerFunc{
		"status": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"invalid prompt: `+secret+`","code":"`+secret+`"}}`)
		},
		"stream": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `data: {"error":{"type":"bad request `+secret+`","message":"`+secret+`"}}`+"\n\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(handler)
			defer server.Close()
			_, err := New(server.URL, testToken, server.Client(), time.Second).Stream(context.Background(), domain.GatewayAccess{}, "acme/a", []domain.Turn{{Role: domain.RoleUser, Content: secret}}, func(string) error { return nil })
			if !errors.Is(err, domain.ErrGatewayUnavailable) || strings.Contains(err.Error(), "sécurité") || !strings.Contains(err.Error(), "unknown") {
				t.Fatalf("Stream() error = %v", err)
			}
		})
	}
}

func TestListModelsTimesOutWhileReadingTheBody(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[`)
		w.(http.Flusher).Flush()
		<-release
	}))
	defer server.Close()
	defer close(release)

	start := time.Now()
	_, err := New(server.URL, testToken, server.Client(), 50*time.Millisecond).ListModels(context.Background(), domain.GatewayAccess{})
	if !errors.Is(err, domain.ErrGatewayUnavailable) || time.Since(start) > 5*time.Second {
		t.Fatalf("ListModels() error = %v after %v", err, time.Since(start))
	}
}
