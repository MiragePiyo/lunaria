package tools

import "context"

// Caller はモデルの引数ではなく、Discord の実送信者。
type Caller struct {
	AuthorID   string
	AuthorName string
	ChannelID  string
	GuildID    string
	Recent     string
	// Mentions はユーザー名（小文字）から Discord ID。
	Mentions map[string]string
}

type callerKey struct{}

// WithCaller は道具の実行に実送信者を渡す。
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// CallerFrom は無ければゼロ値。
func CallerFrom(ctx context.Context) Caller {
	c, _ := ctx.Value(callerKey{}).(Caller)
	return c
}
