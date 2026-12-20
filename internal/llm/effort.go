package llm

import "strings"

// 小さいほうから。同距離のときは大きい側へ寄せる。
var effortLadder = []string{"none", "low", "medium", "high", "max"}

// 一覧 API が reasoning_options を返さないときの既定。
// deepseek は none から max まで、glm は low|high|max、hy4 は none|high。
// Mistral 上の deepseek-v4-1-flash-1017 は none|low|high|max。medium は近い値へ寄せる。
var builtinEffort = map[string][]string{
	"hy4-flash-free":           {"none", "high"},
	"glm-5.3-flash":            {"low", "high", "max"},
	"deepseek-v4.1-flash":      {"none", "low", "medium", "high", "max"},
	"deepseek-v4-1-flash-1017": {"none", "low", "high", "max"},
	"zai-glm-5-3":              {"low", "high", "max"},
	"zai-glm-5-3-flash":        {"low", "high", "max"},
	"mistral-small-2603":       {"none", "high"},
	"mistral-medium-3-5":       {"none", "high"},
	"mistral-large-4-0":        {"low", "medium", "high"},
}

// ParseEffort は none|low|medium|high|max と、空（パラメータを付けない）を受ける。
func ParseEffort(s string) (string, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "", "none", "low", "medium", "high", "max":
		return s, true
	default:
		return "", false
	}
}

// AdjustEffort はモデルが受けない強さを、一番近い受けられる値へ寄せる。
// known が false のときはそのまま通す。supported が空ならパラメータを外す。
func AdjustEffort(requested string, supported []string, known bool) (string, bool) {
	if requested == "" {
		return "", false
	}
	if !known {
		return requested, false
	}
	if len(supported) == 0 {
		return "", true
	}
	reqIdx := ladderIndex(requested)
	if reqIdx < 0 {
		return requested, false
	}
	for _, s := range supported {
		if s == requested {
			return requested, false
		}
	}
	best := ""
	bestDist := 0
	bestIdx := -1
	for _, s := range supported {
		si := ladderIndex(s)
		if si < 0 {
			continue
		}
		d := abs(si - reqIdx)
		if best == "" || d < bestDist || (d == bestDist && si > bestIdx) {
			best = s
			bestDist = d
			bestIdx = si
		}
	}
	if best == "" {
		return "", true
	}
	return best, best != requested
}

func ladderIndex(s string) int {
	for i, v := range effortLadder {
		if v == s {
			return i
		}
	}
	return -1
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// BuiltinEfforts は組み込み表。無ければ nil。
func BuiltinEfforts(model string) []string {
	e, ok := builtinEffort[model]
	if !ok {
		return nil
	}
	return append([]string{}, e...)
}

// ShiftEffort は基準の強さを delta 段階だけ上下させる。
// 基準が空のときは medium を起点にする。未知の値はそのまま返す。
func ShiftEffort(current string, delta int) string {
	if delta == 0 {
		return current
	}
	base := strings.TrimSpace(strings.ToLower(current))
	if base == "" {
		base = "medium"
	}
	idx := ladderIndex(base)
	if idx < 0 {
		return current
	}
	next := idx + delta
	if next < 0 {
		next = 0
	}
	if next >= len(effortLadder) {
		next = len(effortLadder) - 1
	}
	return effortLadder[next]
}
