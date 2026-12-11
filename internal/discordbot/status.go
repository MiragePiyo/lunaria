package discordbot

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

const statusLimit = 128

func statusCommand() *discordgo.ApplicationCommand {
	return &discordgo.ApplicationCommand{
		Name:        "status",
		Description: "カスタムステータス。管理者だけ",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "set",
				Description: "表示する短い文を変える",
				Options: []*discordgo.ApplicationCommandOption{
					{Type: discordgo.ApplicationCommandOptionString, Name: "text", Description: "表示する文", Required: true},
				},
			},
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "clear", Description: "ステータスを消す"},
		},
	}
}

func (b *Bot) statusCommand(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if !b.isAdmin(i) {
		b.ephemeral(s, i, "ステータスはいじれない、管理者だけ")
		return
	}
	data := i.ApplicationCommandData()
	if len(data.Options) == 0 {
		b.ephemeral(s, i, "set か clear を指定して")
		return
	}
	sub := data.Options[0]
	text := ""
	switch sub.Name {
	case "set":
		v, ok := optString(sub.Options, "text")
		if !ok || v == "" {
			b.ephemeral(s, i, "text を指定して")
			return
		}
		text = clampStatus(v)
	case "clear":
		text = ""
	default:
		b.ephemeral(s, i, "知らない操作")
		return
	}
	b.Status = text
	note := ""
	if b.Store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		err := b.Store.PutSetting(ctx, "status", map[string]string{"text": text})
		cancel()
		if err != nil {
			slog.Warn("status save", "err", err)
			note = "保存は失敗した。今の接続だけ変わる"
		}
	} else {
		note = "記憶庫が無いので、再起動すると環境変数に戻る"
	}
	b.pushStatus(s)
	msg := "ステータスを消した"
	if text != "" {
		msg = "ステータスを「" + text + "」にした"
	}
	if note != "" {
		msg += "。" + note
	}
	b.ephemeral(s, i, msg)
}

func (b *Bot) pushStatus(s *discordgo.Session) {
	if s == nil {
		return
	}
	if err := s.UpdateCustomStatus(clampStatus(b.Status)); err != nil {
		slog.Warn("status", "err", err)
	}
}

func clampStatus(s string) string {
	s = strings.TrimSpace(s)
	rs := []rune(s)
	if len(rs) > statusLimit {
		return string(rs[:statusLimit])
	}
	return s
}
