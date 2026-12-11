package batch

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/schema"
)

// Message is one Discord line from the day being summarized.
type Message struct {
	AuthorID   string
	AuthorName string
	Text       string
	At         time.Time
	Bot        bool
}

// LogSource reads channel history. The bot does not keep its own transcript.
type LogSource interface {
	Channels(ctx context.Context) ([]string, error)
	Messages(ctx context.Context, channelID string, from, to time.Time) ([]Message, error)
}

// Memory is the companion store the batch is allowed to touch.
type Memory interface {
	Ran(ctx context.Context, kind, channelID, memberID string, day time.Time) (bool, error)
	MarkRan(ctx context.Context, kind, channelID, memberID string, day time.Time) error
	PutSummary(ctx context.Context, channelID string, day time.Time, body string) error
	Notes(ctx context.Context, memberID string) ([]string, error)
	ReplaceNotes(ctx context.Context, memberID, displayName string, bodies []string) error
	LogUsage(ctx context.Context, kind, channelID, model string, usage llm.Usage, latency time.Duration) error
}

// Completer is one chat completion.
type Completer interface {
	Complete(ctx context.Context, req llm.Request) (llm.Response, error)
}

// notesKind is written only after notes are stored.
// Older rows use kind "notes" and were inserted even when the model returned
// HTTP 400, so catch-up must not treat those as done.
const notesKind = "member_notes"

// Notes stay at effort none. low spends the token budget on reasoning and
// returns finish_reason=length with an empty or cut-off JSON object.
const (
	notesMaxTokens   = 2048
	notesRetryTokens = 4096
)

// Runner writes one local day's summaries and member notes.
type Runner struct {
	Source  LogSource
	Memory  Memory
	LLM     Completer
	Model   func() string
	Effort  string
	NoteCap int
	Loc     *time.Location
}

type memberDay struct {
	id    string
	name  string
	lines []string
}

// Run summarizes each active channel and curates notes for members who spoke.
// A second call for the same day does not call the model again.
func (r *Runner) Run(ctx context.Context, day time.Time) error {
	if r == nil || r.Source == nil || r.Memory == nil || r.LLM == nil {
		return fmt.Errorf("memory batch is not configured")
	}
	loc := r.Loc
	if loc == nil {
		loc = time.UTC
	}
	start := time.Date(day.In(loc).Year(), day.In(loc).Month(), day.In(loc).Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	channels, err := r.Source.Channels(ctx)
	if err != nil {
		return err
	}
	byMember := map[string]*memberDay{}
	var failed bool
	for _, channelID := range channels {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := r.summarize(ctx, channelID, start, end, byMember); err != nil {
			slog.Warn("memory batch channel", "channel", channelID, "date", start.Format("2006-01-02"), "err", err)
			failed = true
		}
	}
	for _, member := range byMember {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := r.curate(ctx, member, start); err != nil {
			slog.Warn("memory batch notes", "member", member.id, "date", start.Format("2006-01-02"), "err", err)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// 失敗は台帳に残さない。次の catch-up が同じ日をやり直す。
			failed = true
		}
	}
	if failed {
		return fmt.Errorf("memory batch had failures")
	}
	slog.Info("memory batch done", "date", start.Format("2006-01-02"), "channels", len(channels), "members", len(byMember))
	return nil
}

func (r *Runner) summarize(ctx context.Context, channelID string, start, end time.Time, byMember map[string]*memberDay) error {
	done, err := r.Memory.Ran(ctx, "summary", channelID, "", start)
	if err != nil {
		return err
	}
	msgs, err := r.Source.Messages(ctx, channelID, start, end)
	if err != nil {
		return err
	}
	humans := 0
	var lines []string
	for _, m := range msgs {
		text := strings.TrimSpace(m.Text)
		if text == "" {
			continue
		}
		name := strings.TrimSpace(m.AuthorName)
		if name == "" {
			name = m.AuthorID
		}
		if !m.Bot && m.AuthorID != "" {
			humans++
			slot := byMember[m.AuthorID]
			if slot == nil {
				slot = &memberDay{id: m.AuthorID, name: name}
				byMember[m.AuthorID] = slot
			}
			if name != "" {
				slot.name = name
			}
			slot.lines = append(slot.lines, clip(text, 180))
		}
		lines = append(lines, name+": "+clip(text, 180))
	}
	if done {
		slog.Info("memory batch skip", "channel", channelID, "date", start.Format("2006-01-02"), "cause", "done")
		return nil
	}
	if humans == 0 {
		slog.Info("memory batch skip", "channel", channelID, "date", start.Format("2006-01-02"), "cause", "empty")
		return r.Memory.MarkRan(ctx, "summary", channelID, "", start)
	}
	body, _, usage, model, latency, err := r.complete(ctx, channelID, "memory_summary", summaryPrompt(start, lines), 500, r.memoryEffort())
	if err != nil {
		return err
	}
	if r.Memory != nil {
		_ = r.Memory.LogUsage(ctx, "memory_summary", channelID, model, usage, latency)
	}
	summary, err := parseSummary(body)
	if err != nil {
		return err
	}
	summary = clip(summary, 800)
	if summary == "" {
		return fmt.Errorf("empty summary")
	}
	if err := r.Memory.PutSummary(ctx, channelID, start, summary); err != nil {
		return err
	}
	if err := r.Memory.MarkRan(ctx, "summary", channelID, "", start); err != nil {
		return err
	}
	slog.Info("memory batch summary", "channel", channelID, "date", start.Format("2006-01-02"), "messages", humans, "model", model)
	return nil
}

func (r *Runner) curate(ctx context.Context, member *memberDay, day time.Time) error {
	if member == nil || member.id == "" || len(member.lines) == 0 {
		return nil
	}
	done, err := r.Memory.Ran(ctx, notesKind, "", member.id, day)
	if err != nil {
		return err
	}
	if done {
		slog.Info("memory batch skip", "member", member.id, "date", day.Format("2006-01-02"), "cause", "done")
		return nil
	}
	existing, err := r.Memory.Notes(ctx, member.id)
	if err != nil {
		return err
	}
	raw, finish, usage, model, latency, err := r.complete(ctx, "ses_notes_"+member.id, "memory_notes", notesPrompt(member, existing, r.noteCap()), notesMaxTokens, "none")
	if err != nil {
		return err
	}
	_ = r.Memory.LogUsage(ctx, "memory_notes", "", model, usage, latency)
	ops, perr := parseNotes(raw)
	if perr != nil && notesCutOff(perr, finish) {
		slog.Warn("memory notes cut off", "member", member.id, "date", day.Format("2006-01-02"), "finish_reason", finish, "err", perr)
		raw, _, usage, model, latency, err = r.complete(ctx, "ses_notes_"+member.id, "memory_notes", notesPrompt(member, existing, r.noteCap()), notesRetryTokens, "none")
		if err != nil {
			return err
		}
		_ = r.Memory.LogUsage(ctx, "memory_notes", "", model, usage, latency)
		ops, perr = parseNotes(raw)
	}
	if perr != nil {
		return fmt.Errorf("notes parse: %w", perr)
	}
	next := ApplyNotes(ops, r.noteCap())
	if err := r.Memory.ReplaceNotes(ctx, member.id, member.name, next); err != nil {
		return err
	}
	if err := r.Memory.MarkRan(ctx, notesKind, "", member.id, day); err != nil {
		return err
	}
	slog.Info("memory batch notes", "member", member.id, "date", day.Format("2006-01-02"), "kept", len(next), "model", model)
	return nil
}

func (r *Runner) noteCap() int {
	if r.NoteCap <= 0 {
		return 8
	}
	return r.NoteCap
}

func (r *Runner) memoryEffort() string {
	if r == nil || r.Effort == "" {
		return "low"
	}
	return r.Effort
}

func (r *Runner) complete(ctx context.Context, channelID, kind, user string, maxTokens int, effort string) (string, string, llm.Usage, string, time.Duration, error) {
	model := ""
	if r.Model != nil {
		model = r.Model()
	}
	// deepseek-v4.1-flash turns thinking on for reasoning_effort=low.
	// Temperature does not apply in thinking mode, and this path was sending 0
	// anyway. response_format json_schema is not a DeepSeek type (text or
	// json_object only). The 400 retry dropped the schema and kept temperature,
	// so the second attempt failed with the same status.
	// Notes pass effort none so reasoning does not consume the JSON budget.
	req := llm.Request{
		Kind:    kind,
		Session: channelID,
		Messages: []llm.Message{
			{Role: "system", Content: "ルナリアの夜間の記憶整理。JSONだけを返す。秘密、認証情報、一度きりの気分は書かない。日本語。"},
			{Role: "user", Content: user},
		},
		MaxTokens:  maxTokens,
		JSONObject: true,
		SchemaName: kind,
		Model:      model,
		Effort:     effort,
		EffortSet:  true,
	}
	start := time.Now()
	res, err := r.LLM.Complete(ctx, req)
	if err != nil {
		return "", "", llm.Usage{}, model, 0, err
	}
	used := res.Model
	if used == "" {
		used = model
	}
	return res.Content, res.FinishReason, res.Usage, used, time.Since(start), nil
}

// notesCutOff is a JSON object that stopped before it closed, or a length finish.
func notesCutOff(err error, finish string) bool {
	if err == nil {
		return false
	}
	if strings.Contains(err.Error(), "unterminated json") {
		return true
	}
	return finish == "length" || finish == "max_tokens"
}

func summaryPrompt(day time.Time, lines []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "日付: %s\n次の会話を、あとから読める要約にする。400字以内。JSON {\"summary\":\"...\"}。会話が無い事実は足さない。\n", day.Format("2006-01-02"))
	b.WriteString(clip(strings.Join(lines, "\n"), 5000))
	return b.String()
}

func notesPrompt(member *memberDay, existing []string, cap int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "メンバー: %s（%s）\nメモは最大%d件。各本文は短く。\n", member.name, member.id, cap)
	b.WriteString("今のメモ:\n")
	if len(existing) == 0 {
		b.WriteString("（なし）\n")
	} else {
		for _, note := range existing {
			b.WriteString("- ")
			b.WriteString(clip(note, 200))
			b.WriteByte('\n')
		}
	}
	b.WriteString("今日の発言:\n")
	b.WriteString(clip(strings.Join(member.lines, "\n"), 3000))
	b.WriteString("\nJSON {\"notes\":[{\"action\":\"keep|merge|discard\",\"body\":\"...\"}]}。")
	b.WriteString("残すものは keep、まとめ直すものは merge、要らないものは discard。残したい本文はすべて列挙する。discard だけならメモは空になる。")
	return b.String()
}

func parseSummary(raw string) (string, error) {
	obj, err := schema.JSONObject(raw)
	if err != nil {
		return "", err
	}
	var wire struct {
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(obj, &wire); err != nil {
		return "", err
	}
	return strings.TrimSpace(wire.Summary), nil
}

func parseNotes(raw string) ([]NoteOp, error) {
	obj, err := schema.JSONObject(raw)
	if err != nil {
		return nil, err
	}
	var wire struct {
		Notes []struct {
			Action string `json:"action"`
			Body   string `json:"body"`
		} `json:"notes"`
	}
	if err := json.Unmarshal(obj, &wire); err != nil {
		return nil, err
	}
	if len(wire.Notes) == 0 {
		return nil, fmt.Errorf("notes missing")
	}
	out := make([]NoteOp, 0, len(wire.Notes))
	for _, n := range wire.Notes {
		out = append(out, NoteOp{Action: n.Action, Body: n.Body})
	}
	return out, nil
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
