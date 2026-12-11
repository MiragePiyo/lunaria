package text

import "strings"

// StripThink は <think> ブロックを除く。開始タグの無い </think> は、
// 後ろに JSON があればそちらを本文にし、無ければ後ろ（`{` の断片など）を捨てる。
func StripThink(s string) string {
	for {
		i := strings.Index(s, "<think>")
		if i < 0 {
			break
		}
		j := strings.Index(s[i:], "</think>")
		if j < 0 {
			s = strings.TrimSpace(s[:i])
			break
		}
		s = s[:i] + s[i+j+len("</think>"):]
	}
	for strings.Contains(s, "</think>") {
		i := strings.Index(s, "</think>")
		head := strings.TrimSpace(s[:i])
		tail := strings.TrimSpace(s[i+len("</think>"):])
		if hasJSONObject(tail) {
			s = tail
			continue
		}
		s = head
	}
	return strings.TrimSpace(s)
}

// CloseFence は開きっぱなしのコードフェンスを閉じる。中身は切らない。
func CloseFence(s string) string {
	if s == "" || strings.Count(s, "```")%2 == 0 {
		return s
	}
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return s + "```"
}

// FenceOpen は閉じられていないコードフェンスがあるとき真。
func FenceOpen(s string) bool {
	return strings.Count(s, "```")%2 == 1
}

func hasJSONObject(s string) bool {
	start := strings.Index(s, "{")
	if start < 0 {
		return false
	}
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
				return true
			}
		}
	}
	return false
}
