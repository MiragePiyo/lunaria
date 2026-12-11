package tools

import (
	"testing"
	"time"
)

func TestParseWhen(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 11, 29, 14, 14, 0, 0, loc)
	got, ok := ParseWhen("30分後に声かけて", now, loc)
	if !ok || !got.At.Equal(now.Add(30*time.Minute)) || got.Body != "声かけ" {
		t.Fatalf("%+v %v", got, ok)
	}
	got, ok = ParseWhen("明日21時に集合って覚えといて", now, loc)
	want := time.Date(2026, 11, 30, 21, 0, 0, 0, loc)
	if !ok || !got.At.Equal(want) || got.Body != "集合" {
		t.Fatalf("%+v %v", got, ok)
	}
	if _, ok := ParseWhen("そのうちでいい", now, loc); ok {
		t.Fatal("vague reminder accepted")
	}
	if _, ok := ParseWhen("今日10時に起こして", now, loc); ok {
		t.Fatal("past clock accepted")
	}
	got, ok = ParseWhen("タイマー30秒", now, loc)
	if !ok || !got.At.Equal(now.Add(30*time.Second)) || got.Body != "声かけ" {
		t.Fatalf("30s %+v %v", got, ok)
	}
	got, ok = ParseWhen("じゃあ1分で", now, loc)
	if !ok || !got.At.Equal(now.Add(time.Minute)) || got.Body != "声かけ" {
		t.Fatalf("1m %+v %v", got, ok)
	}
	got, ok = ParseWhen("1分測って", now, loc)
	if !ok || !got.At.Equal(now.Add(time.Minute)) {
		t.Fatalf("measure %+v %v", got, ok)
	}
	if _, ok := ParseWhen("5秒", now, loc); ok {
		t.Fatal("under 10s accepted")
	}
}
