package llm

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestFormatCallErrorTimeout(t *testing.T) {
	got := FormatCallError("タイムアウト")
	want := "あたしの待ち時間が尽きて、まとめきれなかった `AI呼び出しエラー（タイムアウト）`"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if strings.Contains(got, "\n") {
		t.Fatal("notice must stay one line")
	}
	if strings.Count(got, "`") != 2 {
		t.Fatalf("expected one inline code span: %s", got)
	}
	for _, leak := range []string{"goroutine", "panic:", "stack", ".go:"} {
		if strings.Contains(got, leak) {
			t.Fatalf("leaked %s", leak)
		}
	}
}

func TestFormatCallErrorStripsKind(t *testing.T) {
	got := FormatCallError("タイムアウト`\npanic: boom")
	if strings.Contains(got, "panic") || strings.Contains(got, "\n") {
		t.Fatalf("kind leaked: %q", got)
	}
	if !strings.Contains(got, "`AI呼び出しエラー（") {
		t.Fatalf("%s", got)
	}
}

func TestKindOf(t *testing.T) {
	if KindOf(context.DeadlineExceeded) != "タイムアウト" {
		t.Fatal("deadline")
	}
	if KindOf(&StatusError{Code: 429}) != "レート制限" {
		t.Fatal("429")
	}
	if KindOf(&StatusError{Code: 503}) != "サーバエラー" {
		t.Fatal("503")
	}
	if KindOf(&StatusError{Code: 401}) != "認証エラー" {
		t.Fatal("401")
	}
	if KindOf(&StatusError{Code: 402}) != "利用上限" {
		t.Fatal("402")
	}
	if KindOf(ErrAllowance) != "利用上限" {
		t.Fatal("allowance")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	if KindOf(ctx.Err()) != "タイムアウト" {
		t.Fatalf("ctx %v -> %s", ctx.Err(), KindOf(ctx.Err()))
	}
	if KindOf(errors.New("something else")) != "不明" {
		t.Fatal("unknown")
	}
	if KindOf(&EmptyError{Finish: "length"}) != "出力上限" {
		t.Fatal("length")
	}
	if KindOf(&EmptyError{Finish: "stop"}) != "空の応答" {
		t.Fatal("stop empty")
	}
	if KindOf(ErrEmpty) != "空の応答" {
		t.Fatal("empty")
	}
	if KindOf(ErrFormat) != "応答の形式" {
		t.Fatal("format")
	}
}
