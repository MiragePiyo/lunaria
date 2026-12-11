package discordbot

import (
	"context"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/batch"
	"github.com/MiragePiyo/lunaria/internal/discordmsg"
)

// ChannelLog reads allowed channels, their active threads, and a few archived threads.
type ChannelLog struct {
	Session *discordgo.Session
	IDs     []string
	Max     int
}

// Channels lists parent channels plus threads under them.
func (c *ChannelLog) Channels(context.Context) ([]string, error) {
	if c == nil {
		return nil, nil
	}
	seen := map[string]struct{}{}
	var out []string
	add := func(id string) {
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, id := range c.IDs {
		add(id)
		if c.Session == nil {
			continue
		}
		if list, err := c.Session.ThreadsActive(id); err == nil && list != nil {
			for _, th := range list.Threads {
				if th != nil {
					add(th.ID)
				}
			}
		}
		if list, err := c.Session.ThreadsArchived(id, nil, 10); err == nil && list != nil {
			for _, th := range list.Threads {
				if th != nil {
					add(th.ID)
				}
			}
		}
	}
	return out, nil
}

// Messages pages backward until the day window is passed or Max is reached.
func (c *ChannelLog) Messages(ctx context.Context, channelID string, from, to time.Time) ([]batch.Message, error) {
	if c == nil || c.Session == nil || channelID == "" {
		return nil, nil
	}
	max := c.Max
	if max <= 0 {
		max = 400
	}
	var out []batch.Message
	before := ""
	for len(out) < max {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := 100
		batchMsgs, err := discordmsg.ChannelMessages(c.Session, channelID, n, before, "", "")
		if err != nil {
			return nil, err
		}
		if len(batchMsgs) == 0 {
			break
		}
		stop := false
		for _, m := range batchMsgs {
			if m == nil || m.Author == nil {
				continue
			}
			if m.Timestamp.Before(from) {
				stop = true
				continue
			}
			if !m.Timestamp.Before(to) {
				continue
			}
			out = append(out, batch.Message{
				AuthorID:   m.Author.ID,
				AuthorName: displayName(m),
				Text:       readable(c.Session, m, rawLine(m)),
				At:         m.Timestamp,
				Bot:        m.Author.Bot,
			})
			if len(out) >= max {
				break
			}
		}
		before = batchMsgs[len(batchMsgs)-1].ID
		if stop || len(batchMsgs) < n {
			break
		}
	}
	// Newest-first from Discord. The summary reads in time order.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}
