package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Try は定型の道具を実行し、投稿文を返す。迷うときは ok=false。
func (r *Registry) Try(ctx context.Context, tool string, args json.RawMessage) (string, bool) {
	if r == nil {
		return "", false
	}
	line, err := r.try(ctx, tool, args)
	logTool(tool, string(args), err)
	if errors.Is(err, errUnknownPlace) {
		return unknownPlaceReply, true
	}
	if err != nil {
		return "", false
	}
	return line, true
}

func (r *Registry) try(ctx context.Context, tool string, args json.RawMessage) (string, error) {
	switch strings.TrimSpace(tool) {
	case "calc":
		n, ok := evalArgs(args)
		if !ok {
			return "", fmt.Errorf("bad expr")
		}
		return "答えは" + n + "よ", nil
	case "weather":
		return r.weatherLine(ctx, argString(args, "place"))
	case "remind":
		return r.remindLine(ctx, argString(args, "text"))
	case "schedule":
		return r.scheduleLine(ctx, args)
	case "guild_search":
		return r.searchLine(ctx, args)
	case "summary":
		line, ok := r.summaryLine(ctx)
		if !ok {
			return "", fmt.Errorf("summary failed")
		}
		return line, nil
	case "pick":
		choice, ok := Pick(argStrings(args, "items"))
		if !ok {
			return "", fmt.Errorf("need two items")
		}
		return "じゃあ" + choice + "にするよ", nil
	default:
		return "", fmt.Errorf("unknown tool")
	}
}

func (r *Registry) skillBody(name string) string {
	name = strings.TrimSpace(name)
	for _, s := range r.Skills {
		if s.Name == name {
			return s.Body
		}
	}
	return "その技能は無い。"
}

func (r *Registry) weatherLine(ctx context.Context, placeName string) (string, error) {
	if r == nil || r.Weather == nil {
		return "", fmt.Errorf("weather is not configured")
	}
	place, err := r.resolvePlace(ctx, placeName)
	if err != nil {
		return "", err
	}
	fc, err := r.Weather.Report(ctx, place)
	if err != nil {
		return "", err
	}
	if fc.Line() == "" {
		return "", fmt.Errorf("empty forecast")
	}
	return fc.Line(), nil
}

// PlaceForecast は会話の天気と同じ地点解決で、予報の一文を返す。数値は作らない。
func (r *Registry) PlaceForecast(ctx context.Context, name string) (string, bool) {
	if r == nil || r.Weather == nil {
		return "", false
	}
	place, err := r.resolvePlace(ctx, name)
	if err != nil {
		return "", false
	}
	fc, err := r.Weather.Report(ctx, place)
	if err != nil {
		return "", false
	}
	line := strings.TrimSpace(fc.Line())
	if line == "" {
		return "", false
	}
	return line, true
}

func (r *Registry) resolvePlace(ctx context.Context, name string) (Place, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		who := CallerFrom(ctx)
		if r.HomeLoad != nil && who.AuthorID != "" {
			if saved, ok, err := r.HomeLoad(ctx, who.AuthorID); err == nil && ok {
				name = saved
			}
		}
	}
	if name == "" {
		return DefaultPlace(), nil
	}
	if p, ok := LookupPlace(name); ok {
		return p, nil
	}
	if r.Weather != nil {
		if p, ok := r.Weather.Geocode(ctx, name); ok {
			return p, nil
		}
	}
	return Place{}, errUnknownPlace
}

func (r *Registry) remindLine(ctx context.Context, text string) (string, error) {
	if r == nil || r.Remind == nil {
		return "", fmt.Errorf("remind is not configured")
	}
	who := CallerFrom(ctx)
	if who.AuthorID == "" || who.ChannelID == "" {
		return "", fmt.Errorf("missing caller")
	}
	when, ok := ParseWhen(text, r.now(), r.Loc)
	if !ok {
		return "", fmt.Errorf("unparsed time")
	}
	capN := r.RemindCap
	if capN <= 0 {
		capN = 8
	}
	n, err := r.Remind.Pending(ctx, who.AuthorID)
	if err != nil {
		return "", err
	}
	if n >= capN {
		return "今はこれ以上覚えられないよ", nil
	}
	if err := r.Remind.Add(ctx, who.AuthorID, who.ChannelID, who.GuildID, when.Body, when.At); err != nil {
		return "", err
	}
	label := whenLabel(when.At, r.now(), r.Loc)
	if when.Body == "声かけ" {
		return label + "に声かけるよ", nil
	}
	return label + "に" + when.Body + "って覚えたよ", nil
}

type summarizerKey struct{}

// WithSummarizer は定型の要約だけに使う。返信モデルではない。
func WithSummarizer(ctx context.Context, fn func(context.Context, string) (string, bool)) context.Context {
	return context.WithValue(ctx, summarizerKey{}, fn)
}

func (r *Registry) summaryLine(ctx context.Context) (string, bool) {
	fn := r.Summarize
	if v, ok := ctx.Value(summarizerKey{}).(func(context.Context, string) (string, bool)); ok && v != nil {
		fn = v
	}
	if fn == nil {
		return "", false
	}
	who := CallerFrom(ctx)
	if strings.TrimSpace(who.Recent) == "" {
		return "", false
	}
	text, ok := fn(ctx, who.Recent)
	if !ok {
		return "", false
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lines = append(lines, line)
		if len(lines) == 3 {
			break
		}
	}
	if len(lines) == 0 {
		return "", false
	}
	return strings.Join(lines, "\n"), true
}

func (r *Registry) historyLine(ctx context.Context, user string) string {
	who := CallerFrom(ctx)
	if r.History == nil || who.ChannelID == "" || strings.TrimSpace(user) == "" {
		return "このチャンネルの履歴は取れませんでした。"
	}
	out, err := r.History(ctx, who.ChannelID, strings.TrimSpace(user), 100)
	if err != nil {
		return "このチャンネルの履歴は取れませんでした。"
	}
	if strings.TrimSpace(out) == "" {
		return "該当なし"
	}
	return out
}

// Remember は登録地を保存し、確認の一文を返す。
func (r *Registry) Remember(ctx context.Context, userID, place string) (string, error) {
	found, ok := LookupPlace(place)
	if !ok {
		return "", errUnknownPlace
	}
	place = found.Name
	if r.HomeSave == nil {
		return "", fmt.Errorf("memory is not configured")
	}
	if err := r.HomeSave(ctx, userID, place); err != nil {
		return "", err
	}
	return place + "で覚えたよ", nil
}

// Forecast は登録地か東京の予報文。
func (r *Registry) Forecast(ctx context.Context, userID string) (string, error) {
	ctx = WithCaller(ctx, Caller{AuthorID: userID})
	return r.weatherLine(ctx, "")
}

func (r *Registry) now() time.Time {
	if r != nil && r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func whenLabel(at, now time.Time, loc *time.Location) string {
	if loc != nil {
		at = at.In(loc)
		now = now.In(loc)
	}
	if at.Year() == now.Year() && at.YearDay() == now.YearDay()+1 && at.Minute() == 0 {
		return fmt.Sprintf("明日%d時", at.Hour())
	}
	secs := int(at.Sub(now).Round(time.Second).Seconds())
	if secs >= 10 && secs < 60 {
		return fmt.Sprintf("%d秒後", secs)
	}
	mins := int(at.Sub(now).Round(time.Minute).Minutes())
	if mins > 0 && mins < 24*60 && at.Second() == 0 && mins%60 == 0 && at.Sub(now) <= 24*time.Hour {
		if mins < 60 {
			return fmt.Sprintf("%d分後", mins)
		}
	}
	d := at.Sub(now).Round(time.Minute)
	if d > 0 && d < time.Hour {
		return fmt.Sprintf("%d分後", int(d.Minutes()))
	}
	if d >= time.Hour && d < 24*time.Hour && d%time.Hour == 0 {
		return fmt.Sprintf("%d時間後", int(d.Hours()))
	}
	if at.YearDay() == now.YearDay() {
		return fmt.Sprintf("今日%d時", at.Hour())
	}
	return fmt.Sprintf("%d月%d日 %d時", int(at.Month()), at.Day(), at.Hour())
}

func evalArgs(raw json.RawMessage) (string, bool) {
	exprText := argString(raw, "expr")
	if exprText != "" {
		return Eval(exprText)
	}
	op := argString(raw, "op")
	a := argString(raw, "a")
	b := argString(raw, "b")
	if op == "" || a == "" || b == "" {
		return "", false
	}
	return Eval(op + " " + a + " " + b)
}

func argString(raw json.RawMessage, key string) string {
	obj := map[string]json.RawMessage{}
	if len(bytesTrim(raw)) == 0 || string(bytesTrim(raw)) == "null" {
		return ""
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	v := obj[key]
	if len(v) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(v, &s) == nil {
		return strings.TrimSpace(s)
	}
	var f float64
	if json.Unmarshal(v, &f) == nil {
		return formatNum(f)
	}
	return ""
}

func argStrings(raw json.RawMessage, key string) []string {
	obj := map[string]json.RawMessage{}
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	var list []string
	if json.Unmarshal(obj[key], &list) != nil {
		return nil
	}
	return list
}
