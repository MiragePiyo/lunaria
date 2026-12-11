package tools

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// MessageSearch は参加中のサーバーからメッセージを探す。
type MessageSearch interface {
	Search(ctx context.Context, guildID, userID string, q Query) (Page, error)
}

// MemberLookup は表示名やニックネームをメンバー ID に合わせる。
type MemberLookup interface {
	FindMember(ctx context.Context, guildID, query string) (id, display string, ok bool)
}

var loggedToken = regexp.MustCompile(`Bot [A-Za-z0-9._\-]+`)

func (r *Registry) searchLine(ctx context.Context, raw json.RawMessage) (string, error) {
	if r == nil || r.Messages == nil {
		return "今は検索できないよ", nil
	}
	who := CallerFrom(ctx)
	if who.GuildID == "" {
		return "サーバーの中だけ探せるよ", nil
	}
	q, ok := searchQuery(raw, r.now(), r.loc(), who.Mentions)
	if !ok {
		return "何を探せばいいかわからないよ", nil
	}
	if err := r.resolveAuthor(ctx, who, &q); err != nil {
		return err.Error(), nil
	}
	if q.AllChannels {
		q.ChannelID = ""
		q.ChannelHint = ""
	} else if q.ChannelHint != "" {
		if r.Channels == nil {
			return "そのチャンネルは見つからないよ", nil
		}
		id, found := ResolveChannel(q.ChannelHint, r.Channels(who.GuildID))
		if !found {
			return "そのチャンネルは見つからないよ", nil
		}
		q.ChannelID = id
	} else if q.ChannelID == "" {
		q.ChannelID = who.ChannelID
	}
	q.Limit = clampSearchCount(q.Limit, r.SearchCap)
	page, err := r.Messages.Search(ctx, who.GuildID, who.AuthorID, q)
	if errors.Is(err, ErrSearchHidden) {
		return "そのチャンネルは見られないよ", nil
	}
	if err != nil {
		logSearchFailure(err)
		return r.historyFallback(ctx, q.ChannelID, authorQuery(q))
	}
	return FormatSearchResult(page.Total, len(page.Hits), page.Hits, r.loc()), nil
}

func (r *Registry) resolveAuthor(ctx context.Context, who Caller, q *Query) error {
	if q.AuthorID != "" {
		id, name := splitAuthor(q.AuthorID)
		if id != "" {
			q.AuthorID = id
			q.AuthorName = ""
		} else if name != "" {
			q.AuthorName = name
			q.AuthorID = ""
		}
	}
	if q.AuthorName != "" && q.AuthorID == "" {
		if id, ok := who.Mentions[strings.ToLower(q.AuthorName)]; ok {
			q.AuthorID = id
		}
	}
	if q.AuthorName != "" && q.AuthorID == "" && r.Sched != nil {
		id, found, err := r.Sched.MemberIDByName(ctx, q.AuthorName)
		if err != nil {
			slog.Warn("search member", "status", 0, "body", scrubLog(err.Error()))
		} else if found {
			q.AuthorID = id
		}
	}
	if q.AuthorName != "" && q.AuthorID == "" && r.Members != nil {
		id, _, ok := r.Members.FindMember(ctx, who.GuildID, q.AuthorName)
		if ok && id != "" {
			q.AuthorID = id
		}
	}
	if q.AuthorName != "" && q.AuthorID == "" {
		return errString("その人は見つからないよ")
	}
	return nil
}

func (r *Registry) historyFallback(ctx context.Context, channelID, query string) (string, error) {
	note := "検索は使えなかったから、このチャンネルの直近を見た"
	if query != "" && r.HistoryScan != nil {
		line, err := r.HistoryScan(ctx, channelID, query, 100)
		if err == nil && strings.TrimSpace(line) != "" {
			return note + "\n" + line, nil
		}
		if err != nil {
			logSearchFailure(err)
		}
	}
	if query != "" && r.History != nil {
		line, err := r.History(ctx, channelID, query, 100)
		if err == nil && strings.TrimSpace(line) != "" {
			return note + "\n" + line, nil
		}
	}
	return "今は検索できないよ", nil
}

func authorQuery(q Query) string {
	if q.AuthorID != "" {
		return q.AuthorID
	}
	return q.AuthorName
}

func logSearchFailure(err error) {
	var se *StatusError
	if errors.As(err, &se) {
		slog.Warn("guild search", "status", se.Status, "body", scrubLog(se.Snippet))
		return
	}
	msg := ""
	if err != nil {
		msg = scrubLog(err.Error())
	}
	slog.Warn("guild search", "status", 0, "body", msg)
}

func scrubLog(s string) string {
	s = loggedToken.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\n", " ")
	if utf8.RuneCountInString(s) > 180 {
		s = string([]rune(s)[:180])
	}
	return strings.TrimSpace(s)
}

func searchQuery(raw json.RawMessage, now time.Time, loc *time.Location, mentions map[string]string) (Query, bool) {
	text := argString(raw, "text")
	var q Query
	ok := false
	if text != "" {
		q, ok = ParseHistoryAsk(text, now, loc, mentions)
	}
	if author := firstArg(raw, "author", "author_id"); author != "" {
		id, name := splitAuthor(author)
		q.AuthorID = id
		q.AuthorName = name
		ok = true
	}
	if ch := firstArg(raw, "channel", "channel_id"); ch != "" {
		applyChannelArg(ch, &q)
		ok = true
	}
	if content := argString(raw, "content"); content != "" {
		q.Content = clipRunes(content, 200)
		ok = true
	}
	if has := argString(raw, "has"); has != "" {
		q.Has = splitHas(has)
		ok = true
	}
	if ext := argString(raw, "attachment_extension"); ext != "" {
		q.AttachExt = ext
		ok = true
	}
	if name := argString(raw, "attachment_filename"); name != "" {
		q.AttachName = name
		ok = true
	}
	if s := argString(raw, "after"); s != "" {
		if t, parsed := parseWhen(s, loc, false); parsed {
			q.After = t
			ok = true
		}
	}
	if s := argString(raw, "before"); s != "" {
		if t, parsed := parseWhen(s, loc, true); parsed {
			q.Before = t
			ok = true
		}
	}
	if sort := firstArg(raw, "sort", "sort_by"); sort != "" {
		applySort(sort, &q)
		ok = true
	}
	if n := firstArg(raw, "count", "limit"); n != "" {
		if v, err := strconv.Atoi(n); err == nil {
			q.Limit = v
		}
	}
	if argString(raw, "sample") == "true" || argString(raw, "sample") == "1" {
		q.Sample = true
	}
	if strings.Contains(text, "サーバー全体") || strings.EqualFold(firstArg(raw, "channel", "channel_id"), "all") {
		q.AllChannels = true
		q.ChannelID = ""
		q.ChannelHint = ""
	}
	if q.Content == "" && funnyAsk(text) {
		q.Sample = true
	}
	if q.SortBy == "" {
		if q.Content != "" && !strings.Contains(text, "いつ") {
			q.SortBy = "relevance"
		} else {
			q.SortBy = "timestamp"
		}
		if q.SortOrder == "" {
			q.SortOrder = "desc"
		}
	}
	if !ok {
		return Query{}, false
	}
	return q, true
}

func firstArg(raw json.RawMessage, keys ...string) string {
	for _, key := range keys {
		if s := strings.TrimSpace(argString(raw, key)); s != "" {
			return s
		}
	}
	return ""
}

func splitAuthor(s string) (id, name string) {
	s = strings.TrimSpace(s)
	if m := regexp.MustCompile(`^<@!?(\d+)>$`).FindStringSubmatch(s); m != nil {
		return m[1], ""
	}
	if snowflakeID(s) {
		return s, ""
	}
	s = strings.TrimPrefix(s, "@")
	return "", strings.TrimSpace(s)
}

func applyChannelArg(ch string, q *Query) {
	ch = strings.TrimSpace(ch)
	if ch == "" {
		return
	}
	if ch == "all" || ch == "サーバー全体" || strings.EqualFold(ch, "all") {
		q.AllChannels = true
		q.ChannelID = ""
		q.ChannelHint = ""
		return
	}
	if m := regexp.MustCompile(`^<#(\d+)>$`).FindStringSubmatch(ch); m != nil {
		q.ChannelID = m[1]
		return
	}
	if snowflakeID(ch) {
		q.ChannelID = ch
		return
	}
	q.ChannelHint = strings.TrimPrefix(ch, "#")
}

func applySort(sort string, q *Query) {
	switch strings.ToLower(strings.TrimSpace(sort)) {
	case "oldest", "old", "asc":
		q.SortBy, q.SortOrder = "timestamp", "asc"
	case "relevance", "関連":
		q.SortBy, q.SortOrder = "relevance", "desc"
	default:
		q.SortBy, q.SortOrder = "timestamp", "desc"
	}
}

func splitHas(s string) []string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '　' })
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseWhen(s string, loc *time.Location, end bool) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if loc == nil {
		loc = time.FixedZone("JST", 9*3600)
	}
	layouts := []struct {
		layout string
		day    bool
	}{
		{"2006-01-02 15:04", false},
		{"2006-01-02", true},
		{"2006/01/02", true},
	}
	for _, item := range layouts {
		t, err := time.ParseInLocation(item.layout, s, loc)
		if err != nil {
			continue
		}
		if end && item.day {
			t = t.AddDate(0, 0, 1)
		}
		return t, true
	}
	return time.Time{}, false
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n])
	}
	return s
}

func snowflakeID(s string) bool {
	if len(s) < 17 || len(s) > 20 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func clampSearchCount(n, cap int) int {
	if cap <= 0 {
		cap = 100
	}
	if cap > 200 {
		cap = 200
	}
	if n <= 0 || n > cap {
		return cap
	}
	return n
}
