package text

import (
	"strings"
	"testing"
)

func TestTakeFilesLeavesShortCodeInline(t *testing.T) {
	reply := "これよ\n```css\nbody{}\n```"
	got, files := TakeFiles("自己紹介して", reply)
	if got != reply || files != nil {
		t.Fatalf("got %q files %#v", got, files)
	}
}

func TestShortHTMLIsAPage(t *testing.T) {
	got, files := TakeFiles("自己紹介して", "これよ\n```html\n<p>短い</p>\n```")
	if len(files) != 1 || !files[0].Page || files[0].Name != "index.html" || string(files[0].Body) != "<p>短い</p>\n" {
		t.Fatalf("%#v", files)
	}
	if got != "これよ" || strings.Contains(got, "しといた") || strings.Contains(got, "```") {
		t.Fatalf("%q", got)
	}
}

func TestTakeFilesOnRequest(t *testing.T) {
	reply := "ほら\n```html\n<p>ルナリアよ</p>\n```\n以上よ"
	got, files := TakeFiles("HTMLをファイルでちょうだい", reply)
	if len(files) != 1 || files[0].Name != "index.html" {
		t.Fatalf("%#v", files)
	}
	if string(files[0].Body) != "<p>ルナリアよ</p>\n" {
		t.Fatalf("body %q", files[0].Body)
	}
	if strings.Contains(got, "```") || strings.Contains(got, "。") || strings.Contains(got, "しといた") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "ほら") || !strings.Contains(got, "以上よ") {
		t.Fatalf("%q", got)
	}
	empty, _ := TakeFiles("HTMLをファイルで", "```html\n<p>x</p>\n```")
	if !IsAskedLine(empty) || strings.Contains(empty, "しといた") || strings.Contains(empty, "。") {
		t.Fatalf("empty request %q", empty)
	}
}

func TestTakeFilesLongCSS(t *testing.T) {
	var b strings.Builder
	b.WriteString("```css\n")
	for i := 0; i < 80; i++ {
		b.WriteString(".card { color: #112233; margin: 12px; }\n")
	}
	b.WriteString("```")
	got, files := TakeFiles("見た目を整えて", b.String())
	if len(files) != 1 || files[0].Name != "style.css" {
		t.Fatalf("%#v", files)
	}
	if len(files[0].Body) < longFence {
		t.Fatalf("short body %d", len(files[0].Body))
	}
	if !IsUnaskedLine(got) || strings.Contains(got, "。") || strings.Contains(string(files[0].Body), "```") {
		t.Fatalf("speech %q", got)
	}
	with := "色はこれよ\n" + b.String()
	got, files = TakeFiles("見た目を整えて", with)
	if !strings.Contains(got, "色はこれよ") || !IsUnaskedLine(got) || strings.Contains(got, "。") {
		t.Fatalf("with text %q", got)
	}
	said, _ := TakeFiles("見た目を整えて", "ファイルにしといたわ\n"+b.String())
	if strings.Count(said, "しといた") != 1 || !strings.HasPrefix(said, "ファイルにしといたわ") {
		t.Fatalf("doubled %q", said)
	}
}

func TestTakeFilesImageSVG(t *testing.T) {
	reply := "```svg\n<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 8 8\"><rect width=\"8\" height=\"8\"/></svg>\n```"
	got, files := TakeFiles("猫の絵をPNGで", reply)
	if len(files) != 1 || !files[0].Page || files[0].Name != "index.html" || !strings.Contains(string(files[0].Body), "<svg") {
		t.Fatalf("%#v", files)
	}
	if !IsAskedLine(got) || strings.Contains(got, "しといた") || strings.Contains(got, "。") || !AsksImage("猫の絵をPNGで") || AsksImage("自己紹介して") {
		t.Fatalf("%q", got)
	}
	kept, keptFiles := TakeFiles("猫の絵をPNGで", "描いたわ\n"+reply)
	if kept != "描いたわ" || len(keptFiles) != 1 {
		t.Fatalf("kept %q %#v", kept, keptFiles)
	}
	if !AsksImage("猫の絵描いてみて") || !AsksImage("猫を描いて") || AsksImage("自己紹介して") {
		t.Fatal("draw request")
	}
	if !WantsSource("SVGでちょうだい") || !WantsSource("ファイルで") || WantsSource("猫の画像") {
		t.Fatal("source request")
	}
}

func TestInlineAndBareHTMLStayWhole(t *testing.T) {
	html := "<!DOCTYPE html><html><body><svg viewBox=\"0 0 720 460\"><path d=\"M442 382\"></path></svg></body></html>"
	inline := "お気に入りなんだから```html\n" + html + "```"
	got, files := TakeFiles("猫の絵描いてみて", inline)
	if len(files) != 1 || !files[0].Page || string(files[0].Body) != html {
		t.Fatalf("inline %#v %q", files, got)
	}
	if strings.Contains(got, "<svg") || strings.Contains(got, "```") || strings.Contains(got, "。") {
		t.Fatalf("speech %q", got)
	}
	polite := "今度はちゃんと描けましたよ、見てくださいね```html\n" + html + "```"
	got, files = TakeFiles("猫の絵描いてみて", polite)
	if !IsAskedLine(got) || strings.Contains(got, "ました") || string(files[0].Body) != html {
		t.Fatalf("polite %q %#v", got, files)
	}
	bare := "描いたわ\n" + html + "\nあとよ"
	got, files = TakeFiles("猫の絵描いてみて", bare)
	if len(files) != 1 || string(files[0].Body) != html || strings.Contains(got, "<html") || strings.Contains(got, "あとよ") {
		t.Fatalf("bare %q body %q", got, string(files[0].Body))
	}
	kept, keptFiles := TakeFiles("自己紹介して", "見て\n"+html)
	if string(keptFiles[0].Body) != html || !strings.Contains(kept, "見て") || strings.Contains(kept, "<html") {
		t.Fatalf("kept %q %#v", kept, keptFiles)
	}
}

func TestLongMarkupBecomesFile(t *testing.T) {
	reply := strings.Repeat("あ", discordLimit) + `<svgviewBox="0 0 1 1"><pathd="M1"></path></svg>`
	got, files := TakeFiles("こんにちは", reply)
	if len(files) != 1 || !files[0].Page || files[0].Name != "index.html" {
		t.Fatalf("%#v", files)
	}
	if !IsUnaskedLine(got) || strings.Contains(got, "<svg") || strings.Contains(got, "<path") {
		t.Fatalf("speech %q", got)
	}
	if !strings.Contains(string(files[0].Body), `<svgviewBox="0 0 1 1"`) {
		t.Fatalf("body %s", files[0].Body)
	}
	short := `<svg viewBox="0 0 1 1"></svg>`
	got, files = TakeFiles("こんにちは", "小さい "+short)
	if files != nil || !strings.Contains(got, "<svg") {
		t.Fatalf("short stayed text %q %#v", got, files)
	}
}

func TestTakeFilesNamesSecondBlock(t *testing.T) {
	reply := "```html\n<p>a</p>\n```\n```css\nbody{}\n```"
	_, files := TakeFiles("両方ダウンロードしたい", reply)
	if len(files) != 2 || files[0].Name != "index.html" || files[1].Name != "style.css" {
		t.Fatalf("%#v", files)
	}
}
