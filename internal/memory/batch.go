package memory

import (
	"context"
	"net/url"
	"strings"
	"time"
)

// Ran reports a finished nightly unit. Missing rows are not an error.
func (s *Store) Ran(ctx context.Context, kind, channelID, memberID string, day time.Time) (bool, error) {
	if s == nil || s.BaseURL == "" {
		return false, nil
	}
	var rows []struct {
		ID int64 `json:"id"`
	}
	q := url.Values{
		"select":     {"id"},
		"kind":       {"eq." + kind},
		"channel_id": {"eq." + channelID},
		"member_id":  {"eq." + memberID},
		"on_date":    {"eq." + day.Format("2006-01-02")},
		"limit":      {"1"},
	}
	if err := s.get(ctx, "companion_batch_runs", q, &rows); err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// MarkRan records a finished unit. A repeat insert is ignored.
func (s *Store) MarkRan(ctx context.Context, kind, channelID, memberID string, day time.Time) error {
	if s == nil || s.BaseURL == "" {
		return nil
	}
	return s.post(ctx, "companion_batch_runs?on_conflict=kind,channel_id,member_id,on_date", map[string]any{
		"kind":       kind,
		"channel_id": channelID,
		"member_id":  memberID,
		"on_date":    day.Format("2006-01-02"),
	}, "resolution=ignore-duplicates,return=minimal")
}

// PutSummary upserts one channel's daily summary.
func (s *Store) PutSummary(ctx context.Context, channelID string, day time.Time, body string) error {
	if s == nil || s.BaseURL == "" || channelID == "" {
		return nil
	}
	if err := s.post(ctx, "companion_daily_summaries?on_conflict=channel_id,on_date", map[string]any{
		"channel_id": channelID,
		"on_date":    day.Format("2006-01-02"),
		"body":       strings.TrimSpace(body),
	}, "resolution=merge-duplicates,return=minimal"); err != nil {
		return err
	}
	s.forget()
	return nil
}

// Notes lists one member's note bodies, oldest first.
func (s *Store) Notes(ctx context.Context, memberID string) ([]string, error) {
	if s == nil || s.BaseURL == "" || memberID == "" {
		return nil, nil
	}
	var notes []note
	if err := s.get(ctx, "companion_memory_entries", url.Values{
		"select":    {"body"},
		"scope":     {"eq.member"},
		"member_id": {"eq." + memberID},
		"order":     {"updated_at.asc"},
	}, &notes); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(notes))
	for _, n := range notes {
		if strings.TrimSpace(n.Body) != "" {
			out = append(out, strings.TrimSpace(n.Body))
		}
	}
	return out, nil
}

// ReplaceNotes replaces one member's notes with bodies, in order.
func (s *Store) ReplaceNotes(ctx context.Context, memberID, displayName string, bodies []string) error {
	if s == nil || s.BaseURL == "" || memberID == "" {
		return nil
	}
	if err := s.UpsertMember(ctx, memberID, displayName); err != nil {
		return err
	}
	q := url.Values{
		"scope":     {"eq.member"},
		"member_id": {"eq." + memberID},
	}
	if err := s.do(ctx, "DELETE", "companion_memory_entries", q, nil, "return=minimal", nil); err != nil {
		return err
	}
	if len(bodies) == 0 {
		s.forget()
		return nil
	}
	rows := make([]map[string]any, 0, len(bodies))
	for _, body := range bodies {
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}
		rows = append(rows, s.noteFields(ctx, memberID, body, "auto"))
	}
	if len(rows) == 0 {
		s.forget()
		return nil
	}
	if err := s.post(ctx, "companion_memory_entries", rows, "return=minimal"); err != nil {
		return err
	}
	s.forget()
	return nil
}

func (s *Store) forget() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cache = nil
	s.mu.Unlock()
}
