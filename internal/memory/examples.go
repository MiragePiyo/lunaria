package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/text"
)

// ExampleLine is one preceding message kept with a liked or disliked reply.
type ExampleLine struct {
	Author string `json:"author"`
	Text   string `json:"text"`
}

// Example is one companion_examples row.
type Example struct {
	MessageID string
	ChannelID string
	GuildID   string
	Context   []ExampleLine
	Reply     string
	Label     string
	Score     int
	Embedding []float64
}

// ExampleMinSim is the cosine cutoff. Zero uses 0.8.
func (s *Store) SimilarExamples(ctx context.Context, query string) (string, error) {
	if s == nil || s.BaseURL == "" {
		return "", nil
	}
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) < 8 || text.HasSecret(query) {
		return "", nil
	}
	if block, ok := s.cachedExample(query); ok {
		return block, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	vec, err := s.Embed(cctx, query)
	if err != nil {
		return "", err
	}
	minSim := s.ExampleMinSim
	if minSim <= 0 || minSim > 1 {
		minSim = 0.8
	}
	var rows []exampleHit
	err = s.rpc(cctx, "match_companion_examples", map[string]any{
		"query_embedding": formatVector(vec),
		"match_count":     3,
		"min_similarity":  minSim,
	}, &rows)
	if err != nil {
		return "", err
	}
	block := formatLiked(rows)
	s.rememberExample(query, block)
	return block, nil
}

// Embed calls the lunaria-embed Edge Function with the service key.
func (s *Store) Embed(ctx context.Context, input string) ([]float64, error) {
	if s == nil || s.BaseURL == "" || strings.TrimSpace(input) == "" {
		return nil, fmt.Errorf("embed is not configured")
	}
	u := strings.TrimRight(s.BaseURL, "/") + "/functions/v1/lunaria-embed"
	body, err := json.Marshal(map[string]string{"input": input})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("apikey", s.Key)
	req.Header.Set("Authorization", "Bearer "+s.Key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("embed http %d", resp.StatusCode)
	}
	var out struct {
		Embedding []float64 `json:"embedding"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(out.Embedding) != 384 {
		return nil, fmt.Errorf("embedding dims %d", len(out.Embedding))
	}
	return out.Embedding, nil
}

// SaveExample upserts one row. A nil embedding leaves any stored vector in place.
func (s *Store) SaveExample(ctx context.Context, ex Example) error {
	if s == nil || s.BaseURL == "" {
		return fmt.Errorf("memory is not configured")
	}
	if ex.MessageID == "" || (ex.Label != "good" && ex.Label != "bad") {
		return fmt.Errorf("example needs a message and a label")
	}
	row := map[string]any{
		"message_id": ex.MessageID,
		"channel_id": ex.ChannelID,
		"guild_id":   ex.GuildID,
		"context":    ex.Context,
		"reply":      ex.Reply,
		"label":      ex.Label,
		"score":      ex.Score,
	}
	if len(ex.Embedding) == 384 {
		row["embedding"] = formatVector(ex.Embedding)
	}
	return s.do(ctx, http.MethodPost, "companion_examples?on_conflict=message_id", nil, row, "resolution=merge-duplicates,return=minimal", nil)
}

// DeleteExample removes the row when no qualifying reactions remain.
func (s *Store) DeleteExample(ctx context.Context, messageID string) error {
	if s == nil || s.BaseURL == "" || messageID == "" {
		return nil
	}
	q := url.Values{"message_id": {"eq." + messageID}}
	return s.do(ctx, http.MethodDelete, "companion_examples", q, nil, "return=minimal", nil)
}

type exampleHit struct {
	Context    []ExampleLine `json:"context"`
	Reply      string        `json:"reply"`
	Similarity float64       `json:"similarity"`
}

func formatLiked(rows []exampleHit) string {
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("過去に人が好んだ返事。感じだけ合わせ、文言は写さない。")
	n := 0
	for _, row := range rows {
		reply := strings.TrimSpace(row.Reply)
		if reply == "" || text.HasSecret(reply) {
			continue
		}
		if n == 3 {
			break
		}
		n++
		b.WriteString("\n状況: ")
		b.WriteString(truncate(contextText(row.Context), 400))
		b.WriteString("\n返事: ")
		b.WriteString(truncate(reply, 240))
	}
	if n == 0 {
		return ""
	}
	return b.String()
}

func contextText(lines []ExampleLine) string {
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		text := strings.TrimSpace(line.Text)
		if text == "" {
			continue
		}
		if line.Author != "" {
			parts = append(parts, line.Author+": "+text)
		} else {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " / ")
}

func formatVector(v []float64) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, n := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(n, 'f', -1, 64))
	}
	b.WriteByte(']')
	return b.String()
}

func (s *Store) cachedExample(query string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exampleCache == nil {
		return "", false
	}
	block, ok := s.exampleCache[query]
	return block, ok
}

func (s *Store) rememberExample(query, block string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exampleCache == nil {
		s.exampleCache = map[string]string{}
	}
	if len(s.exampleCache) > 128 {
		s.exampleCache = map[string]string{}
	}
	s.exampleCache[query] = block
}
