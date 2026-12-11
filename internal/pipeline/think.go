package pipeline

import (
	"strings"
	"time"
)

// typingPulse は Discord の入力中表示を出し直す間隔。表示は約10秒で消える。
var typingPulse = 8 * time.Second

// WantsThink はパズルや証明のように、推論を長く使う依頼。
func WantsThink(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return false
	}
	for _, hint := range []string{
		"問題解", "問題を解", "考えて", "パズル", "なぞなぞ", "論理",
		"証明", "推理して", "数学", "数学者", "クイズ",
		"puzzle", "logic",
	} {
		if strings.Contains(text, hint) {
			return true
		}
	}
	return false
}
