package pipeline

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/tools"
)

type stubExamples struct {
	block string
	err   error
	calls int
}

func (s *stubExamples) SimilarExamples(context.Context, string) (string, error) {
	s.calls++
	return s.block, s.err
}

func TestRouterSceneInjected(t *testing.T) {
	var replySystem, routerSystem string
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools: &tools.Registry{},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			switch req.Kind {
			case "router":
				routerSystem = req.Messages[0].Content
				return llm.Response{Content: `{"kind":"chat","scene":"self-intro"}`}, nil
			default:
				replySystem = req.Messages[0].Content
				return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"いいわよ"}`}, nil
			}
		}},
		Sink: &memSink{},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "ルナリア、自己紹介して", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(routerSystem, "self-intro") || !strings.Contains(routerSystem, "greetings") {
		t.Fatalf("router prompt missing scenes:\n%s", routerSystem)
	}
	if !strings.Contains(replySystem, "## 場面") || !strings.Contains(replySystem, "みなさんこんにちは") {
		t.Fatalf("scene was not injected:\n%s", replySystem)
	}
	if strings.Contains(replySystem, "# 慰め") || strings.Contains(replySystem, "無理しないのが一番よ") {
		t.Fatal("another scene leaked in")
	}
}

func TestUnknownSceneStaysCore(t *testing.T) {
	var system string
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools: &tools.Registry{},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "router" {
				return llm.Response{Content: `{"kind":"chat","scene":"dance"}`}, nil
			}
			system = req.Messages[0].Content
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"うん"}`}, nil
		}},
		Sink: &memSink{},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "今日の予定は？", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(system, "## 場面") {
		t.Fatalf("unknown scene injected:\n%s", system)
	}
}

func TestExamplesFailOpen(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	ex := &stubExamples{err: errors.New("rpc down")}
	sink := &memSink{}
	p := &Pipeline{
		Opt:      Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		Examples: ex,
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if strings.Contains(req.Messages[1].Content, "好まれた返事") {
				t.Fatal("failed examples leaked into the prompt")
			}
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"聞いてるわよ"}`}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "ルナリアって何者なの", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if ex.calls != 1 || len(sink.texts) != 1 || sink.texts[0] != "聞いてるわよ" {
		t.Fatalf("calls %d texts %#v", ex.calls, sink.texts)
	}
	if !strings.Contains(buf.String(), "examples") || !strings.Contains(buf.String(), "rpc down") {
		t.Fatalf("log %s", buf.String())
	}
}

func TestLikedExamplesEnterThePrompt(t *testing.T) {
	var user string
	p := &Pipeline{
		Opt:      Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		Examples: &stubExamples{block: "過去に人が好んだ返事。感じだけ合わせ、文言は写さない。\n状況: 自己紹介して\n返事: しょうがないわね"},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			user = req.Messages[1].Content
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"うん"}`}, nil
		}},
		Sink: &memSink{},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "ルナリア、自己紹介して", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(user, "## 好まれた返事") || !strings.Contains(user, "感じだけ合わせ") || !strings.Contains(user, "しょうがないわね") {
		t.Fatalf("examples missing:\n%s", user)
	}
	if strings.Contains(user, "悪い例") {
		t.Fatal("bad examples do not belong in the prompt")
	}
}
