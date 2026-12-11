package discordbot

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/memory"
)

// GuildChoice は朝の投稿先を選ぶときのギルド。
type GuildChoice struct {
	ID              string
	SystemChannelID string
	Allowed         int
}

// PickScheduleChannel は朝の雨を書くチャンネルを決める。
// env があればそれを使う。空なら、許可チャンネルが一番多いギルドのシステムチャンネル。
// 同数のときはギルド ID の小さい方。システムチャンネルが無い、または投稿できないチャンネルは飛ばす。
func PickScheduleChannel(env string, guilds []GuildChoice, canPost func(channelID string) bool) (string, bool) {
	if canPost == nil {
		canPost = func(string) bool { return true }
	}
	env = trimSpace(env)
	if env != "" {
		if canPost(env) {
			return env, true
		}
		return "", false
	}
	list := append([]GuildChoice(nil), guilds...)
	sort.Slice(list, func(i, j int) bool {
		if list[i].Allowed != list[j].Allowed {
			return list[i].Allowed > list[j].Allowed
		}
		return list[i].ID < list[j].ID
	})
	for _, g := range list {
		if g.Allowed <= 0 || g.SystemChannelID == "" {
			continue
		}
		if canPost(g.SystemChannelID) {
			return g.SystemChannelID, true
		}
	}
	return "", false
}

// ScheduleGuilds は state から、許可チャンネルを持つギルドを読む。state が空なら空。
func ScheduleGuilds(s *discordgo.Session, allowed map[string]struct{}) []GuildChoice {
	if s == nil || s.State == nil {
		return nil
	}
	s.State.RLock()
	defer s.State.RUnlock()
	out := make([]GuildChoice, 0, len(s.State.Guilds))
	for _, g := range s.State.Guilds {
		if g == nil || g.ID == "" {
			continue
		}
		n := 0
		for _, ch := range g.Channels {
			if ch == nil {
				continue
			}
			if _, ok := allowed[ch.ID]; ok {
				n++
			}
		}
		out = append(out, GuildChoice{ID: g.ID, SystemChannelID: g.SystemChannelID, Allowed: n})
	}
	return out
}

// BindMorning は Ready と GuildCreate のあと、朝の雨の行をシステムチャンネルへ合わせる。
// 起動直後に state が空でも、ギルドが届いてからもう一度決める。
func (b *Bot) BindMorning(store *memory.Store, envChannel string) {
	if b == nil || store == nil {
		return
	}
	b.morningStore = store
	b.morningEnv = envChannel
	if b.Session == nil {
		return
	}
	b.Session.AddHandler(func(s *discordgo.Session, _ *discordgo.Ready) {
		b.pokeMorning(s)
	})
	b.Session.AddHandler(func(s *discordgo.Session, _ *discordgo.GuildCreate) {
		b.pokeMorning(s)
	})
}

func (b *Bot) pokeMorning(s *discordgo.Session) {
	if b == nil || b.morningStore == nil {
		return
	}
	wait := b.morningWait
	if wait <= 0 {
		wait = 1500 * time.Millisecond
	}
	b.morningMu.Lock()
	b.morningGen++
	gen := b.morningGen
	b.morningMu.Unlock()
	time.AfterFunc(wait, func() {
		b.morningMu.Lock()
		latest := b.morningGen == gen
		b.morningMu.Unlock()
		if !latest || s == nil {
			return
		}
		b.applyMorning(s)
	})
}

func (b *Bot) applyMorning(s *discordgo.Session) {
	can := func(id string) bool {
		ok, err := b.canPost(s, id)
		if err != nil {
			slog.Warn("schedule channel permission", "err", err, "channel", id)
			return true
		}
		if !ok {
			slog.Warn("schedule channel is not writable", "channel", id)
			return false
		}
		return true
	}
	channelID, ok := PickScheduleChannel(b.morningEnv, ScheduleGuilds(s, b.Allowed), can)
	if !ok {
		slog.Info("morning rain has no channel")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := b.morningStore.EnsureMorningRain(ctx, channelID); err != nil {
		slog.Warn("morning rain schedule", "err", err)
	}
}

func (b *Bot) canPost(s *discordgo.Session, channelID string) (bool, error) {
	if s == nil || s.State == nil || s.State.User == nil || channelID == "" {
		return false, errNoHistory
	}
	perm, err := s.UserChannelPermissions(s.State.User.ID, channelID)
	if err != nil {
		return false, err
	}
	return perm&discordgo.PermissionSendMessages != 0, nil
}

func trimSpace(s string) string {
	i, j := 0, len(s)
	for i < j && (s[i] == ' ' || s[i] == '\n' || s[i] == '\t') {
		i++
	}
	for j > i && (s[j-1] == ' ' || s[j-1] == '\n' || s[j-1] == '\t') {
		j--
	}
	return s[i:j]
}
