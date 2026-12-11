package tools

import (
	"context"
	"strings"
	"testing"
)

func TestSelectUserStaysWithThatPerson(t *testing.T) {
	lines := []LogLine{
		{AuthorID: "a", AuthorName: "花子", Text: "先"},
		{AuthorID: "b", AuthorName: "太郎", Text: "集合は21時"},
		{AuthorID: "a", AuthorName: "花子", Text: "了解"},
	}
	got := SelectUser(lines, "太郎", 100)
	if got != "太郎: 集合は21時" {
		t.Fatalf("%q", got)
	}
	if SelectUser(lines, "c-other", 100) != "" {
		t.Fatal("other channel user leaked")
	}
}

func TestHistoryUsesCallerChannel(t *testing.T) {
	var got string
	r := &Registry{History: func(_ context.Context, channelID, query string, limit int) (string, error) {
		got = channelID + ":" + query
		if limit != 100 {
			t.Fatalf("limit %d", limit)
		}
		return "太郎: やあ", nil
	}}
	ctx := WithCaller(context.Background(), Caller{ChannelID: "here", AuthorID: "u"})
	out := r.Run(ctx, "channel_history", `{"user":"太郎","channel_id":"elsewhere"}`)
	if got != "here:太郎" || out != "太郎: やあ" {
		t.Fatalf("got %q out %q", got, out)
	}
}

func TestSelectUserAcceptsMention(t *testing.T) {
	lines := []LogLine{{AuthorID: "100000000000000002", AuthorName: "花", Text: "やあ"}}
	if SelectUser(lines, "<@100000000000000002>", 100) != "花: やあ" {
		t.Fatal(SelectUser(lines, "<@100000000000000002>", 100))
	}
}

func TestPageAuthorUsesBeforeAndStops(t *testing.T) {
	var befores []string
	got, err := PageAuthor(func(before string) ([]LogLine, string, bool, error) {
		befores = append(befores, before)
		n := len(befores)
		return []LogLine{{AuthorID: "u", AuthorName: "花", Text: "p"}}, string(rune('a' + n - 1)), false, nil
	}, "u", 100, 10)
	if err != nil || len(befores) != 10 || befores[0] != "" || befores[1] != "a" {
		t.Fatalf("%v %q %v", err, got, befores)
	}
	if strings.Count(got, "花: p") != 10 {
		t.Fatal(got)
	}
	befores = nil
	_, err = PageAuthor(func(before string) ([]LogLine, string, bool, error) {
		befores = append(befores, before)
		return nil, "", true, nil
	}, "u", 100, 10)
	if err != nil || len(befores) != 1 {
		t.Fatalf("%v %v", err, befores)
	}
}
