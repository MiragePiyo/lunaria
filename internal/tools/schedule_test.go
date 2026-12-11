package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/internal/schedule"
)

type schedMem struct {
	added []schedule.Draft
	rows  []schedule.Row
}

func (m *schedMem) AddSchedule(_ context.Context, d schedule.Draft) (schedule.Row, error) {
	row, err := schedule.Prepare(d, time.Date(2026, 11, 29, 15, 0, 0, 0, time.FixedZone("JST", 9*3600)))
	if err != nil {
		return schedule.Row{}, err
	}
	row.ID = int64(len(m.added) + 1)
	m.added = append(m.added, d)
	return row, nil
}

func (m *schedMem) ListSchedules(context.Context, string, string) ([]schedule.Row, error) {
	return m.rows, nil
}

func (m *schedMem) GetSchedule(_ context.Context, id int64) (schedule.Row, error) {
	for _, row := range m.rows {
		if row.ID == id {
			return row, nil
		}
	}
	return schedule.Row{}, schedule.ErrMissing
}

func (m *schedMem) UpdateSchedule(_ context.Context, actor string, id int64, d schedule.Draft) (schedule.Row, error) {
	for i, row := range m.rows {
		if row.ID != id {
			continue
		}
		if !schedule.CanManage(row.MemberID, actor) {
			return schedule.Row{}, schedule.ErrDenied
		}
		next, err := schedule.Prepare(schedule.Draft{
			ChannelID: row.ChannelID,
			GuildID:   row.GuildID,
			MemberID:  row.MemberID,
			Prompt:    d.Prompt,
			MentionID: d.MentionID,
			Cron:      d.Cron,
			Timezone:  "Asia/Tokyo",
			RunAt:     d.RunAt,
			Source:    "human",
			CheckKind: d.CheckKind,
			CheckArgs: d.CheckArgs,
			Spec:      d.Spec,
		}, time.Date(2026, 11, 29, 15, 0, 0, 0, time.FixedZone("JST", 9*3600)))
		if err != nil {
			return schedule.Row{}, err
		}
		if next.Cron == "" && d.Cron == "" {
			next.Cron = row.Cron
		}
		next.ID = id
		m.rows[i] = next
		m.added = append(m.added, d)
		return next, nil
	}
	return schedule.Row{}, schedule.ErrMissing
}

func (m *schedMem) CancelSchedule(_ context.Context, actor string, id int64) (bool, error) {
	for _, row := range m.rows {
		if row.ID != id {
			continue
		}
		if !schedule.CanManage(row.MemberID, actor) {
			return false, schedule.ErrDenied
		}
		return true, nil
	}
	return false, nil
}

func (m *schedMem) MemberIDByName(context.Context, string) (string, bool, error) {
	return "", false, nil
}

func TestSchedulePhrases(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 11, 29, 15, 0, 0, 0, loc)
	mem := &schedMem{}
	r := &Registry{Sched: mem, Loc: loc, Now: func() time.Time { return now }}
	ctx := WithCaller(context.Background(), Caller{
		AuthorID:  "u1",
		ChannelID: "c1",
		Mentions:  map[string]string{"miragepiyo": schedule.OwnerID},
	})
	line, ok := r.Try(ctx, "schedule", json.RawMessage(`{"action":"add","text":"21時に@miragepiyoを呼び出すこと覚えておいて"}`))
	if !ok || !strings.Contains(line, "21時") || !strings.Contains(line, "これで覚える？") || len(mem.added) != 0 {
		t.Fatalf("%s %v %#v", line, ok, mem.added)
	}
	line, ok = r.Try(ctx, "schedule", json.RawMessage(`{"action":"confirm"}`))
	if !ok || !strings.Contains(line, "覚えたよ") {
		t.Fatalf("confirm %s", line)
	}
	if len(mem.added) != 1 || mem.added[0].MentionID != schedule.OwnerID {
		t.Fatalf("%#v", mem.added)
	}
	if mem.added[0].RunAt.Hour() != 21 {
		t.Fatal(mem.added[0].RunAt)
	}
	line, ok = r.Try(ctx, "schedule", json.RawMessage(`{"action":"add","text":"明日の朝8時にリマインドして"}`))
	if !ok || !strings.Contains(line, "これで覚える？") {
		t.Fatalf("%s %v", line, ok)
	}
	line, ok = r.Try(ctx, "schedule", json.RawMessage(`{"action":"confirm"}`))
	if !ok || !strings.Contains(line, "覚えたよ") {
		t.Fatalf("%s %v", line, ok)
	}
	if mem.added[1].RunAt.Day() != 30 || mem.added[1].RunAt.Hour() != 8 {
		t.Fatal(mem.added[1].RunAt)
	}
	tool, _, ok := RouteFast("21時に@miragepiyoを呼び出すこと覚えておいて", now, loc)
	if !ok || tool != "schedule" {
		t.Fatalf("route %s %v", tool, ok)
	}
	tool, _, ok = RouteFast("明日の朝8時にリマインドして", now, loc)
	if !ok || tool != "schedule" {
		t.Fatalf("morning %s %v", tool, ok)
	}
	tool, _, ok = RouteFast("30分後に声かけて", now, loc)
	if !ok || tool != "remind" {
		t.Fatalf("timer %s %v", tool, ok)
	}
	mem.rows = []schedule.Row{{ID: 4, MemberID: "u1", Prompt: "リマインド", NextRunAt: now.Add(time.Hour)}}
	line, ok = r.Try(ctx, "schedule", json.RawMessage(`{"action":"cancel","text":"予約消して 9"}`))
	if !ok || line != "その予約は見つからないよ" {
		t.Fatalf("other %s", line)
	}
	line, ok = r.Try(ctx, "schedule", json.RawMessage(`{"action":"cancel","text":"予約消して 4"}`))
	if !ok || line != "その予約は消したよ" {
		t.Fatalf("own %s", line)
	}
}

func TestDailyWeatherKeepsPrompt(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 11, 29, 15, 0, 0, 0, loc)
	mem := &schedMem{}
	r := &Registry{Sched: mem, Loc: loc, Now: func() time.Time { return now }}
	ctx := WithCaller(context.Background(), Caller{AuthorID: "u1", ChannelID: "c1"})
	text := "毎朝7時に沖ノ鳥島の天気を知らせて"
	line, ok := r.Try(ctx, "schedule", json.RawMessage(`{"action":"add","text":"`+text+`"}`))
	if !ok || !strings.Contains(line, "毎朝7時") || !strings.Contains(line, "沖ノ鳥島") || !strings.Contains(line, "これで覚える？") {
		t.Fatalf("%s %v", line, ok)
	}
	if len(mem.added) != 0 {
		t.Fatal("saved before confirm")
	}
	line, ok = r.Try(ctx, "schedule", json.RawMessage(`{"action":"confirm"}`))
	if !ok || !strings.Contains(line, "覚えたよ") {
		t.Fatalf("confirm %s", line)
	}
	if len(mem.added) != 1 || mem.added[0].Cron != "0 7 * * *" {
		t.Fatalf("%#v", mem.added)
	}
	spec := schedule.ParseSpec(mem.added[0].Spec)
	if spec.Request != text || spec.Kind != "weather" || spec.Condition != "always" || len(spec.Places) != 1 || spec.Places[0].Source != "open-meteo" {
		t.Fatalf("%+v", spec)
	}
	if strings.Contains(mem.added[0].Prompt, "知らせて") {
		t.Fatal(mem.added[0].Prompt)
	}
	tool, _, ok := RouteFast(text, now, loc)
	if !ok || tool != "schedule" {
		t.Fatalf("route %s %v", tool, ok)
	}
	raw := json.RawMessage(`{"action":"add","repeat":"weekly","time":"09:00","weekdays":["mon","wed"],"prompt":"週の途中で声をかける"}`)
	line, ok = r.Try(ctx, "schedule", raw)
	if !ok || !strings.Contains(line, "毎週月水9時") || !strings.Contains(line, "これで覚える？") {
		t.Fatalf("weekly %s", line)
	}
	line, ok = r.Try(ctx, "schedule", json.RawMessage(`{"action":"confirm"}`))
	if !ok || !strings.Contains(line, "覚えたよ") {
		t.Fatalf("weekly confirm %s", line)
	}
	if mem.added[1].Cron != "0 9 * * 1,3" || mem.added[1].Prompt != "週の途中で声をかける" {
		t.Fatalf("%#v", mem.added[1])
	}
}

func TestScheduleListShowsMorningAndPermissions(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, loc)
	args := []byte(`{"places":["香川","大阪","福岡","宮城","広島","東京","北海道"],"condition":"rain","min_pop":50}`)
	mem := &schedMem{rows: []schedule.Row{{
		ID: 1, ChannelID: "c1", MemberID: schedule.OwnerID, Prompt: "朝の雨知らせ",
		Cron: "0 7 * * *", NextRunAt: time.Date(2026, 12, 7, 7, 0, 0, 0, loc),
		CheckKind: "weather", CheckArgs: args, Enabled: true, Source: "human",
	}}}
	r := &Registry{Sched: mem, Loc: loc, Now: func() time.Time { return now }}
	other := WithCaller(context.Background(), Caller{AuthorID: "u2", ChannelID: "c1"})
	line, ok := r.Try(other, "schedule", json.RawMessage(`{"action":"list","text":"予約一覧"}`))
	if !ok || !strings.Contains(line, "毎朝7時") || !strings.Contains(line, "朝の雨知らせ") || !strings.Contains(line, "香川") || !strings.Contains(line, "雨のとき50%") || !strings.Contains(line, "オーナー") {
		t.Fatal(line)
	}
	line, ok = r.Try(other, "schedule", json.RawMessage(`{"action":"cancel","id":"1"}`))
	if !ok || line != "その予約は触れないよ" {
		t.Fatalf("cancel %s", line)
	}
	line, ok = r.Try(other, "schedule", json.RawMessage(`{"action":"edit","id":1,"places_add":["沖縄"]}`))
	if !ok || line != "その予約は触れないよ" {
		t.Fatalf("edit %s", line)
	}
	owner := WithCaller(context.Background(), Caller{AuthorID: schedule.OwnerID, ChannelID: "c1"})
	line, ok = r.Try(owner, "schedule", json.RawMessage(`{"action":"edit","id":1,"places_remove":["北海道"],"time":"08:00","repeat":"daily"}`))
	if !ok || !strings.Contains(line, "毎朝8時") {
		t.Fatalf("owner edit %s", line)
	}
	saved := string(mem.rows[0].Spec)
	if strings.Contains(saved, "北海道") || !strings.Contains(saved, "香川") {
		t.Fatal(saved)
	}
	if mem.rows[0].Cron != "0 8 * * *" {
		t.Fatal(mem.rows[0].Cron)
	}
	line, ok = r.Try(owner, "schedule", json.RawMessage(`{"action":"cancel","id":1}`))
	if !ok || line != "その予約は消したよ" {
		t.Fatalf("owner cancel %s", line)
	}
}
