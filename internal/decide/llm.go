package decide

import (
	"context"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/schema"
)

const speakSystem = `ルナリアが今の発言に返事するかを決める。JSONだけを返す。
形は {"respond":false,"reason":"..."}。reason は40字以内の判断理由で、発言の長い引用は書かない。
メンション、このボットへの返信、名前での呼びかけは必ず respond を true にする。直前のルナリアの返事への続きでも、今の文がルナリアに向いていれば true。
種類が continuation のときは、やり直しの依頼、冗談への反応、会話の最中に三人称でルナリアをからかう・コメントする短い続きも true。
次は false。迷ったら false。
他の人同士の会話。名前が出ただけの噂や説明。話題が別の人に移った続き。他のメンバー同士の無関係な横道の会話。
ルナリアの話題でも、人間に向けた質問は false。例: 「AIで見た目も作ったの？」は開発者への質問なので false。`

// Completer is the chat client. Tests can stub it.
type Completer interface {
	Complete(ctx context.Context, req llm.Request) (llm.Response, error)
}

// LLM is the OpenCode-backed decider.
// The primary model comes from the router role. On error or timeout it calls
// the fallback model once, at the fallback effort.
type LLM struct {
	Client         Completer
	Model          func() (model, effort string)
	FallbackModel  string
	FallbackEffort string
	PrimaryWait    time.Duration
	FallbackWait   time.Duration
}

// Decide asks the router model, then the fallback. It does not log message text.
func (d *LLM) Decide(ctx context.Context, in Input) (Decision, error) {
	if d == nil || d.Client == nil {
		return Decision{}, context.Canceled
	}
	model, effort := "", ""
	if d.Model != nil {
		model, effort = d.Model()
	}
	primaryWait := d.PrimaryWait
	if primaryWait <= 0 {
		primaryWait = 15 * time.Second
	}
	fallbackWait := d.FallbackWait
	if fallbackWait <= 0 {
		fallbackWait = 25 * time.Second
	}
	res, used, err := d.once(ctx, in, model, effort, primaryWait)
	if err != nil {
		fb := strings.TrimSpace(d.FallbackModel)
		if fb == "" || ctx.Err() != nil {
			return Decision{}, err
		}
		slog.Warn("interject router fallback", "model", model, "fallback", fb, "kind", in.Kind, "channel", in.ChannelID)
		fbEffort := d.FallbackEffort
		if strings.TrimSpace(fbEffort) == "" {
			fbEffort = "low"
		}
		res, used, err = d.once(ctx, in, fb, fbEffort, fallbackWait)
		if err != nil {
			return Decision{}, err
		}
	}
	return Decision{Respond: res.Respond, Reason: clip(res.Reason, 80), Model: used}, nil
}

func (d *LLM) once(ctx context.Context, in Input, model, effort string, wait time.Duration) (schema.Speak, string, error) {
	cctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	zero := 0.0
	req := llm.Request{
		Kind:    "interject",
		Session: in.ChannelID,
		Messages: []llm.Message{
			{Role: "system", Content: speakSystem},
			{Role: "user", Content: userPrompt(in)},
		},
		MaxTokens:   120,
		Temperature: &zero,
		JSONSchema:  schema.SpeakSchema(),
		SchemaName:  "speak",
		Model:       model,
		Effort:      effort,
		EffortSet:   true,
		NoFallback:  true,
	}
	res, err := d.Client.Complete(cctx, req)
	if err != nil {
		return schema.Speak{}, model, err
	}
	spoken, err := schema.ParseSpeak(res.Content)
	if err != nil {
		return schema.Speak{}, model, err
	}
	if res.Model != "" {
		model = res.Model
	}
	return spoken, model, nil
}

func userPrompt(in Input) string {
	var b strings.Builder
	b.WriteString("種類: ")
	if in.Kind == "" {
		b.WriteString("mention")
	} else {
		b.WriteString(in.Kind)
	}
	b.WriteString("\n発言者: ")
	b.WriteString(strings.TrimSpace(in.AuthorName))
	b.WriteString("\n直近:\n")
	recent := strings.TrimSpace(in.Recent)
	if recent == "" {
		b.WriteString("（なし）\n")
	} else {
		b.WriteString(clip(recent, 1800))
		b.WriteByte('\n')
	}
	b.WriteString("今回: ")
	b.WriteString(clip(strings.TrimSpace(in.Content), 500))
	return b.String()
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
