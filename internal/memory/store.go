// Package memory reads and writes the companion_* tables through PostgREST.
// It never touches the other bots' tables in the same Supabase project.
package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/relationship"
)

// Store is a service-role PostgREST client.
type Store struct {
	BaseURL string
	Key     string
	HTTP    *http.Client
	// ExampleMinSim is the cosine cutoff for liked replies. Zero uses 0.8.
	ExampleMinSim float64

	mu           sync.Mutex
	cache        map[string]cacheEntry
	exampleCache map[string]string
}

type cacheEntry struct {
	at          time.Time
	lore, daily string
}

type member struct {
	DiscordID   string `json:"discord_id"`
	DisplayName string `json:"display_name"`
}

type note struct {
	MemberID string `json:"member_id"`
	Body     string `json:"body"`
}

type summary struct {
	Body   string `json:"body"`
	OnDate string `json:"on_date"`
}

// PromptContext loads shared lore, the daily summary, and profiles for focus.
// Focus is the speaker, mentions, and people in the recent log. The owner is
// always included, as a short summary when they are not already in focus.
// A partial result is still returned when a later request fails.
func (s *Store) PromptContext(ctx context.Context, channelID string, now time.Time, focus []string) (lore, profiles, daily string, err error) {
	if s == nil || s.BaseURL == "" {
		return "", "", "", nil
	}
	lore, daily, err = s.loreAndDaily(ctx, channelID, now)
	if err != nil && lore == "" && daily == "" {
		return "", "", "", err
	}
	profiles, perr := s.standingProfiles(ctx, focus)
	if perr != nil {
		if err == nil {
			err = perr
		}
		return lore, "", daily, err
	}
	return lore, profiles, daily, err
}

func (s *Store) loreAndDaily(ctx context.Context, channelID string, now time.Time) (lore, daily string, err error) {
	day := now.Format("2006-01-02")
	key := channelID + "|" + day
	s.mu.Lock()
	if s.cache != nil {
		if hit, ok := s.cache[key]; ok && time.Since(hit.at) < 10*time.Minute {
			s.mu.Unlock()
			return hit.lore, hit.daily, nil
		}
	}
	s.mu.Unlock()

	var shared []note
	if err = s.get(ctx, "companion_memory_entries", url.Values{
		"select": {"body"},
		"scope":  {"eq.shared"},
		"order":  {"updated_at.asc"},
	}, &shared); err != nil {
		return "", "", err
	}
	lore = joinBodies(shared, 2200)

	since := now.Add(-24 * time.Hour).Format("2006-01-02")
	var sums []summary
	if err = s.get(ctx, "companion_daily_summaries", url.Values{
		"select":     {"on_date,body"},
		"channel_id": {"eq." + channelID},
		"on_date":    {"gte." + since},
		"order":      {"on_date.desc"},
		"limit":      {"1"},
	}, &sums); err != nil {
		return lore, "", err
	}
	if len(sums) > 0 {
		daily = truncate(sums[0].Body, 800)
	}
	s.mu.Lock()
	if s.cache == nil {
		s.cache = map[string]cacheEntry{}
	}
	s.cache[key] = cacheEntry{at: time.Now(), lore: lore, daily: daily}
	s.mu.Unlock()
	return lore, daily, nil
}

// Search calls the PGroonga RPC. The SQL function is created by the migration.
func (s *Store) Search(ctx context.Context, query string, limit int) (string, error) {
	if s == nil || s.BaseURL == "" {
		return "", fmt.Errorf("memory is not configured")
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return "", fmt.Errorf("empty query")
	}
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	var hits []struct {
		Kind      string `json:"kind"`
		Scope     string `json:"scope"`
		MemberID  string `json:"member_id"`
		ChannelID string `json:"channel_id"`
		Body      string `json:"body"`
	}
	if err := s.rpc(ctx, "companion_search_memory", map[string]any{"q": query, "lim": limit}, &hits); err != nil {
		return "", err
	}
	if len(hits) == 0 {
		return "該当なし", nil
	}
	var b strings.Builder
	for i, hit := range hits {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "- [%s %s %s] %s", hit.Kind, hit.Scope, hit.ChannelID, truncate(hit.Body, 300))
	}
	return b.String(), nil
}

// MemberNote reads one member's notes by Discord ID or display name.
func (s *Store) MemberNote(ctx context.Context, memberID, name string) (string, error) {
	if s == nil || s.BaseURL == "" {
		return "", fmt.Errorf("memory is not configured")
	}
	memberID = strings.TrimSpace(memberID)
	name = strings.TrimSpace(name)
	if memberID == "" && name != "" {
		var members []member
		if err := s.get(ctx, "companion_members", url.Values{
			"select":       {"discord_id,display_name"},
			"display_name": {"eq." + name},
			"limit":        {"1"},
		}, &members); err != nil {
			return "", err
		}
		if len(members) == 0 {
			return "該当なし", nil
		}
		memberID = members[0].DiscordID
	}
	if memberID == "" {
		return "", fmt.Errorf("member_id or name is required")
	}
	var notes []note
	if err := s.get(ctx, "companion_memory_entries", url.Values{
		"select":    {"member_id,body"},
		"scope":     {"eq.member"},
		"member_id": {"eq." + memberID},
		"order":     {"updated_at.asc"},
	}, &notes); err != nil {
		return "", err
	}
	if len(notes) == 0 {
		return "該当なし", nil
	}
	return joinBodies(notes, 1200), nil
}

// LogUsage appends one companion_usage_logs row.
func (s *Store) LogUsage(ctx context.Context, kind, channelID, model string, usage llm.Usage, latency time.Duration) error {
	if s == nil || s.BaseURL == "" {
		return nil
	}
	cached := usage.CachedTokens
	if cached == 0 {
		cached = usage.CacheRead
	}
	row := map[string]any{
		"model":             model,
		"kind":              kind,
		"prompt_tokens":     usage.PromptTokens,
		"cached_tokens":     cached,
		"completion_tokens": usage.CompletionTokens,
		"latency_ms":        int(latency.Milliseconds()),
		"channel_id":        channelID,
	}
	if usage.Allowance != nil {
		row["allowance"] = *usage.Allowance
	}
	return s.post(ctx, "companion_usage_logs", row, "return=minimal")
}

// UpsertMember stores the Discord username in companion_members.display_name.
// The column name is unchanged. Missing tables are ignored by the caller.
func (s *Store) UpsertMember(ctx context.Context, discordID, displayName string) error {
	if s == nil || s.BaseURL == "" || discordID == "" {
		return nil
	}
	if strings.TrimSpace(displayName) == "" {
		displayName = discordID
	}
	return s.post(ctx, "companion_members?on_conflict=discord_id", map[string]any{
		"discord_id":   discordID,
		"display_name": displayName,
		"updated_at":   time.Now().UTC().Format(time.RFC3339),
	}, "resolution=merge-duplicates,return=minimal")
}

// LoadRelations returns stored scores. Missing rows are simply absent.
func (s *Store) LoadRelations(ctx context.Context, ids []string) (map[string]relationship.Scores, error) {
	out := map[string]relationship.Scores{}
	if s == nil || s.BaseURL == "" || len(ids) == 0 {
		return out, nil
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
		"select":     {"discord_id,affinity,trust,exasperation,aversion,impression,nickname,address"},
		"discord_id": {"in.(" + strings.Join(ids, ",") + ")"},
	}
	if err := s.get(ctx, "companion_relationships", q, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.DiscordID] = relationship.Scores{
			Affinity: row.Affinity, Trust: row.Trust, Exasperation: row.Exasperation, Aversion: row.Aversion,
			Impression: row.Impression, Nickname: row.Nickname, Address: row.Address,
		}
	}
	return out, nil
}

// RelationSpent sums absolute model-proposed movement since the given time.
func (s *Store) RelationSpent(ctx context.Context, discordID string, since time.Time) (relationship.Spent, error) {
	var spent relationship.Spent
	if s == nil || s.BaseURL == "" || discordID == "" {
		return spent, nil
	}
	var rows []struct {
		Affinity     int `json:"affinity_delta"`
		Trust        int `json:"trust_delta"`
		Exasperation int `json:"exasperation_delta"`
		Aversion     int `json:"aversion_delta"`
	}
	q := url.Values{
		"select":     {"affinity_delta,trust_delta,exasperation_delta,aversion_delta"},
		"discord_id": {"eq." + discordID},
		"source":     {"eq.model"},
		"created_at": {"gte." + since.UTC().Format(time.RFC3339)},
	}
	if err := s.get(ctx, "companion_relationship_events", q, &rows); err != nil {
		return spent, err
	}
	for _, row := range rows {
		spent.Affinity += absInt(row.Affinity)
		spent.Trust += absInt(row.Trust)
		spent.Exasperation += absInt(row.Exasperation)
		spent.Aversion += absInt(row.Aversion)
	}
	return spent, nil
}

// SaveRelation writes the new scores and one event. A zero delta is not logged.
func (s *Store) SaveRelation(ctx context.Context, discordID, displayName string, before, after relationship.Scores, applied relationship.Delta, source string) error {
	if s == nil || s.BaseURL == "" || discordID == "" || applied.Zero() {
		return nil
	}
	_ = before
	if err := s.UpsertMember(ctx, discordID, displayName); err != nil {
		return err
	}
	after = relationship.ClampScores(after)
	row := map[string]any{
		"discord_id":   discordID,
		"affinity":     after.Affinity,
		"trust":        after.Trust,
		"exasperation": after.Exasperation,
		"aversion":     after.Aversion,
		"impression":   after.Impression,
		"nickname":     after.Nickname,
		"address":      after.Address,
		"updated_at":   time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.post(ctx, "companion_relationships?on_conflict=discord_id", row, "resolution=merge-duplicates,return=minimal"); err != nil {
		return err
	}
	reason := strings.TrimSpace(applied.Reason)
	if reason == "" {
		reason = "理由の記載なし"
	}
	if source == "" {
		source = "model"
	}
	return s.post(ctx, "companion_relationship_events", map[string]any{
		"discord_id":         discordID,
		"affinity_delta":     applied.Affinity,
		"trust_delta":        applied.Trust,
		"exasperation_delta": applied.Exasperation,
		"aversion_delta":     applied.Aversion,
		"affinity":           after.Affinity,
		"trust":              after.Trust,
		"exasperation":       after.Exasperation,
		"aversion":           after.Aversion,
		"reason":             reason,
		"source":             source,
	}, "return=minimal")
}

// SetRelation replaces a member's scores from an admin command and logs the difference.
func (s *Store) SetRelation(ctx context.Context, discordID, displayName string, next relationship.Scores, reason string) error {
	if s == nil || s.BaseURL == "" {
		return fmt.Errorf("memory is not configured")
	}
	next = relationship.ClampScores(next)
	cur := relationship.Scores{}
	loaded, err := s.LoadRelations(ctx, []string{discordID})
	if err != nil {
		return err
	}
	if prev, ok := loaded[discordID]; ok {
		cur = prev
	}
	next.Impression = relationship.ClampScores(next).Impression
	delta := relationship.Delta{
		Affinity:     next.Affinity - cur.Affinity,
		Trust:        next.Trust - cur.Trust,
		Exasperation: next.Exasperation - cur.Exasperation,
		Aversion:     next.Aversion - cur.Aversion,
		Reason:       reason,
	}
	if delta.Zero() && next.Impression == cur.Impression && next.Nickname == cur.Nickname && next.Address == cur.Address {
		// Text-only edits still need a row. Log a zero-number event so the reason is kept.
		if err := s.UpsertMember(ctx, discordID, displayName); err != nil {
			return err
		}
		row := relationRow(discordID, next)
		if err := s.post(ctx, "companion_relationships?on_conflict=discord_id", row, "resolution=merge-duplicates,return=minimal"); err != nil {
			return err
		}
		if strings.TrimSpace(reason) == "" {
			reason = "管理者が文面を直した"
		}
		return s.post(ctx, "companion_relationship_events", map[string]any{
			"discord_id": discordID, "affinity_delta": 0, "trust_delta": 0, "exasperation_delta": 0, "aversion_delta": 0,
			"affinity": next.Affinity, "trust": next.Trust, "exasperation": next.Exasperation, "aversion": next.Aversion,
			"reason": reason, "source": "admin",
		}, "return=minimal")
	}
	if strings.TrimSpace(delta.Reason) == "" {
		delta.Reason = "管理者が直接設定した"
	}
	return s.saveUnchecked(ctx, discordID, displayName, next, delta, "admin")
}

func (s *Store) saveUnchecked(ctx context.Context, discordID, displayName string, after relationship.Scores, applied relationship.Delta, source string) error {
	if err := s.UpsertMember(ctx, discordID, displayName); err != nil {
		return err
	}
	if err := s.post(ctx, "companion_relationships?on_conflict=discord_id", relationRow(discordID, after), "resolution=merge-duplicates,return=minimal"); err != nil {
		return err
	}
	return s.post(ctx, "companion_relationship_events", map[string]any{
		"discord_id":     discordID,
		"affinity_delta": applied.Affinity, "trust_delta": applied.Trust,
		"exasperation_delta": applied.Exasperation, "aversion_delta": applied.Aversion,
		"affinity": after.Affinity, "trust": after.Trust, "exasperation": after.Exasperation, "aversion": after.Aversion,
		"reason": applied.Reason, "source": source,
	}, "return=minimal")
}

func relationRow(discordID string, s relationship.Scores) map[string]any {
	return map[string]any{
		"discord_id": discordID, "affinity": s.Affinity, "trust": s.Trust,
		"exasperation": s.Exasperation, "aversion": s.Aversion,
		"impression": s.Impression, "nickname": s.Nickname, "address": s.Address,
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	}
}

// ForgetMemberNotes deletes one member's personal notes. Relationships stay.
func (s *Store) ForgetMemberNotes(ctx context.Context, memberID string) error {
	if s == nil || s.BaseURL == "" || memberID == "" {
		return fmt.Errorf("memory is not configured")
	}
	q := url.Values{
		"scope":     {"eq.member"},
		"member_id": {"eq." + memberID},
	}
	return s.do(ctx, http.MethodDelete, "companion_memory_entries", q, nil, "return=minimal", nil)
}

// PruneUsage deletes usage rows older than the cutoff.
func (s *Store) PruneUsage(ctx context.Context, before time.Time) error {
	if s == nil || s.BaseURL == "" {
		return nil
	}
	q := url.Values{"created_at": {"lt." + before.UTC().Format(time.RFC3339)}}
	return s.do(ctx, http.MethodDelete, "companion_usage_logs", q, nil, "return=minimal", nil)
}

func formatProfiles(members []member, notes []note, perMember int) string {
	byID := map[string][]string{}
	for _, n := range notes {
		byID[n.MemberID] = append(byID[n.MemberID], strings.TrimSpace(n.Body))
	}
	sort.Slice(members, func(i, j int) bool { return members[i].DiscordID < members[j].DiscordID })
	var b strings.Builder
	for _, m := range members {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "%s（%s）", m.DisplayName, m.DiscordID)
		bodies := byID[m.DiscordID]
		text := truncate(strings.Join(bodies, "\n"), perMember)
		if text != "" {
			b.WriteByte('\n')
			b.WriteString(text)
		}
	}
	return b.String()
}

func joinBodies(notes []note, max int) string {
	parts := make([]string, 0, len(notes))
	for _, n := range notes {
		if strings.TrimSpace(n.Body) != "" {
			parts = append(parts, strings.TrimSpace(n.Body))
		}
	}
	return truncate(strings.Join(parts, "\n\n"), max)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}

func (s *Store) get(ctx context.Context, table string, q url.Values, dest any) error {
	return s.do(ctx, http.MethodGet, table, q, nil, "", dest)
}

func (s *Store) post(ctx context.Context, table string, body any, prefer string) error {
	return s.do(ctx, http.MethodPost, table, nil, body, prefer, nil)
}

func (s *Store) rpc(ctx context.Context, fn string, body any, dest any) error {
	return s.do(ctx, http.MethodPost, "rpc/"+fn, nil, body, "", dest)
}

func (s *Store) do(ctx context.Context, method, path string, q url.Values, body any, prefer string, dest any) error {
	u, err := url.Parse(s.BaseURL + "/rest/v1/" + path)
	if err != nil {
		return err
	}
	if q != nil {
		u.RawQuery = q.Encode()
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rdr)
	if err != nil {
		return err
	}
	req.Header.Set("apikey", s.Key)
	req.Header.Set("Authorization", "Bearer "+s.Key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if prefer != "" {
		req.Header.Set("Prefer", prefer)
	}
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("supabase %s %s: %d", method, path, resp.StatusCode)
	}
	if dest == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dest)
}
