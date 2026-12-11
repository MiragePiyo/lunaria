// Package window cuts a Discord history down to the current conversation.
package window

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Message is one Discord message in chronological order after Cut.
type Message struct {
	ID         string
	AuthorID   string
	AuthorName string
	Text       string
	At         time.Time
	ReplyTo    string
}

// Options controls the gap cut. Zero durations and a nil anaphora list pick
// the defaults from the design (30/60 minutes).
type Options struct {
	Soft      time.Duration
	Hard      time.Duration
	ShortTail int
	Anaphora  []string
	TriggerID string
}

// Result is the cut. Indexes refer to Ordered.
type Result struct {
	Ordered     []Message
	Start       int
	NeedLLM     bool
	Reason      string
	MustInclude []int
	Trigger     int
}

// DefaultAnaphora are the references that pull an earlier topic back in.
var DefaultAnaphora = []string{
	"さっき",
	"先ほど",
	"あの件",
	"あの話",
	"その件",
	"その話",
	"例の",
	"この前",
	"こないだ",
}

// Cut copies msgs, sorts them by time, and decides where the current
// conversation starts. The latest gap of at least Soft is the boundary:
// Hard or more is a hard cut, and the band between Soft and Hard asks a
// cheap model. Reply parents of the trigger are listed in MustInclude so a
// later gap cannot drop them.
func Cut(msgs []Message, opt Options) Result {
	opt = opt.norm()
	ordered := append([]Message(nil), msgs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].At.Before(ordered[j].At)
	})
	res := Result{Ordered: ordered, Reason: "no_gap"}
	if len(ordered) == 0 {
		return res
	}
	trigger := len(ordered) - 1
	if opt.TriggerID != "" {
		for i := range ordered {
			if ordered[i].ID == opt.TriggerID {
				trigger = i
				break
			}
		}
	}
	res.Trigger = trigger

	start, gap, found := latestSoftGap(ordered[:trigger+1], opt.Soft)
	switch {
	case !found:
		start = 0
		res.Reason = "no_gap"
	case gap >= opt.Hard:
		res.Reason = "hard_gap"
		tail := trigger - start + 1
		if tail < opt.ShortTail && hasAnaphora(ordered[trigger].Text, opt.Anaphora) {
			res.NeedLLM = true
			res.Reason = "anaphora"
		}
	default:
		res.NeedLLM = true
		res.Reason = "soft_gap"
	}
	if start < 0 {
		start = 0
	}
	if start > trigger {
		start = trigger
	}
	res.Start = start
	res.MustInclude = replyChain(ordered, trigger, start)
	return res
}

func (o Options) norm() Options {
	if o.Soft <= 0 {
		o.Soft = 30 * time.Minute
	}
	if o.Hard <= 0 {
		o.Hard = 60 * time.Minute
	}
	if o.ShortTail <= 0 {
		o.ShortTail = 5
	}
	if o.Anaphora == nil {
		o.Anaphora = DefaultAnaphora
	}
	return o
}

func latestSoftGap(msgs []Message, soft time.Duration) (start int, gap time.Duration, found bool) {
	start = -1
	for i := 1; i < len(msgs); i++ {
		g := msgs[i].At.Sub(msgs[i-1].At)
		if g < soft {
			continue
		}
		start = i
		gap = g
		found = true
	}
	return start, gap, found
}

func hasAnaphora(text string, words []string) bool {
	for _, w := range words {
		if w != "" && strings.Contains(text, w) {
			return true
		}
	}
	return false
}

// replyChain walks ReplyTo from the trigger, up to 10 hops, and returns
// indexes that sit before the cut so they stay in the window.
func replyChain(msgs []Message, trigger, start int) []int {
	const maxHops = 10
	byID := make(map[string]int, len(msgs))
	for i := range msgs {
		if msgs[i].ID != "" {
			byID[msgs[i].ID] = i
		}
	}
	var extra []int
	seen := map[int]bool{trigger: true}
	id := msgs[trigger].ReplyTo
	for hop := 0; hop < maxHops && id != ""; hop++ {
		idx, ok := byID[id]
		if !ok || seen[idx] {
			break
		}
		seen[idx] = true
		if idx < start {
			extra = append(extra, idx)
		}
		id = msgs[idx].ReplyTo
	}
	sort.Ints(extra)
	return extra
}

// Selected returns Ordered messages that belong in the prompt, in time order.
func (r Result) Selected() []Message {
	if len(r.Ordered) == 0 {
		return nil
	}
	keep := map[int]bool{}
	end := r.Trigger
	if end < 0 || end >= len(r.Ordered) {
		end = len(r.Ordered) - 1
	}
	for i := r.Start; i <= end; i++ {
		keep[i] = true
	}
	for _, i := range r.MustInclude {
		if i >= 0 && i < len(r.Ordered) {
			keep[i] = true
		}
	}
	out := make([]Message, 0, len(keep))
	for i := range r.Ordered {
		if keep[i] {
			out = append(out, r.Ordered[i])
		}
	}
	return out
}

// ApplyStart moves the cut when the window model names a valid index.
// Reply-chain messages stay included.
func (r Result) ApplyStart(start int) Result {
	if len(r.Ordered) == 0 {
		return r
	}
	if start < 0 {
		start = 0
	}
	if start > r.Trigger {
		start = r.Trigger
	}
	r.Start = start
	r.NeedLLM = false
	r.MustInclude = replyChain(r.Ordered, r.Trigger, start)
	return r
}

const maxLineRunes = 400

// FormatClock renders one line as [HH:MM name] text.
func FormatClock(at time.Time, name, text string, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	return fmt.Sprintf("[%s %s] %s", at.In(loc).Format("15:04"), cleanName(name), oneLine(text))
}

// FormatIndexed renders one line as [index HH:MM name] text.
// The index is the position in the fetched log, which the model echoes back.
func FormatIndexed(index int, at time.Time, name, text string, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	return fmt.Sprintf("[%d %s %s] %s", index, at.In(loc).Format("15:04"), cleanName(name), oneLine(text))
}

// Transcript renders the selected window with fetched-log indexes.
func Transcript(res Result, loc *time.Location) string {
	if len(res.Ordered) == 0 {
		return ""
	}
	keep := map[int]bool{}
	end := res.Trigger
	if end < 0 || end >= len(res.Ordered) {
		end = len(res.Ordered) - 1
	}
	for i := res.Start; i <= end; i++ {
		keep[i] = true
	}
	for _, i := range res.MustInclude {
		if i >= 0 && i < len(res.Ordered) {
			keep[i] = true
		}
	}
	var b strings.Builder
	for i, m := range res.Ordered {
		if !keep[i] {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(FormatIndexed(i, m.At, m.AuthorName, m.Text, loc))
	}
	return b.String()
}

func cleanName(name string) string {
	name = oneLine(name)
	name = strings.ReplaceAll(name, "]", "）")
	if name == "" {
		return "誰か"
	}
	return name
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= maxLineRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxLineRunes]) + "…"
}
