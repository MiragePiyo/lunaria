package llm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompleteDropsReasoning(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "lunaria-bot/1.0" {
			t.Errorf("user agent %s", r.Header.Get("User-Agent"))
		}
		if r.Header.Get("x-opencode-session") != "chan-1" {
			t.Errorf("session %s", r.Header.Get("x-opencode-session"))
		}
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, string(body))
		if !strings.Contains(string(body), `"reasoning_effort":"low"`) {
			t.Errorf("body %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "model":"deepseek-v4.1-flash",
		  "choices":[{"message":{
		    "role":"assistant",
		    "content":"<think>secret-reasoning</think>{\"mode\":\"silent\"}",
		    "reasoning_content":"secret-reasoning"
		  }}],
		  "usage":{
		    "prompt_tokens":10,
		    "completion_tokens":4,
		    "prompt_tokens_details":{"cached_tokens":7},
		    "opencode":{"allowance":0.01,"tokens":{"cache_read":7}}
		  }
		}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4.1-flash", Reasoning: "low", UserAgent: "lunaria-bot/1.0", HTTP: srv.Client()}
	res, err := c.Complete(context.Background(), Request{
		Kind:     "reply",
		Session:  "chan-1",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Content, "secret-reasoning") {
		t.Fatalf("reasoning leaked into content: %q", res.Content)
	}
	if res.Content != `{"mode":"silent"}` {
		t.Fatalf("content %q", res.Content)
	}
	if res.Reasoning != "secret-reasoning" {
		t.Fatalf("reasoning not retained for replay: %q", res.Reasoning)
	}
	if res.Usage.CachedTokens != 7 || res.Usage.CacheRead != 7 {
		t.Fatalf("usage %+v", res.Usage)
	}
}

func TestEmptySessionStillSendsHeader(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("x-opencode-session")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"m","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "m", HTTP: srv.Client()}
	if _, err := c.Complete(context.Background(), Request{
		Kind:     "memory_notes",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got != "ses_memory_notes" {
		t.Fatalf("header %q", got)
	}
}

func TestToolReplayKeepsReasoningOffContent(t *testing.T) {
	msg := Message{
		Role:      "assistant",
		Reasoning: "hidden-trace",
		ToolCalls: []ToolCall{{ID: "call_1", Name: "web_search", Arguments: `{"query":"x"}`}},
	}
	b, err := msg.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "hidden-trace") || !strings.Contains(s, "web_search") {
		t.Fatalf("replay body %s", s)
	}
	if strings.Contains(s, "goroutine") {
		t.Fatal(s)
	}
}

func TestRetryFallbackOn429(t *testing.T) {
	var models []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"model":"primary"`) {
			models = append(models, "primary")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		models = append(models, "fallback")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{}}`)
	}))
	defer srv.Close()
	c := &Client{
		BaseURL: srv.URL, APIKey: "k", Model: "primary",
		FallbackBaseURL: srv.URL, FallbackAPIKey: "k", FallbackModel: "fallback",
		HTTP: srv.Client(),
	}
	res, err := c.Complete(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "ok" {
		t.Fatalf("content %q models %v", res.Content, models)
	}
	if len(models) != 2 || models[0] != "primary" || models[1] != "fallback" {
		t.Fatalf("models %v", models)
	}
}

func TestRequestEffortOverridesAndCanOmit(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"m","choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	c := &Client{
		BaseURL: srv.URL, APIKey: "k", Model: "client-model", Reasoning: "low", HTTP: srv.Client(),
		Normalize: func(model, requested string) (string, bool) {
			if model == "glm-5.3-flash" && requested == "medium" {
				return "high", true
			}
			return requested, false
		},
	}
	if _, err := c.Complete(context.Background(), Request{
		Kind: "reply", Model: "glm-5.3-flash", Effort: "medium", EffortSet: true,
		Messages: []Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Complete(context.Background(), Request{
		Kind: "router", Effort: "", EffortSet: true,
		Messages: []Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bodies[0], `"model":"glm-5.3-flash"`) || !strings.Contains(bodies[0], `"reasoning_effort":"high"`) {
		t.Fatalf("mapped %s", bodies[0])
	}
	if strings.Contains(bodies[1], "reasoning_effort") || !strings.Contains(bodies[1], `"model":"client-model"`) {
		t.Fatalf("omit %s", bodies[1])
	}
}

func TestBudgetTokensLeavesProbeAndRaisesReasoning(t *testing.T) {
	if budgetTokens(200, "low") != 2248 || budgetTokens(800, "high") != 8992 || budgetTokens(800, "") != 800 || budgetTokens(120, "none") != 120 {
		t.Fatalf("budget %d %d %d %d", budgetTokens(200, "low"), budgetTokens(800, "high"), budgetTokens(800, ""), budgetTokens(120, "none"))
	}
	if budgetTokens(8, "high") != 8 || budgetTokens(7000, "max") != 15192 || budgetTokens(16000, "high") != 24192 {
		t.Fatalf("probe or cap %d %d %d", budgetTokens(8, "high"), budgetTokens(7000, "max"), budgetTokens(16000, "high"))
	}
}

func TestLengthEmptyDoesNotUseReasoningJSON(t *testing.T) {
	res, err := decodeCompletion([]byte(`{
	  "choices":[{"finish_reason":"length","message":{
	    "content":null,
	    "reasoning_content":"考えた {\"mode\":\"silent\"}"
	  }}],
	  "usage":{"completion_tokens":200,"completion_tokens_details":{"reasoning_tokens":200}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "" || res.FinishReason != "length" || res.Usage.ReasoningTokens != 200 {
		t.Fatalf("%+v", res)
	}
}

func TestStopUsesJSONHiddenInReasoning(t *testing.T) {
	res, err := decodeCompletion([]byte(`{
	  "choices":[{"finish_reason":"stop","message":{
	    "content":"",
	    "reasoning_content":"途中のメモ\n{\"mode\":\"reply\",\"text\":\"はいはい\"}"
	  }}],
	  "usage":{"output_tokens_details":{"reasoning_tokens":12}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != `{"mode":"reply","text":"はいはい"}` || res.Usage.ReasoningTokens != 12 {
		t.Fatalf("%+v", res)
	}
	if strings.Contains(res.Content, "途中のメモ") {
		t.Fatalf("prose leaked %q", res.Content)
	}
}

func TestEmptyContentRetriesOnceAtLowerEffort(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		w.Header().Set("Content-Type", "application/json")
		if len(bodies) == 1 {
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":null,"reasoning_content":"考え中"}}],"usage":{"completion_tokens":800,"completion_tokens_details":{"reasoning_tokens":800}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"mode\":\"reply\",\"text\":\"付き合いますよ\"}"}}],"usage":{"completion_tokens":20}}`)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4.1-flash", Reasoning: "high", HTTP: srv.Client()}
	res, err := c.Complete(context.Background(), Request{
		Kind: "reply", MaxTokens: 800,
		Messages: []Message{{Role: "user", Content: "お話ししよ"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != `{"mode":"reply","text":"付き合いますよ"}` {
		t.Fatalf("content %q", res.Content)
	}
	if strings.Contains(res.Content, "空") || strings.Contains(res.Content, "考え中") {
		t.Fatalf("mixed %q", res.Content)
	}
	if len(bodies) != 2 {
		t.Fatalf("calls %d", len(bodies))
	}
	if !strings.Contains(bodies[0], `"reasoning_effort":"high"`) || !strings.Contains(bodies[0], `"max_tokens":8992`) {
		t.Fatalf("first %s", bodies[0])
	}
	if !strings.Contains(bodies[1], `"reasoning_effort":"high"`) || strings.Contains(bodies[1], `"reasoning_effort":"none"`) || !strings.Contains(bodies[1], `"max_tokens":9792`) {
		t.Fatalf("retry %s", bodies[1])
	}
}

func TestEmptyCompletionLogsSentMaxTokens(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":null,"reasoning_content":"考え中"}}],"usage":{"completion_tokens":1824,"completion_tokens_details":{"reasoning_tokens":1824}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"答えは8"}}]}`)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4.1-flash", HTTP: srv.Client()}
	res, err := c.Complete(context.Background(), Request{
		Kind: "reply", Effort: "medium", EffortSet: true, MaxTokens: 800,
		Messages: []Message{{Role: "user", Content: "問題解いて"}},
	})
	if err != nil || res.Content != "答えは8" || res.Effort != "medium" {
		t.Fatalf("err %v content %q effort %q", err, res.Content, res.Effort)
	}
	log := buf.String()
	warn := log[strings.Index(log, "empty completion"):]
	if i := strings.Index(warn, "\n"); i >= 0 {
		warn = warn[:i]
	}
	if !strings.Contains(warn, "max_tokens=4896") || strings.Contains(warn, "max_tokens=800") {
		t.Fatalf("warn %s", warn)
	}
}

func TestNoneEffortEmptyStillRetriesWithoutDroppingEffort(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		w.Header().Set("Content-Type", "application/json")
		if len(bodies) == 1 {
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":null}}],"usage":{"completion_tokens":120,"completion_tokens_details":{"reasoning_tokens":120}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"respond\":false,\"reason\":\"噂\"}"}}]}`)
	}))
	defer srv.Close()
	c := &Client{
		BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4.1-flash",
		FallbackModel: "should-not-run", Reasoning: "high", HTTP: srv.Client(),
	}
	res, err := c.Complete(context.Background(), Request{
		Kind: "interject", Model: "hy4-flash-free", Effort: "none", EffortSet: true,
		NoFallback: true, MaxTokens: 120,
		Messages: []Message{{Role: "user", Content: "ルナリアって"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content == "" || res.Effort != "none" {
		t.Fatalf("content %q effort %q", res.Content, res.Effort)
	}
	if len(bodies) != 2 {
		t.Fatalf("calls %d", len(bodies))
	}
	for i, body := range bodies {
		if !strings.Contains(body, `"model":"hy4-flash-free"`) || !strings.Contains(body, `"reasoning_effort":"none"`) || strings.Contains(body, "should-not-run") {
			t.Fatalf("call %d %s", i, body)
		}
	}
	if !strings.Contains(bodies[0], `"max_tokens":120`) || !strings.Contains(bodies[1], `"max_tokens":240`) {
		t.Fatalf("budgets %s | %s", bodies[0], bodies[1])
	}
}

func TestEmptyContentFinalFailureStaysEmpty(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}],"usage":{"completion_tokens":10,"reasoning_tokens":10}}`)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "m", Reasoning: "low", HTTP: srv.Client()}
	_, err := c.Complete(context.Background(), Request{
		Kind: "window", MaxTokens: 200,
		Messages: []Message{{Role: "user", Content: "x"}},
	})
	if n != 2 {
		t.Fatalf("calls %d", n)
	}
	var empty *EmptyError
	if !errors.As(err, &empty) || empty.Finish != "length" || KindOf(err) != "出力上限" {
		t.Fatalf("%v", err)
	}
}

func TestJSONObjectOmitsSchemaAndTemperature(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"notes\":[]}"}}]}`)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4.1-flash", HTTP: srv.Client()}
	_, err := c.Complete(context.Background(), Request{
		Kind: "memory_notes", Model: "deepseek-v4.1-flash", Effort: "low", EffortSet: true,
		MaxTokens: 700, JSONObject: true,
		Messages: []Message{
			{Role: "system", Content: "JSONだけを返す"},
			{Role: "user", Content: "今日の発言"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, `"response_format":{"type":"json_object"}`) || strings.Contains(body, "json_schema") || strings.Contains(body, "temperature") {
		t.Fatalf("body %s", body)
	}
	if !strings.Contains(body, `"reasoning_effort":"low"`) || !strings.Contains(body, `"max_tokens":`) {
		t.Fatalf("body %s", body)
	}
}

func TestBadRequestDropsSchemaAndTemperature(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		if strings.Contains(string(raw), "json_schema") || strings.Contains(string(raw), "temperature") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"rejected sk-abcdefghijklmnopqrstuvwxyz","type":"invalid_request_error"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"summary\":\"ok\"}"}}]}`)
	}))
	defer srv.Close()
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	zero := 0.0
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4.1-flash", HTTP: srv.Client()}
	res, err := c.Complete(context.Background(), Request{
		Kind: "memory_notes", Effort: "low", EffortSet: true, MaxTokens: 700,
		Temperature: &zero,
		JSONSchema:  map[string]any{"type": "object"},
		SchemaName:  "memory_notes",
		Messages:    []Message{{Role: "user", Content: "メモ"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != `{"summary":"ok"}` || len(bodies) != 2 {
		t.Fatalf("content %q calls %d", res.Content, len(bodies))
	}
	if !strings.Contains(bodies[0], "json_schema") || !strings.Contains(bodies[0], "temperature") {
		t.Fatalf("first %s", bodies[0])
	}
	if strings.Contains(bodies[1], "json_schema") || strings.Contains(bodies[1], "temperature") {
		t.Fatalf("retry %s", bodies[1])
	}
	logged := logs.String()
	if !strings.Contains(logged, "llm http error") || !strings.Contains(logged, "rejected ***") || strings.Contains(logged, "sk-abc") {
		t.Fatalf("log %s", logged)
	}
}

func TestErrorSnippetTruncates(t *testing.T) {
	long := `{"error":{"message":"` + strings.Repeat("あ", 400) + `"}}`
	got := errorSnippet([]byte(long))
	if !strings.HasSuffix(got, "…") || len([]rune(got)) > 241 {
		t.Fatalf("len %d %q", len([]rune(got)), got[:40])
	}
}
