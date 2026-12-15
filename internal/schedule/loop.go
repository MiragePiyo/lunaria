package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Book は期限の行を一つずつ取る。
type Book interface {
	Due(ctx context.Context, now time.Time) ([]Row, error)
	Claim(ctx context.Context, row Row, lease time.Time) (bool, error)
	Finish(ctx context.Context, id int64, next time.Time, enabled bool) error
}

// Checker は発言前の事前チェック。speak が偽なら投稿しない。
type Checker interface {
	Check(ctx context.Context, kind string, args []byte) (note string, speak bool, err error)
}

// Speaker は用件を台詞にする。channelID は OpenCode の session に使う。
type Speaker interface {
	Speak(ctx context.Context, channelID, prompt, facts string) (string, error)
}

// Runner は期限の予約を投稿する。天気とリマインドはコードだけで文を作る。
type Runner struct {
	Book   Book
	Report *Report
	// Check は仕様が無い古い天気行の予備。新しい行は Report を使う。
	Check Checker
	// Speak は kind=live のための入口。実行時には呼ばない。
	Speak Speaker
	Send  func(channelID, text string) error
	Now   func() time.Time
}

// Loop は毎分見る。表が落ちていても、呼び出し元のボットは止めない。
func Loop(ctx context.Context, r Runner, every time.Duration) {
	if every <= 0 {
		every = time.Minute
	}
	tick(ctx, r)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick(ctx, r)
		}
	}
}

func tick(ctx context.Context, r Runner) {
	if r.Book == nil {
		return
	}
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	rows, err := r.Book.Due(ctx, now)
	if err != nil {
		slog.Warn("schedule due", "err", err)
		return
	}
	var claimed []Row
	for _, row := range rows {
		ok, err := r.Book.Claim(ctx, row, now.Add(2*time.Hour))
		if err != nil {
			slog.Warn("schedule claim", "err", err, "id", row.ID)
			continue
		}
		if !ok {
			continue
		}
		claimed = append(claimed, row)
	}
	for _, group := range groupDue(claimed) {
		runGroup(ctx, r, group, now)
	}
}

type dueGroup struct {
	channel string
	rows    []Row
}

// groupDue は同じチャンネルの、同じ分に期限の行を一つにまとめる。
func groupDue(rows []Row) []dueGroup {
	order := []string{}
	bucket := map[string][]Row{}
	for _, row := range rows {
		at := row.NextRunAt.In(tokyo).Truncate(time.Minute)
		key := row.ChannelID + "|" + at.Format(time.RFC3339)
		if _, ok := bucket[key]; !ok {
			order = append(order, key)
		}
		bucket[key] = append(bucket[key], row)
	}
	out := make([]dueGroup, 0, len(order))
	for _, key := range order {
		rows := bucket[key]
		channel := ""
		if len(rows) > 0 {
			channel = rows[0].ChannelID
		}
		out = append(out, dueGroup{channel: channel, rows: rows})
	}
	return out
}

func runGroup(ctx context.Context, r Runner, group dueGroup, now time.Time) {
	var lines []string
	var speakRows []Row
	for _, row := range group.rows {
		line, speak, err := renderRow(ctx, r, row, now)
		if err != nil {
			slog.Warn("schedule check", "err", err, "id", row.ID)
			next, enabled := Retry(row, now)
			finish(ctx, r, row.ID, next, enabled)
			continue
		}
		if !speak || strings.TrimSpace(line) == "" {
			next, enabled := Advance(row, now)
			finish(ctx, r, row.ID, next, enabled)
			continue
		}
		lines = append(lines, strings.TrimSpace(line))
		speakRows = append(speakRows, row)
	}
	if len(lines) == 0 {
		return
	}
	text := strings.Join(lines, "\n")
	if r.Send != nil {
		if err := r.Send(group.channel, text); err != nil {
			slog.Warn("schedule send", "err", err, "channel", group.channel)
			for _, row := range speakRows {
				next, enabled := Retry(row, now)
				finish(ctx, r, row.ID, next, enabled)
			}
			return
		}
	}
	for _, row := range speakRows {
		next, enabled := Advance(row, now)
		finish(ctx, r, row.ID, next, enabled)
	}
}

func renderRow(ctx context.Context, r Runner, row Row, now time.Time) (string, bool, error) {
	spec := specFromRow(row)
	switch spec.Kind {
	case KindLive:
		// TODO: kind=live は実行時にモデルへ渡す種別。ここでは話さない。
		slog.Info("schedule live skipped", "id", row.ID)
		return "", false, nil
	case KindWeather:
		if r.Report == nil && r.Check != nil {
			note, speak, err := r.Check.Check(ctx, row.CheckKind, row.CheckArgs)
			if err != nil || !speak {
				return "", speak, err
			}
			return spec.Say(note, now), true, nil
		}
		if r.Report == nil {
			return "", false, fmt.Errorf("forecast unavailable")
		}
		facts, speak, err := r.Report.Eval(ctx, spec, now)
		if err != nil || !speak {
			return "", false, err
		}
		return spec.Say(facts, now), true, nil
	default:
		spec.Kind = KindReminder
		return spec.Say("", now), true, nil
	}
}

func specFromRow(row Row) Spec {
	spec := ParseSpec(row.Spec)
	if spec.Kind != "" {
		if spec.RequesterID == "" {
			spec.RequesterID = row.MemberID
		}
		if len(spec.MentionIDs) == 0 && row.MentionID != "" {
			spec.MentionIDs = []string{row.MentionID}
		}
		spec.RowID = row.ID
		return spec
	}
	if row.CheckKind == KindWeather {
		var in rainArgs
		_ = json.Unmarshal(row.CheckArgs, &in)
		spec = Spec{
			Kind:      KindWeather,
			Condition: in.Condition,
			MinPop:    in.MinPop,
			Request:   row.Prompt,
			Subject:   "天気",
		}
		if spec.Condition == "" {
			spec.Condition = "rain"
		}
		for _, name := range in.Places {
			spec.Places = append(spec.Places, Place{Name: strings.TrimSpace(name)})
		}
		spec.Templates = defaultTemplates(spec.Kind, spec.Condition)
		spec.RowID = row.ID
		return spec
	}
	return Spec{
		Kind:        KindReminder,
		Subject:     row.Prompt,
		RequesterID: row.MemberID,
		MentionIDs:  mentionIDs(row.MentionID),
		Templates:   []string{row.Prompt},
		RowID:       row.ID,
	}
}

func mentionIDs(id string) []string {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	return []string{id}
}

func finish(ctx context.Context, r Runner, id int64, next time.Time, enabled bool) {
	if err := r.Book.Finish(ctx, id, next, enabled); err != nil {
		slog.Warn("schedule finish", "err", err, "id", id)
	}
}
