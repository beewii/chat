package rag

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
	"github.com/beewii/chat/internal/core/chat/port/driven"
)

const (
	maxCollectionsResponse = 1 << 20
	maxRetrieveResponse    = 4 << 20
	maxProblemBody         = 16 << 10
)

var _ driven.RAG = (*Client)(nil)

type Client struct {
	httpClient *http.Client
	timeout    time.Duration
}

// New returns a client of RAG over httpClient; timeout bounds each call as a
// whole, body included.
func New(httpClient *http.Client, timeout time.Duration) *Client {
	return &Client{httpClient: httpClient, timeout: timeout}
}

type collectionBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type collectionList struct {
	Collections []collectionBody `json:"collections"`
}

type retrieveRequest struct {
	Query        string `json:"query"`
	CollectionID string `json:"collection_id"`
	Limit        int    `json:"limit,omitempty"`
}

type retrieveResponse struct {
	Passages []struct {
		Text     string  `json:"text"`
		Score    float64 `json:"score"`
		Document struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"document"`
		Source struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"source"`
		Collection collectionBody `json:"collection"`
	} `json:"passages"`
}

func (c *Client) ListCollections(ctx context.Context, access domain.GatewayAccess, organizationID string) ([]domain.Collection, error) {
	var list collectionList
	if err := c.call(ctx, access, http.MethodGet, "/organizations/"+url.PathEscape(organizationID)+"/collections", nil, maxCollectionsResponse, &list); err != nil {
		return nil, fmt.Errorf("list rag collections: %w", err)
	}
	collections := make([]domain.Collection, 0, len(list.Collections))
	for _, body := range list.Collections {
		if collection := (domain.Collection{ID: body.ID, Name: body.Name}); domain.IsValidCollection(collection) {
			collections = append(collections, collection)
		}
	}
	return collections, nil
}

func (c *Client) Retrieve(ctx context.Context, access domain.GatewayAccess, retrieval domain.Retrieval) ([]domain.Passage, error) {
	body, err := json.Marshal(retrieveRequest{Query: retrieval.Query, CollectionID: retrieval.CollectionID, Limit: retrieval.Limit})
	if err != nil {
		return nil, fmt.Errorf("encode rag retrieval: %w", err)
	}
	var response retrieveResponse
	if err := c.call(ctx, access, http.MethodPost, "/organizations/"+url.PathEscape(retrieval.OrganizationID)+"/retrieve", body, maxRetrieveResponse, &response); err != nil {
		return nil, fmt.Errorf("retrieve rag passages: %w", err)
	}
	passages := make([]domain.Passage, 0, len(response.Passages))
	for _, p := range response.Passages {
		passages = append(passages, domain.Passage{
			Text: p.Text, Score: p.Score,
			Document:   domain.PassageDocument{ID: p.Document.ID, Name: p.Document.Name, Path: p.Document.Path},
			Source:     domain.PassageSource{ID: p.Source.ID, Name: p.Source.Name},
			Collection: domain.Collection{ID: p.Collection.ID, Name: p.Collection.Name},
		})
	}
	return passages, nil
}

// call sends one request to the access's endpoint with the member's token
// and decodes a 200 body of at most limit bytes into out.
func (c *Client) call(ctx context.Context, access domain.GatewayAccess, method, path string, body []byte, limit int64, out any) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(access.BaseURL, "/")+path, reader)
	if err != nil {
		return fmt.Errorf("%w: build request: %w", domain.ErrRAGUnavailable, err)
	}
	request.Header.Set("Authorization", "Bearer "+access.Token)
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %w", domain.ErrRAGUnavailable, err)
	}
	defer response.Body.Close()
	if err := statusError(response); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return fmt.Errorf("%w: read body: %w", domain.ErrRAGUnavailable, err)
	}
	if int64(len(data)) > limit {
		return fmt.Errorf("%w: body over %d bytes", domain.ErrRAGUnavailable, limit)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%w: malformed body", domain.ErrRAGUnavailable)
	}
	return nil
}

// codePattern keeps a problem code that is a plain identifier, so nothing
// else of a response enters errors and logs.
var codePattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

func statusError(response *http.Response) error {
	if response.StatusCode == http.StatusOK {
		return nil
	}
	var problem struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(io.LimitReader(response.Body, maxProblemBody)).Decode(&problem)
	code := problem.Code
	if !codePattern.MatchString(code) {
		code = "unknown"
	}
	kind := domain.ErrRAGUnavailable
	switch {
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		kind = domain.ErrGatewayRejected
	case response.StatusCode == http.StatusNotFound && code == "collection_not_found":
		kind = domain.ErrUnknownCollection
	case response.StatusCode == http.StatusBadRequest && code == "invalid_query":
		kind = domain.ErrRetrievalRefused
	}
	return fmt.Errorf("%w: status %d: %s", kind, response.StatusCode, code)
}
