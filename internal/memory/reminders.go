package memory

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/MiragePiyo/lunaria/internal/remind"
)

type reminderRow struct {
	ID        int64  `json:"id"`
	DiscordID string `json:"discord_id"`
	ChannelID string `json:"channel_id"`
	GuildID   string `json:"guild_id"`
	Body      string `json:"body"`
	FireAt    string `json:"fire_at"`
}

// Add は companion_reminders に1件足す。
func (s *Store) Add(ctx context.Context, discordID, channelID, guildID, body string, fireAt time.Time) error {
	if s == nil || s.BaseURL == "" {
		return fmt.Errorf("memory is not configured")
	}
	row := map[string]any{
		"discord_id": discordID,
		"channel_id": channelID,
		"guild_id":   guildID,
		"body":       body,
		"fire_at":    fireAt.UTC().Format(time.RFC3339),
	}
	return s.do(ctx, http.MethodPost, "companion_reminders", nil, row, "return=minimal", nil)
}

// Pending はまだ鳴っていない件数。
func (s *Store) Pending(ctx context.Context, discordID string) (int, error) {
	if s == nil || s.BaseURL == "" || discordID == "" {
		return 0, fmt.Errorf("memory is not configured")
	}
	var rows []reminderRow
	err := s.get(ctx, "companion_reminders", url.Values{
		"select":     {"id"},
		"discord_id": {"eq." + discordID},
		"fired_at":   {"is.null"},
		"limit":      {"100"},
	}, &rows)
	return len(rows), err
}

// Due は期限を過ぎた未処理。
func (s *Store) Due(ctx context.Context, now time.Time) ([]remind.Item, error) {
	if s == nil || s.BaseURL == "" {
		return nil, fmt.Errorf("memory is not configured")
	}
	var rows []reminderRow
	err := s.get(ctx, "companion_reminders", url.Values{
		"select":   {"id,discord_id,channel_id,body,fire_at"},
		"fired_at": {"is.null"},
		"fire_at":  {"lte." + now.UTC().Format(time.RFC3339)},
		"order":    {"fire_at.asc"},
		"limit":    {"20"},
	}, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]remind.Item, 0, len(rows))
	for _, row := range rows {
		out = append(out, remind.Item{ID: row.ID, DiscordID: row.DiscordID, ChannelID: row.ChannelID, Body: row.Body})
	}
	return out, nil
}

// MarkFired は鳴らし済みにする。
func (s *Store) MarkFired(ctx context.Context, id int64, now time.Time) error {
	if s == nil || s.BaseURL == "" || id == 0 {
		return fmt.Errorf("memory is not configured")
	}
	return s.do(ctx, http.MethodPatch, "companion_reminders", url.Values{
		"id": {"eq." + strconv.FormatInt(id, 10)},
	}, map[string]any{"fired_at": now.UTC().Format(time.RFC3339)}, "return=minimal", nil)
}
