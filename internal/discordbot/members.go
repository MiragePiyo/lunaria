package discordbot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/bwmarrin/discordgo"
)

// FindMember は ID、メンション、ユーザー名、表示名、ニックネームをメンバーに合わせる。
func (b *Bot) FindMember(ctx context.Context, guildID, query string) (string, string, bool) {
	query = strings.TrimSpace(query)
	query = strings.TrimPrefix(query, "@")
	if b == nil || b.Session == nil || !digits(guildID) || query == "" {
		return "", "", false
	}
	if snowflakeID(query) {
		m, err := b.Session.GuildMember(guildID, query, discordgo.WithContext(ctx))
		if err != nil || m == nil || m.User == nil {
			warnDiscord("member search", err)
			return query, "", true
		}
		return m.User.ID, memberLabel(m), true
	}
	q := url.Values{}
	q.Set("query", query)
	q.Set("limit", "10")
	endpoint := discordgo.EndpointGuildMembersSearch(guildID)
	body, err := b.Session.RequestWithBucketID(http.MethodGet, endpoint+"?"+q.Encode(), nil, endpoint, discordgo.WithContext(ctx))
	if err != nil {
		warnDiscord("member search", err)
		return "", "", false
	}
	var members []discordgo.Member
	if json.Unmarshal(body, &members) != nil {
		return "", "", false
	}
	return chooseMember(members, query)
}

func memberLabel(m *discordgo.Member) string {
	if m == nil {
		return ""
	}
	if strings.TrimSpace(m.Nick) != "" {
		return m.Nick
	}
	if m.User == nil {
		return ""
	}
	if strings.TrimSpace(m.User.GlobalName) != "" {
		return m.User.GlobalName
	}
	return m.User.Username
}

func chooseMember(members []discordgo.Member, query string) (string, string, bool) {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return "", "", false
	}
	var exact []discordgo.Member
	for _, m := range members {
		if m.User == nil || m.User.ID == "" {
			continue
		}
		if strings.EqualFold(m.Nick, query) || strings.EqualFold(m.User.Username, query) || strings.EqualFold(m.User.GlobalName, query) {
			exact = append(exact, m)
		}
	}
	if len(exact) == 1 {
		return exact[0].User.ID, memberLabel(&exact[0]), true
	}
	if len(exact) > 1 {
		return "", "", false
	}
	if len(members) == 1 && members[0].User != nil && members[0].User.ID != "" {
		return members[0].User.ID, memberLabel(&members[0]), true
	}
	return "", "", false
}
