package discordbot

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/relationship"
)

func (b *Bot) registerCommands(s *discordgo.Session, appID string) error {
	intOpt := func(name, desc string) *discordgo.ApplicationCommandOption {
		return &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionInteger, Name: name, Description: desc}
	}
	userOpt := &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionUser, Name: "user", Description: "対象のメンバー", Required: true}
	cmds := []*discordgo.ApplicationCommand{
		{
			Name:        "relation",
			Description: "関係の帳面。数値を見たり直したりできるのは管理者だけ",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type: discordgo.ApplicationCommandOptionSubCommand, Name: "view", Description: "いまの値を見る",
					Options: []*discordgo.ApplicationCommandOption{userOpt},
				},
				{
					Type: discordgo.ApplicationCommandOptionSubCommand, Name: "set", Description: "値、あだ名、印象、呼称を上書きする",
					Options: []*discordgo.ApplicationCommandOption{
						userOpt,
						intOpt("affinity", "親密度。-100から100"),
						intOpt("trust", "信頼。0から100"),
						intOpt("exasperation", "呆れ。0から100"),
						intOpt("aversion", "嫌悪。0から100"),
						{Type: discordgo.ApplicationCommandOptionString, Name: "impression", Description: "短い印象"},
						{Type: discordgo.ApplicationCommandOptionString, Name: "nickname", Description: "あだ名。空なら消す"},
						{Type: discordgo.ApplicationCommandOptionString, Name: "address", Description: "呼称の指定。空なら段階から決める"},
					},
				},
			},
		},
		{Name: "memory", Description: "自分の個人メモを見る。数値は出ない"},
		{Name: "forget", Description: "自分の個人メモを消す。関係の帳面は残る"},
		modelCommand(),
		statusCommand(),
		weatherCommand(),
	}
	_, err := s.ApplicationCommandBulkOverwrite(appID, b.GuildID, cmds)
	return err
}

func (b *Bot) onInteraction(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if i == nil {
		return
	}
	if i.Type == discordgo.InteractionApplicationCommandAutocomplete {
		b.onModelAutocomplete(s, i)
		return
	}
	if i.Type != discordgo.InteractionApplicationCommand {
		return
	}
	data := i.ApplicationCommandData()
	if data.Name == "model" {
		b.modelCommand(s, i)
		return
	}
	if data.Name == "status" {
		b.statusCommand(s, i)
		return
	}
	if data.Name == "weather" {
		b.weatherSlash(s, i)
		return
	}
	var text string
	switch data.Name {
	case "relation":
		text = b.relationCommand(s, i)
	case "memory":
		text = b.memoryCommand(i)
	case "forget":
		text = b.forgetCommand(i)
	default:
		return
	}
	b.ephemeral(s, i, text)
}

func (b *Bot) ephemeral(s *discordgo.Session, i *discordgo.InteractionCreate, text string) {
	if strings.TrimSpace(text) == "" {
		text = "（空）"
	}
	_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content:         text,
			Flags:           discordgo.MessageFlagsEphemeral,
			AllowedMentions: allowedMentions(text),
		},
	})
}

func (b *Bot) relationCommand(s *discordgo.Session, i *discordgo.InteractionCreate) string {
	if b.AdminID == "" || actorID(i) != b.AdminID {
		return "その帳面はあたしが見るもの。あなたには見せない。"
	}
	data := i.ApplicationCommandData()
	if len(data.Options) == 0 {
		return "view か set を指定して。"
	}
	sub := data.Options[0]
	user := optionUser(s, sub.Options, "user")
	if user == nil {
		return "対象が取れなかった。"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	switch sub.Name {
	case "view":
		return b.viewRelation(ctx, user)
	case "set":
		return b.setRelation(ctx, user, sub.Options)
	default:
		return "知らない操作。"
	}
}

func (b *Bot) viewRelation(ctx context.Context, user *discordgo.User) string {
	if b.Store == nil {
		return "記憶庫はまだ繋がっていない。"
	}
	loaded, err := b.Store.LoadRelations(ctx, []string{user.ID})
	if err != nil {
		slog.Warn("relation view", "err", err)
		return "帳面を開けなかった。"
	}
	scores := loaded[user.ID]
	tier := relationship.Derive(scores)
	name := accountName(user, nil)
	return fmt.Sprintf("%s\n段階: %s\n親密度: %d\n信頼: %d\n呆れ: %d\n嫌悪: %d\n印象: %s\nあだ名: %s\n呼称: %s",
		name, tier, scores.Affinity, scores.Trust, scores.Exasperation, scores.Aversion,
		blank(scores.Impression), blank(scores.Nickname), relationship.AddressRule(name, scores, tier))
}

func (b *Bot) setRelation(ctx context.Context, user *discordgo.User, opts []*discordgo.ApplicationCommandInteractionDataOption) string {
	if b.Store == nil {
		return "記憶庫はまだ繋がっていない。"
	}
	loaded, err := b.Store.LoadRelations(ctx, []string{user.ID})
	if err != nil {
		slog.Warn("relation set load", "err", err)
		return "帳面を開けなかった。"
	}
	next := loaded[user.ID]
	for _, opt := range opts {
		switch opt.Name {
		case "affinity":
			next.Affinity = int(opt.IntValue())
		case "trust":
			next.Trust = int(opt.IntValue())
		case "exasperation":
			next.Exasperation = int(opt.IntValue())
		case "aversion":
			next.Aversion = int(opt.IntValue())
		case "impression":
			next.Impression = opt.StringValue()
		case "nickname":
			next.Nickname = opt.StringValue()
		case "address":
			next.Address = opt.StringValue()
		}
	}
	name := accountName(user, nil)
	if err := b.Store.SetRelation(ctx, user.ID, name, next, "管理者が直接設定した"); err != nil {
		slog.Warn("relation set", "err", err)
		return "帳面に書けなかった。"
	}
	return "書いた。" + b.viewRelation(ctx, user)
}

func (b *Bot) memoryCommand(i *discordgo.InteractionCreate) string {
	if b.Store == nil {
		return "記憶庫はまだ繋がっていない。"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	text, err := b.Store.MemberNote(ctx, actorID(i), "")
	if err != nil {
		slog.Warn("memory", "err", err)
		return "メモを取れなかった。"
	}
	if strings.TrimSpace(text) == "" || text == "該当なし" {
		return "あなた宛のメモは、まだない。"
	}
	return text
}

func (b *Bot) forgetCommand(i *discordgo.InteractionCreate) string {
	if b.Store == nil {
		return "記憶庫はまだ繋がっていない。"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := b.Store.ForgetMemberNotes(ctx, actorID(i)); err != nil {
		slog.Warn("forget", "err", err)
		return "メモを消せなかった。"
	}
	return "あなたのメモは消した。関係の帳面は残してある。"
}

func actorID(i *discordgo.InteractionCreate) string {
	if i.Member != nil && i.Member.User != nil {
		return i.Member.User.ID
	}
	if i.User != nil {
		return i.User.ID
	}
	return ""
}

func optionUser(s *discordgo.Session, opts []*discordgo.ApplicationCommandInteractionDataOption, name string) *discordgo.User {
	for _, opt := range opts {
		if opt.Name == name && opt.Type == discordgo.ApplicationCommandOptionUser {
			return opt.UserValue(s)
		}
	}
	return nil
}

func blank(s string) string {
	if strings.TrimSpace(s) == "" {
		return "（なし）"
	}
	return s
}
