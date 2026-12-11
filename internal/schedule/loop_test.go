package schedule

import (
	"context"
	"testing"
	"time"
)

type fakeBook struct {
	rows    []Row
	claims  int
	held    map[int64]bool
	enabled []bool
}

func (f *fakeBook) Due(context.Context, time.Time) ([]Row, error) { return f.rows, nil }

func (f *fakeBook) Claim(_ context.Context, row Row, _ time.Time) (bool, error) {
	f.claims++
	if f.held[row.ID] {
		return false, nil
	}
	if f.held == nil {
		f.held = map[int64]bool{}
	}
	f.held[row.ID] = true
	return true, nil
}

func (f *fakeBook) Finish(_ context.Context, _ int64, _ time.Time, enabled bool) error {
	f.enabled = append(f.enabled, enabled)
	return nil
}

func TestClaimSkipsSecondFire(t *testing.T) {
	now := time.Date(2026, 11, 29, 21, 0, 0, 0, tokyo)
	book := &fakeBook{rows: []Row{{
		ID: 1, ChannelID: "c", Prompt: "呼ぶ", MentionID: OwnerID,
		NextRunAt: now, Source: "human",
		Spec: []byte(`{"kind":"reminder","subject":"呼ぶ","templates":["時間だよ"],"mention_ids":["` + OwnerID + `"]}`),
	}}}
	var sent []string
	spoke := 0
	r := Runner{
		Book: book,
		Speak: speakerFunc(func(string, string) (string, error) {
			spoke++
			return "時間だよ", nil
		}),
		Send: func(_, text string) error {
			sent = append(sent, text)
			return nil
		},
		Now: func() time.Time { return now },
	}
	tick(context.Background(), r)
	tick(context.Background(), r)
	if len(sent) != 1 || sent[0] != "<@"+OwnerID+"> 時間だよ" {
		t.Fatalf("sent %#v", sent)
	}
	if spoke != 0 {
		t.Fatal("model was called")
	}
	if book.claims != 2 {
		t.Fatalf("claims %d", book.claims)
	}
	if len(book.enabled) != 1 || book.enabled[0] {
		t.Fatalf("one-shot %#v", book.enabled)
	}
}

func TestQuietCheckDoesNotPost(t *testing.T) {
	now := time.Date(2026, 11, 29, 7, 0, 0, 0, tokyo)
	book := &fakeBook{rows: []Row{{
		ID: 2, ChannelID: "c", Prompt: "雨", Cron: "0 7 * * *",
		NextRunAt: now, CheckKind: "weather", Source: "system",
	}}}
	sent := 0
	r := Runner{
		Book: book,
		Check: checkerFunc(func(string, []byte) (string, bool, error) {
			return "", false, nil
		}),
		Send: func(_, _ string) error {
			sent++
			return nil
		},
		Now: func() time.Time { return now },
	}
	tick(context.Background(), r)
	if sent != 0 {
		t.Fatal("posted on a dry morning")
	}
	if len(book.enabled) != 1 || !book.enabled[0] {
		t.Fatalf("cron stayed %#v", book.enabled)
	}
}

type speakerFunc func(prompt, facts string) (string, error)

func (f speakerFunc) Speak(_ context.Context, _, prompt, facts string) (string, error) {
	return f(prompt, facts)
}

type checkerFunc func(kind string, args []byte) (string, bool, error)

func (f checkerFunc) Check(_ context.Context, kind string, args []byte) (string, bool, error) {
	return f(kind, args)
}
