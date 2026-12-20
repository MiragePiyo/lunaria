package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestMistralAPIDetectsBothBases(t *testing.T) {
	for _, base := range []string{
		"https://api.mistral.ai/v1",
		"https://api.mistral.ai/openai/v1",
		"https://api.mistral.ai/v1/",
	} {
		if !MistralAPI(base) {
			t.Fatalf("expected mistral: %s", base)
		}
	}
	for _, base := range []string{
		"https://opencode.ai/inference/go/openai/v1",
		"http://127.0.0.1:8080/v1",
		"",
	} {
		if MistralAPI(base) {
			t.Fatalf("did not expect mistral: %s", base)
		}
	}
}

func TestMistralOmitsRejectedFields(t *testing.T) {
	body, err := buildBody("https://api.mistral.ai/v1", "deepseek-v4-1-flash-1017", "high", Request{
		Stream:    true,
		MaxTokens: 32,
		Messages: []Message{
			{Role: "user", Content: "search"},
			{
				Role:      "assistant",
				Reasoning: "need a tool",
				ToolCalls: []ToolCall{{ID: "call_1", Name: "web_search", Arguments: `{"query":"x"}`}},
			},
			{Role: "tool", ToolCallID: "call_1", Content: "hit"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if strings.Contains(s, "stream_options") || strings.Contains(s, "include_usage") {
		t.Fatalf("stream_options leaked: %s", s)
	}
	if strings.Contains(s, "reasoning_content") {
		t.Fatalf("reasoning_content leaked: %s", s)
	}
	if !strings.Contains(s, `"stream":true`) || !strings.Contains(s, `"reasoning_effort":"high"`) {
		t.Fatalf("body %s", s)
	}
	if !strings.Contains(s, `"type":"thinking"`) || !strings.Contains(s, "need a tool") {
		t.Fatalf("thinking chunk missing: %s", s)
	}

	openAI, err := buildBody("https://opencode.ai/inference/go/openai/v1", "deepseek-v4.1-flash", "medium", Request{
		Stream: true,
		Messages: []Message{{
			Role:      "assistant",
			Reasoning: "need a tool",
			ToolCalls: []ToolCall{{ID: "call_1", Name: "web_search", Arguments: `{"query":"x"}`}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	keep := string(openAI)
	if !strings.Contains(keep, `"stream_options"`) || !strings.Contains(keep, `"reasoning_content":"need a tool"`) {
		t.Fatalf("openai-compatible body changed: %s", keep)
	}
}

func TestMistralCompleteOmitsRejectedFields(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	c := &Client{
		BaseURL: "https://api.mistral.ai/openai/v1",
		APIKey:  "k",
		Model:   "deepseek-v4-1-flash-1017",
		HTTP:    rewriteClient(t, srv),
	}
	if _, err := c.Complete(context.Background(), Request{
		Kind:   "tool",
		Stream: true,
		Messages: []Message{{
			Role:      "assistant",
			Reasoning: "trace",
			ToolCalls: []ToolCall{{ID: "c1", Name: "calc", Arguments: `{}`}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "stream_options") || strings.Contains(got, "reasoning_content") {
		t.Fatalf("rejected fields sent: %s", got)
	}
}

func TestArrayContentNonStreaming(t *testing.T) {
	res, err := decodeCompletion([]byte(`{
	  "choices":[{"finish_reason":"stop","message":{
	    "content":[
	      {"type":"thinking","thinking":[{"type":"text","text":"hidden-trace"}]},
	      {"type":"text","text":"visible-reply"}
	    ]
	  }}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "visible-reply" {
		t.Fatalf("content %q", res.Content)
	}
	if res.Reasoning != "hidden-trace" {
		t.Fatalf("reasoning %q", res.Reasoning)
	}
	if strings.Contains(res.Content, "thinking") || strings.Contains(res.Content, "[") {
		t.Fatalf("raw json leaked: %q", res.Content)
	}
}

func TestArrayContentStreaming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"thinking\",\"thinking\":[{\"type\":\"text\",\"text\":\"The\"}]}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"thinking\",\"thinking\":[{\"type\":\"text\",\"text\":\"n.\"}]},{\"type\":\"text\",\"text\":\"Hello\"}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\" world\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "m", HTTP: srv.Client()}
	res, err := c.Complete(context.Background(), Request{
		Kind: "reply", Stream: true, MaxTokens: 32,
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "Hello world" {
		t.Fatalf("content %q", res.Content)
	}
	if res.Reasoning != "Then." {
		t.Fatalf("reasoning %q", res.Reasoning)
	}
	if strings.Contains(res.Content, "thinking") || strings.Contains(res.Content, "{") {
		t.Fatalf("raw json leaked: %q", res.Content)
	}
}

func TestDecodeDeltaNeverEmitsRawJSON(t *testing.T) {
	raw := json.RawMessage(`[{"type":"thinking","thinking":[{"type":"text","text":"secret"}]}]`)
	if got := decodeDelta(raw); got != "" {
		t.Fatalf("thinking leaked into delta text: %q", got)
	}
}

func TestMistralEffortMapping(t *testing.T) {
	supported, known := builtinEffort["deepseek-v4-1-flash-1017"], true
	got, changed := AdjustEffort("medium", supported, known)
	if got != "high" || !changed {
		t.Fatalf("medium -> %q changed %v", got, changed)
	}
	got, changed = AdjustEffort("none", supported, known)
	if got != "none" || changed {
		t.Fatalf("none -> %q changed %v", got, changed)
	}
	cat := NewCatalog(nil, nil, "deepseek-v4-1-flash-1017", "deepseek-v4-1-flash-1017", "none", "medium", "medium")
	eff, changed := cat.Normalize("deepseek-v4-1-flash-1017", "medium")
	if eff != "high" || !changed {
		t.Fatalf("catalog %q %v", eff, changed)
	}
}

func TestListModelsMissingAndQuota(t *testing.T) {
	missing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer missing.Close()
	c := &Client{BaseURL: missing.URL, APIKey: "k", HTTP: missing.Client()}
	if _, err := c.ListModels(context.Background()); !errors.Is(err, ErrNoModelList) {
		t.Fatalf("missing list: %v", err)
	}

	quota := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
	}))
	defer quota.Close()
	c = &Client{BaseURL: quota.URL, APIKey: "k", HTTP: quota.Client()}
	_, err := c.ListModels(context.Background())
	var status *StatusError
	if !errors.As(err, &status) || status.Code != 402 || KindOf(err) != "利用上限" {
		t.Fatalf("quota: %v kind %s", err, KindOf(err))
	}
}

func TestUsageURLForMistral(t *testing.T) {
	if got := UsageURLFor("https://api.mistral.ai/v1", "https://opencode.ai/inference/go/v1/usage"); got != "" {
		t.Fatalf("kept opencode usage url: %s", got)
	}
	if got := UsageURLFor("https://opencode.ai/inference/go/openai/v1", "https://opencode.ai/inference/go/v1/usage"); got == "" {
		t.Fatal("opencode usage url dropped")
	}
	if got := UsageURLFor("https://api.mistral.ai/v1", ""); got != "" {
		t.Fatalf("empty %q", got)
	}
}

func rewriteClient(t *testing.T, srv *httptest.Server) *http.Client {
	t.Helper()
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: rewriteHost{target: target, base: srv.Client().Transport}}
}

type rewriteHost struct {
	target *url.URL
	base   http.RoundTripper
}

func (r rewriteHost) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = r.target.Scheme
	clone.URL.Host = r.target.Host
	clone.Host = r.target.Host
	base := r.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}
