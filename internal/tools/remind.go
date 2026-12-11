package tools

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// When は声かけの時刻と、残す用件。
type When struct {
	At   time.Time
	Body string
}

var (
	afterSec  = regexp.MustCompile(`(\d+)\s*秒`)
	afterMin  = regexp.MustCompile(`(\d+)\s*分`)
	afterHour = regexp.MustCompile(`(\d+)\s*時間`)
	clockDay  = regexp.MustCompile(`(今日|明日)\s*(\d{1,2})時(?:(\d{1,2})分)?`)
)

const (
	minRemind = 10 * time.Second
	maxRemind = 14 * 24 * time.Hour
)

// ParseWhen は「30秒」「1分」「30分後に声かけて」「明日21時に集合って覚えといて」を読む。
// 10秒未満は受けない。
func ParseWhen(text string, now time.Time, loc *time.Location) (When, bool) {
	if loc == nil {
		loc = time.FixedZone("JST", 9*3600)
	}
	text = foldDigits(strings.TrimSpace(text))
	now = now.In(loc)
	var at time.Time
	switch {
	case afterSec.MatchString(text):
		n, _ := strconv.Atoi(afterSec.FindStringSubmatch(text)[1])
		at = now.Add(time.Duration(n) * time.Second)
	case afterMin.MatchString(text):
		n, _ := strconv.Atoi(afterMin.FindStringSubmatch(text)[1])
		at = now.Add(time.Duration(n) * time.Minute)
	case afterHour.MatchString(text):
		n, _ := strconv.Atoi(afterHour.FindStringSubmatch(text)[1])
		at = now.Add(time.Duration(n) * time.Hour)
	case clockDay.MatchString(text):
		m := clockDay.FindStringSubmatch(text)
		hour, _ := strconv.Atoi(m[2])
		min := 0
		if m[3] != "" {
			min, _ = strconv.Atoi(m[3])
		}
		if hour > 23 || min > 59 {
			return When{}, false
		}
		day := now
		if m[1] == "明日" {
			day = now.AddDate(0, 0, 1)
		}
		at = time.Date(day.Year(), day.Month(), day.Day(), hour, min, 0, 0, loc)
		if !at.After(now) {
			return When{}, false
		}
	default:
		return When{}, false
	}
	if d := at.Sub(now); d < minRemind || d > maxRemind {
		return When{}, false
	}
	body := text
	body = afterSec.ReplaceAllString(body, "")
	body = afterMin.ReplaceAllString(body, "")
	body = afterHour.ReplaceAllString(body, "")
	body = clockDay.ReplaceAllString(body, "")
	body = strings.TrimLeft(body, "後")
	for _, word := range []string{"タイマー", "タイマ", "timer", "測って", "はかって", "計って", "って覚えといて", "と覚えといて", "覚えといて", "声かけて", "教えて", "知らせて", "じゃあ", "じゃ"} {
		body = strings.ReplaceAll(body, word, "")
	}
	body = strings.Trim(body, " 　ってとにをはがで、,")
	if body == "" {
		body = "声かけ"
	}
	if len([]rune(body)) > 80 {
		return When{}, false
	}
	return When{At: at, Body: body}, true
}

func foldDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '０' && r <= '９' {
			b.WriteRune('0' + (r - '０'))
			continue
		}
		if unicode.IsSpace(r) && r != ' ' {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
