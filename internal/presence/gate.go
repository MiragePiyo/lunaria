// Package presence decides whether a Discord message is worth a model call.
// Most messages stop here. Affinity-based joining is intentionally absent.
package presence

import (
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	KindIgnore       = "ignore"
	KindDirect       = "direct"
	KindMention      = "mention"
	KindContinuation = "continuation"
)

// Incoming is one channel message, already stripped of secrets.
type Incoming struct {
	ChannelID       string
	ParentID        string
	AuthorID        string
	AuthorBot       bool
	Content         string
	MentionedBot    bool
	ReplyToBot      bool
	ReplyToAuthorID string
	MentionedOthers bool
	At              time.Time
}

// Verdict is the prefilter result. Kind ignore never calls a model.
// Reason is a short skip or accept label for the log.
type Verdict struct {
	Kind   string
	Reason string
}

// Config is the code-side limits. Zero durations and caps get defaults.
type Config struct {
	Allowed         map[string]struct{}
	Names           []string
	Window          time.Duration
	CapWindow       time.Duration
	ChannelCap      int
	UserCap         int
	MentionCooldown time.Duration
	Now             func() time.Time
}

// Gate is safe for concurrent Classify calls.
type Gate struct {
	allowed         map[string]struct{}
	names           []string
	window          time.Duration
	capWindow       time.Duration
	channelCap      int
	userCap         int
	mentionCooldown time.Duration
	now             func() time.Time

	mu   sync.Mutex
	wins map[string]time.Time
	hits []hit
	cool map[string]time.Time
}

type hit struct {
	at      time.Time
	channel string
	user    string
}

// New builds a gate. ルナリア and lunaria are always names.
func New(cfg Config) *Gate {
	if cfg.Window <= 0 {
		cfg.Window = 3 * time.Minute
	}
	if cfg.CapWindow <= 0 {
		cfg.CapWindow = 10 * time.Minute
	}
	if cfg.ChannelCap <= 0 {
		cfg.ChannelCap = 12
	}
	if cfg.UserCap <= 0 {
		cfg.UserCap = 8
	}
	if cfg.MentionCooldown <= 0 {
		cfg.MentionCooldown = 15 * time.Minute
	}
	return &Gate{
		allowed:         cfg.Allowed,
		names:           withDefaultNames(cfg.Names),
		window:          cfg.Window,
		capWindow:       cfg.CapWindow,
		channelCap:      cfg.ChannelCap,
		userCap:         cfg.UserCap,
		mentionCooldown: cfg.MentionCooldown,
		now:             cfg.Now,
		wins:            map[string]time.Time{},
		cool:            map[string]time.Time{},
	}
}

// Classify applies channel, bot, name, window, cooldown, and frequency rules.
// A returned mention or continuation has already consumed one cap slot.
func (g *Gate) Classify(in Incoming) Verdict {
	if g == nil {
		return Verdict{Kind: KindIgnore}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if in.AuthorBot || in.AuthorID == "" {
		return Verdict{Kind: KindIgnore, Reason: "bot"}
	}
	if !g.allowedChannel(in.ChannelID, in.ParentID) {
		return Verdict{Kind: KindIgnore, Reason: "channel"}
	}
	at := in.At
	if at.IsZero() {
		at = g.nowLocked()
	}
	// メンションと、彼女自身のメッセージへの返信は名前呼び出しと同じで、窓もクールダウンも見ない。
	if in.MentionedBot {
		return Verdict{Kind: KindDirect, Reason: "discord mention"}
	}
	if in.ReplyToBot {
		return Verdict{Kind: KindDirect, Reason: "reply to her"}
	}
	directed, mentioned := nameUse(in.Content, g.names)
	if directed {
		return Verdict{Kind: KindDirect, Reason: "name"}
	}
	if addressingSomeoneElse(in) {
		delete(g.wins, pair(in.ChannelID, in.AuthorID))
		return Verdict{Kind: KindIgnore, Reason: "other"}
	}
	// 続きの窓は彼女が最後に送った時刻から。名前が入っていても、開いているあいだは言及のクールダウンより先。
	if until, ok := g.wins[pair(in.ChannelID, in.AuthorID)]; ok && at.Before(until) {
		if g.overCap(in.ChannelID, in.AuthorID, at) {
			return Verdict{Kind: KindIgnore, Reason: "cap"}
		}
		g.note(in.ChannelID, in.AuthorID, at)
		return Verdict{Kind: KindContinuation, Reason: "window"}
	}
	delete(g.wins, pair(in.ChannelID, in.AuthorID))
	if mentioned {
		if until, ok := g.cool[pair(in.ChannelID, in.AuthorID)]; ok && at.Before(until) {
			return Verdict{Kind: KindIgnore, Reason: "cooldown"}
		}
		if g.overCap(in.ChannelID, in.AuthorID, at) {
			return Verdict{Kind: KindIgnore, Reason: "cap"}
		}
		g.note(in.ChannelID, in.AuthorID, at)
		return Verdict{Kind: KindMention, Reason: "name mention"}
	}
	return Verdict{Kind: KindIgnore, Reason: "outside window"}
}

// NoteReply は、彼女が送った時刻から続きの窓を開く。期限はその時刻に窓の長さを足したもの。
func (g *Gate) NoteReply(channelID, authorID string) {
	if g == nil || channelID == "" || authorID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.wins[pair(channelID, authorID)] = g.nowLocked().Add(g.window)
}

// NoteMention starts the mere-mention cooldown after she actually answered one.
func (g *Gate) NoteMention(channelID, authorID string) {
	if g == nil || channelID == "" || authorID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cool[pair(channelID, authorID)] = g.nowLocked().Add(g.mentionCooldown)
}

// Close ends the continuation window, for a topic change or a rejected follow-up.
func (g *Gate) Close(channelID, authorID string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.wins, pair(channelID, authorID))
}

func addressingSomeoneElse(in Incoming) bool {
	if in.ReplyToAuthorID != "" && !in.ReplyToBot {
		return true
	}
	return in.MentionedOthers
}

func (g *Gate) allowedChannel(channelID, parentID string) bool {
	if len(g.allowed) == 0 {
		return false
	}
	if _, ok := g.allowed[channelID]; ok {
		return true
	}
	if parentID == "" {
		return false
	}
	_, ok := g.allowed[parentID]
	return ok
}

func (g *Gate) overCap(channelID, authorID string, at time.Time) bool {
	g.prune(at)
	ch, user := 0, 0
	for _, h := range g.hits {
		if h.channel == channelID {
			ch++
		}
		if h.user == authorID {
			user++
		}
	}
	return ch >= g.channelCap || user >= g.userCap
}

func (g *Gate) note(channelID, authorID string, at time.Time) {
	g.hits = append(g.hits, hit{at: at, channel: channelID, user: authorID})
}

func (g *Gate) prune(at time.Time) {
	cut := at.Add(-g.capWindow)
	kept := g.hits[:0]
	for _, h := range g.hits {
		if h.at.After(cut) {
			kept = append(kept, h)
		}
	}
	g.hits = kept
	for k, until := range g.wins {
		if !at.Before(until) {
			delete(g.wins, k)
		}
	}
	for k, until := range g.cool {
		if !at.Before(until) {
			delete(g.cool, k)
		}
	}
}

func (g *Gate) nowLocked() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

func pair(channelID, authorID string) string {
	return channelID + "\x00" + authorID
}

func withDefaultNames(extra []string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		key := fold(s)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, s)
	}
	add("ルナリア")
	add("lunaria")
	for _, s := range extra {
		add(s)
	}
	return out
}

// nameUse reports a directed instruction and any name hit.
// 「ルナリア、自己紹介して」 is directed. 「ルナリアってDeepSeekで動いてる」 is only a mention.
func nameUse(content string, names []string) (directed, mentioned bool) {
	for _, name := range names {
		idx := indexFold(content, name)
		if idx < 0 {
			continue
		}
		mentioned = true
		if isDirected(content, name, idx) {
			directed = true
		}
	}
	return directed, mentioned
}

func isDirected(content, name string, byteIdx int) bool {
	after := content[byteIdx+len(name):]
	if particleAfter(after) {
		return false
	}
	before := content[:byteIdx]
	trimmedBefore := strings.TrimRight(before, " \t\n\r　")
	atBoundary := trimmedBefore == "" || strings.HasSuffix(before, " ") || strings.HasSuffix(before, "　") || strings.HasSuffix(before, "\n")
	afterTrim := strings.TrimLeft(after, " \t　")
	comma := hasPrefixFold(afterTrim, "、") || strings.HasPrefix(afterTrim, ",") || strings.HasPrefix(afterTrim, "，")
	call := strings.HasPrefix(afterTrim, "？") || strings.HasPrefix(afterTrim, "?") || strings.HasPrefix(afterTrim, "！") || strings.HasPrefix(afterTrim, "!")
	if !atBoundary && !comma && !call {
		return false
	}
	if call {
		return true
	}
	return instruction(content)
}

func particleAfter(after string) bool {
	after = strings.TrimLeft(after, " \t　")
	for _, p := range []string{"って", "とは", "は", "が", "の", "を", "も", "と", "ね", "よ", "な", "じゃ", "ってば"} {
		if strings.HasPrefix(after, p) {
			return true
		}
	}
	return false
}

func instruction(content string) bool {
	for _, cue := range []string{"して", "しろ", "ください", "お願い", "教えて", "ちょうだい", "頼む", "答えて", "聞いて", "話して", "見て", "紹介"} {
		if strings.Contains(content, cue) {
			return true
		}
	}
	return false
}

func indexFold(s, name string) int {
	if name == "" {
		return -1
	}
	if strings.Contains(s, name) {
		return strings.Index(s, name)
	}
	ls, ln := fold(s), fold(name)
	i := strings.Index(ls, ln)
	if i < 0 {
		return -1
	}
	// fold is 1:1 for the ASCII names we care about. Japanese names match above.
	if utf8.RuneCountInString(s) != utf8.RuneCountInString(ls) {
		return strings.Index(strings.ToLower(s), strings.ToLower(name))
	}
	return i
}

func fold(s string) string {
	return strings.Map(func(r rune) rune {
		return unicode.ToLower(r)
	}, s)
}

func hasPrefixFold(s, prefix string) bool {
	return strings.HasPrefix(s, prefix)
}
