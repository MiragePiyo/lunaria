package pipeline

import (
	"context"
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/relationship"
)

func TestWantsThink(t *testing.T) {
	for _, text := range []string{"問題解いてみて", "この論理パズル考えて", "math puzzle"} {
		if !WantsThink(text) {
			t.Fatalf("want think %s", text)
		}
	}
	for _, text := range []string{"天気は？", "タイマー30秒", "こんにちは"} {
		if WantsThink(text) {
			t.Fatalf("not a puzzle %s", text)
		}
	}
}

func TestPuzzleUsesThinkBudget(t *testing.T) {
	sink := &memSink{}
	var saw llm.Request
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools: &fakeTools{},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "router" {
				return llm.Response{Content: `{"kind":"chat"}`}, nil
			}
			saw = req
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"和は8よ"}`}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "問題解いてみて", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 2 || !relationship.IsThink(sink.texts[0]) || sink.texts[1] != "和は8よ" {
		t.Fatalf("%#v", sink.texts)
	}
	if sink.typingCount() < 1 {
		t.Fatal("typing was not shown")
	}
	if saw.Kind != "think" || saw.MaxTokens != 16000 || saw.Effort != "high" || !saw.EffortSet {
		t.Fatalf("req kind %s tokens %d effort %s set %v", saw.Kind, saw.MaxTokens, saw.Effort, saw.EffortSet)
	}
}

func TestRouterThinkWithoutLocalHint(t *testing.T) {
	sink := &memSink{}
	saw := 0
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools: &fakeTools{},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "router" {
				return llm.Response{Content: `{"kind":"think"}`}, nil
			}
			saw++
			if req.Kind != "think" || req.MaxTokens != 16000 || req.Effort != "high" {
				t.Fatalf("req %+v", req)
			}
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"Aは8を知らないわ"}`}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "二人の数学者の和の話", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if saw != 1 || !relationship.IsThink(sink.texts[0]) || sink.typingCount() < 1 {
		t.Fatalf("calls %d texts %#v typing %d", saw, sink.texts, sink.typingCount())
	}
}

func TestThinkKeepsTypingDuringTheWait(t *testing.T) {
	old := typingPulse
	typingPulse = 15 * time.Millisecond
	t.Cleanup(func() { typingPulse = old })
	sink := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, ThinkTokens: 16000},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			deadline := time.Now().Add(time.Second)
			for sink.typingCount() < 2 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"和は8よ"}`}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "問題解いてみて", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if sink.typingCount() < 2 {
		t.Fatalf("typing pulses %d", sink.typingCount())
	}
}

func TestThinkLengthEmptyPostsInCharacter(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind != "think" || req.Effort != "high" || req.MaxTokens != 16000 {
				t.Fatalf("req %+v", req)
			}
			return llm.Response{}, &llm.EmptyError{Finish: "length", ReasoningTokens: 16000, CompletionTokens: 16000}
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "問題解いてみて", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 2 || !relationship.IsThink(sink.texts[0]) {
		t.Fatalf("%#v", sink.texts)
	}
	if sink.texts[1] != "考えたんだけど、答えがまとまらなかったわ" || sink.texts[1] == llm.FormatCallError("タイムアウト") {
		t.Fatalf("error line %q", sink.texts[1])
	}
	if sink.texts[1] != llm.FormatCallError("出力上限") {
		t.Fatalf("error line %q", sink.texts[1])
	}
}
