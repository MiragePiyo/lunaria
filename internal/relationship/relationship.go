// Package relationship derives how Lunaria addresses a member and clamps
// the small score changes a turn is allowed to make.
package relationship

import (
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	// Affinity runs from cold to close. The other scores run from none to full.
	MinAffinity = -100
	MaxAffinity = 100
	MaxUnit     = 100

	// StepCap is the largest change one interaction may propose.
	StepCap = 5
	// DailyCap is the largest absolute movement of one score in a local day.
	DailyCap = 15

	MaxImpression = 400
	MaxNickname   = 40
	MaxAddress    = 80
)

// Tier is the register derived from the scores. It is for the prompt only.
type Tier string

const (
	TierDearest Tier = "最親密"
	TierClose   Tier = "親密"
	TierNormal  Tier = "通常"
	TierWary    Tier = "呆れ・警戒"
	TierAverse  Tier = "嫌悪"
)

// Scores is one member's relationship. Zero values are the 通常 default.
type Scores struct {
	Affinity     int
	Trust        int
	Exasperation int
	Aversion     int
	Impression   string
	Nickname     string
	Address      string
}

// Delta is a proposed change. Reason is stored in the event log, not in chat.
type Delta struct {
	Affinity     int
	Trust        int
	Exasperation int
	Aversion     int
	Reason       string
}

// Spent is how far each score has already moved today, as absolute values.
type Spent struct {
	Affinity     int
	Trust        int
	Exasperation int
	Aversion     int
}

// Person is someone named in the volatile prompt.
type Person struct {
	Role   string
	ID     string
	Name   string
	Scores Scores
}

// Derive maps scores onto a register. Aversion wins, then exasperation or a
// clearly cold affinity, then the two close readings. Everything else,
// including a fresh member, is 通常.
//
// 最親密 is affinity ≥ 75 and trust ≥ 80, with aversion ≤ 10 and
// exasperation ≤ 15. 親密 stays at affinity ≥ 45 and trust ≥ 60, with
// aversion ≤ 20 and exasperation ≤ 30.
func Derive(s Scores) Tier {
	if s.Aversion >= 60 {
		return TierAverse
	}
	if s.Exasperation >= 55 || s.Affinity <= -30 {
		return TierWary
	}
	if s.Affinity >= 75 && s.Trust >= 80 && s.Aversion <= 10 && s.Exasperation <= 15 {
		return TierDearest
	}
	if s.Affinity >= 45 && s.Trust >= 60 && s.Aversion <= 20 && s.Exasperation <= 30 {
		return TierClose
	}
	return TierNormal
}

// ackLines は道具の前の一言。毎回同じ文にしない。
var ackLines = []string{
	"今見てあげますよ",
	"今見てあげる",
	"確認してきます",
	"調べてくる",
	"ちょっと待ってて",
}

var (
	ackMu   sync.Mutex
	ackLast = -1
)

// Ack is the one line sent before a tool run.
// It rotates through short variants and does not repeat the previous one.
// tier is unused; the line is the same set for every register.
func Ack(tier Tier) string {
	_ = tier
	ackMu.Lock()
	defer ackMu.Unlock()
	n := len(ackLines)
	i := rand.Intn(n)
	if ackLast >= 0 && n > 1 {
		i = rand.Intn(n - 1)
		if i >= ackLast {
			i++
		}
	}
	ackLast = i
	return ackLines[i]
}

// IsAck reports whether s is one of the pre-tool lines.
func IsAck(s string) bool {
	for _, line := range ackLines {
		if s == line {
			return true
		}
	}
	return false
}

// thinkLines は難しい問題に入る前の一言。毎回同じ文にしない。
var thinkLines = []string{
	"ちょっと考えるわね",
	"考えてみる",
	"少し頭を使うね",
	"ちょっと考えさせて",
	"解いてみるわ",
}

var (
	thinkMu   sync.Mutex
	thinkLast = -1
)

// Think はパズルや証明の前に出す一行。直前と同じ文にはしない。
func Think() string {
	thinkMu.Lock()
	defer thinkMu.Unlock()
	n := len(thinkLines)
	i := rand.Intn(n)
	if thinkLast >= 0 && n > 1 {
		i = rand.Intn(n - 1)
		if i >= thinkLast {
			i++
		}
	}
	thinkLast = i
	return thinkLines[i]
}

// IsThink はその一行が考える前の見本かどうか。
func IsThink(s string) bool {
	for _, line := range thinkLines {
		if s == line {
			return true
		}
	}
	return false
}

// Apply clamps a proposal to the step cap, the remaining daily budget, and
// the score bounds. The returned delta is what actually changed.
func Apply(cur Scores, delta Delta, spent Spent) (Scores, Delta, Spent) {
	next := cur
	var applied Delta
	next.Affinity, applied.Affinity, spent.Affinity = move(cur.Affinity, delta.Affinity, spent.Affinity, MinAffinity, MaxAffinity)
	next.Trust, applied.Trust, spent.Trust = move(cur.Trust, delta.Trust, spent.Trust, 0, MaxUnit)
	next.Exasperation, applied.Exasperation, spent.Exasperation = move(cur.Exasperation, delta.Exasperation, spent.Exasperation, 0, MaxUnit)
	next.Aversion, applied.Aversion, spent.Aversion = move(cur.Aversion, delta.Aversion, spent.Aversion, 0, MaxUnit)
	applied.Reason = strings.TrimSpace(delta.Reason)
	return next, applied, spent
}

// Zero reports that nothing moved.
func (d Delta) Zero() bool {
	return d.Affinity == 0 && d.Trust == 0 && d.Exasperation == 0 && d.Aversion == 0
}

// ClampScores forces admin-entered values into range and shortens free text.
func ClampScores(s Scores) Scores {
	s.Affinity = clamp(s.Affinity, MinAffinity, MaxAffinity)
	s.Trust = clamp(s.Trust, 0, MaxUnit)
	s.Exasperation = clamp(s.Exasperation, 0, MaxUnit)
	s.Aversion = clamp(s.Aversion, 0, MaxUnit)
	s.Impression = trimRunes(strings.TrimSpace(s.Impression), MaxImpression)
	s.Nickname = trimRunes(strings.TrimSpace(s.Nickname), MaxNickname)
	s.Address = trimRunes(strings.TrimSpace(s.Address), MaxAddress)
	return s
}

func move(cur, delta, spent, lo, hi int) (int, int, int) {
	want := clamp(delta, -StepCap, StepCap)
	room := DailyCap - spent
	if room < 0 {
		room = 0
	}
	want = clamp(want, -room, room)
	next := clamp(cur+want, lo, hi)
	applied := next - cur
	return next, applied, spent + abs(applied)
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func trimRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// Format renders tier, impression, and the address rule for the prompt.
// It does not include the numeric scores.
func Format(people ...Person) string {
	var b strings.Builder
	b.WriteString("内部メモ。段階名も数値も、キーと数字を並べた行も、text に写さない。呼称と文体だけに使う。\n")
	seen := map[string]bool{}
	for _, p := range people {
		if p.ID == "" || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		name := p.Name
		if name == "" {
			name = "誰か"
		}
		tier := Derive(p.Scores)
		fmt.Fprintf(&b, "%s %s\n", p.Role, name)
		fmt.Fprintf(&b, "- 段階: %s\n", tier)
		fmt.Fprintf(&b, "- 印象: %s\n", orNone(p.Scores.Impression))
		fmt.Fprintf(&b, "- あだ名: %s\n", orNone(p.Scores.Nickname))
		fmt.Fprintf(&b, "- 呼称: %s\n", AddressRule(name, p.Scores, tier))
	}
	return strings.TrimSpace(b.String())
}

// AddressRule is the nickname and register instruction for one member.
func AddressRule(name string, s Scores, tier Tier) string {
	if strings.TrimSpace(s.Address) != "" {
		return strings.TrimSpace(s.Address)
	}
	switch tier {
	case TierDearest:
		if nick := strings.TrimSpace(s.Nickname); nick != "" {
			return nick + "、または" + name + "の呼び捨て。タメ口。さん付けは使わない"
		}
		return name + "の呼び捨て。タメ口。あだ名があればそれを優先する"
	case TierClose:
		if nick := strings.TrimSpace(s.Nickname); nick != "" {
			return nick + "、または" + name + "さん。近いときは呼び捨てや「あんた」も可"
		}
		return name + "さん。近いときは呼び捨てや「あんた」も可"
	case TierAverse:
		return name + "さんで固定。あだ名や砕けた呼び方は使わない"
	default:
		return name + "さん"
	}
}

func orNone(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "（なし）"
	}
	return s
}

const (
	// OtherCap is how many other members the comparative memo may list.
	OtherCap             = 15
	otherImpressionRunes = 80
	otherBlockRunes      = 1400
)

// Tendency is a qualitative reading of the scores. It never includes numbers
// or the internal stage names.
func Tendency(s Scores) string {
	switch Derive(s) {
	case TierDearest, TierClose:
		return "近い"
	case TierWary:
		if s.Exasperation >= 55 {
			return "少し呆れている"
		}
		return "警戒している"
	case TierAverse:
		return "距離がある"
	default:
		return "ふつう"
	}
}

// Known is one other member who already has a relationship row.
type Known struct {
	ID     string
	Name   string
	Scores Scores
}

// Event is one stored score change. The nightly impression writer reads it.
type Event struct {
	Reason       string
	Affinity     int
	Trust        int
	Exasperation int
	Aversion     int
}

// PickOthers chooses a compact set of other members for comparative questions.
// Recent channel speakers come first, then known members with a stored
// impression or a non-neutral reading. The current speaker is left out.
func PickOthers(speakerID string, recent []Known, known []Known, cap int) []Known {
	if cap <= 0 {
		cap = OtherCap
	}
	byID := map[string]Known{}
	for _, p := range known {
		if p.ID == "" {
			continue
		}
		byID[p.ID] = p
	}
	seen := map[string]bool{}
	if speakerID != "" {
		seen[speakerID] = true
	}
	var out []Known
	fill := func(p Known) Known {
		if stored, ok := byID[p.ID]; ok {
			if strings.TrimSpace(p.Name) == "" {
				p.Name = stored.Name
			}
			p.Scores = stored.Scores
		}
		return p
	}
	for _, p := range recent {
		if len(out) >= cap {
			return out
		}
		if p.ID == "" || seen[p.ID] {
			continue
		}
		if _, ok := byID[p.ID]; !ok {
			continue
		}
		seen[p.ID] = true
		out = append(out, fill(p))
	}
	for _, p := range known {
		if len(out) >= cap {
			return out
		}
		if p.ID == "" || seen[p.ID] {
			continue
		}
		if strings.TrimSpace(p.Scores.Impression) == "" && Derive(p.Scores) == TierNormal {
			continue
		}
		seen[p.ID] = true
		out = append(out, p)
	}
	return out
}

// FormatOthers renders a compact internal memo of other members.
// Numbers and internal stage names are omitted.
func FormatOthers(people []Known) string {
	if len(people) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("ほかのメンバー。内部メモ。数値も段階の名前も台詞に写さない。比較や軽い不満を聞かれたときの材料にする。\n")
	for _, p := range people {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = "誰か"
		}
		fmt.Fprintf(&b, "- %s: %s。%s\n", name, Tendency(p.Scores), clipRunes(orNone(p.Scores.Impression), otherImpressionRunes))
		if utf8.RuneCountInString(b.String()) >= otherBlockRunes {
			break
		}
	}
	return strings.TrimSpace(clipRunes(b.String(), otherBlockRunes))
}

func clipRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
