package tools

import (
	"math/rand"
	"strings"
)

// Pick は候補から一つ。2つ未満は決めない。
func Pick(items []string) (string, bool) {
	clean := make([]string, 0, len(items))
	seen := map[string]struct{}{}
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		clean = append(clean, item)
	}
	if len(clean) < 2 {
		return "", false
	}
	return clean[rand.Intn(len(clean))], true
}
