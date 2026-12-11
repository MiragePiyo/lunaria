package pipeline

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/tools"
)

type fixedModels struct {
	effort string
}

func (f fixedModels) Resolve(kind string) (string, string) {
	if kind == "router" {
		return "hy4-flash-free", "none"
	}
	return "deepseek-v4.1-flash", f.effort
}

func TestMoodShiftsReplyEffortAndPersistsBriefly(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	var efforts []string
	routerResp := `{"kind":"chat","scene":"praised","mood":"praise"}`

	p := &Pipeline{
		Opt:    Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools:  &tools.Registry{},
		Models: fixedModels{effort: "medium"},
		Now:    func() time.Time { return now },
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "router" {
				return llm.Response{Content: routerResp}, nil
			}
			efforts = append(efforts, req.Effort)
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"わかったよ"}`}, nil
		}},
		Sink: &memSink{},
	}

	turn := Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "ルナリアすごいね！", History: history(),
	}
	// 1. 褒められたターン: medium -> high
	if err := p.Respond(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	// 2. 3分後の通常ターン: 余韻で引き続き high
	now = now.Add(3 * time.Minute)
	routerResp = `{"kind":"chat","scene":"none","mood":"neutral"}`
	turn.Content = "これ教えて"
	if err := p.Respond(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	// 3. さらに10分後: 余韻が切れて基準の medium に戻る
	now = now.Add(10 * time.Minute)
	if err := p.Respond(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	// 4. 貶されたターン: medium -> low
	routerResp = `{"kind":"chat","scene":"none","mood":"insult"}`
	turn.Content = "ポンコツだな"
	if err := p.Respond(context.Background(), turn); err != nil {
		t.Fatal(err)
	}

	want := []string{"high", "high", "medium", "low"}
	if len(efforts) != len(want) {
		t.Fatalf("got efforts %v, want %v", efforts, want)
	}
	for i := range want {
		if efforts[i] != want[i] {
			t.Fatalf("turn %d: got effort %q, want %q (all=%v)", i+1, efforts[i], want[i], efforts)
		}
	}
}

func TestNoteMoodDropsExpiredAndStaysBounded(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	p := &Pipeline{}
	for i := 0; i < moodCap; i++ {
		p.noteMood(fmt.Sprintf("old-%d", i), "praise", now.Add(-moodTTL))
	}
	p.noteMood("fresh", "praise", now)
	if len(p.moods) != 1 || p.moods["fresh"].delta != 1 {
		t.Fatalf("expired entries stayed: %d %#v", len(p.moods), p.moods["fresh"])
	}

	p = &Pipeline{}
	for i := 0; i < moodCap-1; i++ {
		p.noteMood(fmt.Sprintf("live-%d", i), "praise", now)
	}
	p.noteMood("stale", "praise", now.Add(-moodTTL))
	p.noteMood("fresh", "insult", now)
	if len(p.moods) != moodCap {
		t.Fatalf("len %d", len(p.moods))
	}
	if p.moods["fresh"].delta != -1 {
		t.Fatal("fresh mood missing")
	}
	if _, ok := p.moods["stale"]; ok {
		t.Fatal("expired entry kept")
	}

	p.noteMood("overflow", "praise", now)
	if len(p.moods) != moodCap {
		t.Fatalf("grew to %d", len(p.moods))
	}
	if _, ok := p.moods["overflow"]; ok {
		t.Fatal("map grew past the cap")
	}
	p.noteMood("live-0", "insult", now)
	if p.moods["live-0"].delta != -1 || len(p.moods) != moodCap {
		t.Fatalf("existing mood not updated: %d %d", p.moods["live-0"].delta, len(p.moods))
	}
}
