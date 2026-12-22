package text

import (
	"strings"
	"testing"
)

func TestCounterGe(t *testing.T) {
	cases := map[string]string{
		"三个まとめます": "三つまとめます",
		"3个ある":    "3つある",
		"12个ある":   "12個ある",
		"何个ある":    "何個ある",
		"十个":      "十つ",
		"二十个":     "二十個",
	}
	for in, want := range cases {
		if got := Polish(in); got != want {
			t.Fatalf("%q -> %q want %q", in, got, want)
		}
	}
}

func TestStripPeriods(t *testing.T) {
	if got := Polish("こんにちは。何か"); got != "こんにちは。何か" {
		t.Fatalf("mid-line period rewritten: %q", got)
	}
	if got := Polish("おわり。"); got != "おわり" {
		t.Fatalf("%q", got)
	}
	if got := Polish("行。\n次"); got != "行\n次" {
		t.Fatalf("%q", got)
	}
	if got := Polish("文。 次"); got != "文。 次" {
		t.Fatalf("mid-line period rewritten: %q", got)
	}
	if got := Polish("おわり。  "); got != "おわり" {
		t.Fatalf("trailing period and spaces %q", got)
	}
	if got := Polish("ほんと?"); got != "ほんと?" {
		t.Fatalf("%q", got)
	}
}

func TestPolishSkipsCodeAndURL(t *testing.T) {
	fence := "```\n三个。\n```"
	if got := Polish(fence); got != fence {
		t.Fatalf("fence %q", got)
	}
	inline := "これは `文。` です。"
	if got := Polish(inline); got != "これは `文。` です" {
		t.Fatalf("inline %q", got)
	}
	inlineFence := "前。```html\n三个。 <svg viewBox=\"0 0\"></svg>```あと。"
	if got := Polish(inlineFence); got != "前。```html\n三个。 <svg viewBox=\"0 0\"></svg>```あと" {
		t.Fatalf("inline fence %q", got)
	}
	url := "見て https://example.com/a.b。続き"
	if got := Polish(url); got != "見て https://example.com/a.b。続き" {
		t.Fatalf("url %q", got)
	}
}

func TestStripRelationStatsLine(t *testing.T) {
	in := "ぼちぼちですよ、大きな問題もなく動いてます\nそっちは調子どうなの？ 無理してないなら何よりですけどね\n\n関係: 0, trust: 0, exasperation: 0, aversion: 0"
	got := Polish(in)
	if strings.Contains(got, "関係:") || strings.Contains(got, "exasperation") || strings.Contains(got, "aversion") {
		t.Fatalf("stats leaked %q", got)
	}
	if !strings.Contains(got, "ぼちぼちですよ") || !strings.Contains(got, "調子どうなの") {
		t.Fatalf("answer dropped %q", got)
	}
	kept := Polish("関係は普通ですよ\ntrustは言葉だけ")
	if !strings.Contains(kept, "関係は普通") || !strings.Contains(kept, "trustは言葉") {
		t.Fatalf("plain mention dropped %q", kept)
	}
}

func TestNormalizeEllipsis(t *testing.T) {
	if got := Polish("待って..."); got != "待って…" {
		t.Fatalf("three dots %q", got)
	}
	if got := Polish("待って...."); got != "待って…" {
		t.Fatalf("four dots %q", got)
	}
	if got := Polish("まだ..途中"); got != "まだ..途中" {
		t.Fatalf("two dots %q", got)
	}
	fence := "```\nwait...\n```"
	if got := Polish(fence); got != fence {
		t.Fatalf("fence %q", got)
	}
	inline := "これは `wait...` です"
	if got := Polish(inline); got != inline {
		t.Fatalf("inline %q", got)
	}
	url := "見て https://example.com/wait..."
	if got := Polish(url); got != url {
		t.Fatalf("url %q", got)
	}
}

func TestSimplifiedLeft(t *testing.T) {
	got := Polish("这は三个")
	if got != "这は三つ" {
		t.Fatalf("%q", got)
	}
	if string(simplifiedRunes(got)) != "这" {
		t.Fatalf("left %q", string(simplifiedRunes(got)))
	}
	if string(simplifiedRunes("会社の点は没です")) != "" {
		t.Fatal("japanese kanji flagged")
	}
}
