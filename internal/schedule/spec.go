package schedule

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// KindWeather は実行時にモデルを使わない天気の定期。
	KindWeather = "weather"
	// KindReminder は実行時にモデルを使わないリマインド。
	KindReminder = "reminder"
	// KindLive は実行時にモデルへ渡す予約。まだ動かさない。
	KindLive = "live"
)

// Spec は登録時に確定した予約。原文は request にだけ置き、投稿文には使わない。
type Spec struct {
	Kind        string   `json:"kind"`
	Request     string   `json:"request,omitempty"`
	Subject     string   `json:"subject,omitempty"`
	RequesterID string   `json:"requester_id,omitempty"`
	MentionIDs  []string `json:"mention_ids,omitempty"`
	Condition   string   `json:"condition,omitempty"`
	MinPop      int      `json:"min_pop,omitempty"`
	Warning     string   `json:"warning,omitempty"`
	Places      []Place  `json:"places,omitempty"`
	Templates   []string `json:"templates,omitempty"`
}

// Intent はモデルか規則が読み取った中身。地点コードはまだ無い。
type Intent struct {
	Kind      string
	Places    []string
	Condition string
	MinPop    int
	Warning   string
	Subject   string
	Templates []string
}

// PlaceError は地点が空か、区域も緯度経度も決まらない。
type PlaceError struct{ Name string }

func (e *PlaceError) Error() string {
	if e == nil || e.Name == "" {
		return "schedule place"
	}
	return "schedule place " + e.Name
}

func (e *PlaceError) Unwrap() error { return ErrPlace }

// ErrPlace は天気の地点が決まらない。
var ErrPlace = errPlace("schedule place")

type errPlace string

func (e errPlace) Error() string { return string(e) }

// ParseSpec は JSON を仕様にする。空はゼロ値。
func ParseSpec(raw []byte) Spec {
	var spec Spec
	if len(raw) == 0 {
		return spec
	}
	_ = json.Unmarshal(raw, &spec)
	return spec
}

// Validate は種別と地点を確かめる。天気で地点が空、または未解決なら拒む。
func (s Spec) Validate() error {
	switch s.Kind {
	case KindWeather, KindReminder, KindLive, "":
	default:
		return ErrInvalid
	}
	if s.Kind != KindWeather {
		return nil
	}
	if len(s.Places) == 0 {
		return &PlaceError{}
	}
	for _, p := range s.Places {
		if strings.TrimSpace(p.Name) == "" {
			return &PlaceError{}
		}
		switch p.Source {
		case "jma":
			if p.Office == "" || len(p.Areas) == 0 || p.Areas[0].Code == "" {
				return &PlaceError{Name: p.Name}
			}
		case "open-meteo":
			if p.Lat == 0 && p.Lon == 0 {
				return &PlaceError{Name: p.Name}
			}
		default:
			return &PlaceError{Name: p.Name}
		}
	}
	return nil
}

// Label は一覧に出す短い名前。依頼の原文ではない。
func (s Spec) Label() string {
	if s.Kind != KindWeather {
		if strings.TrimSpace(s.Subject) != "" {
			return strings.TrimSpace(s.Subject)
		}
		return "リマインド"
	}
	if sub := strings.TrimSpace(s.Subject); sub != "" && utf8.RuneCountInString(sub) <= 24 && sub != strings.TrimSpace(s.Request) {
		return sub
	}
	names := placeNames(s.Places)
	if len(names) == 0 {
		return "天気"
	}
	switch s.Condition {
	case "warning":
		return strings.Join(names, "、") + "の大雨"
	case "rain":
		return strings.Join(names, "、") + "の雨"
	default:
		return strings.Join(names, "、") + "の天気"
	}
}

// Readback は保存前に依頼者へ読み返す文。
func Readback(d Draft, loc *time.Location) string {
	spec := ParseSpec(d.Spec)
	when := whenLabel(d, loc)
	var b strings.Builder
	b.WriteString(when)
	b.WriteString("に")
	switch spec.Kind {
	case KindReminder:
		b.WriteString(spec.Subject)
		if len(spec.MentionIDs) > 0 {
			b.WriteString("、頼んだ人を呼んで聞く")
		}
	default:
		b.WriteString(strings.Join(placeNames(spec.Places), "、"))
		switch spec.Condition {
		case "warning":
			b.WriteString("で、大雨の警報か注意報が出ているときだけ知らせる")
		case "rain":
			min := spec.MinPop
			if min <= 0 {
				min = 50
			}
			b.WriteString(fmt.Sprintf("で、これからの降水確率が%d%%以上のときだけ知らせる", min))
		default:
			b.WriteString("の天気を知らせる")
		}
	}
	b.WriteString("\nこれで覚える？")
	return b.String()
}

func whenLabel(d Draft, loc *time.Location) string {
	if label := Describe(d.Cron); label != "" {
		return label
	}
	if loc == nil {
		loc = tokyo
	}
	if d.RunAt.IsZero() {
		return "その時刻"
	}
	at := d.RunAt.In(loc)
	if at.Minute() == 0 {
		return fmt.Sprintf("%d時", at.Hour())
	}
	return fmt.Sprintf("%d時%d分", at.Hour(), at.Minute())
}

// Say はひな型の穴を埋める。原文は入れない。句点は残さない。
func (s Spec) Say(facts string, now time.Time) string {
	tmpl := s.pick(now)
	mention := mentionTokens(s.MentionIDs)
	out := strings.ReplaceAll(tmpl, "{facts}", strings.TrimSpace(facts))
	out = strings.ReplaceAll(out, "{subject}", strings.TrimSpace(s.Subject))
	out = strings.ReplaceAll(out, "{mention}", mention)
	out = strings.ReplaceAll(out, "。", "")
	out = strings.TrimSpace(out)
	if mention != "" && !strings.Contains(out, "<@") {
		out = strings.TrimSpace(mention + " " + out)
	}
	if s.Request != "" && s.Request != s.Subject && strings.Contains(out, s.Request) {
		out = strings.ReplaceAll(out, s.Request, "")
		out = strings.TrimSpace(out)
	}
	return out
}

func (s Spec) pick(now time.Time) string {
	list := sanitizeTemplates(s.Templates, s.Request)
	if len(list) == 0 {
		list = defaultTemplates(s.Kind, s.Condition)
	}
	if now.IsZero() {
		now = time.Now()
	}
	return list[now.In(tokyo).YearDay()%len(list)]
}

func defaultTemplates(kind, cond string) []string {
	switch {
	case kind == KindReminder:
		return []string{
			"{mention} {subject}、終わった？頼まれてたから聞いてあげてるんだからね",
			"{mention} {subject}、まだでしょ。あたしが覚えてたんだから",
		}
	case cond == "warning":
		return []string{
			"{facts}\n気をつけなさいよね",
			"{facts}\nあたしが先に言っといてあげる",
		}
	case cond == "always":
		return []string{
			"{facts}\nほら、今日の分よ",
			"{facts}\nあたしが見てきてあげたわよ",
		}
	default:
		return []string{
			"{facts}\n傘、持ったほうがいいわよ",
			"ねえ、{facts}\nあたしが教えてあげてるんだから",
		}
	}
}

func sanitizeTemplates(in []string, request string) []string {
	request = strings.TrimSpace(request)
	var out []string
	for _, tmpl := range in {
		tmpl = strings.TrimSpace(strings.ReplaceAll(tmpl, "。", ""))
		if tmpl == "" {
			continue
		}
		if request != "" && utf8.RuneCountInString(request) >= 12 && strings.Contains(tmpl, request) {
			continue
		}
		out = append(out, tmpl)
		if len(out) == 3 {
			break
		}
	}
	return out
}

func mentionTokens(ids []string) string {
	var b strings.Builder
	seen := map[string]struct{}{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if !userID.MatchString(id) {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString("<@")
		b.WriteString(id)
		b.WriteByte('>')
	}
	return b.String()
}

func placeNames(places []Place) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, p := range places {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

func (s Spec) bytes() []byte {
	raw, err := json.Marshal(s)
	if err != nil {
		return []byte(`{}`)
	}
	return raw
}
