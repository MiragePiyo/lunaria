package memory

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/schedule"
	"github.com/MiragePiyo/lunaria/internal/text"
)

const (
	standingRunes   = 480
	ownerShortRunes = 160
	recallLimit     = 3
	recallMinSim    = 0.66
	backfillBatch   = 2
)

func (s *Store) standingProfiles(ctx context.Context, focus []string) (string, error) {
	if s == nil || s.BaseURL == "" {
		return "", nil
	}
	ids := uniqueIDs(append(append([]string{}, focus...), schedule.OwnerID))
	in := "in.(" + strings.Join(ids, ",") + ")"
	var members []member
	if err := s.get(ctx, "companion_members", url.Values{
		"select":     {"discord_id,display_name"},
		"discord_id": {in},
	}, &members); err != nil {
		return "", err
	}
	var notes []note
	if err := s.get(ctx, "companion_memory_entries", url.Values{
		"select":    {"member_id,body"},
		"scope":     {"eq.member"},
		"member_id": {in},
		"order":     {"member_id.asc,updated_at.asc"},
	}, &notes); err != nil {
		return "", err
	}
	return formatStanding(members, notes, focus, standingRunes, schedule.OwnerID, ownerShortRunes), nil
}

// Recall embeds the query and returns a few member notes that are not already
// in the standing set. An empty query returns no error and no text.
func (s *Store) Recall(ctx context.Context, query string, exclude []string) (string, error) {
	if s == nil || s.BaseURL == "" {
		return "", nil
	}
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) < 4 || text.HasSecret(query) {
		return "", nil
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s.backfillEmbeddings(cctx, backfillBatch)
	vec, err := s.Embed(cctx, clipQuery(query))
	if err != nil {
		return "", err
	}
	if exclude == nil {
		exclude = []string{}
	}
	var rows []recallHit
	err = s.rpc(cctx, "match_companion_memory", map[string]any{
		"query_embedding": formatVector(vec),
		"match_count":     recallLimit,
		"min_similarity":  recallMinSim,
		"exclude_ids":     exclude,
	}, &rows)
	if err != nil {
		return "", err
	}
	return formatRecall(rows), nil
}

func clipQuery(s string) string {
	if utf8.RuneCountInString(s) <= 500 {
		return s
	}
	return string([]rune(s)[:500])
}

type recallHit struct {
	MemberID    string  `json:"member_id"`
	DisplayName string  `json:"display_name"`
	Body        string  `json:"body"`
	Similarity  float64 `json:"similarity"`
}

func formatRecall(rows []recallHit) string {
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("関連しそうな記憶。使えるときだけ自然に一言添える。無理に使わない。")
	n := 0
	for _, row := range rows {
		body := strings.TrimSpace(row.Body)
		if body == "" || text.HasSecret(body) {
			continue
		}
		if n == recallLimit {
			break
		}
		n++
		name := strings.TrimSpace(row.DisplayName)
		if name == "" {
			name = row.MemberID
		}
		fmt.Fprintf(&b, "\n- %s: %s", name, truncate(body, 160))
	}
	if n == 0 {
		return ""
	}
	return b.String()
}

func formatStanding(members []member, notes []note, focus []string, per int, ownerID string, ownerShort int) string {
	byID := map[string][]string{}
	for _, n := range notes {
		body := strings.TrimSpace(n.Body)
		if body == "" {
			continue
		}
		byID[n.MemberID] = append(byID[n.MemberID], body)
	}
	names := map[string]string{}
	for _, m := range members {
		names[m.DiscordID] = strings.TrimSpace(m.DisplayName)
	}
	var b strings.Builder
	seen := map[string]bool{}
	write := func(id string, cap int, label string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		name := names[id]
		if name == "" {
			name = id
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		if label != "" {
			fmt.Fprintf(&b, "%s %s（%s）", label, name, id)
		} else {
			fmt.Fprintf(&b, "%s（%s）", name, id)
		}
		text := truncate(strings.Join(byID[id], "\n"), cap)
		if text != "" {
			b.WriteByte('\n')
			b.WriteString(text)
		}
	}
	for _, id := range focus {
		write(id, per, "")
	}
	if !seen[ownerID] {
		write(ownerID, ownerShort, "オーナー要約")
	}
	return strings.TrimSpace(b.String())
}

func uniqueIDs(ids []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (s *Store) noteFields(ctx context.Context, memberID, body, source string) map[string]any {
	row := map[string]any{
		"scope":     "member",
		"member_id": memberID,
		"body":      body,
		"source":    source,
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if vec, err := s.Embed(cctx, body); err == nil && len(vec) == 384 {
		row["embedding"] = formatVector(vec)
	}
	return row
}

// backfillEmbeddings fills a few member notes that have no vector yet.
// A missing column or a failed embed stops the batch. The caller ignores the result.
func (s *Store) backfillEmbeddings(ctx context.Context, n int) {
	if s == nil || n <= 0 {
		return
	}
	var rows []struct {
		ID   int64  `json:"id"`
		Body string `json:"body"`
	}
	err := s.get(ctx, "companion_memory_entries", url.Values{
		"select":    {"id,body"},
		"scope":     {"eq.member"},
		"embedding": {"is.null"},
		"limit":     {strconv.Itoa(n)},
	}, &rows)
	if err != nil {
		return
	}
	for _, row := range rows {
		body := strings.TrimSpace(row.Body)
		if body == "" || row.ID == 0 {
			continue
		}
		vec, err := s.Embed(ctx, body)
		if err != nil {
			return
		}
		q := url.Values{"id": {"eq." + strconv.FormatInt(row.ID, 10)}}
		if err := s.do(ctx, http.MethodPatch, "companion_memory_entries", q, map[string]any{
			"embedding": formatVector(vec),
		}, "return=minimal", nil); err != nil {
			return
		}
	}
}
