package batch

import (
	"strings"
	"unicode/utf8"
)

const maxNoteRunes = 400

// NoteOp is one keep, merge, or discard from the nightly curator.
type NoteOp struct {
	Action string
	Body   string
}

// ApplyNotes keeps and merges, drops discards, and caps the count.
// The same ops applied twice yield the same list. Empty bodies are skipped.
func ApplyNotes(ops []NoteOp, cap int) []string {
	if cap <= 0 {
		cap = 8
	}
	seen := map[string]struct{}{}
	var out []string
	for _, op := range ops {
		switch strings.ToLower(strings.TrimSpace(op.Action)) {
		case "discard", "drop", "delete":
			continue
		}
		body := trimRunes(strings.TrimSpace(op.Body), maxNoteRunes)
		if body == "" {
			continue
		}
		if _, ok := seen[body]; ok {
			continue
		}
		seen[body] = struct{}{}
		out = append(out, body)
		if len(out) >= cap {
			break
		}
	}
	return out
}

func trimRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
