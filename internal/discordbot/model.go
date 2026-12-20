package discordbot

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/text"
)

func modelCommand() *discordgo.ApplicationCommand {
	roleChoices := []*discordgo.ApplicationCommandOptionChoice{
		{Name: "返信", Value: "reply"},
		{Name: "ツール", Value: "tools"},
		{Name: "振り分け", Value: "router"},
		{Name: "全部", Value: "all"},
	}
	effortChoices := []*discordgo.ApplicationCommandOptionChoice{
		{Name: "none", Value: "none"},
		{Name: "low", Value: "low"},
		{Name: "medium", Value: "medium"},
		{Name: "high", Value: "high"},
		{Name: "max", Value: "max"},
		{Name: "指定なし", Value: "omit"},
	}
	return &discordgo.ApplicationCommand{
		Name:        "model",
		Description: "モデルと推論の強さ。管理者だけ",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "show", Description: "いまのモデルと強さ"},
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "list", Description: "使えるモデルの一覧"},
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "set",
				Description: "モデルを切り替える",
				Options: []*discordgo.ApplicationCommandOption{
					{Type: discordgo.ApplicationCommandOptionString, Name: "role", Description: "対象", Required: true, Choices: roleChoices},
					{Type: discordgo.ApplicationCommandOptionString, Name: "model", Description: "モデルID", Required: true, Autocomplete: true},
					{Type: discordgo.ApplicationCommandOptionString, Name: "effort", Description: "推論の強さ。省略なら現状維持", Choices: effortChoices},
				},
			},
		},
	}
}

func (b *Bot) modelCommand(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if !b.isAdmin(i) {
		b.ephemeral(s, i, "モデルはいじれない、管理者だけ")
		return
	}
	if b.Models == nil {
		b.ephemeral(s, i, "モデル設定はまだ無い")
		return
	}
	data := i.ApplicationCommandData()
	if len(data.Options) == 0 {
		b.ephemeral(s, i, "show か list か set を指定して")
		return
	}
	sub := data.Options[0]
	switch sub.Name {
	case "show":
		text := b.Models.Describe()
		if !b.Models.Persistent() {
			text += "\n記憶庫が無いので、再起動すると環境変数に戻る"
		}
		b.ephemeral(s, i, text)
	case "list":
		b.modelList(s, i)
	case "set":
		b.modelSet(s, i, sub.Options)
	default:
		b.ephemeral(s, i, "知らない操作")
	}
}

func (b *Bot) modelList(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if err := b.deferEphemeral(s, i); err != nil {
		slog.Warn("model list defer", "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := b.Models.Models(ctx)
	if err != nil {
		msg := "一覧を取れなかった"
		if errors.Is(err, llm.ErrNoModelList) {
			msg = "この先はモデル一覧を返さない"
		} else if llm.KindOf(err) == "利用上限" {
			msg = "利用上限に達していて、一覧を取れなかった"
		}
		b.followup(s, i, msg)
		return
	}
	if len(list) == 0 {
		b.followup(s, i, "一覧は空だった")
		return
	}
	var buf strings.Builder
	buf.WriteString("使えるモデル\n")
	for _, m := range list {
		buf.WriteString("- ")
		buf.WriteString(m.ID)
		if m.Known && len(m.Efforts) > 0 {
			buf.WriteString("（")
			buf.WriteString(strings.Join(m.Efforts, "/"))
			buf.WriteString("）")
		}
		buf.WriteByte('\n')
	}
	b.followup(s, i, strings.TrimRight(buf.String(), "\n"))
}

func (b *Bot) modelSet(s *discordgo.Session, i *discordgo.InteractionCreate, opts []*discordgo.ApplicationCommandInteractionDataOption) {
	role, _ := optString(opts, "role")
	model, _ := optString(opts, "model")
	effort, hasEffort := optString(opts, "effort")
	if hasEffort && effort == "omit" {
		effort = ""
	}
	if err := b.deferEphemeral(s, i); err != nil {
		slog.Warn("model set defer", "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	err := b.Models.Set(ctx, role, model, effort, hasEffort)
	if err != nil {
		var probe *llm.ProbeError
		if errors.As(err, &probe) {
			b.followup(s, i, "試したら失敗した（"+llm.KindOf(probe.Err)+"） 前の設定のまま")
			return
		}
		if strings.Contains(err.Error(), "invalid model") {
			b.followup(s, i, "モデル名が変")
			return
		}
		slog.Warn("model set", "err", err)
		b.followup(s, i, "書き込めなかった。前の設定のまま")
		return
	}
	text := "切り替えた\n" + b.Models.Describe()
	if !b.Models.Persistent() {
		text += "\n記憶庫が無いので、再起動すると環境変数に戻る"
	}
	b.followup(s, i, text)
}

func (b *Bot) onModelAutocomplete(s *discordgo.Session, i *discordgo.InteractionCreate) {
	data := i.ApplicationCommandData()
	if data.Name != "model" {
		return
	}
	focused, typed := focusedString(data.Options)
	if focused != "model" {
		_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionApplicationCommandAutocompleteResult,
			Data: &discordgo.InteractionResponseData{Choices: []*discordgo.ApplicationCommandOptionChoice{}},
		})
		return
	}
	var choices []*discordgo.ApplicationCommandOptionChoice
	if b.isAdmin(i) && b.Models != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		list, err := b.Models.Models(ctx)
		cancel()
		if err != nil {
			slog.Debug("model autocomplete", "err", err)
		}
		q := strings.ToLower(strings.TrimSpace(typed))
		for _, m := range list {
			if q != "" && !strings.Contains(strings.ToLower(m.ID), q) {
				continue
			}
			if len(m.ID) > 100 {
				continue
			}
			choices = append(choices, &discordgo.ApplicationCommandOptionChoice{Name: m.ID, Value: m.ID})
			if len(choices) == 25 {
				break
			}
		}
	}
	if len(choices) == 0 && typed != "" && len(typed) <= 100 {
		choices = append(choices, &discordgo.ApplicationCommandOptionChoice{Name: typed, Value: typed})
	}
	_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionApplicationCommandAutocompleteResult,
		Data: &discordgo.InteractionResponseData{Choices: choices},
	})
}

func (b *Bot) deferEphemeral(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	return s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral},
	})
}

func (b *Bot) followup(s *discordgo.Session, i *discordgo.InteractionCreate, body string) {
	parts := text.Chunk(body, 2000)
	if len(parts) == 0 {
		parts = []string{"（空）"}
	}
	for _, part := range parts {
		_, err := s.FollowupMessageCreate(i.Interaction, true, &discordgo.WebhookParams{
			Content:         part,
			Flags:           discordgo.MessageFlagsEphemeral,
			AllowedMentions: allowedMentions(part),
		})
		if err != nil {
			slog.Warn("followup", "err", err)
			return
		}
	}
}

func (b *Bot) isAdmin(i *discordgo.InteractionCreate) bool {
	return b.AdminID != "" && actorID(i) == b.AdminID
}

func optString(opts []*discordgo.ApplicationCommandInteractionDataOption, name string) (string, bool) {
	for _, opt := range opts {
		if opt.Name == name {
			return strings.TrimSpace(opt.StringValue()), true
		}
	}
	return "", false
}

func focusedString(opts []*discordgo.ApplicationCommandInteractionDataOption) (name, value string) {
	for _, opt := range opts {
		if opt.Type == discordgo.ApplicationCommandOptionSubCommand || opt.Type == discordgo.ApplicationCommandOptionSubCommandGroup {
			return focusedString(opt.Options)
		}
		if opt.Focused {
			return opt.Name, opt.StringValue()
		}
	}
	return "", ""
}
