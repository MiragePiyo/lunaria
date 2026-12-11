package schedule

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Repeat は Asia/Tokyo の cron にする繰り返し。Kind は daily, weekly, monthly, yearly。
// Day が 31、またはその月に無い日は、発火側が月末に寄せる。平年の 2 月 29 日も 2 月 28 日。
type Repeat struct {
	Kind     string
	Hour     int
	Minute   int
	Weekdays []int
	Day      int
	Month    int
}

var (
	reDaily     = regexp.MustCompile(`毎(朝|日|晩|夜|昼)`)
	reClockKan  = regexp.MustCompile(`(\d{1,2})時(?:(\d{1,2})分)?`)
	reClockCol  = regexp.MustCompile(`(\d{1,2}):(\d{2})`)
	reMonthDay  = regexp.MustCompile(`(\d{1,2})月(\d{1,2})日`)
	reDayOfMon  = regexp.MustCompile(`(\d{1,2})日`)
	weekdayName = map[rune]int{'日': 0, '月': 1, '火': 2, '水': 3, '木': 4, '金': 5, '土': 6}
	weekdayWord = map[string]int{
		"sun": 0, "sunday": 0, "日": 0,
		"mon": 1, "monday": 1, "月": 1,
		"tue": 2, "tuesday": 2, "火": 2,
		"wed": 3, "wednesday": 3, "水": 3,
		"thu": 4, "thursday": 4, "木": 4,
		"fri": 5, "friday": 5, "金": 5,
		"sat": 6, "saturday": 6, "土": 6,
	}
)

// ParseRepeat は日本語の繰り返しを読む。一回きりは false。
func ParseRepeat(text string) (Repeat, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Repeat{}, false
	}
	hour, minute, hasClock := clockIn(text)
	switch {
	case strings.Contains(text, "毎年"):
		m := reMonthDay.FindStringSubmatch(text)
		if m == nil || !hasClock {
			return Repeat{}, false
		}
		month, _ := strconv.Atoi(m[1])
		day, _ := strconv.Atoi(m[2])
		rep := Repeat{Kind: "yearly", Hour: hour, Minute: minute, Month: month, Day: day}
		if _, err := rep.Cron(); err != nil {
			return Repeat{}, false
		}
		return rep, true
	case strings.Contains(text, "毎月"):
		if !hasClock {
			return Repeat{}, false
		}
		day := 31
		if strings.Contains(text, "月末") || strings.Contains(text, "末日") {
			day = 31
		} else if m := reDayOfMon.FindStringSubmatch(text); m != nil {
			day, _ = strconv.Atoi(m[1])
		} else {
			return Repeat{}, false
		}
		rep := Repeat{Kind: "monthly", Hour: hour, Minute: minute, Day: day}
		if _, err := rep.Cron(); err != nil {
			return Repeat{}, false
		}
		return rep, true
	case strings.Contains(text, "毎週"):
		if !hasClock {
			return Repeat{}, false
		}
		days := weekdaysIn(text)
		if len(days) == 0 {
			return Repeat{}, false
		}
		rep := Repeat{Kind: "weekly", Hour: hour, Minute: minute, Weekdays: days}
		if _, err := rep.Cron(); err != nil {
			return Repeat{}, false
		}
		return rep, true
	default:
		m := reDaily.FindStringSubmatch(text)
		if m == nil {
			return Repeat{}, false
		}
		if !hasClock {
			switch m[1] {
			case "朝":
				hour, minute, hasClock = 7, 0, true
			case "昼":
				hour, minute, hasClock = 12, 0, true
			case "晩", "夜":
				hour, minute, hasClock = 21, 0, true
			default:
				return Repeat{}, false
			}
		}
		rep := Repeat{Kind: "daily", Hour: hour, Minute: minute}
		if _, err := rep.Cron(); err != nil {
			return Repeat{}, false
		}
		return rep, true
	}
}

// FromInput は道具の構造化フィールドを繰り返しにする。repeat が none なら一回きり。
func FromInput(repeat, clock string, weekdays []string, day, month int) (Repeat, bool, error) {
	repeat = strings.ToLower(strings.TrimSpace(repeat))
	if repeat == "" || repeat == "none" || repeat == "once" {
		return Repeat{}, false, nil
	}
	hour, minute, ok := parseClock(clock)
	if !ok {
		return Repeat{}, false, ErrInvalid
	}
	rep := Repeat{Kind: repeat, Hour: hour, Minute: minute, Day: day, Month: month}
	switch repeat {
	case "daily":
	case "weekly":
		for _, w := range weekdays {
			d, ok := weekdayToken(w)
			if !ok {
				return Repeat{}, false, ErrInvalid
			}
			rep.Weekdays = append(rep.Weekdays, d)
		}
		rep.Weekdays = uniqDays(rep.Weekdays)
	case "monthly":
		if day == 0 {
			return Repeat{}, false, ErrInvalid
		}
		if day < 0 {
			rep.Day = 31
		}
	case "yearly":
		if day < 0 {
			rep.Day = 31
		}
	default:
		return Repeat{}, false, ErrInvalid
	}
	if _, err := rep.Cron(); err != nil {
		return Repeat{}, false, ErrInvalid
	}
	return rep, true, nil
}

// OnceFromClock は今日か翌日のその時刻。
func OnceFromClock(clock string, now time.Time, loc *time.Location) (time.Time, bool) {
	hour, minute, ok := parseClock(clock)
	if !ok {
		return time.Time{}, false
	}
	if loc == nil {
		loc = tokyo
	}
	now = now.In(loc)
	at := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, loc)
	if !at.After(now) {
		at = at.AddDate(0, 0, 1)
	}
	if !at.After(now) {
		return time.Time{}, false
	}
	return at, true
}

// Cron は 5 欄。分は一つ。
func (r Repeat) Cron() (string, error) {
	if r.Hour < 0 || r.Hour > 23 || r.Minute < 0 || r.Minute > 59 {
		return "", ErrInvalid
	}
	head := fmt.Sprintf("%d %d", r.Minute, r.Hour)
	switch r.Kind {
	case "daily":
		return head + " * * *", nil
	case "weekly":
		days := uniqDays(r.Weekdays)
		if len(days) == 0 {
			return "", ErrInvalid
		}
		parts := make([]string, len(days))
		for i, d := range days {
			parts[i] = strconv.Itoa(d)
		}
		return head + " * * " + strings.Join(parts, ","), nil
	case "monthly":
		if r.Day < 1 || r.Day > 31 {
			return "", ErrInvalid
		}
		return fmt.Sprintf("%s %d * *", head, r.Day), nil
	case "yearly":
		if r.Month < 1 || r.Month > 12 || r.Day < 1 || r.Day > 31 {
			return "", ErrInvalid
		}
		return fmt.Sprintf("%s %d %d *", head, r.Day, r.Month), nil
	default:
		return "", ErrInvalid
	}
}

// Describe は cron を短い日本語にする。読めなければ空。
func Describe(expr string) string {
	spec, err := parseCron(expr)
	if err != nil || len(spec.min) != 1 || len(spec.hour) != 1 {
		return ""
	}
	clock := clockLabel(spec.hour[0], spec.min[0])
	switch {
	case !spec.monthStar() && len(spec.month) == 1 && len(spec.dom) == 1 && spec.dowStar:
		day := dayLabel(spec.dom[0], daysIn(2000, time.Month(spec.month[0])))
		return fmt.Sprintf("毎年%d月%s%s", spec.month[0], day, clock)
	case spec.monthStar() && !spec.domStar && len(spec.dom) == 1 && spec.dowStar:
		return "毎月" + dayLabel(spec.dom[0], 30) + clock
	case spec.domStar && spec.monthStar() && !spec.dowStar:
		return "毎週" + dowLabel(spec.dow) + clock
	case spec.domStar && spec.dowStar && spec.monthStar():
		h := spec.hour[0]
		switch {
		case h >= 5 && h <= 10:
			return "毎朝" + clock
		case h >= 18 && h <= 23:
			return "毎晩" + clock
		default:
			return "毎日" + clock
		}
	default:
		return ""
	}
}

func (s cronSpec) monthStar() bool {
	return len(s.month) == 12
}

func clockIn(text string) (int, int, bool) {
	if m := reClockKan.FindStringSubmatch(text); m != nil {
		h, _ := strconv.Atoi(m[1])
		min := 0
		if m[2] != "" {
			min, _ = strconv.Atoi(m[2])
		}
		if h >= 0 && h <= 23 && min >= 0 && min <= 59 {
			return h, min, true
		}
	}
	if m := reClockCol.FindStringSubmatch(text); m != nil {
		h, _ := strconv.Atoi(m[1])
		min, _ := strconv.Atoi(m[2])
		if h >= 0 && h <= 23 && min >= 0 && min <= 59 {
			return h, min, true
		}
	}
	return 0, 0, false
}

func parseClock(s string) (int, int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0, false
	}
	if h, m, ok := clockIn(s); ok {
		return h, m, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 23 {
		return 0, 0, false
	}
	return n, 0, true
}

func weekdaysIn(text string) []int {
	span := text
	if i := strings.Index(text, "毎週"); i >= 0 {
		span = text[i:]
	}
	if i := strings.Index(span, "時"); i >= 0 {
		span = span[:i]
	}
	var days []int
	if strings.Contains(span, "平日") {
		days = append(days, 1, 2, 3, 4, 5)
	}
	if strings.Contains(span, "土日") || strings.Contains(span, "週末") {
		days = append(days, 6, 0)
	}
	span = strings.NewReplacer("曜日", "", "平日", "", "土日", "", "週末", "").Replace(span)
	for _, r := range span {
		if d, ok := weekdayName[r]; ok {
			days = append(days, d)
		}
	}
	return uniqDays(days)
}

func weekdayToken(s string) (int, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "weekday", "weekdays", "平日":
		return -2, true
	case "weekend", "土日", "週末":
		return -3, true
	}
	d, ok := weekdayWord[s]
	return d, ok
}

func uniqDays(in []int) []int {
	seen := map[int]struct{}{}
	var out []int
	for _, d := range in {
		if d == -2 {
			for _, n := range []int{1, 2, 3, 4, 5} {
				if _, ok := seen[n]; ok {
					continue
				}
				seen[n] = struct{}{}
				out = append(out, n)
			}
			continue
		}
		if d == -3 {
			for _, n := range []int{6, 0} {
				if _, ok := seen[n]; ok {
					continue
				}
				seen[n] = struct{}{}
				out = append(out, n)
			}
			continue
		}
		if d == 7 {
			d = 0
		}
		if d < 0 || d > 6 {
			continue
		}
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}
		out = append(out, d)
	}
	return out
}

func clockLabel(hour, minute int) string {
	if minute == 0 {
		return fmt.Sprintf("%d時", hour)
	}
	return fmt.Sprintf("%d時%d分", hour, minute)
}

func dayLabel(day, _ int) string {
	if day >= 31 {
		return "月末"
	}
	return fmt.Sprintf("%d日", day)
}

func dowLabel(days []int) string {
	set := map[int]struct{}{}
	for _, d := range days {
		set[d] = struct{}{}
	}
	if len(set) == 5 && hasAll(set, 1, 2, 3, 4, 5) {
		return "平日"
	}
	if len(set) == 2 && hasAll(set, 0, 6) {
		return "土日"
	}
	names := []string{"日", "月", "火", "水", "木", "金", "土"}
	order := []int{1, 2, 3, 4, 5, 6, 0}
	var b strings.Builder
	for _, d := range order {
		if _, ok := set[d]; ok {
			b.WriteString(names[d])
		}
	}
	return b.String()
}

func hasAll(set map[int]struct{}, days ...int) bool {
	for _, d := range days {
		if _, ok := set[d]; !ok {
			return false
		}
	}
	return true
}

func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}
