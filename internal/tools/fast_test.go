package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/prompts"
)

type memRemind struct {
	n    int
	body string
}

func (m *memRemind) Pending(context.Context, string) (int, error) { return m.n, nil }
func (m *memRemind) Add(_ context.Context, _, _, _, body string, _ time.Time) error {
	m.body = body
	m.n++
	return nil
}

func TestFastCalcDoesNotNeedAReplyModel(t *testing.T) {
	r := &Registry{}
	line, ok := r.Try(context.Background(), "calc", json.RawMessage(`{"expr":"302+300"}`))
	if !ok || line != "答えは602よ" {
		t.Fatalf("%q %v", line, ok)
	}
	line, ok = r.Try(context.Background(), "calc", json.RawMessage(`{"op":"add","a":302,"b":300}`))
	if !ok || line != "答えは602よ" {
		t.Fatalf("op %q %v", line, ok)
	}
	if _, ok := r.Try(context.Background(), "calc", json.RawMessage(`{"expr":"now()"}`)); ok {
		t.Fatal("doubt should fall back")
	}
}

func TestFastRemindUsesCallerNotArgs(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 11, 29, 14, 0, 0, 0, loc)
	book := &memRemind{}
	r := &Registry{Remind: book, Now: func() time.Time { return now }, Loc: loc}
	ctx := WithCaller(context.Background(), Caller{AuthorID: "user", ChannelID: "chan", GuildID: "guild"})
	line, ok := r.Try(ctx, "remind", json.RawMessage(`{"text":"明日21時に集合って覚えといて","discord_id":"other"}`))
	if !ok || line != "明日21時に集合って覚えたよ" {
		t.Fatalf("%q %v", line, ok)
	}
	if book.body != "集合" {
		t.Fatalf("stored %q", book.body)
	}
}

func TestFastSummaryUsesInjectedModel(t *testing.T) {
	r := &Registry{}
	ctx := WithCaller(context.Background(), Caller{Recent: "花子: 集合は21時"})
	ctx = WithSummarizer(ctx, func(context.Context, string) (string, bool) {
		return "集合の話\n21時\n場所は未定\n余分", true
	})
	line, ok := r.Try(ctx, "summary", nil)
	if !ok || line != "集合の話\n21時\n場所は未定" {
		t.Fatalf("%q %v", line, ok)
	}
}

func TestFastPickAndSkill(t *testing.T) {
	r := &Registry{Skills: []prompts.Skill{{Name: "calc", Body: "式だけ"}}}
	if r.skillBody("calc") != "式だけ" || r.skillBody("nope") == "式だけ" {
		t.Fatal("skill")
	}
	line, ok := r.Try(context.Background(), "pick", json.RawMessage(`{"items":["紅茶","コーヒー"]}`))
	if !ok || (line != "じゃあ紅茶にするよ" && line != "じゃあコーヒーにするよ") {
		t.Fatalf("%q %v", line, ok)
	}
	if _, ok := r.Try(context.Background(), "pick", json.RawMessage(`{"items":["だけ"]}`)); ok {
		t.Fatal("one item")
	}
}
