package schedule

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/llm"
)

var (
	reClockWords = regexp.MustCompile(`(?:今日|明日|明後日)?(?:朝|昼|夜|晩)?\d{1,2}時(?:\d{1,2}分)?`)
	reMentionAny = regexp.MustCompile(`<@!?\d+>|@[A-Za-z0-9_.]+`)
)

const compileSystem = "利用者が頼んだ定期連絡をJSONにする。kind は weather, reminder, live のいずれか。天気なら places に地名の配列、condition は always, rain, warning。豪雨や大雨の警報は warning と warning=大雨。雨のときだけなら rain。templates は投稿用のひな型を4つから6つ。文の形を変え、どれも利用者へのリマインドか質問にする。自慢は書かない。一人称はあたし。ツンデレのメイド。句点は付けない。節は「、」「！」「？」か改行で分ける。穴は {facts} {mention} {subject} だけ。利用者の文をひな型へ写さない。subject は短い用件。JSONだけ。"

// CompileLLM は自然文を仕様の下書きにする。地点コードは付けない。
func CompileLLM(ctx context.Context, llm Completer, text string) (Intent, error) {
	text = strings.TrimSpace(text)
	if llm == nil || text == "" {
		return Intent{}, ErrInvalid
	}
	zero := 0.2
	res, err := llm.Complete(ctx, llmRequest(text, zero))
	if err != nil {
		return Intent{}, err
	}
	return parseIntent(res.Content)
}

func llmRequest(text string, zero float64) llm.Request {
	return llm.Request{
		Kind:    "schedule-compile",
		Session: "ses_schedule_compile",
		Messages: []llm.Message{
			{Role: "system", Content: compileSystem},
			{Role: "user", Content: text},
		},
		MaxTokens:   400,
		Temperature: &zero,
		JSONObject:  true,
	}
}

func parseIntent(raw string) (Intent, error) {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexByte(raw, '{'); i >= 0 {
		raw = raw[i:]
	}
	if j := strings.LastIndexByte(raw, '}'); j >= 0 {
		raw = raw[:j+1]
	}
	var doc struct {
		Kind      string   `json:"kind"`
		Places    []string `json:"places"`
		Condition string   `json:"condition"`
		MinPop    int      `json:"min_pop"`
		Warning   string   `json:"warning"`
		Subject   string   `json:"subject"`
		Templates []string `json:"templates"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return Intent{}, err
	}
	return Intent{
		Kind:      strings.TrimSpace(doc.Kind),
		Places:    doc.Places,
		Condition: strings.TrimSpace(doc.Condition),
		MinPop:    doc.MinPop,
		Warning:   strings.TrimSpace(doc.Warning),
		Subject:   strings.TrimSpace(doc.Subject),
		Templates: doc.Templates,
	}, nil
}

// Interpret はモデルが使えないときの読み取り。
func Interpret(text string, cat *Catalog) Intent {
	text = strings.TrimSpace(text)
	in := Intent{Subject: subjectOf(text)}
	switch {
	case strings.Contains(text, "豪雨") || strings.Contains(text, "大雨") || strings.Contains(text, "警報"):
		in.Kind = KindWeather
		in.Condition = "warning"
		in.Warning = "大雨"
	case strings.Contains(text, "天気") || strings.Contains(text, "雨"):
		in.Kind = KindWeather
		rain := strings.Contains(text, "雨") && (strings.Contains(text, "だけ") || strings.Contains(text, "とき") || strings.Contains(text, "なら") || !strings.Contains(text, "天気"))
		if rain {
			in.Condition = "rain"
			in.MinPop = 50
		} else {
			in.Condition = "always"
		}
	default:
		in.Kind = KindReminder
	}
	if cat != nil {
		in.Places = cat.Mentioned(text)
	}
	return in
}

// Materialize は地点を解決し、ひな型を付け、保存できる下書きにする。
func Materialize(cat *Catalog, in Intent, base Draft) (Draft, error) {
	request := strings.TrimSpace(base.Prompt)
	if cat == nil {
		cat = Builtin()
	}
	if in.Kind == "" {
		got := Interpret(request, cat)
		in.Kind = got.Kind
		if in.Condition == "" {
			in.Condition = got.Condition
		}
		if len(in.Places) == 0 {
			in.Places = got.Places
		}
		if in.Subject == "" {
			in.Subject = got.Subject
		}
		if in.Warning == "" {
			in.Warning = got.Warning
		}
		if in.MinPop == 0 {
			in.MinPop = got.MinPop
		}
	}
	if in.Kind == KindLive {
		return Draft{}, ErrInvalid
	}
	if in.Kind != KindWeather && in.Kind != KindReminder {
		in.Kind = KindReminder
	}
	if in.Subject == "" {
		in.Subject = subjectOf(request)
	}
	spec := Spec{
		Kind:        in.Kind,
		Request:     request,
		Subject:     in.Subject,
		RequesterID: strings.TrimSpace(base.MemberID),
		Condition:   in.Condition,
		MinPop:      in.MinPop,
		Warning:     in.Warning,
		Templates:   sanitizeTemplates(in.Templates, request),
	}
	if base.MentionID != "" {
		spec.MentionIDs = []string{base.MentionID}
	}
	if spec.Kind == KindWeather {
		if spec.Condition == "" {
			spec.Condition = "always"
		}
		if spec.Condition == "rain" && spec.MinPop <= 0 {
			spec.MinPop = 50
		}
		if spec.Condition == "warning" && spec.Warning == "" {
			spec.Warning = "大雨"
		}
		if len(in.Places) == 0 {
			return Draft{}, &PlaceError{}
		}
		for _, name := range in.Places {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			p, ok := cat.Resolve(context.Background(), name)
			if !ok {
				return Draft{}, &PlaceError{Name: name}
			}
			spec.Places = append(spec.Places, p)
		}
		if len(spec.Places) == 0 {
			return Draft{}, &PlaceError{}
		}
	}
	if len(spec.Templates) == 0 {
		spec.Templates = defaultTemplates(spec.Kind, spec.Condition)
	}
	if err := spec.Validate(); err != nil {
		return Draft{}, err
	}
	base.Prompt = spec.Label()
	if utf8.RuneCountInString(base.Prompt) > MaxPromptRunes {
		base.Prompt = string([]rune(base.Prompt)[:MaxPromptRunes])
	}
	base.CheckKind = spec.Kind
	base.CheckArgs = []byte(`{}`)
	base.Spec = spec.bytes()
	return base, nil
}

func subjectOf(text string) string {
	s := reMentionAny.ReplaceAllString(text, "")
	s = reClockWords.ReplaceAllString(s, "")
	replacer := strings.NewReplacer(
		"毎朝", "", "毎日", "", "毎週", "", "毎月", "", "毎年", "",
		"今夜", "", "明日", "", "今日", "", "朝", "",
		"覚えておいて", "", "覚えて", "", "知らせて", "", "教えて", "",
		"してほしい", "", "追加して", "", "通知に", "", "ときだけ", "",
		"リマインドして", "", "呼び出して", "", "呼び出すこと", "呼ぶ",
		"の天気", "", "の雨", "", "が豪雨", "", "豪雨", "",
	)
	s = replacer.Replace(s)
	s = strings.Trim(s, " 　にのをはが、,。！!？?")
	if s == "" {
		return "リマインド"
	}
	if utf8.RuneCountInString(s) > 40 {
		s = string([]rune(s)[:40])
	}
	return s
}
