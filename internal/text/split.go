// Package text splits Discord messages on rune boundaries.
package text

import "strings"

// Chunk は max ルーン以内に切る。改行を優先し、コードフェンスの途中では切らない。
// フェンスが max を超えるときだけ閉じ、次の塊で同じ言語指定を開き直す。
func Chunk(s string, max int) []string {
	if s == "" {
		return nil
	}
	if max <= 0 {
		max = 2000
	}
	rs := []rune(s)
	if len(rs) <= max {
		return []string{s}
	}
	lines := splitLines(rs)
	var chunks []string
	var buf []rune
	inFence := false
	lang := ""

	flush := func() {
		if len(buf) == 0 {
			return
		}
		chunks = append(chunks, string(buf))
		buf = buf[:0]
	}
	seal := func() {
		if inFence && len(buf) > 0 {
			if buf[len(buf)-1] != '\n' {
				buf = append(buf, '\n')
			}
			buf = append(buf, '`', '`', '`')
		}
		flush()
	}
	reopen := func() {
		if inFence {
			buf = append(buf, []rune("```"+lang+"\n")...)
		}
	}
	prefixLen := func() int {
		if !inFence {
			return 0
		}
		return len([]rune("```" + lang + "\n"))
	}

	for i, line := range lines {
		info, mark := fenceMarker(line)
		if mark && !inFence && len(buf) > 0 && len(buf)+fenceBlockLen(lines[i:]) > max {
			flush()
		}
		rest := line
		guard := 0
		for len(rest) > 0 {
			guard++
			if guard > len(line)+8 {
				buf = append(buf, rest...)
				rest = nil
				break
			}
			closes := mark && inFence && len(rest) == len(line)
			reserve := 0
			if inFence && !closes {
				reserve = 4
			}
			room := max - len(buf) - reserve
			if room < 1 && len(buf) > 0 {
				seal()
				reopen()
				continue
			}
			if room < 1 {
				room = 1
			}
			// 行全体が次の塊に収まるなら、ここでぶつ切りにしない。
			fresh := max - prefixLen() - reserve
			if fresh < 1 {
				fresh = 1
			}
			if len(rest) > room && len(rest) <= fresh && len(buf) > prefixLen() {
				seal()
				reopen()
				continue
			}
			if mark && len(rest) == len(line) && len(rest) > room && len(buf) > prefixLen() {
				seal()
				reopen()
				continue
			}
			take := len(rest)
			if take > room {
				take = room
			}
			if take < 1 {
				take = 1
			}
			buf = append(buf, rest[:take]...)
			rest = rest[take:]
			if len(rest) > 0 {
				mark = false
				seal()
				reopen()
			}
		}
		if mark {
			if inFence {
				inFence = false
				lang = ""
			} else {
				inFence = true
				lang = trimLang(info)
			}
		}
	}
	if inFence && len(buf) > 0 {
		reserve := 4
		if buf[len(buf)-1] == '\n' {
			reserve = 3
		}
		if len(buf)+reserve <= max {
			if buf[len(buf)-1] != '\n' {
				buf = append(buf, '\n')
			}
			buf = append(buf, '`', '`', '`')
		}
	}
	flush()
	return chunks
}

func splitLines(rs []rune) [][]rune {
	var out [][]rune
	start := 0
	for i, r := range rs {
		if r == '\n' {
			out = append(out, rs[start:i+1])
			start = i + 1
		}
	}
	if start < len(rs) {
		out = append(out, rs[start:])
	}
	if len(out) == 0 {
		out = append(out, []rune{})
	}
	return out
}

func fenceBlockLen(lines [][]rune) int {
	n := 0
	for i, line := range lines {
		n += len(line)
		if i > 0 {
			if _, ok := fenceMarker(line); ok {
				return n
			}
		}
	}
	return n
}

func fenceMarker(line []rune) (string, bool) {
	s := strings.TrimRight(string(line), "\r\n")
	lead := 0
	for _, r := range s {
		if r == ' ' || r == '\t' {
			lead++
			continue
		}
		break
	}
	if lead > 3 {
		return "", false
	}
	body := strings.TrimLeft(s, " \t")
	if !strings.HasPrefix(body, "```") {
		return "", false
	}
	rest := strings.TrimSpace(body[3:])
	if strings.Contains(rest, "`") {
		return "", false
	}
	return rest, true
}

func trimLang(info string) string {
	info = strings.TrimSpace(info)
	rs := []rune(info)
	if len(rs) > 32 {
		rs = rs[:32]
	}
	return string(rs)
}
