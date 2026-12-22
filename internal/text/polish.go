package text

import (
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// 日本語の常用漢字と重なる字（会、点、没、的 など）は入れない。
const simplifiedOnly = "个们这么说时为过还对样问题开关两发经长门车电话语请谢现实从给让进东头边产众优仅"

var simplifiedSet = map[rune]struct{}{}

func init() {
	for _, r := range simplifiedOnly {
		simplifiedSet[r] = struct{}{}
	}
}

var numeralVal = map[rune]int{
	'〇': 0, '零': 0,
	'一': 1, '二': 2, '三': 3, '四': 4, '五': 5,
	'六': 6, '七': 7, '八': 8, '九': 9,
	'十': 10, '百': 100, '千': 1000, '万': 10000, '億': 100000000,
}

// Polish はモデル出力の簡体字と文末の「。」を軽く直す。
// コードフェンス、インラインコード、URL は触らない。直せず残った簡体字は警告だけ出す。
func Polish(s string) string {
	if s == "" {
		return ""
	}
	var bad []rune
	out := mapPlain(s, func(part string) string {
		fixed := fixCounter(normalizeEllipsis(part))
		bad = append(bad, simplifiedRunes(fixed)...)
		return fixed
	})
	out = stripPeriods(out)
	if len(bad) > 0 {
		slog.Warn("簡体字が残った", "chars", string(uniqueRunes(bad)))
	}
	return StripRelationStats(out)
}

// statPair は「関係: 0, trust: 0」のような内部メモの1組。
var statPair = regexp.MustCompile(`(?i)(?:関係|affinity|trust|exasperation|aversion)\s*[:：=]\s*-?\d+`)

// StripRelationStats は関係値を並べた行を落とす。コードフェンスの中は残す。
func StripRelationStats(s string) string {
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	fence := false
	dropped := false
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fence = !fence
			out = append(out, line)
			continue
		}
		if !fence && len(statPair.FindAllString(line, -1)) >= 2 {
			dropped = true
			continue
		}
		out = append(out, line)
	}
	if dropped {
		slog.Warn("関係の数値が本文に出た")
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

func mapPlain(s string, fn func(string) string) string {
	rs := []rune(s)
	var b strings.Builder
	i := 0
	for i < len(rs) {
		if n, ok := skipFence(rs, i); ok {
			b.WriteString(string(rs[i:n]))
			i = n
			continue
		}
		if n, ok := skipInline(rs, i); ok {
			b.WriteString(string(rs[i:n]))
			i = n
			continue
		}
		if n, ok := skipURL(rs, i); ok {
			b.WriteString(string(rs[i:n]))
			i = n
			continue
		}
		j := i + 1
		for j < len(rs) && !plainStops(rs, j) {
			j++
		}
		b.WriteString(fn(string(rs[i:j])))
		i = j
	}
	return b.String()
}

func plainStops(rs []rune, i int) bool {
	if _, ok := skipFence(rs, i); ok {
		return true
	}
	if _, ok := skipInline(rs, i); ok {
		return true
	}
	if _, ok := skipURL(rs, i); ok {
		return true
	}
	return false
}

func skipFence(rs []rune, i int) (int, bool) {
	if !hasPrefix(rs[i:], "```") {
		return 0, false
	}
	if i > 0 && rs[i-1] == '`' {
		return 0, false
	}
	j := i + 3
	for j < len(rs) && rs[j] != '\n' {
		j++
	}
	if j < len(rs) && rs[j] == '\n' {
		j++
	}
	for j < len(rs) {
		if hasPrefix(rs[j:], "```") && (j == 0 || rs[j-1] != '`') {
			if j == 0 || rs[j-1] == '\n' {
				for j < len(rs) && rs[j] != '\n' {
					j++
				}
				if j < len(rs) && rs[j] == '\n' {
					j++
				}
				return j, true
			}
			return j + 3, true
		}
		j++
	}
	return len(rs), true
}

func skipInline(rs []rune, i int) (int, bool) {
	if rs[i] != '`' || hasPrefix(rs[i:], "```") {
		return 0, false
	}
	j := i + 1
	for j < len(rs) && rs[j] != '`' && rs[j] != '\n' {
		j++
	}
	if j < len(rs) && rs[j] == '`' {
		return j + 1, true
	}
	return 0, false
}

func skipURL(rs []rune, i int) (int, bool) {
	if !hasPrefix(rs[i:], "https://") && !hasPrefix(rs[i:], "http://") {
		return 0, false
	}
	j := i
	for j < len(rs) {
		switch rs[j] {
		case ' ', '\n', '\t', ')', '>', '）', '。', '、':
			return j, j > i
		}
		j++
	}
	return j, j > i
}

func hasPrefix(rs []rune, prefix string) bool {
	p := []rune(prefix)
	if len(rs) < len(p) {
		return false
	}
	for i, r := range p {
		if rs[i] != r {
			return false
		}
	}
	return true
}

func fixCounter(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		if r != '个' {
			b.WriteRune(r)
			continue
		}
		n, numeric, kanji := lookback(rs, i)
		switch {
		case numeric && n <= 10:
			b.WriteRune('つ')
		case numeric:
			b.WriteRune('個')
		case kanji:
			b.WriteRune('個')
		default:
			b.WriteRune('个')
		}
	}
	return b.String()
}

func lookback(rs []rune, i int) (n int, numeric bool, kanji bool) {
	if i == 0 {
		return 0, false, false
	}
	prev := rs[i-1]
	if prev >= '0' && prev <= '9' {
		j := i - 1
		for j > 0 && rs[j-1] >= '0' && rs[j-1] <= '9' {
			j--
		}
		v, err := strconv.Atoi(string(rs[j:i]))
		if err != nil {
			return 0, false, false
		}
		return v, true, false
	}
	if _, ok := numeralVal[prev]; ok {
		j := i - 1
		for j > 0 {
			if _, ok := numeralVal[rs[j-1]]; !ok {
				break
			}
			j--
		}
		v, ok := parseKanjiNum(rs[j:i])
		if !ok {
			return 0, false, true
		}
		return v, true, true
	}
	if unicode.Is(unicode.Han, prev) {
		return 0, false, true
	}
	return 0, false, false
}

func parseKanjiNum(rs []rune) (int, bool) {
	if len(rs) == 0 {
		return 0, false
	}
	total := 0
	cur := 0
	for _, r := range rs {
		v, ok := numeralVal[r]
		if !ok {
			return 0, false
		}
		switch r {
		case '十', '百', '千', '万', '億':
			if cur == 0 {
				cur = 1
			}
			total += cur * v
			cur = 0
		default:
			cur = v
		}
	}
	return total + cur, true
}

func normalizeEllipsis(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i := 0; i < len(rs); {
		if rs[i] != '.' {
			b.WriteRune(rs[i])
			i++
			continue
		}
		j := i + 1
		for j < len(rs) && rs[j] == '.' {
			j++
		}
		if j-i >= 3 {
			b.WriteRune('…')
		} else {
			for k := i; k < j; k++ {
				b.WriteByte('.')
			}
		}
		i = j
	}
	return b.String()
}

func stripPeriods(s string) string {
	lines := strings.Split(s, "\n")
	fence := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		lines[i] = trimTrailingPeriod(line)
	}
	return strings.Join(lines, "\n")
}

// trimTrailingPeriod drops 「。」 only at the end of a line. Mid-line 「。」 stays.
func trimTrailingPeriod(line string) string {
	rs := []rune(line)
	j := len(rs)
	for j > 0 && (rs[j-1] == ' ' || rs[j-1] == '\t' || rs[j-1] == '　') {
		j--
	}
	if j == 0 || rs[j-1] != '。' {
		return line
	}
	for j > 0 && rs[j-1] == '。' {
		j--
	}
	return string(rs[:j])
}

func simplifiedRunes(s string) []rune {
	var out []rune
	for _, r := range s {
		if _, ok := simplifiedSet[r]; ok {
			out = append(out, r)
		}
	}
	return out
}

func uniqueRunes(rs []rune) []rune {
	seen := map[rune]struct{}{}
	var out []rune
	for _, r := range rs {
		if _, ok := seen[r]; ok {
			continue
		}
		seen[r] = struct{}{}
		out = append(out, r)
		if len(out) >= 24 {
			break
		}
	}
	return out
}
