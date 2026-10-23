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
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
	"github.com/beewii/chat/internal/core/chat/port/driven"
)

const (
	maxModelsResponse = 1 << 20
	maxQuotaResponse  = 64 << 10
	maxStreamLine     = 1 << 20
	maxErrorBody      = 64 << 10
)

var (
	_ driven.ModelCatalog = (*Client)(nil)
	_ driven.Completer    = (*Client)(nil)
	_ driven.QuotaReader  = (*Client)(nil)
)

type Client struct {
	baseURL       string
	token         string
	httpClient    *http.Client
	modelsTimeout time.Duration
}

// New returns a client of the gateway at baseURL, reached with token for a
// zero access. modelsTimeout bounds a whole model list or quota request, body
// included; completions are bounded by their caller.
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

// newRequest targets the application's gateway for a zero access, otherwise
// the tenant's binding endpoint with the member's token.
func (c *Client) newRequest(ctx context.Context, access domain.GatewayAccess, method, path string, body io.Reader) (*http.Request, error) {
	baseURL, token := c.baseURL, c.token
	if access.BaseURL != "" {
		baseURL, token = strings.TrimSuffix(access.BaseURL, "/"), access.Token
	}
	request, err := http.NewRequestWithContext(ctx, method, baseURL+path, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	return request, nil
}

func (c *Client) ListModels(ctx context.Context, access domain.GatewayAccess) ([]domain.Model, error) {
	ctx, cancel := context.WithTimeout(ctx, c.modelsTimeout)
	defer cancel()
	request, err := c.newRequest(ctx, access, http.MethodGet, "/models", nil)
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

type quotaPeriod struct {
	Budget   *int64    `json:"budget"`
	Spent    int64     `json:"spent"`
	ResetsAt time.Time `json:"resets_at"`
}

type quotaResponse struct {
	Source   string `json:"source"`
	Currency string `json:"currency"`
	Periods  struct {
		Daily   quotaPeriod `json:"daily"`
		Monthly quotaPeriod `json:"monthly"`
		Yearly  quotaPeriod `json:"yearly"`
	} `json:"periods"`
}

// currencyPattern accepts an ISO 4217 code, the only currency Xolo reports.
var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

// Quota reads GET /quota, the budget of the member the access authenticates
// inside organizationID. A 404 means the gateway does not know the endpoint
// or the organization.
func (c *Client) Quota(ctx context.Context, access domain.GatewayAccess, organizationID string) (domain.Quota, error) {
	ctx, cancel := context.WithTimeout(ctx, c.modelsTimeout)
	defer cancel()
	request, err := c.newRequest(ctx, access, http.MethodGet, "/quota?organization="+url.QueryEscape(organizationID), nil)
	if err != nil {
		return domain.Quota{}, fmt.Errorf("build quota request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return domain.Quota{}, fmt.Errorf("%w: read quota: %w", domain.ErrGatewayUnavailable, err)
	}
	defer response.Body.Close()
	if err := statusError(response, domain.ErrQuotaUnavailable); err != nil {
		return domain.Quota{}, fmt.Errorf("read quota: %w", err)
	}

	var body quotaResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, maxQuotaResponse)).Decode(&body); err != nil {
		return domain.Quota{}, fmt.Errorf("%w: malformed quota", domain.ErrGatewayUnavailable)
	}
	source := domain.QuotaSource(body.Source)
	switch source {
	case domain.QuotaPersonal, domain.QuotaShared, domain.QuotaNone:
	default:
		return domain.Quota{}, fmt.Errorf("%w: unknown quota source %s", domain.ErrGatewayUnavailable, errorCode(body.Source))
	}
	if !currencyPattern.MatchString(body.Currency) {
		return domain.Quota{}, fmt.Errorf("%w: quota without a currency", domain.ErrGatewayUnavailable)
	}
	periods := []quotaPeriod{body.Periods.Daily, body.Periods.Monthly, body.Periods.Yearly}
	for _, period := range periods {
		if period.Spent < 0 || (period.Budget != nil && *period.Budget < 0) || period.ResetsAt.IsZero() {
			return domain.Quota{}, fmt.Errorf("%w: malformed quota period", domain.ErrGatewayUnavailable)
		}
	}
	period := func(p quotaPeriod) domain.QuotaPeriod {
		return domain.QuotaPeriod{Budget: p.Budget, Spent: p.Spent, ResetsAt: p.ResetsAt}
	}
	return domain.Quota{Source: source, Currency: body.Currency, Daily: period(body.Periods.Daily), Monthly: period(body.Periods.Monthly), Yearly: period(body.Periods.Yearly)}, nil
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
	// Model names the model that answered, the provider's; the final chunk
	// carries Usage when the provider reports its counters.
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Stream reads the OpenAI-compatible event stream until [DONE]. A stream that
// ends without it is a gateway failure, so a cut connection never passes for a
// complete reply.
func (c *Client) Stream(ctx context.Context, access domain.GatewayAccess, model string, turns []domain.Turn, onDelta func(string) error) (domain.ReplyUsage, error) {
	payload := completionRequest{Model: model, Messages: make([]chatMessage, len(turns)), Stream: true}
	for i, turn := range turns {
		payload.Messages[i] = chatMessage{Role: string(turn.Role), Content: turn.Content}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return domain.ReplyUsage{}, fmt.Errorf("encode completion request: %w", err)
	}
	request, err := c.newRequest(ctx, access, http.MethodPost, "/chat/completions", bytes.NewReader(body))
	if err != nil {
		return domain.ReplyUsage{}, fmt.Errorf("build completion request: %w", err)
	}
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("Content-Type", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return domain.ReplyUsage{}, fmt.Errorf("%w: stream: %w", domain.ErrGatewayUnavailable, err)
	}
	defer response.Body.Close()
	if err := statusError(response, domain.ErrModelUnavailable); err != nil {
		return domain.ReplyUsage{}, fmt.Errorf("stream: %w", err)
	}

	// Start from the default small buffer: a large first read buffer made the
	// gateway's events arrive only at the end of the reply.
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(nil, maxStreamLine)
	var usage domain.ReplyUsage
	for scanner.Scan() {
		data, isData := strings.CutPrefix(scanner.Text(), "data:")
		if !isData {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			return usage, nil
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return usage, fmt.Errorf("%w: malformed stream chunk", domain.ErrGatewayUnavailable)
		}
		if chunk.Error != nil {
			kind, code := domain.ErrGatewayUnavailable, chunk.Error.Code
			if code == contextLengthExceeded {
				kind = domain.ErrContextTooLong
			} else if code == "" {
				code = chunk.Error.Type
			}
			return usage, fmt.Errorf("%w: stream error %s", kind, errorCode(code))
		}
		usage = chunk.usage(usage)
		for _, choice := range chunk.Choices {
			if choice.Delta.Content == "" {
				continue
			}
			if err := onDelta(choice.Delta.Content); err != nil {
				return usage, err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return usage, fmt.Errorf("%w: read stream: %w", domain.ErrGatewayUnavailable, err)
	}
	return usage, fmt.Errorf("%w: stream ended before [DONE]", domain.ErrGatewayUnavailable)
}

// maxTokens bounds a reported token count; maxModelName a reported model
// name, which is shown to the member.
const (
	maxTokens    = 100_000_000
	maxModelName = 200
)

// modelName matches the model names the reply metadata keeps: letters,
// digits and the punctuation of provider names, without spaces.
var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]*$`)

// usage folds what a chunk reports into what the stream reported so far: a
// later model name or counter replaces an earlier one, and an implausible
// value is ignored.
func (c streamChunk) usage(usage domain.ReplyUsage) domain.ReplyUsage {
	if len(c.Model) <= maxModelName && modelName.MatchString(c.Model) {
		usage.Model = c.Model
	}
	if c.Usage != nil {
		if c.Usage.PromptTokens >= 0 && c.Usage.PromptTokens <= maxTokens {
			usage.PromptTokens = c.Usage.PromptTokens
		}
		if c.Usage.CompletionTokens >= 0 && c.Usage.CompletionTokens <= maxTokens {
			usage.CompletionTokens = c.Usage.CompletionTokens
		}
	}
	return usage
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
// an unknown model for completions, an unknown organization for the quota, a
// wrong base URL for the model list.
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
