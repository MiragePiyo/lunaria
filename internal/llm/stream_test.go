package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamAssemblesAndIdles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"stream":true`) {
			t.Fatalf("body %s", body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"描\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"いたわ\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "m", HTTP: srv.Client(), Idle: time.Second}
	res, err := c.Complete(context.Background(), Request{
		Kind: "reply", Stream: true, MaxTokens: 16000,
		Messages: []Message{{Role: "user", Content: "猫"}},
	})
	if err != nil || res.Content != "描いたわ" || res.FinishReason != "stop" || res.Usage.CompletionTokens != 2 {
		t.Fatalf("err %v %+v", err, res)
	}
}

func TestStreamKeepsDeltaWhitespace(t *testing.T) {
	deltas := []string{"<svg ", "viewBox=\"0 0 ", "720 460\"", ">\n", " <path ", "\n", " d=\"M1\""}
	want := strings.Join(deltas, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, d := range deltas {
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":"+string(raw)+"}}]}\n\n")
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "m", HTTP: srv.Client(), Idle: time.Second}
	res, err := c.Complete(context.Background(), Request{
		Kind: "reply", Stream: true, MaxTokens: 16000,
		Messages: []Message{{Role: "user", Content: "猫"}},
	})
	if err != nil || res.Content != want {
		t.Fatalf("err %v\ngot %q\nwant %q", err, res.Content, want)
	}
}

func TestStreamIdleTimeoutLogs(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"…\"}}]}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(500 * time.Millisecond)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "slow", HTTP: srv.Client(), Idle: 40 * time.Millisecond}
	_, err := c.Complete(context.Background(), Request{
		Kind: "reply", Stream: true, MaxTokens: 16000, NoFallback: true,
		Messages: []Message{{Role: "user", Content: "猫"}},
	})
	if err == nil || KindOf(err) != "タイムアウト" {
		t.Fatal(err)
	}
	log := buf.String()
	if !strings.Contains(log, "llm call failed") || !strings.Contains(log, "kind=reply") || !strings.Contains(log, "model=slow") || !strings.Contains(log, "max_tokens=") {
		t.Fatalf("log %s", log)
	}
}
