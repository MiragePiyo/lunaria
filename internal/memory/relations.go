package memory

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/MiragePiyo/lunaria/internal/relationship"
)

// ListRelationEvents returns recent score changes for one member, newest first.
func (s *Store) ListRelationEvents(ctx context.Context, discordID string, limit int) ([]relationship.Event, error) {
	if s == nil || s.BaseURL == "" || discordID == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 8
	}
	var rows []struct {
		Reason       string `json:"reason"`
		Affinity     int    `json:"affinity_delta"`
		Trust        int    `json:"trust_delta"`
		Exasperation int    `json:"exasperation_delta"`
		Aversion     int    `json:"aversion_delta"`
	}
	q := url.Values{
		"select":     {"reason,affinity_delta,trust_delta,exasperation_delta,aversion_delta"},
		"discord_id": {"eq." + discordID},
		"order":      {"created_at.desc"},
		"limit":      {fmt.Sprintf("%d", limit)},
	}
	if err := s.get(ctx, "companion_relationship_events", q, &rows); err != nil {
		return nil, err
	}
	out := make([]relationship.Event, 0, len(rows))
	for _, row := range rows {
		out = append(out, relationship.Event{
			Reason: strings.TrimSpace(row.Reason), Affinity: row.Affinity, Trust: row.Trust,
			Exasperation: row.Exasperation, Aversion: row.Aversion,
		})
	}
	return out, nil
}

// SaveImpression writes only the impression text. Scores, nickname, and
// address stay as they are. An empty impression is refused so a blank model
// reply cannot wipe a stored sentence.
func (s *Store) SaveImpression(ctx context.Context, discordID, displayName, impression string) error {
	if s == nil || s.BaseURL == "" || discordID == "" {
		return nil
	}
	impression = relationship.ClampScores(relationship.Scores{Impression: impression}).Impression
	if impression == "" {
		return fmt.Errorf("empty impression")
	}
	loaded, err := s.LoadRelations(ctx, []string{discordID})
	if err != nil {
		return err
	}
	if _, ok := loaded[discordID]; ok {
		q := url.Values{"discord_id": {"eq." + discordID}}
		return s.patch(ctx, "companion_relationships", q, map[string]any{
			"impression": impression,
			"updated_at": time.Now().UTC().Format(time.RFC3339),
		})
	}
	if err := s.UpsertMember(ctx, discordID, displayName); err != nil {
		return err
	}
	row := relationRow(discordID, relationship.Scores{Impression: impression})
	return s.post(ctx, "companion_relationships?on_conflict=discord_id", row, "resolution=merge-duplicates,return=minimal")
}

// ListKnownRelations returns stored relationship rows with account names.
// Newest updates come first. Missing member rows keep the Discord ID as the name.
func (s *Store) ListKnownRelations(ctx context.Context) ([]relationship.Known, error) {
	if s == nil || s.BaseURL == "" {
		return nil, nil
	}
	var rows []struct {
		DiscordID    string `json:"discord_id"`
		Affinity     int    `json:"affinity"`
		Trust        int    `json:"trust"`
		Exasperation int    `json:"exasperation"`
		Aversion     int    `json:"aversion"`
		Impression   string `json:"impression"`
		Nickname     string `json:"nickname"`
		Address      string `json:"address"`
	}
	q := url.Values{
		"select": {"discord_id,affinity,trust,exasperation,aversion,impression,nickname,address"},
		"order":  {"updated_at.desc"},
		"limit":  {"40"},
	}
	if err := s.get(ctx, "companion_relationships", q, &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.DiscordID != "" {
			ids = append(ids, row.DiscordID)
		}
	}
	names := map[string]string{}
	if len(ids) > 0 {
		var members []member
		if err := s.get(ctx, "companion_members", url.Values{
			"select":     {"discord_id,display_name"},
			"discord_id": {"in.(" + strings.Join(ids, ",") + ")"},
		}, &members); err != nil {
			return nil, err
		}
		for _, m := range members {
			names[m.DiscordID] = strings.TrimSpace(m.DisplayName)
		}
	}
	out := make([]relationship.Known, 0, len(rows))
	for _, row := range rows {
		if row.DiscordID == "" {
			continue
		}
		name := names[row.DiscordID]
		if name == "" {
			name = row.DiscordID
		}
		out = append(out, relationship.Known{
			ID:   row.DiscordID,
			Name: name,
			Scores: relationship.Scores{
				Affinity: row.Affinity, Trust: row.Trust, Exasperation: row.Exasperation, Aversion: row.Aversion,
				Impression: row.Impression, Nickname: row.Nickname, Address: row.Address,
			},
		})
	}
	return out, nil
}

func (s *Store) patch(ctx context.Context, table string, q url.Values, body any) error {
	return s.do(ctx, http.MethodPatch, table, q, body, "return=minimal", nil)
}
