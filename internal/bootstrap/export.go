package bootstrap

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

const exportContext = 3

var userMention = regexp.MustCompile(`<@!?(\d+)>`)

// Export writes the stratified sample for each eligible member, with the
// preceding channel lines and any replied-to message. It does not call a
// model or a database. The returned text is the file body. A short count
// summary is written to opt.Out.
func Export(ctx context.Context, opt Options) (string, error) {
	if opt.History == nil {
		return "", fmt.Errorf("bootstrap is missing a dependency")
	}
	if strings.TrimSpace(opt.GuildID) == "" {
		return "", fmt.Errorf("guild id is empty")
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
	if opt.Now.IsZero() {
		opt.Now = time.Now()
	}
	if opt.Out == nil {
		opt.Out = io.Discard
	}
	got, err := collect(ctx, opt)
	if err != nil {
		return "", err
	}
	return renderExport(got, opt), nil
}

// WritePrivate creates or replaces path with mode 0600.
func WritePrivate(path, body string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.WriteString(body); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func renderExport(got *corpus, opt Options) string {
	ids := make([]string, 0, len(got.members))
	for id := range got.members {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var body strings.Builder
	members, sampled := 0, 0
	for _, id := range ids {
		m := got.members[id]
		if len(m.lines) < opt.MinMsgs {
			fmt.Fprintf(opt.Out, "skip %s %s messages=%d (under %d)\n", m.id, m.name, len(m.lines), opt.MinMsgs)
			continue
		}
		picked := sampleLines(m.lines, opt.PerMember)
		members++
		sampled += len(picked)
		fmt.Fprintf(opt.Out, "%s id=%s messages=%d sampled=%d\n", m.name, m.id, len(m.lines), len(picked))
		fmt.Fprintf(&body, "# %s id=%s sampled=%d\n", m.name, m.id, len(picked))
		for _, ln := range picked {
			body.WriteString(renderSample(got, m.id, ln))
			body.WriteByte('\n')
		}
	}
	fmt.Fprintf(opt.Out, "members=%d sampled=%d\n", members, sampled)
	return body.String()
}

func renderSample(got *corpus, self string, ln line) string {
	msg, ok := got.byID[ln.id]
	if !ok {
		msg = Msg{ID: ln.id, At: ln.at, AuthorID: self, Text: ln.text}
	}
	var b strings.Builder
	prev := preceding(got.channel[msg.ChannelID], msg.ID, exportContext)
	shown := map[string]struct{}{}
	for _, p := range prev {
		shown[p.ID] = struct{}{}
		b.WriteString(formatContextLine(p, self, got, p.ID == msg.ReplyTo))
	}
	if msg.ReplyTo != "" {
		if _, ok := shown[msg.ReplyTo]; !ok {
			if ref, ok := got.byID[msg.ReplyTo]; ok {
				b.WriteString(formatContextLine(ref, self, got, true))
			} else {
				fmt.Fprintf(&b, "reply unresolved %s\n", msg.ReplyTo)
			}
		}
	}
	b.WriteString(formatContextLine(msg, self, got, false))
	return b.String()
}

func preceding(ch []Msg, id string, n int) []Msg {
	idx := -1
	for i := range ch {
		if ch[i].ID == id {
			idx = i
			break
		}
	}
	if idx <= 0 || n <= 0 {
		return nil
	}
	start := idx - n
	if start < 0 {
		start = 0
	}
	return ch[start:idx]
}

func formatContextLine(m Msg, self string, got *corpus, reply bool) string {
	name := m.AuthorName
	if got != nil && got.names[m.AuthorID] != "" {
		name = got.names[m.AuthorID]
	}
	if name == "" {
		name = m.AuthorID
	}
	text := m.Text
	if got != nil {
		text = resolveMentions(text, got.names)
	}
	var mark string
	if m.AuthorID == self {
		mark = ">> "
	}
	if reply {
		mark += "reply "
	}
	return fmt.Sprintf("[%s %s] %s%s: %s\n", weekKey(m.At), m.At.UTC().Format("2006-01-02"), mark, name, text)
}

func resolveMentions(text string, names map[string]string) string {
	return userMention.ReplaceAllStringFunc(text, func(raw string) string {
		id := userMention.FindStringSubmatch(raw)
		if len(id) != 2 {
			return raw
		}
		if name := strings.TrimSpace(names[id[1]]); name != "" {
			return "@" + name
		}
		return raw
	})
}
