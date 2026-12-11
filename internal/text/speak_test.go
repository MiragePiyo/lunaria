package text

import (
	"strings"
	"testing"
)

func TestStripThinkKeepsJSONAfterStrayCloser(t *testing.T) {
	got := StripThink("考えた</think>{\"mode\":\"reply\",\"text\":\"短い\"}")
	if got != `{"mode":"reply","text":"短い"}` {
		t.Fatalf("%q", got)
	}
	got = StripThink("<think>secret</think>本文")
	if got != "本文" || strings.Contains(got, "secret") {
		t.Fatalf("%q", got)
	}
}

func TestThinkFragmentDropsWithoutCuttingTheAnswer(t *testing.T) {
	raw := "" +
		"モデルの中身までは教えられませんよ、そこは企業秘密ってやつです\n" +
		"言えるのは、このチャンネルのログだけを見て、調べものをまとめて返してる、ってところまでですね\n" +
		"それで、何が知りたいんです？\n" +
		"\n" +
		"このサーバーの専属メイド、ルナリアって呼んでください\n" +
		"\n" +
		"このサーバーの専属メイド、もう一度言います\n" +
		"RUNAの変更点は、1つずつ丁寧に見ていきましょうか\n" +
		"\n" +
		"---\n" +
		"\n" +
		"</think>{"
	got := StripThink(raw)
	if strings.Contains(got, "</think>") || strings.Contains(got, "<think>") || strings.Contains(got, "{") {
		t.Fatalf("leak remains %q", got)
	}
	if !strings.Contains(got, "---") || !strings.Contains(got, "RUNA") || strings.Count(got, "このサーバーの専属メイド") != 2 {
		t.Fatalf("answer cut %q", got)
	}
}

func TestLongReplyIsNotCut(t *testing.T) {
	var b strings.Builder
	b.WriteString("```css\n")
	line := ".card { color: #112233; margin: 12px; }\n"
	for i := 0; i < 40; i++ {
		b.WriteString(line)
	}
	b.WriteString("```\n\n---\n\nこのサーバーの専属メイド、ルナリアよ\nこのサーバーの専属メイド、ルナリアよ")
	raw := b.String()
	if StripThink(raw) != raw {
		t.Fatal("think strip changed a fenced reply")
	}
	if !strings.Contains(raw, ".card") || strings.Count(raw, "```") != 2 {
		t.Fatal("fixture")
	}
}

func TestCloseFence(t *testing.T) {
	open := "```html\n<p>自己紹介</p>\n<style>body{color:#111}</style>"
	got := CloseFence(open)
	if strings.Count(got, "```") != 2 || !strings.HasSuffix(got, "```") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "<style>body{color:#111}</style>") {
		t.Fatalf("body cut: %q", got)
	}
	closed := "```html\n<p>x</p>\n```"
	if CloseFence(closed) != closed {
		t.Fatalf("closed changed: %q", CloseFence(closed))
	}
	if !FenceOpen(open) || FenceOpen(closed) || FenceOpen("") {
		t.Fatal("fence state")
	}
}
