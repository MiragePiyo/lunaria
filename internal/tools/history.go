package tools

import (
	"fmt"
	"strings"
)

// LogLine はこのチャンネルの1発言。
type LogLine struct {
	AuthorID   string
	AuthorName string
	Text       string
}

// SelectUser は指定の人の発言だけ、最大100件。
func SelectUser(lines []LogLine, query string, limit int) string {
	query = normalizeAuthorQuery(query)
	if query == "" || limit <= 0 {
		return ""
	}
	if limit > 100 {
		limit = 100
	}
	var hits []LogLine
	for _, line := range lines {
		if matchesUser(line, query) {
			hits = append(hits, line)
		}
	}
	if len(hits) > limit {
		hits = hits[len(hits)-limit:]
	}
	if len(hits) == 0 {
		return ""
	}
	var b strings.Builder
	for i, line := range hits {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s: %s", line.AuthorName, strings.TrimSpace(line.Text))
	}
	return b.String()
}

func matchesUser(line LogLine, query string) bool {
	return line.AuthorID == query || line.AuthorName == query || strings.Contains(line.AuthorName, query)
}

func normalizeAuthorQuery(query string) string {
	query = strings.TrimSpace(query)
	if strings.HasPrefix(query, "<@") && strings.HasSuffix(query, ">") {
		query = strings.TrimPrefix(query, "<@!")
		query = strings.TrimPrefix(query, "<@")
		query = strings.TrimSuffix(query, ">")
	}
	return strings.TrimSpace(query)
}

// PageAuthor は before を辿って作者の発言を集める。pages は最大ページ数。
func PageAuthor(fetch func(before string) (lines []LogLine, nextBefore string, done bool, err error), query string, limit, pages int) (string, error) {
	if pages <= 0 {
		pages = 10
	}
	if pages > 10 {
		pages = 10
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	var all []LogLine
	before := ""
	for i := 0; i < pages; i++ {
		lines, next, done, err := fetch(before)
		if err != nil {
			if i == 0 {
				return "", err
			}
			break
		}
		all = append(all, lines...)
		if countUser(all, query) >= limit || done || next == "" || next == before {
			break
		}
		before = next
	}
	got := SelectUser(all, query, limit)
	if got == "" {
		return "該当なし", nil
	}
	return got, nil
}

func countUser(lines []LogLine, query string) int {
	query = normalizeAuthorQuery(query)
	n := 0
	for _, line := range lines {
		if matchesUser(line, query) {
			n++
		}
	}
	return n
}
