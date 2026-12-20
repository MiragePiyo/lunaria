package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/text"
)

// Client calls an OpenAI-compatible chat completions API.
type Client struct {
	BaseURL         string
	APIKey          string
	Model           string
	FallbackBaseURL string
	FallbackAPIKey  string
	FallbackModel   string
	Reasoning       string
	UserAgent       string
	HTTP            *http.Client
	// Normalize はモデルが受けない reasoning_effort を寄せる。nil ならそのまま。
	Normalize func(model, requested string) (effective string, changed bool)
	// Idle はストリームでトークンが途切れてよい時間。0 なら 30 秒。
	Idle time.Duration
}

// ErrNoModelList は GET /models が無いときの印。
var ErrNoModelList = errors.New("model list is not available")

// ModelInfo は一覧の1件。Known は reasoning の選択肢が載っていたとき。
type ModelInfo struct {
	ID      string
	Efforts []string
	Known   bool
}

// ProbeError は切替前の試し呼び出しが失敗した印。設定は変えない。
type ProbeError struct{ Err error }

func (e *ProbeError) Error() string {
	if e == nil || e.Err == nil {
		return "probe failed"
	}
	return e.Err.Error()
}

func (e *ProbeError) Unwrap() error { return e.Err }

// Complete performs one completion. A 400 that still carries json_schema or
// temperature is retried once without them: DeepSeek rejects json_schema, and
// a thinking request that also sets temperature fails the same way after the
// schema is removed. A 429, 5xx, or timeout is retried once. The second try
// uses the fallback model when one is configured.
func (c *Client) Complete(ctx context.Context, req Request) (Response, error) {
	res, err := c.finish(ctx, req, false)
	if err != nil && isBadRequest(err) && (req.JSONSchema != nil || req.Temperature != nil) {
		req.JSONSchema = nil
		req.Temperature = nil
		res, err = c.finish(ctx, req, false)
	}
	if err != nil && retryable(err) && !req.NoFallback {
		res, err = c.finish(ctx, req, true)
	}
	if empty, ok := emptyOf(err); ok {
		slog.Warn("empty completion",
			"kind", req.Kind,
			"finish_reason", empty.Finish,
			"reasoning_tokens", empty.ReasoningTokens,
			"completion_tokens", empty.CompletionTokens,
			"max_tokens", sentMaxTokens(req, res),
			"effort", res.Effort,
		)
		if next, ok := retryForEmpty(req, res); ok {
			res2, err2 := c.finish(ctx, next, false)
			if err2 == nil {
				slog.Info("empty completion recovered", "kind", req.Kind, "effort", res2.Effort, "finish_reason", res2.FinishReason)
				return res2, nil
			}
			return Response{}, err2
		}
	}
	if err != nil {
		return Response{}, err
	}
	return res, nil
}

func (c *Client) finish(ctx context.Context, req Request, fallback bool) (Response, error) {
	res, err := c.attempt(ctx, req, fallback)
	if err != nil {
		return res, err
	}
	if strings.TrimSpace(res.Content) == "" && len(res.ToolCalls) == 0 {
		return res, &EmptyError{
			Finish:           res.FinishReason,
			ReasoningTokens:  res.Usage.ReasoningTokens,
			CompletionTokens: res.Usage.CompletionTokens,
		}
	}
	return res, nil
}

func sentMaxTokens(req Request, res Response) int {
	if res.SentMaxTokens > 0 {
		return res.SentMaxTokens
	}
	return req.MaxTokens
}

func emptyOf(err error) (*EmptyError, bool) {
	var empty *EmptyError
	if errors.As(err, &empty) {
		return empty, true
	}
	return nil, false
}

// retryForEmpty は finish_reason=length の空応答を、同じ effort のまま上限を倍にして1回だけやり直す。
func retryForEmpty(req Request, res Response) (Request, bool) {
	truncated := res.FinishReason == "length" || res.FinishReason == "max_tokens"
	if !truncated || req.MaxTokens <= 0 || req.MaxTokens >= 32768 {
		return req, false
	}
	bumped := req.MaxTokens * 2
	if bumped > 32768 {
		bumped = 32768
	}
	if bumped <= req.MaxTokens {
		return req, false
	}
	next := req
	next.MaxTokens = bumped
	return next, true
}

// budgetTokens は推論の分を本文枠の外に足す。
// 試し呼び出しのような極小枠と、推論なしの呼び出しはそのままにする。
func budgetTokens(visible int, effort string) int {
	if visible <= 0 {
		return 0
	}
	extra := 0
	switch effort {
	case "low":
		extra = 2048
	case "medium":
		extra = 4096
	case "high", "max":
		extra = 8192
	}
	if extra == 0 || visible < 64 {
		return visible
	}
	const maxCompletion = 32768
	total := visible + extra
	if total > maxCompletion {
		if visible >= maxCompletion {
			return visible
		}
		return maxCompletion
	}
	return total
}

func (c *Client) attempt(ctx context.Context, req Request, fallback bool) (Response, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	key := c.APIKey
	model := c.Model
	if req.Model != "" {
		model = req.Model
	}
	if fallback && c.FallbackModel != "" {
		model = c.FallbackModel
		if c.FallbackBaseURL != "" {
			base = strings.TrimRight(c.FallbackBaseURL, "/")
		}
		if c.FallbackAPIKey != "" {
			key = c.FallbackAPIKey
		}
	}
	if key == "" {
		return Response{}, &StatusError{Code: 401}
	}
	reasoning := c.Reasoning
	if req.EffortSet {
		reasoning = req.Effort
	}
	requested := reasoning
	if c.Normalize != nil {
		next, changed := c.Normalize(model, reasoning)
		if changed {
			slog.Info("reasoning effort adjusted", "kind", req.Kind, "model", model, "from", requested, "to", next)
		}
		reasoning = next
	}
	req.MaxTokens = budgetTokens(req.MaxTokens, reasoning)
	sent := req.MaxTokens
	body, err := buildBody(base, model, reasoning, req)
	if err != nil {
		return Response{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+key)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	ua := c.UserAgent
	if ua == "" {
		ua = "lunaria-bot/1.0"
	}
	httpReq.Header.Set("User-Agent", ua)
	// OpenCode Go の chat completions は x-opencode-session が無いと HTTP 400 MissingSessionID。
	// 呼び出し元の値（チャンネル ID など）を優先し、空なら kind から安定した ses_ を付ける。
	session := strings.TrimSpace(req.Session)
	if session == "" {
		kind := strings.TrimSpace(req.Kind)
		if kind == "" {
			kind = "default"
		}
		session = "ses_" + kind
	}
	req.Session = session
	httpReq.Header.Set("x-opencode-session", session)
	start := time.Now()
	fail := func(err error) (Response, error) {
		slog.Warn("llm call failed", "kind", req.Kind, "model", model, "max_tokens", sent, "elapsed", time.Since(start).Round(time.Millisecond).String(), "err", err)
		return Response{}, err
	}
	resp, err := c.http().Do(httpReq)
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		slog.Warn("llm http error", "kind", req.Kind, "status", resp.StatusCode, "bytes", len(raw), "body", errorSnippet(raw))
		return fail(&StatusError{Code: resp.StatusCode})
	}
	var out Response
	if req.Stream && streamResponse(resp) {
		out, err = c.collectStream(ctx, resp.Body)
	} else {
		var raw []byte
		raw, err = io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err == nil {
			out, err = decodeCompletion(raw)
		}
	}
	if err != nil {
		return fail(err)
	}
	out.Usage.Model = model
	out.Effort = reasoning
	out.SentMaxTokens = sent
	if out.Model == "" {
		out.Model = model
	}
	var allowance any
	if out.Usage.Allowance != nil {
		allowance = *out.Usage.Allowance
	}
	effortLog := reasoning
	if effortLog == "" {
		effortLog = "omit"
	}
	attrs := []any{
		"kind", req.Kind,
		"model", out.Model,
		"effort", effortLog,
		"prompt_tokens", out.Usage.PromptTokens,
		"cached_tokens", out.Usage.CachedTokens,
		"cache_read", out.Usage.CacheRead,
		"completion_tokens", out.Usage.CompletionTokens,
		"reasoning_tokens", out.Usage.ReasoningTokens,
		"finish_reason", out.FinishReason,
		"max_tokens", req.MaxTokens,
		"allowance", allowance,
		"latency_ms", time.Since(start).Milliseconds(),
		"session", req.Session,
		"usage", string(out.Usage.Raw),
	}
	if requested != reasoning {
		attrs = append(attrs, "effort_from", requested)
	}
	slog.Info("llm usage", attrs...)
	return out, nil
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	// 全体の待ちは呼び出しの context が決める。ここを短くすると、その前に切れる。
	return &http.Client{}
}

func buildBody(base, model, reasoning string, req Request) ([]byte, error) {
	mistral := MistralAPI(base)
	msgs := make([]json.RawMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		b, err := marshalMessage(m, mistral)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, b)
	}
	payload := map[string]any{
		"model":    model,
		"messages": msgs,
	}
	if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}
	if req.Stream {
		payload["stream"] = true
		// Mistral rejects stream_options with 422 extra_forbidden.
		if !mistral {
			payload["stream_options"] = map[string]any{"include_usage": true}
		}
	}
	if reasoning != "" {
		payload["reasoning_effort"] = reasoning
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	switch {
	case req.JSONSchema != nil:
		name := req.SchemaName
		if name == "" {
			name = "result"
		}
		payload["response_format"] = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   name,
				"strict": false,
				"schema": req.JSONSchema,
			},
		}
	case req.JSONObject:
		payload["response_format"] = map[string]any{"type": "json_object"}
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, tool := range req.Tools {
			params := tool.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        tool.Name,
					"description": tool.Description,
					"parameters":  params,
				},
			})
		}
		payload["tools"] = tools
		choice := req.ToolChoice
		if choice == "" {
			choice = "auto"
		}
		payload["tool_choice"] = choice
	}
	return json.Marshal(payload)
}

func (m Message) MarshalJSON() ([]byte, error) {
	return marshalMessage(m, false)
}

func marshalMessage(m Message, mistral bool) ([]byte, error) {
	payload := map[string]any{"role": m.Role}
	switch {
	case m.Role == "tool":
		payload["content"] = m.Content
		payload["tool_call_id"] = m.ToolCallID
	case len(m.ToolCalls) > 0:
		payload["content"] = assistantContent(m, mistral)
		if !mistral && m.Reasoning != "" {
			payload["reasoning_content"] = m.Reasoning
		}
		calls := make([]map[string]any, 0, len(m.ToolCalls))
		for _, tc := range m.ToolCalls {
			calls = append(calls, map[string]any{
				"id":   tc.ID,
				"type": "function",
				"function": map[string]any{
					"name":      tc.Name,
					"arguments": tc.Arguments,
				},
			})
		}
		payload["tool_calls"] = calls
	default:
		if mistral && m.Reasoning != "" && m.Role == "assistant" {
			payload["content"] = assistantContent(m, true)
		} else {
			payload["content"] = m.Content
		}
	}
	return json.Marshal(payload)
}

// assistantContent is the assistant payload. Mistral rejects reasoning_content,
// so a replayed thinking trace is sent as a typed thinking chunk instead.
func assistantContent(m Message, mistral bool) any {
	if mistral && m.Reasoning != "" {
		parts := []map[string]any{{
			"type": "thinking",
			"thinking": []map[string]any{{
				"type": "text",
				"text": m.Reasoning,
			}},
		}}
		if m.Content != "" {
			parts = append(parts, map[string]any{"type": "text", "text": m.Content})
		}
		return parts
	}
	if m.Content == "" {
		return nil
	}
	return m.Content
}

func decodeCompletion(raw []byte) (Response, error) {
	var wire struct {
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          json.RawMessage `json:"content"`
				ReasoningContent json.RawMessage `json:"reasoning_content"`
				Reasoning        json.RawMessage `json:"reasoning"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return Response{}, fmt.Errorf("completion json: %w", err)
	}
	if len(wire.Choices) == 0 {
		return Response{}, fmt.Errorf("completion has no choices")
	}
	msg := wire.Choices[0].Message
	visible, embedded := splitContent(msg.Content)
	content := stripThink(strings.TrimSpace(visible))
	reasoning := reasoningField(msg.ReasoningContent)
	if reasoning == "" {
		reasoning = reasoningField(msg.Reasoning)
	}
	if reasoning == "" {
		reasoning = strings.TrimSpace(embedded)
	}
	candidate := reasoning
	if candidate == "" {
		candidate = rawJSONObject(msg.ReasoningContent)
	}
	if candidate == "" {
		candidate = rawJSONObject(msg.Reasoning)
	}
	content = visibleContent(content, candidate, wire.Choices[0].FinishReason)
	out := Response{
		Content:      content,
		Reasoning:    reasoning,
		Model:        wire.Model,
		FinishReason: wire.Choices[0].FinishReason,
		Usage:        parseUsage(wire.Usage),
	}
	for _, tc := range msg.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: tc.Function.Arguments,
		})
	}
	return out, nil
}

// decodeDelta はストリームの1差分。前後の空白や改行も本文なので、落とさない。
// 配列の content は本文チャンクだけを返し、思考チャンクと生の JSON は出さない。
func decodeDelta(raw json.RawMessage) string {
	text, _ := splitContent(raw)
	return text
}

func rawJSONObject(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' || !json.Valid(raw) {
		return ""
	}
	return string(raw)
}

func textField(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" || raw[0] != '"' {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

// visibleContent は content が空で、切れていないときだけ reasoning 内の JSON を本文にする。
// 推論の地の文は Discord に出さない。length で切れた JSON は使わない。
func visibleContent(content, reasoning, finish string) string {
	trimmed := strings.TrimSpace(content)
	reasoning = strings.TrimSpace(reasoning)
	if reasoning != "" && trimmed == reasoning {
		trimmed = ""
		content = ""
	}
	if trimmed != "" {
		return content
	}
	if finish == "length" || finish == "max_tokens" {
		return ""
	}
	obj := jsonObject(reasoning)
	if obj == "" {
		return ""
	}
	slog.Info("completion content from reasoning", "finish_reason", finish)
	return obj
}

func jsonObject(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "{") && json.Valid([]byte(s)) {
		return s
	}
	return lastJSONObject(s)
}

func lastJSONObject(s string) string {
	rs := []rune(s)
	if len(rs) > 8000 {
		rs = rs[len(rs)-8000:]
	}
	str := string(rs)
	last := ""
	for i := 0; i < len(str); i++ {
		if str[i] != '{' {
			continue
		}
		obj := matchObject(str[i:])
		if obj == "" {
			continue
		}
		last = obj
		i += len(obj) - 1
	}
	return last
}

func matchObject(s string) string {
	depth := 0
	inStr := false
	esc := false
	for j := 0; j < len(s); j++ {
		c := s[j]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				cand := s[:j+1]
				if json.Valid([]byte(cand)) {
					return cand
				}
				return ""
			}
		}
	}
	return ""
}

func stripThink(s string) string {
	return text.StripThink(s)
}

func parseUsage(raw json.RawMessage) Usage {
	u := Usage{Raw: append(json.RawMessage(nil), raw...)}
	if len(raw) == 0 {
		return u
	}
	var wire struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		PromptDetails    struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionDetails struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
		OutputDetails struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"output_tokens_details"`
		ReasoningTokens int `json:"reasoning_tokens"`
		OpenCode        struct {
			Allowance *float64 `json:"allowance"`
			Tokens    struct {
				CacheRead int `json:"cache_read"`
			} `json:"tokens"`
		} `json:"opencode"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return u
	}
	u.PromptTokens = wire.PromptTokens
	u.CompletionTokens = wire.CompletionTokens
	u.ReasoningTokens = wire.CompletionDetails.ReasoningTokens
	if u.ReasoningTokens == 0 {
		u.ReasoningTokens = wire.OutputDetails.ReasoningTokens
	}
	if u.ReasoningTokens == 0 {
		u.ReasoningTokens = wire.ReasoningTokens
	}
	u.CachedTokens = wire.PromptDetails.CachedTokens
	u.CacheRead = wire.OpenCode.Tokens.CacheRead
	u.Allowance = wire.OpenCode.Allowance
	return u
}

// Probe はモデルが返事できるかの短い試し。空の本文でも HTTP が成功なら通す。
func (c *Client) Probe(ctx context.Context, model, effort string) error {
	_, err := c.attempt(ctx, Request{
		Kind:      "probe",
		Model:     model,
		Effort:    effort,
		EffortSet: true,
		MaxTokens: 8,
		Messages:  []Message{{Role: "user", Content: "ping"}},
	}, false)
	if err != nil {
		return &ProbeError{Err: err}
	}
	return nil
}

// ListModels は OpenAI 互換の GET /models。無ければ ErrNoModelList。
func (c *Client) ListModels(ctx context.Context) ([]ModelInfo, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	key := c.APIKey
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Accept", "application/json")
	ua := c.UserAgent
	if ua == "" {
		ua = "lunaria-bot/1.0"
	}
	req.Header.Set("User-Agent", ua)
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		return nil, ErrNoModelList
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		slog.Warn("llm models http", "status", resp.StatusCode, "bytes", len(raw))
		return nil, &StatusError{Code: resp.StatusCode}
	}
	return parseModelList(raw)
}

func parseModelList(raw []byte) ([]ModelInfo, error) {
	var asObj struct {
		Data []json.RawMessage `json:"data"`
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &asObj); err == nil && asObj.Data != nil {
		items = asObj.Data
	} else if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("models json: %w", err)
	}
	out := make([]ModelInfo, 0, len(items))
	for _, item := range items {
		var head struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(item, &head); err != nil || strings.TrimSpace(head.ID) == "" {
			continue
		}
		efforts, known := effortsFromItem(item)
		out = append(out, ModelInfo{ID: head.ID, Efforts: efforts, Known: known})
	}
	return out, nil
}

func effortsFromItem(raw json.RawMessage) ([]string, bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, false
	}
	blob, ok := obj["reasoning_options"]
	if !ok {
		if meta, ok := obj["meta"]; ok {
			return effortsFromItem(meta)
		}
		return nil, false
	}
	var opts []struct {
		Type   string   `json:"type"`
		Values []string `json:"values"`
	}
	if err := json.Unmarshal(blob, &opts); err != nil {
		return nil, false
	}
	seen := map[string]bool{}
	var vals []string
	toggle := false
	for _, opt := range opts {
		if strings.EqualFold(opt.Type, "toggle") {
			toggle = true
		}
		for _, v := range opt.Values {
			v = strings.ToLower(strings.TrimSpace(v))
			if v == "" || seen[v] {
				continue
			}
			seen[v] = true
			vals = append(vals, v)
		}
	}
	if toggle && !seen["none"] {
		vals = append(vals, "none")
	}
	return vals, true
}

// errorSnippet is a single log line: secrets masked, length capped.
func errorSnippet(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t':
			return ' '
		default:
			return r
		}
	}, s)
	s = text.RedactSecrets(s)
	const limit = 240
	if utf8.RuneCountInString(s) > limit {
		s = string([]rune(s)[:limit]) + "…"
	}
	return s
}

func isBadRequest(err error) bool {
	var status *StatusError
	return errors.As(err, &status) && (status.Code == 400 || status.Code == 422)
}

func retryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var status *StatusError
	if errors.As(err, &status) {
		return status.Code == 429 || status.Code == 408 || status.Code >= 500
	}
	return false
}
