// Package decision calls Google AI Studio's Decisions API (Gemini Decision 2).
// One request scores every routing question against the same short state.
package decision

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultEndpoint = "https://generativelanguage.googleapis.com/v1beta/decisions"
	defaultModel    = "gemini-decision-2"
	defaultTimeout  = 3 * time.Second
)

// Client is a small REST client. It does not use an SDK.
// The API key is sent only as x-goog-api-key and is never written to logs.
type Client struct {
	APIKey   string
	Model    string
	Endpoint string
	HTTP     *http.Client
	Timeout  time.Duration
}

// APIError is a non-2xx Decisions response.
// Quota is set for HTTP 429 and for quota / resource-exhausted bodies.
type APIError struct {
	Status  int
	Quota   bool
	Message string
}

func (e *APIError) Error() string {
	if e == nil {
		return "decision api"
	}
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	if e.Quota {
		return fmt.Sprintf("decision api %d quota: %s", e.Status, msg)
	}
	return fmt.Sprintf("decision api %d: %s", e.Status, msg)
}

// Question is one typed check. Criteria is omitted for a bare noul question.
type Question struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
	Criteria     any    `json:"criteria,omitempty"`
}

// Answer is one calibrated result. Unused fields stay zero.
type Answer struct {
	Type          string             `json:"type"`
	Noul          float64            `json:"noul"`
	Choice        string             `json:"choice"`
	Confidence    float64            `json:"confidence"`
	Probabilities map[string]float64 `json:"probabilities"`
	Score         float64            `json:"score"`
}

// Usage is the Decisions API token accounting. Output tokens are always 0.
type Usage struct {
	TotalInputTokens  int `json:"total_input_tokens"`
	TotalOutputTokens int `json:"total_output_tokens"`
	TotalTokens       int `json:"total_tokens"`
}

// Result is a parsed Decisions response plus a local token estimate.
// The request text is not kept here, so logs cannot print it.
type Result struct {
	Answers       map[string]Answer
	Usage         Usage
	TokenEstimate int
	Latency       time.Duration
}

type wireResponse struct {
	Answers map[string]Answer `json:"answers"`
	Usage   Usage             `json:"usage"`
	Error   *struct {
		Code    any    `json:"code"`
		Status  string `json:"status"`
		Message string `json:"message"`
	} `json:"error"`
}

// Classify posts one batch. The context should already carry the deadline.
func (c *Client) Classify(ctx context.Context, in Input) (res Result, err error) {
	start := time.Now()
	defer func() { res.Latency = time.Since(start) }()
	if c == nil || strings.TrimSpace(c.APIKey) == "" {
		return Result{}, fmt.Errorf("decision api key is empty")
	}
	model := strings.TrimSpace(c.Model)
	if model == "" {
		model = defaultModel
	}
	state := State(in)
	questions := Questions()
	body, err := json.Marshal(struct {
		Model     string              `json:"model"`
		Input     string              `json:"input"`
		Questions map[string]Question `json:"questions"`
	}{
		Model:     model,
		Input:     state,
		Questions: questions,
	})
	if err != nil {
		return Result{}, err
	}
	estimate := EstimateTokens(state, len(questions))
	endpoint := c.Endpoint
	if strings.TrimSpace(endpoint) == "" {
		endpoint = defaultEndpoint
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", c.APIKey)
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}
	httpRes, err := httpClient.Do(req)
	if err != nil {
		return Result{TokenEstimate: estimate}, err
	}
	defer httpRes.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(httpRes.Body, 1<<20))
	if err != nil {
		return Result{TokenEstimate: estimate}, err
	}
	if httpRes.StatusCode < 200 || httpRes.StatusCode >= 300 {
		return Result{TokenEstimate: estimate}, apiErr(httpRes.StatusCode, raw, c.APIKey)
	}
	var wire wireResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return Result{TokenEstimate: estimate}, fmt.Errorf("decision json: %w", err)
	}
	if wire.Error != nil && strings.TrimSpace(wire.Error.Message) != "" {
		return Result{TokenEstimate: estimate}, apiErr(httpRes.StatusCode, raw, c.APIKey)
	}
	if len(wire.Answers) == 0 {
		return Result{TokenEstimate: estimate}, fmt.Errorf("decision json: no answers")
	}
	return Result{
		Answers:       wire.Answers,
		Usage:         wire.Usage,
		TokenEstimate: estimate,
	}, nil
}

func apiErr(status int, raw []byte, key string) error {
	msg := strings.TrimSpace(redact(string(raw), key))
	var wire wireResponse
	if json.Unmarshal(raw, &wire) == nil && wire.Error != nil && strings.TrimSpace(wire.Error.Message) != "" {
		msg = redact(strings.TrimSpace(wire.Error.Message), key)
	}
	if utf8.RuneCountInString(msg) > 240 {
		msg = string([]rune(msg)[:240])
	}
	quota := status == http.StatusTooManyRequests || quotaText(msg) || quotaText(string(raw))
	return &APIError{Status: status, Quota: quota, Message: msg}
}

func quotaText(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "quota") || strings.Contains(s, "resource_exhausted") || strings.Contains(s, "rate limit")
}

func redact(s, key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[redacted]")
}

// EstimateTokens is a local upper-ish count: the shared state in runes,
// plus a fixed allowance per question for instructions and criteria.
// The API's total_input_tokens is the billed figure and is logged beside this.
func EstimateTokens(state string, questions int) int {
	if questions < 1 {
		questions = 1
	}
	return utf8.RuneCountInString(state) + questions*80
}
