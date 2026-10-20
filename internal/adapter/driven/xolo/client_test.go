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

	models, err := New(server.URL+"/api/v1/", testToken, server.Client()).ListModels(context.Background())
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

			_, err := New(server.URL, testToken, client).ListModels(context.Background())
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

	_, err := New(server.URL, testToken, &http.Client{Transport: transport}).ListModels(context.Background())
	if !errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("ListModels() error = %v, want ErrGatewayUnavailable", err)
	}
}

func TestListModelsUnreachableGateway(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	_, err := New(url, testToken, http.DefaultClient).ListModels(context.Background())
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
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"Sec"},"finish_reason":null}]}`+"\n\n"+
			`data: {"choices":[{"index":0,"delta":{"content":"ond\nline"},"finish_reason":null}]}`+"\n\n"+
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"total_tokens":3}}`+"\n\n"+
			"data: [DONE]\n\n")
	}))
	defer server.Close()

	turns := []domain.Turn{{Role: domain.RoleUser, Content: "Hi"}, {Role: domain.RoleAssistant, Content: "Hello"}, {Role: domain.RoleUser, Content: "Again"}}
	var deltas []string
	err := New(server.URL+"/api/v1", testToken, server.Client()).Stream(context.Background(), "acme/mistral-small", turns, func(delta string) error {
		deltas = append(deltas, delta)
		return nil
	})
	if err != nil || strings.Join(deltas, "|") != "Sec|ond\nline" {
		t.Fatalf("Stream() deltas = %q, err = %v", deltas, err)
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
		{name: "upstream key rejected", status: http.StatusUnauthorized, body: `{"error":{"type":"authentication_error","message":"Invalid API Key"}}`, want: domain.ErrGatewayRejected, excerpt: "Invalid API Key"},
		{name: "quota", status: http.StatusTooManyRequests, body: `{"error":{"message":"quota exceeded","code":"quota_exceeded"}}`, want: domain.ErrGatewayRateLimited, excerpt: "quota"},
		{name: "unknown model", status: http.StatusNotFound, body: `{"error":{"message":"The model does not exist.","code":"model_not_found"}}`, want: domain.ErrModelUnavailable, excerpt: "does not exist"},
		{name: "server error", status: http.StatusBadGateway, body: `upstream down`, want: domain.ErrGatewayUnavailable, excerpt: "upstream down"},
		{name: "mid-stream error", body: `data: {"choices":[{"delta":{"content":"Half"}}]}` + "\n\n" + `data: {"error":{"type":"server_error","message":"upstream reset"}}` + "\n\n", want: domain.ErrGatewayUnavailable, excerpt: "upstream reset", deltas: 1},
		{name: "cut before DONE", body: `data: {"choices":[{"delta":{"content":"Half"}}]}` + "\n\n", want: domain.ErrGatewayUnavailable, excerpt: "before [DONE]", deltas: 1},
		{name: "invalid chunk", body: "data: {not json\n\n", want: domain.ErrGatewayUnavailable, excerpt: "decode stream chunk"},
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
			err := New(server.URL, testToken, server.Client()).Stream(context.Background(), "acme/a", []domain.Turn{{Role: domain.RoleUser, Content: "Hi"}}, func(string) error {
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
	client := New(server.URL, testToken, server.Client())

	stop := errors.New("client gone")
	if err := client.Stream(context.Background(), "acme/a", nil, func(string) error { return stop }); !errors.Is(err, stop) || errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("delta error = %v, want it returned as is", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	err := client.Stream(ctx, "acme/a", nil, func(string) error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled stream error = %v", err)
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if err := New(closed.URL, testToken, http.DefaultClient).Stream(context.Background(), "acme/a", nil, func(string) error { return nil }); !errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("unreachable gateway error = %v", err)
	}
}
