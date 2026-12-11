package discordbot

import (
	"context"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/discordmsg"
	"github.com/MiragePiyo/lunaria/internal/tools"
)

// UserHistory はこのチャンネルの直近から、指定した人の発言だけを返す。1ページまで。
func (b *Bot) UserHistory(_ context.Context, channelID, query string, limit int) (string, error) {
	if b == nil || b.Session == nil || channelID == "" {
		return "", errNoHistory
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	msgs, err := discordmsg.ChannelMessages(b.Session, channelID, limit, "", "", "")
	if err != nil {
		warnDiscord("channel history", err)
		return "", err
	}
	return tools.SelectUser(messagesToLines(b, msgs), query, limit), nil
}

// ScanHistory は検索が使えないとき、before で最大10ページさかのぼって作者で絞る。
func (b *Bot) ScanHistory(ctx context.Context, channelID, query string, limit int) (string, error) {
	if b == nil || b.Session == nil || channelID == "" {
		return "", errNoHistory
	}
	return tools.PageAuthor(func(before string) ([]tools.LogLine, string, bool, error) {
		if ctx.Err() != nil {
			return nil, "", true, ctx.Err()
		}
		msgs, err := discordmsg.ChannelMessages(b.Session, channelID, 100, before, "", "")
		if err != nil {
			warnDiscord("channel history", err)
			return nil, "", false, err
		}
		if len(msgs) == 0 {
			return nil, "", true, nil
		}
		oldest := ""
		if last := msgs[len(msgs)-1]; last != nil {
			oldest = last.ID
		}
		return messagesToLines(b, msgs), oldest, len(msgs) < 100, nil
	}, query, limit, 10)
}

func messagesToLines(b *Bot, msgs []*discordgo.Message) []tools.LogLine {
	lines := make([]tools.LogLine, 0, len(msgs))
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m == nil || m.Author == nil {
			continue
		}
		lines = append(lines, tools.LogLine{
			AuthorID:   m.Author.ID,
			AuthorName: displayName(m),
			Text:       b.line(b.Session, m),
		})
	}
	return lines
}
