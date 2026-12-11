package tools

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

// RouteContext は本文と、直前のボットの台詞から定型の道具を決める。
// 振り分けが落ちても、天気の続きならここが当たる。
func RouteContext(text, prevBot string, now time.Time, loc *time.Location) (tool string, args json.RawMessage, ok bool) {
	if place, ok := weatherFollow(text, prevBot); ok {
		raw, err := json.Marshal(map[string]string{"place": place})
		if err != nil {
			return "", nil, false
		}
		return "weather", raw, true
	}
	return RouteFast(text, now, loc)
}

// RouteFast は利用者の文だけで定型の道具を決める。
// 振り分けモデルが kind=fast を返さなくても、ここが当たれば返信モデルを呼ばない。
func RouteFast(text string, now time.Time, loc *time.Location) (tool string, args json.RawMessage, ok bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil, false
	}
	if args, ok := searchAsk(text); ok {
		return "guild_search", args, true
	}
	if utf8.RuneCountInString(text) > 80 {
		return "", nil, false
	}
	if args, ok := scheduleAsk(text); ok {
		return "schedule", args, true
	}
	if place, ok := weatherAsk(text); ok {
		raw, err := json.Marshal(map[string]string{"place": place})
		if err != nil {
			return "", nil, false
		}
		return "weather", raw, true
	}
	if spoken, ok := remindAsk(text, now, loc); ok {
		raw, err := json.Marshal(map[string]string{"text": spoken})
		if err != nil {
			return "", nil, false
		}
		return "remind", raw, true
	}
	return "", nil, false
}

func searchAsk(text string) (json.RawMessage, bool) {
	body := stripCall(text)
	if body == "" || utf8.RuneCountInString(body) > 120 || !searchShaped(body) {
		return nil, false
	}
	raw, err := json.Marshal(map[string]string{"text": body})
	if err != nil {
		return nil, false
	}
	return raw, true
}

func weatherAsk(text string) (string, bool) {
	body := stripCall(text)
	body = strings.Trim(body, " 　?？!！。")
	if body == "" || !strings.Contains(body, "天気") {
		return "", false
	}
	if utf8.RuneCountInString(body) > 24 {
		return "", false
	}
	best := ""
	for alias := range aliases {
		if utf8.RuneCountInString(alias) < 2 {
			continue
		}
		if strings.Contains(body, alias) && utf8.RuneCountInString(alias) > utf8.RuneCountInString(best) {
			best = alias
		}
	}
	if best != "" {
		p, ok := LookupPlace(best)
		if ok {
			return p.Name, true
		}
	}
	if bareWeather(body) {
		return "", true
	}
	return "", false
}

func bareWeather(body string) bool {
	body = strings.Trim(body, " 　?？!！。")
	for _, pre := range []string{"最新の", "今の", "今日の"} {
		body = strings.TrimPrefix(body, pre)
	}
	body = strings.Trim(body, " 　")
	for _, suf := range []string{"を教えて", "教えて", "をおしえて", "おしえて", "はどう", "どう", "は"} {
		if strings.HasSuffix(body, suf) {
			body = strings.TrimSuffix(body, suf)
			break
		}
	}
	body = strings.Trim(body, " 　の")
	return body == "天気" || body == "天気予報"
}

// weatherFollow は、直前の台詞が天気の地名を聞いていて、今の文が地名だけのとき。
func weatherFollow(text, prevBot string) (string, bool) {
	if !askedWeatherPlace(prevBot) {
		return "", false
	}
	body := stripCall(text)
	body = strings.Trim(body, " 　でのはがをよね。、")
	if body == "" || utf8.RuneCountInString(body) > 12 {
		return "", false
	}
	if p, ok := LookupPlace(body); ok {
		return p.Name, true
	}
	return "", false
}

func askedWeatherPlace(prev string) bool {
	if !strings.Contains(prev, "天気") {
		return false
	}
	for _, word := range []string{"どこ", "どの", "地方", "地名", "場所", "県", "どっち"} {
		if strings.Contains(prev, word) {
			return true
		}
	}
	return false
}

func remindAsk(text string, now time.Time, loc *time.Location) (string, bool) {
	body := stripCall(text)
	if body == "" || utf8.RuneCountInString(body) > 40 {
		return "", false
	}
	if _, ok := ParseWhen(body, now, loc); !ok {
		return "", false
	}
	if !timerShaped(body) {
		return "", false
	}
	return body, true
}

func timerShaped(text string) bool {
	text = foldDigits(text)
	if strings.Contains(text, "秒") || strings.Contains(text, "分後") || strings.Contains(text, "時間後") || strings.Contains(text, "時") {
		return true
	}
	for _, word := range []string{"タイマー", "タイマ", "測って", "はかって", "計って", "声かけ", "覚えといて"} {
		if strings.Contains(text, word) {
			return true
		}
	}
	// 「1分」「1分で」「じゃあ1分で」
	trimmed := strings.Trim(text, " 　で。")
	return afterMin.MatchString(trimmed) && utf8.RuneCountInString(trimmed) <= 6
}

func stripCall(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, " 　、,")
	for _, p := range []string{"ルナリアちゃん", "ルナリア", "じゃあ", "じゃ"} {
		if strings.HasPrefix(s, p) {
			s = strings.TrimSpace(strings.TrimPrefix(s, p))
			s = strings.TrimLeft(s, "、, 　")
		}
	}
	return strings.TrimSpace(s)
}
