package decide

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/internal/llm"
)

type script struct {
	calls []llm.Request
	fn    func(llm.Request) (llm.Response, error)
}

func (s *script) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	s.calls = append(s.calls, req)
	return s.fn(req)
}

func TestSpeakPromptKeepsHumanQuestionsQuiet(t *testing.T) {
	s := &script{fn: func(req llm.Request) (llm.Response, error) {
		sys := req.Messages[0].Content
		if !strings.Contains(sys, "AIで見た目も作ったの？") || !strings.Contains(sys, "必ず") {
			t.Fatalf("prompt %s", sys)
		}
		if !strings.Contains(sys, "continuation") || !strings.Contains(sys, "やり直し") || !strings.Contains(sys, "三人称") {
			t.Fatalf("continuation criteria missing: %s", sys)
		}
		return llm.Response{Content: `{"respond":false,"reason":"開発者への質問"}`}, nil
	}}
	d := &LLM{Client: s, Model: func() (string, string) { return "m", "none" }, PrimaryWait: time.Second}
	got, err := d.Decide(context.Background(), Input{Kind: "continuation", Content: "AIで見た目も作ったの？"})
	if err != nil || got.Respond {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestRouterFallsBackOnTimeout(t *testing.T) {
	s := &script{fn: func(req llm.Request) (llm.Response, error) {
		if req.Model == "hy4-flash-free" {
			if !req.NoFallback || !req.EffortSet || req.Effort != "none" || req.Kind != "interject" {
				t.Fatalf("primary %+v", req)
			}
			return llm.Response{}, context.DeadlineExceeded
		}
		if req.Model != "deepseek-v4.1-flash" || req.Effort != "low" {
			t.Fatalf("fallback %+v", req)
		}
		return llm.Response{Content: `{"respond":false,"reason":"噂話"}`, Model: req.Model}, nil
	}}
	d := &LLM{
		Client:         s,
		Model:          func() (string, string) { return "hy4-flash-free", "none" },
		FallbackModel:  "deepseek-v4.1-flash",
		FallbackEffort: "low",
		PrimaryWait:    time.Second,
		FallbackWait:   time.Second,
	}
	got, err := d.Decide(context.Background(), Input{Kind: "mention", ChannelID: "c", AuthorID: "u", AuthorName: "太郎", Content: "ルナリアってDeepSeek"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Respond || got.Reason != "噂話" || got.Model != "deepseek-v4.1-flash" {
		t.Fatalf("%+v", got)
	}
	if len(s.calls) != 2 {
		t.Fatalf("calls %d", len(s.calls))
	}
}

func TestRouterKeepsPrimaryWhenItAnswers(t *testing.T) {
	s := &script{fn: func(req llm.Request) (llm.Response, error) {
		return llm.Response{Content: `{"respond":true,"reason":"続き"}`, Model: "hy4-flash-free"}, nil
	}}
	d := &LLM{
		Client:        s,
		Model:         func() (string, string) { return "hy4-flash-free", "high" },
		FallbackModel: "deepseek-v4.1-flash",
		PrimaryWait:   time.Second,
	}
	got, err := d.Decide(context.Background(), Input{Kind: "continuation", Content: "誰が作ったの？", Recent: "ルナリア: 万里の長城の話"})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Respond || got.Model != "hy4-flash-free" || len(s.calls) != 1 {
		t.Fatalf("%+v calls %d", got, len(s.calls))
	}
}

func TestRouterStopsWhenParentCancelled(t *testing.T) {
	s := &script{fn: func(req llm.Request) (llm.Response, error) {
		return llm.Response{}, errors.New("down")
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := &LLM{Client: s, Model: func() (string, string) { return "hy4-flash-free", "none" }, FallbackModel: "deepseek-v4.1-flash"}
	if _, err := d.Decide(ctx, Input{Content: "x"}); err == nil {
		t.Fatal("expected error")
	}
	if len(s.calls) != 1 {
		t.Fatalf("fallback ran after cancel: %d", len(s.calls))
	}
}
