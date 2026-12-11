package schedule

import (
	"context"
	"strings"
	"testing"

	"github.com/MiragePiyo/lunaria/internal/llm"
)

type say struct{ content string }

func (s say) Complete(context.Context, llm.Request) (llm.Response, error) {
	return llm.Response{Content: s.content}, nil
}

func TestSpeakDropsMeta(t *testing.T) {
	v := &Voice{LLM: say{content: "今日は香川が雨だよ\n<<<meta>>>\n{\"mode\":\"reply\",\"reactions\":[]}"}}
	got, err := v.Speak(context.Background(), "c", "知らせて", "香川 60%")
	if err != nil {
		t.Fatal(err)
	}
	if got != "今日は香川が雨だよ" || strings.Contains(got, "mode") || strings.Contains(got, "<<<") {
		t.Fatalf("%q", got)
	}
}

func TestSpeakFallsBackWhenEmpty(t *testing.T) {
	v := &Voice{LLM: say{content: `{"mode":"reply"}`}}
	got, err := v.Speak(context.Background(), "c", "知らせて", "香川 60%、東京 70%")
	if err != nil {
		t.Fatal(err)
	}
	if got != "今日は香川と東京が雨だよ" {
		t.Fatalf("%q", got)
	}
}

type failSay struct {
	session string
}

func (f *failSay) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	f.session = req.Session
	return llm.Response{}, &llm.StatusError{Code: 400}
}

func TestSpeakFallbackAfterMissingSessionStillPostsOnce(t *testing.T) {
	llm := &failSay{}
	v := &Voice{LLM: llm}
	got, err := v.Speak(context.Background(), "chan-hokkaido", "朝の天気を知らせて", "北海道 80%")
	if err != nil {
		t.Fatal(err)
	}
	if got != "今日は北海道が雨だよ" {
		t.Fatalf("%q", got)
	}
	if llm.session != "chan-hokkaido" {
		t.Fatalf("session %q", llm.session)
	}
}
