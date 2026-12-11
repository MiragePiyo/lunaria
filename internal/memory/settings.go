package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// LoadSettings は companion_settings を読む。
func (s *Store) LoadSettings(ctx context.Context) (map[string]json.RawMessage, error) {
	if s == nil || s.BaseURL == "" {
		return nil, nil
	}
	var rows []struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if err := s.get(ctx, "companion_settings", url.Values{"select": {"key,value"}}, &rows); err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for _, row := range rows {
		out[row.Key] = row.Value
	}
	return out, nil
}

// PutSetting は key を上書きする。
func (s *Store) PutSetting(ctx context.Context, key string, value any) error {
	if s == nil || s.BaseURL == "" || key == "" {
		return fmt.Errorf("memory is not configured")
	}
	return s.post(ctx, "companion_settings?on_conflict=key", map[string]any{
		"key":        key,
		"value":      value,
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	}, "resolution=merge-duplicates,return=minimal")
}

// LoadStatusText は companion_settings の status.text。行が無いときは ok=false。
func (s *Store) LoadStatusText(ctx context.Context) (string, bool, error) {
	rows, err := s.LoadSettings(ctx)
	if err != nil || rows == nil {
		return "", false, err
	}
	raw, ok := rows["status"]
	if !ok {
		return "", false, nil
	}
	var v struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", false, err
	}
	return strings.TrimSpace(v.Text), true, nil
}

func placeKey(discordID string) string { return "place:" + discordID }

// LoadPlace は companion_settings の登録地。
func (s *Store) LoadPlace(ctx context.Context, discordID string) (string, bool, error) {
	if s == nil || s.BaseURL == "" || discordID == "" {
		return "", false, nil
	}
	var rows []struct {
		Value json.RawMessage `json:"value"`
	}
	if err := s.get(ctx, "companion_settings", url.Values{
		"select": {"value"},
		"key":    {"eq." + placeKey(discordID)},
		"limit":  {"1"},
	}, &rows); err != nil {
		return "", false, err
	}
	if len(rows) == 0 {
		return "", false, nil
	}
	var v struct {
		Place string `json:"place"`
	}
	if err := json.Unmarshal(rows[0].Value, &v); err != nil {
		return "", false, err
	}
	place := strings.TrimSpace(v.Place)
	if place == "" {
		return "", false, nil
	}
	return place, true, nil
}

// SavePlace は登録地を上書きする。
func (s *Store) SavePlace(ctx context.Context, discordID, place string) error {
	return s.PutSetting(ctx, placeKey(discordID), map[string]string{"place": place})
}
