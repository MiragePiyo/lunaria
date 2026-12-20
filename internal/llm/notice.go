// Package llm talks to an OpenAI-compatible chat completions endpoint.
package llm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
)

// ErrAllowance means the Go usage meters are already rate-limited.
var ErrAllowance = errors.New("opencode allowance exhausted")

// ErrEmpty means the model returned no visible text and no tool call.
var ErrEmpty = errors.New("empty completion")

// ErrFormat means the reply text could not be shown without leaking structure.
var ErrFormat = errors.New("reply format")

// EmptyError is an empty completion with the provider finish reason.
// finish_reason=length means reasoning or output hit max_tokens.
type EmptyError struct {
	Finish           string
	ReasoningTokens  int
	CompletionTokens int
}

func (e *EmptyError) Error() string {
	if e == nil || e.Finish == "" {
		return ErrEmpty.Error()
	}
	return "empty completion: finish_reason=" + e.Finish
}

func (e *EmptyError) Unwrap() error { return ErrEmpty }

func (e *EmptyError) truncated() bool {
	return e != nil && (e.Finish == "length" || e.Finish == "max_tokens")
}

// StatusError is an HTTP failure whose body is kept off the Discord path.
type StatusError struct {
	Code int
}

func (e *StatusError) Error() string {
	if e == nil {
		return "http status"
	}
	return fmt.Sprintf("http %d", e.Code)
}

// FormatCallError is the user-visible line for a failed model call.
// It is one Lunaria-style sentence plus an inline code span naming the kind.
// It never includes a stack trace.
func FormatCallError(kind string) string {
	kind = sanitizeKind(kind)
	if kind == "" {
		kind = "不明"
	}
	if kind == "出力上限" {
		return "考えたんだけど、答えがまとまらなかったわ"
	}
	return sentence(kind) + " `AI呼び出しエラー（" + kind + "）`"
}

func sentence(kind string) string {
	switch kind {
	case "タイムアウト":
		return "あたしの待ち時間が尽きて、まとめきれなかった"
	case "レート制限":
		return "回線が混みすぎ。少し待ってからもう一度呼びなさい。"
	case "サーバエラー":
		return "向こうの回線が騒がしくて、返事が戻ってこなかった。"
	case "利用上限":
		return "今日の回線の取り分は、もう使い切った。"
	case "認証エラー":
		return "アーカイブの鍵が合わなくて、中を開けられない。"
	case "空の応答":
		return "返事は返ってきたのに、中身が空っぽだった。"
	case "応答の形式":
		return "返事の形が崩れてて、そのまま渡せない。"
	default:
		return "回線の具合が悪くて、まとめられなかった。"
	}
}

func sanitizeKind(kind string) string {
	kind = strings.TrimSpace(kind)
	var b strings.Builder
	for _, r := range kind {
		switch r {
		case '`', '\n', '\r', ' ', '\t':
			if b.Len() > 0 {
				return b.String()
			}
			continue
		}
		b.WriteRune(r)
		if len([]rune(b.String())) >= 24 {
			break
		}
	}
	return b.String()
}

// KindOf maps a model-call error to a short Japanese label.
func KindOf(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrAllowance) {
		return "利用上限"
	}
	var empty *EmptyError
	if errors.As(err, &empty) && empty.truncated() {
		return "出力上限"
	}
	if errors.Is(err, ErrFormat) {
		return "応答の形式"
	}
	if errors.Is(err, ErrEmpty) {
		return "空の応答"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "タイムアウト"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "タイムアウト"
	}
	var status *StatusError
	if errors.As(err, &status) {
		switch {
		case status.Code == 401 || status.Code == 403:
			return "認証エラー"
		case status.Code == 402:
			return "利用上限"
		case status.Code == 408 || status.Code == 504:
			return "タイムアウト"
		case status.Code == 429:
			return "レート制限"
		case status.Code >= 500 && status.Code <= 599:
			return "サーバエラー"
		default:
			return "サーバエラー"
		}
	}
	msg := err.Error()
	if strings.Contains(msg, "timeout") || strings.Contains(msg, "Timeout") {
		return "タイムアウト"
	}
	return "不明"
}
