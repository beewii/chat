package xolo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
	"github.com/beewii/chat/internal/core/chat/port/driven"
)

const (
	maxModelsResponse = 1 << 20
	maxStreamLine     = 1 << 20
	maxErrorBody      = 64 << 10
)

var (
	_ driven.ModelCatalog = (*Client)(nil)
	_ driven.Completer    = (*Client)(nil)
)

type Client struct {
	baseURL       string
	token         string
	httpClient    *http.Client
	modelsTimeout time.Duration
}

// New returns a client of the gateway at baseURL. modelsTimeout bounds a
// whole model list request, body included; completions are bounded by their
// caller.
func New(baseURL, token string, httpClient *http.Client, modelsTimeout time.Duration) *Client {
	return &Client{baseURL: strings.TrimSuffix(baseURL, "/"), token: token, httpClient: httpClient, modelsTimeout: modelsTimeout}
}

type modelList struct {
	Data []modelCard `json:"data"`
}

type modelCard struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	ContextLength int    `json:"context_length"`
	Architecture  struct {
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`
	SupportedParameters []string `json:"supported_parameters"`
	Pricing             struct {
		Prompt     float64 `json:"prompt"`
		Completion float64 `json:"completion"`
	} `json:"pricing"`
	// Xolo tells what the OpenRouter card cannot: a gateway without it
	// declares no capability and no price currency.
	Xolo struct {
		CapabilitiesDeclared bool   `json:"capabilities_declared"`
		Currency             string `json:"currency"`
	} `json:"xolo"`
}

// model keeps what the gateway declares: capabilities only when it says they
// are declared, a price only with its currency.
func (card modelCard) model() domain.Model {
	model := domain.Model{ID: card.ID, Name: card.Name, Description: strings.TrimSpace(card.Description), ContextLength: max(card.ContextLength, 0)}
	if model.Name == "" {
		model.Name = card.ID
	}
	if card.Xolo.CapabilitiesDeclared {
		model.Capabilities = &domain.ModelCapabilities{
			Vision:    slices.Contains(card.Architecture.InputModalities, "image"),
			Tools:     slices.Contains(card.SupportedParameters, "tools"),
			Reasoning: slices.Contains(card.SupportedParameters, "reasoning"),
		}
	}
	if card.Xolo.Currency != "" && validPrice(card.Pricing.Prompt) && validPrice(card.Pricing.Completion) {
		model.Price = &domain.ModelPrice{Prompt: card.Pricing.Prompt, Completion: card.Pricing.Completion, Currency: card.Xolo.Currency}
	}
	return model
}

// maxPrice bounds a price per 1,000 tokens: a larger or negative value is not
// a price, and the model is shown without one.
const maxPrice = 1_000_000

func validPrice(price float64) bool {
	return !math.IsNaN(price) && price >= 0 && price <= maxPrice
}

func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	return request, nil
}

func (c *Client) ListModels(ctx context.Context) ([]domain.Model, error) {
	ctx, cancel := context.WithTimeout(ctx, c.modelsTimeout)
	defer cancel()
	request, err := c.newRequest(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, fmt.Errorf("build models request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: list models: %w", domain.ErrGatewayUnavailable, err)
	}
	defer response.Body.Close()
	if err := statusError(response, domain.ErrGatewayUnavailable); err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}

	var list modelList
	if err := json.NewDecoder(io.LimitReader(response.Body, maxModelsResponse)).Decode(&list); err != nil {
		// The decoder error may quote the body; errors are logged.
		return nil, fmt.Errorf("%w: malformed model list", domain.ErrGatewayUnavailable)
	}
	models := make([]domain.Model, 0, len(list.Data))
	seen := make(map[string]bool, len(list.Data))
	for _, item := range list.Data {
		// A conversation stores its model ID, bounded like the database
		// column.
		if item.ID == "" || len(item.ID) > domain.MaxModelIDBytes || slices.Contains(item.Architecture.OutputModalities, "embeddings") {
			continue
		}
		// Xolo repeats a model under each name granting it, org/local then
		// org/team/local. The team segment cannot be parsed out, since local
		// names may contain slashes, but the card name is the local name.
		// Every name stays listed, since a conversation may use any of them.
		model := item.model()
		org, _, _ := strings.Cut(model.ID, "/")
		key := org + "/" + model.Name
		model.Alias = seen[key]
		seen[key] = true
		models = append(models, model)
	}
	return models, nil
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type completionRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	Error *struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Stream reads the OpenAI-compatible event stream until [DONE]. A stream that
// ends without it is a gateway failure, so a cut connection never passes for a
// complete reply.
func (c *Client) Stream(ctx context.Context, model string, turns []domain.Turn, onDelta func(string) error) error {
	payload := completionRequest{Model: model, Messages: make([]chatMessage, len(turns)), Stream: true}
	for i, turn := range turns {
		payload.Messages[i] = chatMessage{Role: string(turn.Role), Content: turn.Content}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode completion request: %w", err)
	}
	request, err := c.newRequest(ctx, http.MethodPost, "/chat/completions", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build completion request: %w", err)
	}
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("Content-Type", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("%w: stream: %w", domain.ErrGatewayUnavailable, err)
	}
	defer response.Body.Close()
	if err := statusError(response, domain.ErrModelUnavailable); err != nil {
		return fmt.Errorf("stream: %w", err)
	}

	// Start from the default small buffer: a large first read buffer made the
	// gateway's events arrive only at the end of the reply.
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(nil, maxStreamLine)
	for scanner.Scan() {
		data, isData := strings.CutPrefix(scanner.Text(), "data:")
		if !isData {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			return nil
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return fmt.Errorf("%w: malformed stream chunk", domain.ErrGatewayUnavailable)
		}
		if chunk.Error != nil {
			kind, code := domain.ErrGatewayUnavailable, chunk.Error.Code
			if code == contextLengthExceeded {
				kind = domain.ErrContextTooLong
			} else if code == "" {
				code = chunk.Error.Type
			}
			return fmt.Errorf("%w: stream error %s", kind, errorCode(code))
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.Content == "" {
				continue
			}
			if err := onDelta(choice.Delta.Content); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("%w: read stream: %w", domain.ErrGatewayUnavailable, err)
	}
	return fmt.Errorf("%w: stream ended before [DONE]", domain.ErrGatewayUnavailable)
}

// errorCodePattern accepts the machine-readable codes of OpenAI-compatible
// errors, such as quota_exceeded. Messages may quote the request, so only a
// code enters errors and logs.
var errorCodePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func errorCode(code string) string {
	if errorCodePattern.MatchString(code) {
		return code
	}
	return "unknown"
}

// contextLengthExceeded is the OpenAI error code of a request longer than the
// model context, which Xolo forwards.
const contextLengthExceeded = "context_length_exceeded"

type errorBody struct {
	Error struct {
		Type string `json:"type"`
		Code string `json:"code"`
	} `json:"error"`
}

// statusError keeps the status and the error code of the gateway's error
// body, never its message, which may quote the request. A 404 means notFound:
// an unknown model for completions, a wrong base URL for the model list.
func statusError(response *http.Response, notFound error) error {
	if response.StatusCode == http.StatusOK {
		return nil
	}
	var body errorBody
	_ = json.NewDecoder(io.LimitReader(response.Body, maxErrorBody)).Decode(&body)
	code := body.Error.Code
	if code == "" {
		code = body.Error.Type
	}
	kind := domain.ErrGatewayUnavailable
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		kind = domain.ErrGatewayRejected
	case http.StatusTooManyRequests:
		kind = domain.ErrGatewayRateLimited
	case http.StatusNotFound:
		kind = notFound
	case http.StatusRequestEntityTooLarge:
		kind = domain.ErrContextTooLong
	}
	if code == contextLengthExceeded {
		kind = domain.ErrContextTooLong
	}
	return fmt.Errorf("%w: status %d: %s", kind, response.StatusCode, errorCode(code))
}
