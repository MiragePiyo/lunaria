package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// Search hits a configured web search provider. Tavily is the default.
type Search struct {
	Provider string
	APIKey   string
	HTTP     *http.Client
}

// WebSearch runs one basic search and compresses the hits.
// country が空なら日本。別の国を渡されたときは国のブーストを付けない。
func (s Search) WebSearch(ctx context.Context, query, country string) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", fmt.Errorf("empty query")
	}
	if utf8.RuneCountInString(query) > 300 {
		query = string([]rune(query)[:300])
	}
	provider := strings.ToLower(s.Provider)
	if provider == "" {
		provider = "tavily"
	}
	if provider != "tavily" {
		return "", fmt.Errorf("search provider %q is not implemented", provider)
	}
	if s.APIKey == "" {
		return "", fmt.Errorf("search is not configured")
	}
	fields := map[string]any{
		"query":          query,
		"max_results":    5,
		"search_depth":   "basic",
		"include_answer": false,
	}
	if c, ok := japanBoost(country); ok {
		fields["country"] = c
	}
	payload, _ := json.Marshal(fields)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.tavily.com/search", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+s.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "lunaria-bot/1.0")
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("search status %d", resp.StatusCode)
	}
	var wire struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return "", err
	}
	if len(wire.Results) == 0 {
		return "該当なし", nil
	}
	var b strings.Builder
	for i, hit := range wire.Results {
		if i >= 5 {
			break
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%d. %s\n%s\n%s", i+1, one(hit.Title, 120), one(hit.URL, 300), one(hit.Content, 240))
	}
	return b.String(), nil
}

func japanBoost(country string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(country)) {
	case "", "japan", "日本", "jp":
		return "japan", true
	default:
		return "", false
	}
}

func one(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}
