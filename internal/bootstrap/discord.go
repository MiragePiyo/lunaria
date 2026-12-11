package bootstrap

import (
	"context"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/discordmsg"
)

// Discord reads guild text channels over REST. It does not open a gateway.
type Discord struct {
	Session *discordgo.Session
}

func (d Discord) Channels(_ context.Context, guildID string) ([]Channel, error) {
	if d.Session == nil {
		return nil, errNoSession
	}
	list, err := d.Session.GuildChannels(guildID)
	if err != nil {
		return nil, err
	}
	out := make([]Channel, 0, len(list))
	for _, ch := range list {
		if ch == nil || !KeepChannel(ch.Type) {
			continue
		}
		out = append(out, Channel{ID: ch.ID, Name: ch.Name})
	}
	return out, nil
}

func (d Discord) Page(_ context.Context, channelID, before string, limit int) ([]Msg, error) {
	if d.Session == nil {
		return nil, errNoSession
	}
	if limit <= 0 || limit > pageSize {
		limit = pageSize
	}
	raw, err := discordmsg.ChannelMessages(d.Session, channelID, limit, before, "", "")
	if err != nil {
		return nil, err
	}
	out := make([]Msg, 0, len(raw))
	for _, m := range raw {
		if m == nil || m.Author == nil {
			continue
		}
		msg := Msg{
			ID:         m.ID,
			ChannelID:  channelID,
			AuthorID:   m.Author.ID,
			AuthorName: m.Author.Username,
			Bot:        m.Author.Bot,
			At:         m.Timestamp,
			Text:       m.Content,
		}
		if m.MessageReference != nil {
			msg.ReplyTo = m.MessageReference.MessageID
		}
		if m.ReferencedMessage != nil && m.ReferencedMessage.Author != nil {
			ref := referenced(channelID, m.ReferencedMessage)
			msg.Reply = &ref
			if msg.ReplyTo == "" {
				msg.ReplyTo = ref.ID
			}
		}
		for _, u := range m.Mentions {
			if u == nil || u.ID == "" {
				continue
			}
			msg.Mentions = append(msg.Mentions, Mention{ID: u.ID, Name: u.Username})
		}
		out = append(out, msg)
	}
	return out, nil
}

// KeepChannel is guild text or announcement. DMs, voice, and threads are out.
func KeepChannel(t discordgo.ChannelType) bool {
	return t == discordgo.ChannelTypeGuildText || t == discordgo.ChannelTypeGuildNews
}

type sessionError string

func (e sessionError) Error() string { return string(e) }

const errNoSession sessionError = "no discord session"

func referenced(channelID string, m *discordgo.Message) Msg {
	ch := m.ChannelID
	if ch == "" {
		ch = channelID
	}
	return Msg{
		ID:         m.ID,
		ChannelID:  ch,
		AuthorID:   m.Author.ID,
		AuthorName: m.Author.Username,
		Bot:        m.Author.Bot,
		At:         m.Timestamp,
		Text:       m.Content,
	}
}
