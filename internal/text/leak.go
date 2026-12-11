package text

import "strings"

// StripMetaLeak removes reply metadata and the model's own correction of it.
// Speech that remains is kept. An empty result means there is nothing to post.
func StripMetaLeak(s string) string {
	s = removeMetaObjects(s)
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if dropMetaLine(line) {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// LooksLikeMetaLeak reports a completion that is only reply metadata or an apology for it.
func LooksLikeMetaLeak(s string) bool {
	if strings.TrimSpace(StripMetaLeak(s)) != "" {
		return false
	}
	t := s
	return strings.Contains(t, `{"mode"`) ||
		strings.Contains(t, "<<<meta>>>") ||
		strings.Contains(t, "いや、正しくは") ||
		strings.Contains(t, "余計なものを混ぜ")
}

func dropMetaLine(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	if strings.Contains(t, `{"mode"`) || strings.Contains(t, `"addressee_name"`) || strings.Contains(t, "<<<meta>>>") {
		return true
	}
	if strings.Contains(t, "いや、正しくは") || strings.Contains(t, "余計なものを混ぜ") {
		return true
	}
	if strings.Contains(t, "JSON") && (strings.Contains(t, "一つ") || strings.Contains(t, "だけ") || strings.Contains(t, "正し") || strings.Contains(t, "落ち着")) {
		return true
	}
	return false
}

// removeMetaObjects drops JSON objects that carry reply metadata.
func removeMetaObjects(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '{' {
			b.WriteByte(s[i])
			i++
			continue
		}
		end, ok := metaObjectEnd(s, i)
		if !ok {
			b.WriteByte(s[i])
			i++
			continue
		}
		obj := s[i : end+1]
		if isMetaObject(obj) {
			i = end + 1
			continue
		}
		b.WriteString(obj)
		i = end + 1
	}
	return b.String()
}

func isMetaObject(obj string) bool {
	return strings.Contains(obj, `"mode"`) || strings.Contains(obj, `"addressee_name"`) || strings.Contains(obj, `"reactions"`)
}

func metaObjectEnd(s string, start int) (int, bool) {
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}
