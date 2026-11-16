package rag

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// exchange is one request and the response the RAG contract fixes for it;
// testdata/contract.json is a copy of RAG's own fixture.
type exchange struct {
	Method      string          `json:"method"`
	Path        string          `json:"path"`
	Request     json.RawMessage `json:"request"`
	Status      int             `json:"status"`
	ContentType string          `json:"content_type"`
	Body        json.RawMessage `json:"body"`
}

type contract struct {
	Collections exchange                   `json:"collections"`
	Retrieve    exchange                   `json:"retrieve"`
	NoMatch     exchange                   `json:"no_match"`
	Problems    map[string]json.RawMessage `json:"problems"`
}

const (
	organizationID = "7c1d2e3f-4a5b-4c6d-8e7f-901a2b3c4d5e"
	memberToken    = "member-token-sentinel"
)

func loadContract(t *testing.T) contract {
	t.Helper()
	data, err := os.ReadFile("testdata/contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var c contract
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func sameJSON(t *testing.T, got []byte, want json.RawMessage) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("not JSON: %s", got)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("fixture is not JSON: %s", want)
	}
	return reflect.DeepEqual(g, w)
}

// serve answers ex at the API base /api/v1 after checking that the request is
// the one the contract fixes, with the member's bearer token.
func serve(t *testing.T, ex exchange) domain.GatewayAccess {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != ex.Method || r.URL.Path != ex.Path || r.Header.Get("Authorization") != "Bearer "+memberToken || r.Header.Get("Accept") != "application/json" {
			t.Errorf("request = %s %s, authorization %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		if ex.Request != nil && (r.Header.Get("Content-Type") != "application/json" || !sameJSON(t, body, ex.Request)) {
			t.Errorf("request body = %s, want %s", body, ex.Request)
		}
		w.Header().Set("Content-Type", ex.ContentType)
		w.WriteHeader(ex.Status)
		_, _ = w.Write(ex.Body)
	}))
	t.Cleanup(server.Close)
	return domain.GatewayAccess{BaseURL: server.URL + "/api/v1/", Token: memberToken}
}

func newClient() *Client { return New(http.DefaultClient, 5*time.Second) }

func TestListCollectionsFollowsTheContract(t *testing.T) {
	c := loadContract(t)
	collections, err := newClient().ListCollections(context.Background(), serve(t, c.Collections), organizationID)
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.Collection{{ID: "21111111-2222-4333-8444-555555555555", Name: "Policies"}}; !reflect.DeepEqual(collections, want) {
		t.Fatalf("collections = %+v, want %+v", collections, want)
	}
}

func TestRetrieveFollowsTheContract(t *testing.T) {
	c := loadContract(t)
	passages, err := newClient().Retrieve(context.Background(), serve(t, c.Retrieve), domain.Retrieval{OrganizationID: organizationID, CollectionID: "21111111-2222-4333-8444-555555555555", Query: "What is the travel policy?", Limit: 6})
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.Passage{{
		Text: "Travel is booked through the travel desk.", Score: 0.031,
		Document:   domain.PassageDocument{ID: "41111111-2222-4333-8444-555555555555", Name: "travel.md", Path: "policies/travel.md"},
		Source:     domain.PassageSource{ID: "51111111-2222-4333-8444-555555555555", Name: "Documents S3"},
		Collection: domain.Collection{ID: "21111111-2222-4333-8444-555555555555", Name: "Policies"},
	}}
	if !reflect.DeepEqual(passages, want) {
		t.Fatalf("passages = %+v, want %+v", passages, want)
	}

	// No limit leaves RAG's default, and no match is an empty result.
	passages, err = newClient().Retrieve(context.Background(), serve(t, c.NoMatch), domain.Retrieval{OrganizationID: organizationID, CollectionID: "21111111-2222-4333-8444-555555555555", Query: "zzyzx"})
	if err != nil || len(passages) != 0 {
		t.Fatalf("no match = %+v, %v", passages, err)
	}
}

func TestProblemsAreClassified(t *testing.T) {
	c := loadContract(t)
	want := map[string]error{
		"unauthorized":         domain.ErrGatewayRejected,
		"forbidden":            domain.ErrGatewayRejected,
		"collection_not_found": domain.ErrUnknownCollection,
		"not_found":            domain.ErrRAGUnavailable,
		"invalid_query":        domain.ErrRetrievalRefused,
		"too_many_documents":   domain.ErrRAGUnavailable,
		"rate_limited":         domain.ErrRAGUnavailable,
		"unavailable":          domain.ErrRAGUnavailable,
		"internal":             domain.ErrRAGUnavailable,
		"method_not_allowed":   domain.ErrRAGUnavailable,
	}
	if len(want) != len(c.Problems) {
		t.Fatalf("the contract holds %d problems, the test %d", len(c.Problems), len(want))
	}
	for code, body := range c.Problems {
		t.Run(code, func(t *testing.T) {
			var problem struct {
				Status int `json:"status"`
			}
			if err := json.Unmarshal(body, &problem); err != nil {
				t.Fatal(err)
			}
			ex := c.Retrieve
			ex.Status, ex.ContentType, ex.Body = problem.Status, "application/problem+json", body
			_, err := newClient().Retrieve(context.Background(), serve(t, ex), domain.Retrieval{OrganizationID: organizationID, CollectionID: "21111111-2222-4333-8444-555555555555", Query: "What is the travel policy?", Limit: 6})
			if !errors.Is(err, want[code]) || !strings.Contains(err.Error(), code) {
				t.Fatalf("error = %v, want %v with its code", err, want[code])
			}
			if strings.Contains(err.Error(), memberToken) || strings.Contains(err.Error(), "travel") {
				t.Fatalf("error carries the token or the query: %v", err)
			}
		})
	}
}

func TestUnreadableAnswers(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"malformed body": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"collections": [`)) },
		"oversized body": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"collections": [], "pad": "` + strings.Repeat("x", maxCollectionsResponse) + `"}`))
		},
		"problem code with a query": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code": "What is the travel policy?"}`))
		},
		"stalled body": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(handler)
			t.Cleanup(server.Close)
			_, err := New(http.DefaultClient, 200*time.Millisecond).ListCollections(context.Background(), domain.GatewayAccess{BaseURL: server.URL, Token: memberToken}, organizationID)
			if !errors.Is(err, domain.ErrRAGUnavailable) || strings.Contains(err.Error(), "travel") || strings.Contains(err.Error(), memberToken) {
				t.Fatalf("error = %v", err)
			}
		})
	}
	if _, err := newClient().ListCollections(context.Background(), domain.GatewayAccess{BaseURL: "http://127.0.0.1:1", Token: memberToken}, organizationID); !errors.Is(err, domain.ErrRAGUnavailable) || strings.Contains(err.Error(), memberToken) {
		t.Fatalf("unreachable error = %v", err)
	}
}

func TestCollectionsTheChatCannotStoreAreLeftOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"collections": [{"id": "", "name": "No ID"}, {"id": "a", "name": ""}, {"id": "` + strings.Repeat("i", domain.MaxCollectionIDBytes+1) + `", "name": "Long"}, {"id": "b", "name": "Kept"}]}`))
	}))
	t.Cleanup(server.Close)
	collections, err := newClient().ListCollections(context.Background(), domain.GatewayAccess{BaseURL: server.URL, Token: memberToken}, organizationID)
	if err != nil || !reflect.DeepEqual(collections, []domain.Collection{{ID: "b", Name: "Kept"}}) {
		t.Fatalf("collections = %+v, %v", collections, err)
	}
}
