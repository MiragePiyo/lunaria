package window

import (
	"strings"
	"testing"
	"time"
)

func at(h, m int) time.Time {
	return time.Date(2026, 11, 29, h, m, 0, 0, time.UTC)
}

func msg(id, reply, name, text string, t time.Time) Message {
	return Message{ID: id, AuthorID: "u" + id, AuthorName: name, Text: text, At: t, ReplyTo: reply}
}

func TestHardGapCutsAtLatestBoundary(t *testing.T) {
	msgs := []Message{
		msg("1", "", "太郎", "朝の話", at(10, 56)),
		msg("2", "", "花子", "昼", at(14, 11)),
		msg("3", "", "太郎", "続き", at(14, 20)),
		msg("4", "", "太郎", "@ルナリア", at(16, 30)),
	}
	// 14:20 to 16:30 is 130 minutes and is the latest gap over 30 minutes.
	res := Cut(msgs, Options{TriggerID: "4"})
	if res.NeedLLM {
		t.Fatal("hard gap should not ask the model")
	}
	if res.Reason != "hard_gap" {
		t.Fatalf("reason %s", res.Reason)
	}
	if res.Start != 3 {
		t.Fatalf("start %d", res.Start)
	}
	got := Transcript(res, time.UTC)
	if !strings.Contains(got, "[3 16:30 太郎]") {
		t.Fatalf("transcript %s", got)
	}
	if strings.Contains(got, "朝の話") || strings.Contains(got, "昼") {
		t.Fatalf("older topic leaked: %s", got)
	}
}

func TestSoftGapAsksModel(t *testing.T) {
	msgs := []Message{
		msg("1", "", "太郎", "前", at(14, 0)),
		msg("2", "", "花子", "45分後", at(14, 45)),
	}
	res := Cut(msgs, Options{TriggerID: "2"})
	if !res.NeedLLM || res.Reason != "soft_gap" {
		t.Fatalf("got need=%v reason=%s start=%d", res.NeedLLM, res.Reason, res.Start)
	}
	if res.Start != 1 {
		t.Fatalf("provisional start %d", res.Start)
	}
}

func TestShortGapKeepsAll(t *testing.T) {
	msgs := []Message{
		msg("1", "", "太郎", "a", at(14, 0)),
		msg("2", "", "花子", "b", at(14, 20)),
		msg("3", "", "太郎", "c", at(14, 25)),
	}
	res := Cut(msgs, Options{})
	if res.NeedLLM || res.Start != 0 || res.Reason != "no_gap" {
		t.Fatalf("%+v", res)
	}
	if len(res.Selected()) != 3 {
		t.Fatalf("selected %d", len(res.Selected()))
	}
}

func TestReplyChainSurvivesHardCut(t *testing.T) {
	msgs := []Message{
		msg("1", "", "花子", "19時だよ", at(10, 0)),
		msg("2", "", "太郎", "別件", at(10, 5)),
		msg("3", "1", "太郎", "花子の予定で合ってる？", at(14, 0)),
	}
	res := Cut(msgs, Options{TriggerID: "3"})
	if res.Start != 2 {
		t.Fatalf("start %d", res.Start)
	}
	if len(res.MustInclude) != 1 || res.MustInclude[0] != 0 {
		t.Fatalf("must %+v", res.MustInclude)
	}
	got := Transcript(res, time.UTC)
	if !strings.Contains(got, "19時だよ") || !strings.Contains(got, "合ってる") {
		t.Fatalf("chain missing: %s", got)
	}
	if strings.Contains(got, "別件") {
		t.Fatalf("unrelated line kept: %s", got)
	}
}

func TestAnaphoraOnShortTailAsksModel(t *testing.T) {
	msgs := []Message{
		msg("1", "", "太郎", "長い話の本体", at(9, 0)),
		msg("2", "", "花子", "続き", at(9, 5)),
		msg("3", "", "太郎", "さっきの件、もう一度", at(12, 0)),
	}
	res := Cut(msgs, Options{TriggerID: "3"})
	if res.Reason != "anaphora" || !res.NeedLLM {
		t.Fatalf("got %+v", res)
	}
	if res.Start != 2 {
		t.Fatalf("provisional start %d", res.Start)
	}
}

func TestHardGapWithoutAnaphoraStaysCut(t *testing.T) {
	msgs := []Message{
		msg("1", "", "太郎", "朝", at(9, 0)),
		msg("2", "", "花子", "昼", at(12, 0)),
	}
	res := Cut(msgs, Options{Anaphora: []string{}})
	if res.NeedLLM || res.Reason != "hard_gap" || res.Start != 1 {
		t.Fatalf("%+v", res)
	}
}

func TestApplyStartKeepsChain(t *testing.T) {
	msgs := []Message{
		msg("1", "", "花子", "親", at(10, 0)),
		msg("2", "1", "太郎", "子", at(11, 0)),
	}
	res := Cut(msgs, Options{TriggerID: "2"}).ApplyStart(1)
	sel := res.Selected()
	if len(sel) != 2 {
		t.Fatalf("selected %+v", sel)
	}
}

func TestFormatClock(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	// 05:08 UTC is 14:08 JST.
	got := FormatClock(time.Date(2026, 11, 29, 5, 8, 0, 0, time.UTC), "花子", "19時だよ", loc)
	want := "[14:08 花子] 19時だよ"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	indexed := FormatIndexed(13, time.Date(2026, 11, 29, 5, 8, 0, 0, time.UTC), "花子", "19時だよ\n次", loc)
	if indexed != "[13 14:08 花子] 19時だよ 次" {
		t.Fatalf("indexed %q", indexed)
	}
}

func TestEarlierHardGapIgnoredWhenLaterGapIsSmall(t *testing.T) {
	msgs := []Message{
		msg("1", "", "太郎", "朝", at(9, 0)),
		msg("2", "", "花子", "午後", at(14, 0)),
		msg("3", "", "太郎", "すぐ", at(14, 10)),
	}
	res := Cut(msgs, Options{TriggerID: "3"})
	if res.Start != 1 || res.NeedLLM {
		t.Fatalf("latest meaningful gap should be the 5h one, got %+v", res)
	}
}
