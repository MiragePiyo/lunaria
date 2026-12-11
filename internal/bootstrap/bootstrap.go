// Package bootstrap builds the first member notes from Discord history.
// It only adds facts. It does not overwrite or delete existing notes.
package bootstrap

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/text"
)

const (
	DefaultPerMember = 300
	DefaultLookback  = 90 * 24 * time.Hour
	DefaultMinMsgs   = 20
	DefaultMinWeeks  = 2
	DefaultCostCap   = 0.10
	pageSize         = 100
	maxFacts         = 12
)

// Channel is one guild text channel.
type Channel struct {
	ID   string
	Name string
}

// Mention is a user ping carried on a message.
type Mention struct {
	ID   string
	Name string
}

// Msg is one guild message. Bots are kept for context and skipped as members.
type Msg struct {
	ID         string
	ChannelID  string
	AuthorID   string
	AuthorName string
	Bot        bool
	At         time.Time
	Text       string
	ReplyTo    string
	Reply      *Msg
	Mentions   []Mention
}

// History reads guild channels and message pages. Pages are newest first.
type History interface {
	Channels(ctx context.Context, guildID string) ([]Channel, error)
	Page(ctx context.Context, channelID, before string, limit int) ([]Msg, error)
}

// Summarizer turns one member's lines into short facts.
type Summarizer interface {
	Summarize(ctx context.Context, displayName string, lines []string) (facts []string, usage llm.Usage, err error)
}

// Notes reads and appends member memos.
type Notes interface {
	Existing(ctx context.Context, memberID string) ([]string, error)
	UpsertMember(ctx context.Context, discordID, displayName string) error
	Insert(ctx context.Context, memberID string, bodies []string) error
}

// Options is one bootstrap run.
type Options struct {
	GuildID    string
	Channels   []string
	PerMember  int
	Lookback   time.Duration
	MinMsgs    int
	CostCap    float64
	InPerM     float64
	OutPerM    float64
	Apply      bool
	Now        time.Time
	PagePause  time.Duration
	ModelPause time.Duration
	Sleep      func(time.Duration)
	Out        io.Writer
	History    History
	Model      Summarizer
	Notes      Notes
}

// Report is the printed outcome.
type Report struct {
	Considered int
	Added      int
	Duplicate  int
	CostUSD    float64
	Stopped    string
}

type memberLines struct {
	id    string
	name  string
	at    time.Time
	lines []line
}

type line struct {
	id   string
	at   time.Time
	text string
}

// corpus is everything collected for one guild: member lines, and the channel
// log used to show who a sampled line was answering.
type corpus struct {
	members map[string]*memberLines
	channel map[string][]Msg
	byID    map[string]Msg
	names   map[string]string
}

// Run collects history, asks for facts, and writes only new ones when Apply is set.
func Run(ctx context.Context, opt Options) (Report, error) {
	if opt.History == nil || opt.Model == nil || opt.Notes == nil {
		return Report{}, fmt.Errorf("bootstrap is missing a dependency")
	}
	if strings.TrimSpace(opt.GuildID) == "" {
		return Report{}, fmt.Errorf("guild id is empty")
	}
	if opt.PerMember <= 0 {
		opt.PerMember = DefaultPerMember
	}
	if opt.Lookback <= 0 {
		opt.Lookback = DefaultLookback
	}
	if opt.MinMsgs <= 0 {
		opt.MinMsgs = DefaultMinMsgs
	}
	if opt.CostCap <= 0 {
		opt.CostCap = DefaultCostCap
	}
	if opt.Now.IsZero() {
		opt.Now = time.Now()
	}
	if opt.Out == nil {
		opt.Out = io.Discard
	}
	got, err := collect(ctx, opt)
	if err != nil {
		return Report{}, err
	}
	members := got.members
	ids := make([]string, 0, len(members))
	for id := range members {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var rep Report
	for _, id := range ids {
		m := members[id]
		if len(m.lines) < opt.MinMsgs {
			fmt.Fprintf(opt.Out, "skip %s %s messages=%d (under %d)\n", m.id, m.name, len(m.lines), opt.MinMsgs)
			continue
		}
		rep.Considered++
		sampled := sampleLines(m.lines, opt.PerMember)
		texts := make([]string, len(sampled))
		for i, ln := range sampled {
			texts[i] = formatPromptLine(ln)
		}
		est := estimateCost(texts, opt.InPerM, opt.OutPerM)
		if rep.CostUSD+est > opt.CostCap {
			rep.Stopped = "cost cap"
			fmt.Fprintf(opt.Out, "stop cost cap spent=$%.4f next~$%.4f cap=$%.4f\n", rep.CostUSD, est, opt.CostCap)
			break
		}
		facts, usage, skipped, err := takeSummary(ctx, opt, &rep, m.id, m.name, texts)
		if err != nil {
			return rep, err
		}
		if skipped {
			if rep.CostUSD >= opt.CostCap {
				rep.Stopped = "cost cap"
				fmt.Fprintf(opt.Out, "stop cost cap spent=$%.4f cap=$%.4f\n", rep.CostUSD, opt.CostCap)
				break
			}
			continue
		}
		spent := tokenCost(usage, opt.InPerM, opt.OutPerM)
		facts = filterFacts(facts, m.name, otherNames(members, m.id))
		existing, err := opt.Notes.Existing(ctx, m.id)
		if err != nil {
			return rep, err
		}
		have := map[string]struct{}{}
		for _, body := range existing {
			have[normFact(body)] = struct{}{}
		}
		var fresh []string
		var dups int
		seen := map[string]struct{}{}
		for _, fact := range facts {
			key := normFact(fact)
			if key == "" {
				continue
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			if _, ok := have[key]; ok {
				dups++
				fmt.Fprintf(opt.Out, "  dup %s\n", fact)
				continue
			}
			fresh = append(fresh, fact)
		}
		rep.Duplicate += dups
		mode := "dry-run"
		if opt.Apply {
			mode = "apply"
		}
		fmt.Fprintf(opt.Out, "%s %s %s messages=%d tokens=%d/%d cost=$%.4f\n", mode, m.id, m.name, len(texts), usage.PromptTokens, usage.CompletionTokens, spent)
		for _, fact := range fresh {
			fmt.Fprintf(opt.Out, "  + %s\n", fact)
		}
		if opt.Apply {
			if err := opt.Notes.UpsertMember(ctx, m.id, m.name); err != nil {
				return rep, err
			}
			if len(fresh) > 0 {
				if err := opt.Notes.Insert(ctx, m.id, fresh); err != nil {
					return rep, err
				}
			}
		}
		rep.Added += len(fresh)
		if rep.CostUSD >= opt.CostCap {
			rep.Stopped = "cost cap"
			fmt.Fprintf(opt.Out, "stop cost cap spent=$%.4f cap=$%.4f\n", rep.CostUSD, opt.CostCap)
			break
		}
		pause(opt, opt.ModelPause)
	}
	fmt.Fprintf(opt.Out, "considered=%d add=%d duplicate=%d cost=$%.4f apply=%v\n", rep.Considered, rep.Added, rep.Duplicate, rep.CostUSD, opt.Apply)
	if !opt.Apply {
		fmt.Fprintln(opt.Out, "dry-run: wrote nothing")
	}
	return rep, nil
}

// takeSummary asks once, and on a parse or model error asks one more time.
// A second failure skips that member. The returned usage is the successful call.
// Every attempt's cost is added to the report. A canceled context still stops the run.
func takeSummary(ctx context.Context, opt Options, rep *Report, id, name string, texts []string) ([]string, llm.Usage, bool, error) {
	var last error
	for try := 1; try <= 2; try++ {
		facts, usage, err := opt.Model.Summarize(ctx, name, texts)
		rep.CostUSD += tokenCost(usage, opt.InPerM, opt.OutPerM)
		if err == nil {
			return facts, usage, false, nil
		}
		last = err
		slog.Warn("bootstrap summarize", "member", id, "try", try, "err", err)
		if ctx.Err() != nil {
			return nil, llm.Usage{}, false, err
		}
	}
	fmt.Fprintf(opt.Out, "skip %s %s summarize: %v\n", id, name, last)
	return nil, llm.Usage{}, true, nil
}

func otherNames(members map[string]*memberLines, self string) []string {
	var out []string
	for id, m := range members {
		if id == self || m == nil {
			continue
		}
		name := strings.TrimSpace(m.name)
		if name == "" || name == id {
			continue
		}
		out = append(out, name)
	}
	return out
}

// sampleLines takes an even share from each ISO week, newest first inside a week.
// The result is oldest first so the prompt reads across the lookback.
func sampleLines(in []line, limit int) []line {
	if len(in) == 0 {
		return nil
	}
	groups := map[string][]line{}
	var keys []string
	for _, ln := range in {
		k := weekKey(ln.at)
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], ln)
	}
	sort.Strings(keys)
	for _, k := range keys {
		sort.Slice(groups[k], func(i, j int) bool { return groups[k][i].at.After(groups[k][j].at) })
	}
	if limit <= 0 || len(in) <= limit {
		return chronological(flatten(keys, groups))
	}
	quota := map[string]int{}
	base := limit / len(keys)
	extra := limit % len(keys)
	if base == 0 {
		for _, i := range spreadWeeks(len(keys), limit) {
			quota[keys[i]] = 1
		}
	} else {
		for i, k := range keys {
			quota[k] = base
			if i >= len(keys)-extra {
				quota[k]++
			}
		}
	}
	var picked []line
	leftover := 0
	for _, k := range keys {
		n := quota[k]
		if n > len(groups[k]) {
			leftover += n - len(groups[k])
			n = len(groups[k])
		}
		picked = append(picked, groups[k][:n]...)
		groups[k] = groups[k][n:]
	}
	for leftover > 0 {
		moved := false
		for _, k := range keys {
			if leftover == 0 || len(groups[k]) == 0 {
				continue
			}
			picked = append(picked, groups[k][0])
			groups[k] = groups[k][1:]
			leftover--
			moved = true
		}
		if !moved {
			break
		}
	}
	return chronological(picked)
}

func spreadWeeks(n, limit int) []int {
	if limit >= n {
		idx := make([]int, n)
		for i := range idx {
			idx[i] = i
		}
		return idx
	}
	if limit <= 1 {
		if n == 0 {
			return nil
		}
		return []int{n - 1}
	}
	idx := make([]int, 0, limit)
	prev := -1
	for i := 0; i < limit; i++ {
		at := i * (n - 1) / (limit - 1)
		if at == prev {
			continue
		}
		prev = at
		idx = append(idx, at)
	}
	return idx
}

func flatten(keys []string, groups map[string][]line) []line {
	var out []line
	for _, k := range keys {
		out = append(out, groups[k]...)
	}
	return out
}

func chronological(in []line) []line {
	out := append([]line(nil), in...)
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out
}

func weekKey(t time.Time) string {
	y, w := t.ISOWeek()
	return fmt.Sprintf("%04d-W%02d", y, w)
}

func formatPromptLine(ln line) string {
	return fmt.Sprintf("[%s %s] %s", weekKey(ln.at), ln.at.UTC().Format("2006-01-02"), strings.TrimSpace(ln.text))
}

func collect(ctx context.Context, opt Options) (*corpus, error) {
	channels, err := opt.History.Channels(ctx, opt.GuildID)
	if err != nil {
		return nil, err
	}
	only := map[string]struct{}{}
	for _, id := range opt.Channels {
		id = strings.TrimSpace(id)
		if id != "" {
			only[id] = struct{}{}
		}
	}
	cutoff := opt.Now.Add(-opt.Lookback)
	got := &corpus{
		members: map[string]*memberLines{},
		channel: map[string][]Msg{},
		byID:    map[string]Msg{},
		names:   map[string]string{},
	}
	for _, ch := range channels {
		if len(only) > 0 {
			if _, ok := only[ch.ID]; !ok {
				continue
			}
		}
		before := ""
		for {
			page, err := opt.History.Page(ctx, ch.ID, before, pageSize)
			if err != nil {
				fmt.Fprintf(opt.Out, "skip channel %s %s err=%v\n", ch.ID, ch.Name, err)
				break
			}
			if len(page) == 0 {
				break
			}
			oldest := page[0].At
			stop := false
			for _, msg := range page {
				if msg.At.Before(oldest) || oldest.IsZero() {
					oldest = msg.At
				}
				inWindow := msg.At.IsZero() || !msg.At.Before(cutoff)
				if !inWindow {
					stop = true
				}
				got.remember(msg, inWindow)
			}
			next := page[len(page)-1].ID
			if stop || len(page) < pageSize || next == "" || next == before {
				break
			}
			before = next
			pause(opt, opt.PagePause)
		}
	}
	for id, list := range got.channel {
		sort.Slice(list, func(i, j int) bool {
			if list[i].At.Equal(list[j].At) {
				return list[i].ID < list[j].ID
			}
			return list[i].At.Before(list[j].At)
		})
		got.channel[id] = list
	}
	return got, nil
}

func (c *corpus) remember(msg Msg, inWindow bool) {
	if c == nil {
		return
	}
	if msg.Reply != nil {
		snap := *msg.Reply
		snap.Text = strings.TrimSpace(text.RedactSecrets(snap.Text))
		snap.Reply = nil
		if snap.ID != "" && snap.Text != "" {
			if _, ok := c.byID[snap.ID]; !ok {
				c.byID[snap.ID] = snap
			}
			c.noteName(snap.AuthorID, snap.AuthorName)
		}
	}
	body := strings.TrimSpace(text.RedactSecrets(msg.Text))
	if body == "" || msg.ID == "" {
		return
	}
	msg.Text = body
	msg.Reply = nil
	for _, mn := range msg.Mentions {
		c.noteName(mn.ID, mn.Name)
	}
	if _, ok := c.byID[msg.ID]; !ok || inWindow {
		c.byID[msg.ID] = msg
	}
	if !inWindow {
		return
	}
	c.channel[msg.ChannelID] = append(c.channel[msg.ChannelID], msg)
	c.noteName(msg.AuthorID, msg.AuthorName)
	if msg.Bot || msg.AuthorID == "" {
		return
	}
	slot := c.members[msg.AuthorID]
	if slot == nil {
		slot = &memberLines{id: msg.AuthorID}
		c.members[msg.AuthorID] = slot
	}
	if msg.At.After(slot.at) && strings.TrimSpace(msg.AuthorName) != "" {
		slot.name = strings.TrimSpace(msg.AuthorName)
		slot.at = msg.At
	}
	if slot.name == "" {
		slot.name = msg.AuthorID
	}
	slot.lines = append(slot.lines, line{id: msg.ID, at: msg.At, text: body})
}

func (c *corpus) noteName(id, name string) {
	name = strings.TrimSpace(name)
	if id == "" || name == "" {
		return
	}
	if _, ok := c.names[id]; !ok {
		c.names[id] = name
	}
}

func pause(opt Options, d time.Duration) {
	if opt.Sleep == nil || d <= 0 {
		return
	}
	opt.Sleep(d)
}

func estimateCost(lines []string, inPerM, outPerM float64) float64 {
	n := 400
	for _, line := range lines {
		n += utf8.RuneCountInString(line)/2 + 1
	}
	return tokenCost(llm.Usage{PromptTokens: n, CompletionTokens: 800}, inPerM, outPerM)
}

func tokenCost(usage llm.Usage, inPerM, outPerM float64) float64 {
	return float64(usage.PromptTokens)/1e6*inPerM + float64(usage.CompletionTokens)/1e6*outPerM
}

// normFact collapses whitespace so the same memo is not stored twice.
func normFact(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
