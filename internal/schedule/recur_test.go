package schedule

import (
	"testing"
	"time"
)

func TestRepeatToCronAndNext(t *testing.T) {
	loc := tokyo
	cases := []struct {
		text string
		cron string
		desc string
	}{
		{"毎朝7時に知らせて", "0 7 * * *", "毎朝7時"},
		{"毎晩", "0 21 * * *", "毎晩21時"},
		{"毎週月曜9時", "0 9 * * 1", "毎週月9時"},
		{"毎週月水金の9時30分", "30 9 * * 1,3,5", "毎週月水金9時30分"},
		{"毎週平日9時", "0 9 * * 1,2,3,4,5", "毎週平日9時"},
		{"毎週土日10時", "0 10 * * 6,0", "毎週土日10時"},
		{"毎月1日9時", "0 9 1 * *", "毎月1日9時"},
		{"毎月月末8時", "0 8 31 * *", "毎月月末8時"},
		{"毎年12月24日9時", "0 9 24 12 *", "毎年12月24日9時"},
		{"毎年2月29日9時", "0 9 29 2 *", "毎年2月29日9時"},
	}
	for _, tc := range cases {
		rep, ok := ParseRepeat(tc.text)
		if !ok {
			t.Fatalf("parse %s", tc.text)
		}
		cron, err := rep.Cron()
		if err != nil || cron != tc.cron {
			t.Fatalf("%s cron %s err %v", tc.text, cron, err)
		}
		if got := Describe(cron); got != tc.desc {
			t.Fatalf("%s describe %s", tc.text, got)
		}
	}
	rep, ok, err := FromInput("weekly", "9:00", []string{"mon", "wed"}, 0, 0)
	if err != nil || !ok {
		t.Fatal(err)
	}
	cron, err := rep.Cron()
	if err != nil || cron != "0 9 * * 1,3" {
		t.Fatalf("fields %s", cron)
	}
	after := time.Date(2026, 11, 29, 12, 0, 0, 0, loc) // Sunday
	next, err := Next("0 9 * * 1,3", after, loc)
	if err != nil {
		t.Fatal(err)
	}
	if !next.Equal(time.Date(2026, 11, 30, 9, 0, 0, 0, loc)) {
		t.Fatal(next)
	}
	wed, err := Next("0 9 * * 1,3", next, loc)
	if err != nil || !wed.Equal(time.Date(2026, 12, 2, 9, 0, 0, 0, loc)) {
		t.Fatal(wed)
	}
	end, err := Next("0 8 31 * *", time.Date(2026, 4, 29, 10, 0, 0, 0, loc), loc)
	if err != nil || !end.Equal(time.Date(2026, 4, 30, 8, 0, 0, 0, loc)) {
		t.Fatalf("april %s", end)
	}
	feb, err := Next("0 9 29 2 *", time.Date(2027, 2, 1, 0, 0, 0, 0, loc), loc)
	if err != nil || !feb.Equal(time.Date(2027, 2, 28, 9, 0, 0, 0, loc)) {
		t.Fatalf("leap fallback %s", feb)
	}
	leap, err := Next("0 9 29 2 *", time.Date(2027, 3, 1, 0, 0, 0, 0, loc), loc)
	if err != nil || !leap.Equal(time.Date(2028, 2, 29, 9, 0, 0, 0, loc)) {
		t.Fatalf("leap %s", leap)
	}
}
