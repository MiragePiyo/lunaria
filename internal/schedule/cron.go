package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Next は 5 欄の cron（分 時 日 月 曜）の、after より後の最初の発火。
// 曜日は 0 と 7 が日曜。日と曜の両方が限定されているときは、どちらかに合えば発火する。
func Next(expr string, after time.Time, loc *time.Location) (time.Time, error) {
	spec, err := parseCron(expr)
	if err != nil {
		return time.Time{}, err
	}
	if loc == nil {
		loc = tokyo
	}
	t := after.In(loc).Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(1, 0, 0)
	for !t.After(limit) {
		if spec.matches(t) {
			return t, nil
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}, fmt.Errorf("no fire within a year")
}

// Hourly は最短間隔が1時間以上のときだけ真。分欄が一つの数字のとき、同じ時には二度鳴らない。
func Hourly(expr string) bool {
	spec, err := parseCron(expr)
	return err == nil && len(spec.min) == 1
}

type cronSpec struct {
	min, hour, dom, month, dow []int
	domStar, dowStar           bool
}

func (s cronSpec) matches(t time.Time) bool {
	if !has(s.min, t.Minute()) || !has(s.hour, t.Hour()) || !has(s.month, int(t.Month())) {
		return false
	}
	dom := s.domMatch(t)
	dow := has(s.dow, int(t.Weekday()))
	switch {
	case s.domStar && s.dowStar:
		return true
	case s.domStar:
		return dow
	case s.dowStar:
		return dom
	default:
		return dom || dow
	}
}

func parseCron(expr string) (cronSpec, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return cronSpec{}, fmt.Errorf("cron needs 5 fields")
	}
	min, err := expand(fields[0], 0, 59)
	if err != nil {
		return cronSpec{}, err
	}
	hour, err := expand(fields[1], 0, 23)
	if err != nil {
		return cronSpec{}, err
	}
	dom, err := expand(fields[2], 1, 31)
	if err != nil {
		return cronSpec{}, err
	}
	month, err := expand(fields[3], 1, 12)
	if err != nil {
		return cronSpec{}, err
	}
	dow, err := expand(fields[4], 0, 7)
	if err != nil {
		return cronSpec{}, err
	}
	norm := make([]int, 0, len(dow))
	seen := map[int]struct{}{}
	for _, d := range dow {
		if d == 7 {
			d = 0
		}
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}
		norm = append(norm, d)
	}
	return cronSpec{
		min: min, hour: hour, dom: dom, month: month, dow: norm,
		domStar: fields[2] == "*",
		dowStar: fields[4] == "*",
	}, nil
}

func expand(field string, lo, hi int) ([]int, error) {
	var out []int
	seen := map[int]struct{}{}
	for _, part := range strings.Split(field, ",") {
		step := 1
		body := part
		if i := strings.Index(part, "/"); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("bad step")
			}
			step = n
			body = part[:i]
		}
		start, end := lo, hi
		switch {
		case body == "*":
		case strings.Contains(body, "-"):
			a, b, ok := strings.Cut(body, "-")
			x, err1 := strconv.Atoi(a)
			y, err2 := strconv.Atoi(b)
			if !ok || err1 != nil || err2 != nil || x > y {
				return nil, fmt.Errorf("bad range")
			}
			start, end = x, y
		default:
			n, err := strconv.Atoi(body)
			if err != nil {
				return nil, fmt.Errorf("bad field")
			}
			start, end = n, n
		}
		if start < lo || end > hi {
			return nil, fmt.Errorf("field out of range")
		}
		for n := start; n <= end; n += step {
			if _, ok := seen[n]; ok {
				continue
			}
			seen[n] = struct{}{}
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty field")
	}
	return out, nil
}

// domMatch は指定日に加え、その月に無い日（31日、平年の2月29日）を月末として扱う。
func (s cronSpec) domMatch(t time.Time) bool {
	if has(s.dom, t.Day()) {
		return true
	}
	if s.domStar {
		return false
	}
	last := time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if t.Day() != last {
		return false
	}
	for _, d := range s.dom {
		if d > last {
			return true
		}
	}
	return false
}

func has(xs []int, n int) bool {
	for _, x := range xs {
		if x == n {
			return true
		}
	}
	return false
}
