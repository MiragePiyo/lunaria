package memory

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/MiragePiyo/lunaria/internal/schedule"
)

type scheduleRow struct {
	ID        int64           `json:"id"`
	ChannelID string          `json:"channel_id"`
	GuildID   string          `json:"guild_id"`
	MemberID  string          `json:"member_id"`
	Prompt    string          `json:"prompt"`
	MentionID string          `json:"mention_id"`
	Cron      string          `json:"cron"`
	Timezone  string          `json:"timezone"`
	RunAt     *time.Time      `json:"run_at"`
	NextRunAt pgTime          `json:"next_run_at"`
	Enabled   bool            `json:"enabled"`
	Source    string          `json:"source"`
	CheckKind string          `json:"check_kind"`
	CheckArgs json.RawMessage `json:"check_args"`
	Spec      json.RawMessage `json:"spec"`
}

func (row scheduleRow) toRow() schedule.Row {
	out := schedule.Row{
		ID:        row.ID,
		ChannelID: row.ChannelID,
		GuildID:   row.GuildID,
		MemberID:  row.MemberID,
		Prompt:    row.Prompt,
		MentionID: row.MentionID,
		Cron:      row.Cron,
		Timezone:  row.Timezone,
		NextRunAt: row.NextRunAt.T,
		NextRaw:   row.NextRunAt.Raw,
		Enabled:   row.Enabled,
		Source:    row.Source,
		CheckKind: row.CheckKind,
		CheckArgs: row.CheckArgs,
		Spec:      row.Spec,
	}
	if row.RunAt != nil {
		out.RunAt = *row.RunAt
	}
	return out
}

// AddSchedule はガードを通した予約を一行足す。
func (s *Store) AddSchedule(ctx context.Context, d schedule.Draft) (schedule.Row, error) {
	row, err := schedule.Prepare(d, time.Now())
	if err != nil {
		return schedule.Row{}, err
	}
	if row.Source != "system" {
		n, err := s.CountSchedules(ctx, row.MemberID)
		if err != nil {
			return schedule.Row{}, err
		}
		if n >= schedule.Cap(row.MemberID) {
			return schedule.Row{}, schedule.ErrCap
		}
	}
	body := scheduleBody(row)
	var out []scheduleRow
	if err := s.do(ctx, http.MethodPost, "companion_schedules", nil, body, "return=representation", &out); err != nil {
		return schedule.Row{}, err
	}
	if len(out) == 0 {
		return row, nil
	}
	return out[0].toRow(), nil
}

// CountSchedules は有効な予約の数。
func (s *Store) CountSchedules(ctx context.Context, memberID string) (int, error) {
	q := url.Values{
		"select":    {"id"},
		"member_id": {"eq." + memberID},
		"enabled":   {"eq.true"},
		"limit":     {"50"},
	}
	var rows []struct {
		ID int64 `json:"id"`
	}
	if err := s.get(ctx, "companion_schedules", q, &rows); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// ListSchedules はチャンネルの有効な予約を発火順に返す。他の人の行も、以前のシステム行も含む。
func (s *Store) ListSchedules(ctx context.Context, channelID, memberID string) ([]schedule.Row, error) {
	if strings.TrimSpace(channelID) == "" && strings.TrimSpace(memberID) == "" {
		return nil, nil
	}
	q := url.Values{
		"select":  {"id,channel_id,member_id,prompt,mention_id,cron,timezone,run_at,next_run_at,enabled,source,check_kind,check_args,spec"},
		"enabled": {"eq.true"},
		"order":   {"next_run_at.asc"},
		"limit":   {"20"},
	}
	if strings.TrimSpace(channelID) != "" {
		q.Set("channel_id", "eq."+channelID)
	} else {
		q.Set("member_id", "eq."+memberID)
	}
	var rows []scheduleRow
	if err := s.get(ctx, "companion_schedules", q, &rows); err != nil {
		return nil, err
	}
	out := make([]schedule.Row, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toRow())
	}
	return out, nil
}

// GetSchedule は id の一行。
func (s *Store) GetSchedule(ctx context.Context, id int64) (schedule.Row, error) {
	if id <= 0 {
		return schedule.Row{}, schedule.ErrMissing
	}
	q := url.Values{
		"select": {"id,channel_id,guild_id,member_id,prompt,mention_id,cron,timezone,run_at,next_run_at,enabled,source,check_kind,check_args,spec"},
		"id":     {"eq." + strconv.FormatInt(id, 10)},
		"limit":  {"1"},
	}
	var rows []scheduleRow
	if err := s.get(ctx, "companion_schedules", q, &rows); err != nil {
		return schedule.Row{}, err
	}
	if len(rows) == 0 {
		return schedule.Row{}, schedule.ErrMissing
	}
	return rows[0].toRow(), nil
}

// CancelSchedule は作った人かオーナーだけが止める。
func (s *Store) CancelSchedule(ctx context.Context, actor string, id int64) (bool, error) {
	if id <= 0 || strings.TrimSpace(actor) == "" {
		return false, nil
	}
	row, err := s.GetSchedule(ctx, id)
	if err != nil {
		if errors.Is(err, schedule.ErrMissing) {
			return false, nil
		}
		return false, err
	}
	if !row.Enabled {
		return false, nil
	}
	if !schedule.CanManage(row.MemberID, actor) {
		return false, schedule.ErrDenied
	}
	q := url.Values{"id": {"eq." + strconv.FormatInt(id, 10)}}
	var out []scheduleRow
	err = s.do(ctx, http.MethodPatch, "companion_schedules", q, map[string]any{"enabled": false}, "return=representation", &out)
	if err != nil {
		return false, err
	}
	return len(out) > 0, nil
}

// UpdateSchedule は作った人かオーナーが用件、時刻、天気の条件を書き換える。
func (s *Store) UpdateSchedule(ctx context.Context, actor string, id int64, d schedule.Draft) (schedule.Row, error) {
	if id <= 0 {
		return schedule.Row{}, schedule.ErrMissing
	}
	row, err := s.GetSchedule(ctx, id)
	if err != nil {
		return schedule.Row{}, err
	}
	if !schedule.CanManage(row.MemberID, actor) {
		return schedule.Row{}, schedule.ErrDenied
	}
	d.ChannelID = row.ChannelID
	d.GuildID = row.GuildID
	d.MemberID = row.MemberID
	if strings.TrimSpace(d.MemberID) == "" {
		d.MemberID = actor
	}
	d.Source = "human"
	if strings.TrimSpace(d.Prompt) == "" {
		d.Prompt = row.Prompt
	}
	if strings.TrimSpace(d.MentionID) == "" {
		d.MentionID = row.MentionID
	}
	if strings.TrimSpace(d.Cron) == "" && d.RunAt.IsZero() {
		d.Cron = row.Cron
		d.RunAt = row.RunAt
	}
	if strings.TrimSpace(d.CheckKind) == "" && len(d.CheckArgs) == 0 {
		d.CheckKind = row.CheckKind
		d.CheckArgs = row.CheckArgs
	}
	if len(d.Spec) == 0 {
		d.Spec = row.Spec
	}
	if strings.TrimSpace(d.Timezone) == "" {
		d.Timezone = row.Timezone
	}
	next, err := schedule.Prepare(d, time.Now())
	if err != nil {
		return schedule.Row{}, err
	}
	next.ID = id
	body := scheduleBody(next)
	if next.RunAt.IsZero() {
		body["run_at"] = nil
	}
	q := url.Values{"id": {"eq." + strconv.FormatInt(id, 10)}}
	if err := s.do(ctx, http.MethodPatch, "companion_schedules", q, body, "return=minimal", nil); err != nil {
		return schedule.Row{}, err
	}
	return next, nil
}

// DueSchedules は期限の行。
func (s *Store) DueSchedules(ctx context.Context, now time.Time) ([]schedule.Row, error) {
	q := url.Values{
		"select":      {"id,channel_id,guild_id,member_id,prompt,mention_id,cron,timezone,run_at,next_run_at,enabled,source,check_kind,check_args,spec"},
		"enabled":     {"eq.true"},
		"next_run_at": {"lte." + now.UTC().Format(time.RFC3339)},
		"order":       {"next_run_at.asc"},
		"limit":       {"20"},
	}
	var rows []scheduleRow
	if err := s.get(ctx, "companion_schedules", q, &rows); err != nil {
		return nil, err
	}
	out := make([]schedule.Row, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toRow())
	}
	return out, nil
}

// ClaimSchedule は next_run_at がまだ同じ行だけ貸す。空なら他が取った。
func (s *Store) ClaimSchedule(ctx context.Context, row schedule.Row, lease time.Time) (bool, error) {
	expect := row.NextRaw
	if expect == "" {
		expect = row.NextRunAt.UTC().Format(time.RFC3339)
	}
	q := url.Values{
		"id":          {"eq." + strconv.FormatInt(row.ID, 10)},
		"next_run_at": {"eq." + expect},
		"enabled":     {"eq.true"},
	}
	body := map[string]any{"next_run_at": lease.UTC().Format(time.RFC3339)}
	var out []scheduleRow
	if err := s.do(ctx, http.MethodPatch, "companion_schedules", q, body, "return=representation", &out); err != nil {
		return false, err
	}
	return len(out) > 0, nil
}

// FinishSchedule は次の発火か、一回きりの無効化を書く。
func (s *Store) FinishSchedule(ctx context.Context, id int64, next time.Time, enabled bool) error {
	q := url.Values{"id": {"eq." + strconv.FormatInt(id, 10)}}
	body := map[string]any{
		"next_run_at": next.UTC().Format(time.RFC3339),
		"last_run_at": time.Now().UTC().Format(time.RFC3339),
		"enabled":     enabled,
	}
	return s.do(ctx, http.MethodPatch, "companion_schedules", q, body, "return=minimal", nil)
}

// MemberIDByName はユーザー名から discord id を引く。
func (s *Store) MemberIDByName(ctx context.Context, name string) (string, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false, nil
	}
	q := url.Values{
		"select":       {"discord_id"},
		"display_name": {"eq." + name},
		"limit":        {"1"},
	}
	var rows []member
	if err := s.get(ctx, "companion_members", q, &rows); err != nil {
		return "", false, err
	}
	if len(rows) == 0 || rows[0].DiscordID == "" {
		return "", false, nil
	}
	return rows[0].DiscordID, true, nil
}

// EnsureMorningRain は朝の雨知らせが一度も無いときだけ置く。
// 既にある行（止めた行を含む）はチャンネルも本文も書き換えない。
func (s *Store) EnsureMorningRain(ctx context.Context, channelID string) error {
	d, ok := schedule.MorningDraft(channelID)
	if !ok {
		return nil
	}
	q := url.Values{
		"select": {"id"},
		"or":     {"(and(source.eq.system,check_kind.eq.weather),prompt.eq." + schedule.MorningPrompt() + ")"},
		"limit":  {"1"},
	}
	var existing []struct {
		ID int64 `json:"id"`
	}
	if err := s.get(ctx, "companion_schedules", q, &existing); err != nil {
		return err
	}
	if len(existing) > 0 {
		return nil
	}
	row, err := schedule.Prepare(d, time.Now())
	if err != nil {
		return err
	}
	err = s.do(ctx, http.MethodPost, "companion_schedules", nil, scheduleBody(row), "return=minimal", nil)
	if err != nil && strings.Contains(err.Error(), "409") {
		return nil
	}
	return err
}

func scheduleBody(row schedule.Row) map[string]any {
	body := map[string]any{
		"channel_id":  row.ChannelID,
		"guild_id":    row.GuildID,
		"member_id":   row.MemberID,
		"prompt":      row.Prompt,
		"mention_id":  row.MentionID,
		"cron":        row.Cron,
		"timezone":    row.Timezone,
		"next_run_at": row.NextRunAt.UTC().Format(time.RFC3339),
		"enabled":     row.Enabled,
		"source":      row.Source,
		"check_kind":  row.CheckKind,
		"check_args":  json.RawMessage(jsonRaw(row.CheckArgs)),
		"spec":        json.RawMessage(jsonRaw(row.Spec)),
	}
	if !row.RunAt.IsZero() {
		body["run_at"] = row.RunAt.UTC().Format(time.RFC3339)
	}
	return body
}

// ScheduleRunner はスケジューラが使う窓口。声かけの Due とは別。
type ScheduleRunner struct{ *Store }

func (b ScheduleRunner) Due(ctx context.Context, now time.Time) ([]schedule.Row, error) {
	if b.Store == nil {
		return nil, nil
	}
	return b.Store.DueSchedules(ctx, now)
}

func (b ScheduleRunner) Claim(ctx context.Context, row schedule.Row, lease time.Time) (bool, error) {
	return b.Store.ClaimSchedule(ctx, row, lease)
}

func (b ScheduleRunner) Finish(ctx context.Context, id int64, next time.Time, enabled bool) error {
	return b.Store.FinishSchedule(ctx, id, next, enabled)
}

type pgTime struct {
	T   time.Time
	Raw string
}

func (p *pgTime) UnmarshalJSON(b []byte) error {
	if string(b) == "null" || len(b) == 0 {
		return nil
	}
	p.Raw = strings.Trim(string(b), `"`)
	t, err := time.Parse(time.RFC3339Nano, p.Raw)
	if err != nil {
		return err
	}
	p.T = t
	return nil
}

func jsonRaw(b []byte) []byte {
	if len(b) == 0 {
		return []byte(`{}`)
	}
	return b
}
