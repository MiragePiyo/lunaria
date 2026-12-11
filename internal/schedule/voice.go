package schedule

import (
	"context"
	"log/slog"
	"strings"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/schema"
	"github.com/MiragePiyo/lunaria/internal/text"
)

// Completer は予約の台詞を一文だけ頼む。
type Completer interface {
	Complete(ctx context.Context, req llm.Request) (llm.Response, error)
}

// Voice はルナリアの口調で用件を言う。失敗したときは事実から短い一文を作る。
type Voice struct {
	LLM     Completer
	Persona string
}

const voiceTail = "予約の用件を、今この場の台詞として1〜2行だけ言う。一人称はあたし。文末に句点は置かない。JSON、<<<meta>>>、前置きは書かない。渡された事実以外は足さない。"

// Speak は投稿する台詞。モデルが落ちても、事実があれば一文を返して error は nil にする。
// 呼び出し側は投稿できた行を失敗扱いにして再送しない。
func (v *Voice) Speak(ctx context.Context, channelID, prompt, facts string) (string, error) {
	prompt = strings.TrimSpace(prompt)
	facts = strings.TrimSpace(facts)
	if v != nil && v.LLM != nil && prompt != "" {
		user := prompt
		if facts != "" {
			user = "事実: " + facts + "\n用件: " + prompt
		}
		persona := strings.TrimSpace(v.Persona)
		if persona != "" {
			persona += "\n\n"
		}
		session := strings.TrimSpace(channelID)
		if session == "" {
			session = "ses_schedule"
		}
		zero := 0.4
		res, err := v.LLM.Complete(ctx, llm.Request{
			Kind:    "schedule",
			Session: session,
			Messages: []llm.Message{
				{Role: "system", Content: persona + voiceTail},
				{Role: "user", Content: user},
			},
			MaxTokens:   180,
			Temperature: &zero,
		})
		if err == nil {
			if line := speechOf(res.Content); line != "" {
				return line, nil
			}
		} else {
			slog.Warn("schedule voice fallback", "err", err, "channel", channelID)
		}
	}
	if facts == "" {
		return "", nil
	}
	return fallback(facts), nil
}

func speechOf(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "<<<meta>>>") {
		if reply, err := schema.ParseSpoken(raw); err == nil {
			raw = reply.Text
		}
	}
	raw = text.StripMetaLeak(raw)
	lines := strings.Split(raw, "\n")
	kept := make([]string, 0, 2)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.TrimRight(line, "。")
		if line == "" {
			continue
		}
		kept = append(kept, line)
		if len(kept) == 2 {
			break
		}
	}
	return strings.Join(kept, "\n")
}

func fallback(facts string) string {
	parts := strings.Split(facts, "、")
	names := make([]string, 0, len(parts))
	for _, p := range parts {
		name := strings.TrimSpace(p)
		if i := strings.IndexAny(name, " 　"); i >= 0 {
			name = strings.TrimSpace(name[:i])
		}
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "今日は" + strings.Join(names, "と") + "が雨だよ"
}
