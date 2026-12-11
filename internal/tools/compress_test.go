package tools

import "strings"
import "testing"

func TestCompressPage(t *testing.T) {
	got := CompressPage("題名", "本文です。 "+strings.Repeat("あ", 4000), []string{"見出し"}, 100)
	if !strings.Contains(got, "title: 題名") || !strings.Contains(got, "見出し") {
		t.Fatalf("%s", got)
	}
	if !strings.Contains(got, "…") {
		t.Fatal("expected truncation")
	}
}
