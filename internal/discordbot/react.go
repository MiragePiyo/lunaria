package discordbot

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/discordmsg"
	"github.com/MiragePiyo/lunaria/internal/memory"
	"github.com/MiragePiyo/lunaria/internal/text"
)

// tracked reactions. Hearts are stored with or without the variation selector.
var goodEmoji = map[string]struct{}{"👍": {}, "❤": {}, "😂": {}}
var badEmoji = map[string]struct{}{"👎": {}}

func normalizeEmoji(name string) string {
	name = strings.ReplaceAll(strings.TrimSpace(name), "\uFE0F", "")
	if _, ok := goodEmoji[name]; ok {
		return name
	}
	if _, ok := badEmoji[name]; ok {
		return name
	}
	return ""
}

func (b *Bot) onReactionAdd(s *discordgo.Session, e *discordgo.MessageReactionAdd) {
	if e == nil || e.MessageReaction == nil {
		return
	}
	b.scheduleReaction(s, e.MessageReaction)
}

func (b *Bot) onReactionRemove(s *discordgo.Session, e *discordgo.MessageReactionRemove) {
	if e == nil || e.MessageReaction == nil {
		return
	}
	b.scheduleReaction(s, e.MessageReaction)
}

func (b *Bot) scheduleReaction(s *discordgo.Session, r *discordgo.MessageReaction) {
	if b == nil || b.Store == nil || r == nil {
		return
	}
	if normalizeEmoji(r.Emoji.Name) == "" || r.Emoji.ID != "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := b.noteReaction(ctx, sessionLook{s}, b.Store, botUserID(s), r); err != nil {
			slog.Warn("example reaction", "err", err, "channel", r.ChannelID, "message", r.MessageID)
		}
	}()
}

func botUserID(s *discordgo.Session) string {
	if s != nil && s.State != nil && s.State.User != nil {
		return s.State.User.ID
	}
	return ""
}

type reactionLook interface {
	Message(channelID, messageID string) (*discordgo.Message, error)
	Reactors(channelID, messageID, emoji string) ([]string, error)
	Before(channelID, messageID string, n int) ([]memory.ExampleLine, error)
}

type exampleBook interface {
	SaveExample(ctx context.Context, ex memory.Example) error
	DeleteExample(ctx context.Context, messageID string) error
	Embed(ctx context.Context, text string) ([]float64, error)
}

func (b *Bot) noteReaction(ctx context.Context, look reactionLook, book exampleBook, botID string, r *discordgo.MessageReaction) error {
	if look == nil || book == nil || r == nil {
		return nil
	}
	if strings.TrimSpace(r.GuildID) == "" {
		return nil
	}
	if normalizeEmoji(r.Emoji.Name) == "" {
		return nil
	}
	if botID != "" && r.UserID == botID {
		return nil
	}
	msg, err := look.Message(r.ChannelID, r.MessageID)
	if err != nil || msg == nil || msg.Author == nil {
		return err
	}
	if msg.Author.ID == r.UserID {
		return nil
	}
	if botID == "" || msg.Author.ID != botID {
		return nil
	}
	reply := strings.TrimSpace(msg.Content)
	if reply == "" || text.HasSecret(reply) {
		slog.Info("example skipped", "channel", r.ChannelID, "message", r.MessageID, "reason", "secret or empty")
		return nil
	}
	good, bad, err := countReactions(look, r.ChannelID, r.MessageID, botID, msg.Author.ID)
	if err != nil {
		return err
	}
	if good+bad == 0 {
		return book.DeleteExample(ctx, r.MessageID)
	}
	lines, err := look.Before(r.ChannelID, r.MessageID, 3)
	if err != nil {
		return err
	}
	for _, line := range lines {
		if text.HasSecret(line.Text) || text.HasSecret(line.Author) {
			slog.Info("example skipped", "channel", r.ChannelID, "message", r.MessageID, "reason", "secret")
			return nil
		}
	}
	label := "bad"
	if good > 0 && good >= bad {
		label = "good"
	}
	ex := memory.Example{
		MessageID: r.MessageID,
		ChannelID: r.ChannelID,
		GuildID:   r.GuildID,
		Context:   lines,
		Reply:     reply,
		Label:     label,
		Score:     good + bad,
	}
	embedText := contextText(lines)
	if embedText == "" {
		embedText = reply
	}
	if !text.HasSecret(embedText) {
		vec, err := book.Embed(ctx, embedText)
		if err != nil {
			slog.Warn("example embed", "err", err, "channel", r.ChannelID, "message", r.MessageID)
		} else {
			ex.Embedding = vec
		}
	}
	return book.SaveExample(ctx, ex)
}

func contextText(lines []memory.ExampleLine) string {
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line.Text) == "" {
			continue
		}
		parts = append(parts, strings.TrimSpace(line.Text))
	}
	return strings.Join(parts, "\n")
}

func countReactions(look reactionLook, channelID, messageID, botID, authorID string) (good, bad int, err error) {
	for _, emoji := range []string{"👍", "😂"} {
		n, err := countOne(look, channelID, messageID, emoji, botID, authorID)
		if err != nil {
			return 0, 0, err
		}
		good += n
	}
	n, err := countEither(look, channelID, messageID, []string{"❤️", "❤"}, botID, authorID)
	if err != nil {
		return 0, 0, err
	}
	good += n
	n, err = countOne(look, channelID, messageID, "👎", botID, authorID)
	if err != nil {
		return 0, 0, err
	}
	return good, n, nil
}

func countEither(look reactionLook, channelID, messageID string, emojis []string, botID, authorID string) (int, error) {
	seen := map[string]struct{}{}
	var failed error
	ok := false
	for _, emoji := range emojis {
		ids, err := look.Reactors(channelID, messageID, emoji)
		if err != nil {
			failed = err
			continue
		}
		ok = true
		for _, id := range ids {
			if id == "" || id == botID || id == authorID {
				continue
			}
			seen[id] = struct{}{}
		}
	}
	if !ok {
		return 0, failed
	}
	return len(seen), nil
}

func countOne(look reactionLook, channelID, messageID, emoji, botID, authorID string) (int, error) {
	ids, err := look.Reactors(channelID, messageID, emoji)
	if err != nil {
		return 0, err
	}
	n := 0
	seen := map[string]struct{}{}
	for _, id := range ids {
		if id == "" || id == botID || id == authorID {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		n++
	}
	return n, nil
}

type sessionLook struct {
	s *discordgo.Session
}

func (l sessionLook) Message(channelID, messageID string) (*discordgo.Message, error) {
	if l.s == nil {
		return nil, errors.New("no session")
	}
	return discordmsg.ChannelMessage(l.s, channelID, messageID)
}

func (l sessionLook) Reactors(channelID, messageID, emoji string) ([]string, error) {
	if l.s == nil {
		return nil, errors.New("no session")
	}
	users, err := l.s.MessageReactions(channelID, messageID, emoji, 100, "", "")
	if err != nil {
		var rest *discordgo.RESTError
		if errors.As(err, &rest) && rest.Response != nil && rest.Response.StatusCode == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	ids := make([]string, 0, len(users))
	for _, u := range users {
		if u != nil {
			ids = append(ids, u.ID)
		}
	}
	return ids, nil
}

func (l sessionLook) Before(channelID, messageID string, n int) ([]memory.ExampleLine, error) {
	if l.s == nil {
		return nil, errors.New("no session")
	}
	if n <= 0 {
		n = 3
	}
	msgs, err := discordmsg.ChannelMessages(l.s, channelID, n, messageID, "", "")
	if err != nil {
		return nil, err
	}
	lines := make([]memory.ExampleLine, 0, len(msgs))
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m == nil || m.Author == nil {
			continue
		}
		text := strings.TrimSpace(messageText(m))
		if text == "" {
			continue
		}
		lines = append(lines, memory.ExampleLine{Author: displayName(m), Text: text})
	}
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	return lines, nil
}
