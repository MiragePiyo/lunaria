package schedule

import (
	"strings"
	"testing"
	"time"
)

func TestNextMorningAndHourlyGap(t *testing.T) {
	loc := tokyo
	after := time.Date(2026, 11, 29, 8, 0, 0, 0, loc)
	next, err := Next("0 7 * * *", after, loc)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 30, 7, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("got %s", next)
	}
	early := time.Date(2026, 11, 29, 6, 30, 0, 0, loc)
	next, err = Next("0 7 * * *", early, loc)
	if err != nil {
		t.Fatal(err)
	}
	if !next.Equal(time.Date(2026, 11, 29, 7, 0, 0, 0, loc)) {
		t.Fatalf("same morning: %s", next)
	}
	if !Hourly("0 7 * * *") || !Hourly("0 * * * *") {
		t.Fatal("hourly accepted")
	}
	if Hourly("*/30 * * * *") || Hourly("0,30 * * * *") || Hourly("* * * * *") {
		t.Fatal("sub-hour cron accepted")
	}
}

func TestGuardsRejectPingsAndShortCron(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, tokyo)
	if _, err := Prepare(Draft{
		ChannelID: "c",
		Prompt:    "@everyone 集合",
		RunAt:     now.Add(time.Hour),
	}, now); err != ErrInvalid {
		t.Fatalf("everyone: %v", err)
	}
	if _, err := Prepare(Draft{
		ChannelID: "c",
		Prompt:    "呼ぶ",
		MentionID: "role",
		RunAt:     now.Add(time.Hour),
	}, now); err != ErrInvalid {
		t.Fatalf("mention: %v", err)
	}
	if _, err := Prepare(Draft{
		ChannelID: "c",
		Prompt:    "雨を見る",
		Cron:      "*/30 * * * *",
		Source:    "system",
	}, now); err != ErrInvalid {
		t.Fatalf("cron: %v", err)
	}
	row, err := Prepare(Draft{
		ChannelID: "c",
		MemberID:  OwnerID,
		Prompt:    "呼ぶ",
		MentionID: OwnerID,
		RunAt:     now.Add(3 * time.Hour),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if row.NextRunAt.Hour() != 15 {
		t.Fatalf("next %s", row.NextRunAt)
	}
	if Cap("1") != MemberCap || Cap(OwnerID) != OwnerCap {
		t.Fatal("cap")
	}
	got := Compose("来て @everyone <@&9>", OwnerID)
	if strings.Contains(got, "everyone") || strings.Contains(got, "<@&") || !strings.Contains(got, "<@"+OwnerID+">") {
		t.Fatal(got)
	}
}
