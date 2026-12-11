package bootstrap

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/schema"
)

const profileModel = "deepseek-v4.1-flash"

// privateLife drops facts that are not hobbies, games, interests, speech, or a preferred name.
var privateLife = regexp.MustCompile(`無職|退職|就職|転職|仕事|勤務|会社|バイト|アルバイト|給料|年収|収入|借金|貯金|家賃|学校|大学|高校|中学|小学|成績|受験|授業|卒業|診断|病名|病院|通院|体調|入院|アレルギー|持病|家族|両親|父親|母親|父|母|兄|姉|弟|妹|息子|娘|彼氏|彼女|恋人|結婚|離婚|浮気|住所|〒|在住|出身|実家|引っ越|本名|リアルネーム|年齢|生年月日|歳|免許|妊娠|出産|電話|メールアドレス|エロ|セックス|性的|ヌード|裸|おっぱい|ちんこ|まんこ|フェラ|アンチ|嫌い|クソ|くそ|死ね|殺す|ビッチ|[A-Z0-9._%+\-]+@[A-Z0-9.\-]+\.[A-Z]{2,}|\d{2,4}-\d{2,4}-\d{3,4}`)

// oneOff drops plans and single events even when the model lists two weeks.
var oneOff = regexp.MustCompile(`になったら|になった|する予定|つもり`)

const profileSystem = `発言だけを材料に、その人の安定した特徴を日本語でJSONにしてください。形式は {"facts":[{"fact":"...","weeks":["2026-W45","2026-W47"]}]} だけ。
各 fact は40字以内。残してよいのは次だけです。趣味、遊ぶゲーム、興味のあること、口癖や話し方、呼ばれたい名前。
weeks には、その事実の根拠になった発言の週だけを入れる。週の表記は発言の先頭 [YYYY-Www] と同じ。1週しか根拠がなければ入れない。
「〜になったら」「〜になった」のような一度きりの予定や出来事は入れない。
呼び方は、本人がそう呼んでほしいと言ったとき、または他の人が繰り返しその呼び方で呼んでいるときだけ。表示名やユーザー名そのものは呼び方にしない。他の人の名前やユーザー名への言及は、この人の事実にしない。
仕事、雇用、学校、成績、健康、お金、家族、恋愛、住所、場所、本名、年齢、免許、退職、引越し、性的な内容、人や店やブランドへのアンチや悪口、下品な口癖は入れない。
推測で埋めない。材料が足りなければ facts は空配列。`

// ProfileRequest is the DeepSeek call: json_object, no temperature, thinking off.
func ProfileRequest(displayName string, lines []string) llm.Request {
	var b strings.Builder
	fmt.Fprintf(&b, "ユーザー名: %s\n発言:\n", strings.TrimSpace(displayName))
	n := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if n > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
		n += utf8.RuneCountInString(line)
		if n >= 12000 {
			break
		}
	}
	return llm.Request{
		Kind:       "bootstrap",
		Messages:   []llm.Message{{Role: "system", Content: profileSystem}, {Role: "user", Content: b.String()}},
		MaxTokens:  800,
		JSONObject: true,
		Model:      profileModel,
		Effort:     "none",
		EffortSet:  true,
	}
}

// ModelSummarizer calls the shared LLM client.
// Session is the x-opencode-session for this run. One id for every member is enough.
// MinWeeks drops a fact evidenced in fewer distinct weeks. Zero means the default.
type ModelSummarizer struct {
	Client   *llm.Client
	Session  string
	MinWeeks int
}

// NewSessionID is one OpenCode session for a whole bootstrap run.
func NewSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "bootstrap"
	}
	return "bootstrap-" + hex.EncodeToString(b[:])
}

func (m ModelSummarizer) Summarize(ctx context.Context, displayName string, lines []string) ([]string, llm.Usage, error) {
	if m.Client == nil {
		return nil, llm.Usage{}, fmt.Errorf("no llm client")
	}
	req := ProfileRequest(displayName, lines)
	req.Session = m.Session
	if req.Session == "" {
		req.Session = "bootstrap"
	}
	res, err := m.Client.Complete(ctx, req)
	if err != nil {
		return nil, llm.Usage{}, err
	}
	parsed, err := ParseFacts(res.Content)
	if err != nil {
		return nil, res.Usage, err
	}
	return stableFacts(parsed, m.MinWeeks), res.Usage, nil
}

// evidence is one model fact and the weeks that support it.
type evidence struct {
	Text  string
	Weeks []string
}

// ParseFacts reads {"facts":[{"fact","weeks"}]} and also a bare string list.
func ParseFacts(raw string) ([]evidence, error) {
	obj, err := schema.JSONObject(raw)
	if err != nil {
		return nil, err
	}
	var wire struct {
		Facts json.RawMessage `json:"facts"`
	}
	if err := json.Unmarshal(obj, &wire); err != nil {
		return nil, err
	}
	trim := bytesTrim(wire.Facts)
	if trim == "" || trim == "null" {
		return nil, nil
	}
	var objs []struct {
		Fact  string   `json:"fact"`
		Weeks []string `json:"weeks"`
	}
	if err := json.Unmarshal([]byte(trim), &objs); err == nil {
		out := make([]evidence, 0, len(objs))
		for _, o := range objs {
			out = append(out, evidence{Text: o.Fact, Weeks: o.Weeks})
		}
		return out, nil
	}
	var strs []string
	if err := json.Unmarshal([]byte(trim), &strs); err != nil {
		return nil, err
	}
	out := make([]evidence, 0, len(strs))
	for _, s := range strs {
		out = append(out, evidence{Text: s})
	}
	return out, nil
}

func bytesTrim(b []byte) string {
	return strings.TrimSpace(string(b))
}

// stableFacts keeps facts evidenced in at least minWeeks distinct weeks.
func stableFacts(facts []evidence, minWeeks int) []string {
	if minWeeks <= 0 {
		minWeeks = DefaultMinWeeks
	}
	out := make([]string, 0, len(facts))
	for _, fact := range facts {
		text := cleanFact(fact.Text)
		if text == "" || oneOff.MatchString(text) || distinctWeeks(fact.Weeks) < minWeeks {
			continue
		}
		out = append(out, text)
	}
	return out
}

func distinctWeeks(weeks []string) int {
	seen := map[string]struct{}{}
	for _, w := range weeks {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		seen[w] = struct{}{}
	}
	return len(seen)
}

func filterFacts(facts []string, self string, others []string) []string {
	out := make([]string, 0, len(facts))
	seen := map[string]struct{}{}
	for _, fact := range facts {
		fact = cleanFact(fact)
		if fact == "" || privateLife.MatchString(fact) || oneOff.MatchString(fact) || utf8.RuneCountInString(fact) > 80 {
			continue
		}
		if dropNickname(fact, self, others) {
			continue
		}
		key := normFact(fact)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, fact)
		if len(out) == maxFacts {
			break
		}
	}
	return out
}

func dropNickname(fact, self string, others []string) bool {
	if isNicknameFact(fact) && sameHandle(nicknameOf(fact), self) {
		return true
	}
	return mentionsOther(fact, others)
}

func isNicknameFact(s string) bool {
	return strings.Contains(s, "呼び方") || strings.Contains(s, "呼ばれ")
}

func nicknameOf(s string) string {
	if i := strings.Index(s, "と呼ば"); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	if i := strings.LastIndex(s, "は"); i >= 0 && i+len("は") < len(s) {
		return strings.TrimSpace(s[i+len("は"):])
	}
	return strings.TrimSpace(s)
}

func mentionsOther(fact string, others []string) bool {
	low := strings.ToLower(fact)
	for _, name := range others {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if isNicknameFact(fact) && sameHandle(nicknameOf(fact), name) {
			return true
		}
		if utf8.RuneCountInString(name) >= 3 && strings.Contains(low, strings.ToLower(name)) {
			return true
		}
	}
	return false
}

func sameHandle(a, b string) bool {
	a, b = normHandle(a), normHandle(b)
	return a != "" && a == b
}

func normHandle(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Trim(s, "_.-")
	s = strings.ReplaceAll(s, "_", "")
	return s
}

func cleanFact(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "・•*- \t")
	return strings.TrimSpace(s)
}
