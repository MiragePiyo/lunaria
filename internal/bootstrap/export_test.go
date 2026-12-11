package bootstrap

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/internal/llm"
)

type boom struct{}

func (boom) Summarize(context.Context, string, []string) ([]string, llm.Usage, error) {
	panic("llm")
}

func (boom) Existing(context.Context, string) ([]string, error) { panic("db") }
func (boom) UpsertMember(context.Context, string, string) error { panic("db") }
func (boom) Insert(context.Context, string, []string) error     { panic("db") }

func TestExportContextAndReply(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	old := Msg{
		ID: "old", ChannelID: "c", AuthorID: "a", AuthorName: "花子",
		At: now.Add(-100 * 24 * time.Hour), Text: "古い話題",
	}
	at := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	page := []Msg{
		{ID: "p1", ChannelID: "c", AuthorID: "a", AuthorName: "花子", At: at(5), Text: "一つ"},
		{ID: "p2", ChannelID: "c", AuthorID: "a", AuthorName: "花子", At: at(4), Text: "二つ"},
		{ID: "p3", ChannelID: "c", AuthorID: "a", AuthorName: "花子", At: at(3), Text: "三つ"},
		{ID: "p4", ChannelID: "c", AuthorID: "a", AuthorName: "花子", At: at(2), Text: "四つ"},
		{
			ID: "t", ChannelID: "c", AuthorID: "s", AuthorName: "member_a", At: at(1),
			Text:     "これ<@222>どう思う sk-abcdefghijklmnopqrstuvwxyz",
			ReplyTo:  "old",
			Reply:    &old,
			Mentions: []Mention{{ID: "222", Name: "次郎"}},
		},
	}
	var buf bytes.Buffer
	body, err := Export(context.Background(), Options{
		GuildID: "g", PerMember: 300, Lookback: 90 * 24 * time.Hour, MinMsgs: 1,
		CostCap: 0.0000001, Now: now, Out: &buf,
		History: &fakeHist{channels: []Channel{{ID: "c", Name: "general"}}, pages: map[string][][]Msg{"c": {page}}},
		Model:   boom{}, Notes: boom{},
	})
	if err != nil {
		t.Fatal(err)
	}
	part := body[strings.Index(body, "# member_a"):]
	for _, want := range []string{">> member_a:", "@次郎", "***", "reply 花子: 古い話題", "二つ", "三つ", "四つ"} {
		if !strings.Contains(part, want) {
			t.Fatalf("missing %q\n%s", want, part)
		}
	}
	if strings.Contains(part, "sk-abc") || strings.Contains(part, "一つ") || strings.Contains(part, "<@222>") {
		t.Fatalf("leak or extra context\n%s", part)
	}
	if !strings.Contains(buf.String(), "member_a id=s messages=1 sampled=1") || strings.Contains(buf.String(), "cost cap") {
		t.Fatalf("summary\n%s", buf.String())
	}
}

func TestWritePrivateIsOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "export.txt")
	if err := WritePrivate(path, "本文"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "本文" {
		t.Fatalf("body %q %v", b, err)
	}
}
