package discordbot

import (
	"context"
	"errors"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/tools"
)

var errNoHistory = errors.New("history unavailable")

func weatherCommand() *discordgo.ApplicationCommand {
	return &discordgo.ApplicationCommand{
		Name:        "weather",
		Description: "登録地の天気。home で地域を覚える",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type: discordgo.ApplicationCommandOptionSubCommand, Name: "now", Description: "登録地、無ければ東京",
			},
			{
				Type: discordgo.ApplicationCommandOptionSubCommand, Name: "home", Description: "自分の地域を覚える",
				Options: []*discordgo.ApplicationCommandOption{
					{Type: discordgo.ApplicationCommandOptionString, Name: "place", Description: "大阪、東京など", Required: true},
				},
			},
		},
	}
}

func (b *Bot) weatherSlash(s *discordgo.Session, i *discordgo.InteractionCreate) {
	b.ephemeral(s, i, b.weatherText(i))
}

func (b *Bot) weatherText(i *discordgo.InteractionCreate) string {
	if b.Weather == nil {
		return "天気はまだ繋がってないよ"
	}
	data := i.ApplicationCommandData()
	if len(data.Options) == 0 {
		return "now か home を指定して"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	sub := data.Options[0]
	switch sub.Name {
	case "home":
		place, ok := optString(sub.Options, "place")
		if !ok || place == "" {
			return "地域の名前が要るよ"
		}
		line, err := b.Weather.Remember(ctx, actorID(i), place)
		if err != nil {
			return "その地域はまだ知らないよ"
		}
		return line
	default:
		line, err := b.Weather.Forecast(ctx, actorID(i))
		if err != nil {
			return "予報が取れなかったよ"
		}
		return line
	}
}

// Weather は登録地と予報。未接続ならコマンドは断る。
type weatherBook interface {
	Remember(ctx context.Context, userID, place string) (string, error)
	Forecast(ctx context.Context, userID string) (string, error)
}

// コンパイル時に Registry が揃っていることを見る。
var _ weatherBook = (*tools.Registry)(nil)
