package discordbot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/tools"
)

const (
	searchPageSize  = 25
	searchOffsetMax = 9975
	searchWaitCap   = 10 * time.Second
)

// tokenInBody は失敗ログにトークンを残さないための印。値そのものは持たない。
var tokenInBody = regexp.MustCompile(`Bot [A-Za-z0-9._\-]+`)

// GuildSearch は公式の Search Guild Messages を叩く。
// discordgo は 200/201/204 以外を失敗にし、GET にも空ボディを付ける。
// インデックス準備中の 202 と、確認できたクエリ（limit 25、offset、author_id、channel_id）を
// ボディの無い GET で扱う。
type GuildSearch struct {
	Token string
	HTTP  *http.Client
	Sleep func(time.Duration)
	// Perm は (見られる, 判定できた)。判定できないときは落とさない。
	Perm func(userID, channelID string) (view bool, known bool)
	NSFW func(channelID string) bool
	// Cap は1回に取る件数。0 なら 100。200 を超えない。
	Cap int
}

// Search は最大 Cap 件までページする。202 と 429 は1回だけ待つ。
func (g *GuildSearch) Search(ctx context.Context, guildID, userID string, q tools.Query) (tools.Page, error) {
	if g == nil || strings.TrimSpace(g.Token) == "" || !digits(guildID) {
		return tools.Page{}, tools.ErrSearchDenied
	}
	if q.ChannelID != "" && g.hidden(userID, q.ChannelID) {
		return tools.Page{}, tools.ErrSearchHidden
	}
	capN := g.want(q)
	pageLimit := searchPageSize
	if !q.Sample && capN < pageLimit {
		pageLimit = capN
	}
	body, err := g.get(ctx, guildID, q, pageLimit, 0)
	if err != nil {
		return tools.Page{}, err
	}
	hits, total, err := parseSearchPage(body, guildID)
	if err != nil {
		return tools.Page{}, err
	}
	pages := (capN + searchPageSize - 1) / searchPageSize
	if pages < 1 {
		pages = 1
	}
	if pages > 8 {
		pages = 8
	}
	offsets := []int{0}
	if len(hits) >= pageLimit {
		if q.Sample && total > capN {
			offsets = spreadOffsets(total, pages)
		} else {
			for off := pageLimit; len(offsets) < pages && off < total && off <= searchOffsetMax; off += searchPageSize {
				offsets = append(offsets, off)
			}
		}
	}
	for _, off := range offsets {
		if off == 0 {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		next, err := g.get(ctx, guildID, q, searchPageSize, off)
		if err != nil {
			logSearchErr(err)
			break
		}
		more, _, err := parseSearchPage(next, guildID)
		if err != nil {
			slog.Warn("guild search", "status", 0, "body", redact([]byte(err.Error()), g.Token))
			break
		}
		hits = append(hits, more...)
		if len(more) < searchPageSize {
			break
		}
	}
	hits = dedupeHits(hits)
	if len(hits) > capN {
		hits = hits[:capN]
	}
	kept := hits[:0]
	for _, h := range hits {
		if g.keep(userID, q.ChannelID, h) {
			kept = append(kept, h)
		}
	}
	return tools.Page{Hits: kept, Total: total}, nil
}

func (g *GuildSearch) want(q tools.Query) int {
	n := g.Cap
	if n <= 0 {
		n = 100
	}
	if n > 200 {
		n = 200
	}
	if q.Limit > 0 && q.Limit < n {
		n = q.Limit
	}
	if n < 1 {
		n = 1
	}
	return n
}

func (g *GuildSearch) hidden(userID, channelID string) bool {
	if g.Perm == nil || userID == "" || channelID == "" {
		return false
	}
	view, known := g.Perm(userID, channelID)
	return known && !view
}

func (g *GuildSearch) keep(userID, asked string, h tools.Hit) bool {
	if h.ChannelID == "" || h.MessageID == "" || h.GuildID == "" {
		return false
	}
	if g.NSFW != nil && g.NSFW(h.ChannelID) && h.ChannelID != asked {
		return false
	}
	if g.Perm == nil || userID == "" {
		return true
	}
	view, known := g.Perm(userID, h.ChannelID)
	if !known {
		return true
	}
	return view
}

func (g *GuildSearch) get(ctx context.Context, guildID string, q tools.Query, limit, offset int) ([]byte, error) {
	raw := "https://discord.com/api/v10/guilds/" + guildID + "/messages/search?" + searchValues(q, limit, offset).Encode()
	waited202 := false
	waited429 := false
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		status, body, hdr, err := g.do(ctx, raw)
		if err != nil {
			return nil, err
		}
		switch status {
		case http.StatusOK:
			return body, nil
		case http.StatusAccepted:
			if waited202 {
				return nil, &tools.StatusError{Status: status, Snippet: redact(body, g.Token)}
			}
			waited202 = true
			g.wait(ctx, retryAfter(body, hdr))
		case http.StatusTooManyRequests:
			if waited429 {
				return nil, &tools.StatusError{Status: status, Snippet: redact(body, g.Token)}
			}
			waited429 = true
			g.wait(ctx, retryAfter(body, hdr))
		default:
			return nil, &tools.StatusError{Status: status, Snippet: redact(body, g.Token)}
		}
	}
}

func (g *GuildSearch) do(ctx context.Context, rawURL string) (int, []byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	token := strings.TrimSpace(g.Token)
	if !strings.HasPrefix(token, "Bot ") {
		token = "Bot " + token
	}
	req.Header.Set("Authorization", token)
	req.Header.Set("User-Agent", "DiscordBot (https://github.com/MiragePiyo/lunaria, 1.0)")
	client := g.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, resp.Header, err
	}
	return resp.StatusCode, body, resp.Header, nil
}

func (g *GuildSearch) wait(ctx context.Context, d time.Duration) {
	if d <= 0 {
		d = 300 * time.Millisecond
	}
	if d > searchWaitCap {
		d = searchWaitCap
	}
	if g.Sleep != nil {
		g.Sleep(d)
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func searchValues(q tools.Query, limit, offset int) url.Values {
	v := url.Values{}
	if limit < 1 {
		limit = 1
	}
	if limit > searchPageSize {
		limit = searchPageSize
	}
	v.Set("limit", strconv.Itoa(limit))
	if offset > 0 {
		if offset > searchOffsetMax {
			offset = searchOffsetMax
		}
		v.Set("offset", strconv.Itoa(offset))
	}
	sortBy := q.SortBy
	if sortBy != "relevance" {
		sortBy = "timestamp"
	}
	v.Set("sort_by", sortBy)
	if q.SortOrder == "asc" {
		v.Set("sort_order", "asc")
	} else {
		v.Set("sort_order", "desc")
	}
	if strings.TrimSpace(q.Content) != "" {
		v.Set("content", q.Content)
	}
	if snowflakeID(q.AuthorID) {
		v.Add("author_id", q.AuthorID)
	}
	if snowflakeID(q.ChannelID) {
		v.Add("channel_id", q.ChannelID)
	}
	for _, h := range q.Has {
		switch h {
		case "link", "embed", "file", "video", "image", "sound", "sticker", "poll", "snapshot":
			v.Add("has", h)
		}
	}
	if ext := strings.TrimSpace(q.AttachExt); ext != "" {
		v.Set("attachment_extension", ext)
	}
	if name := strings.TrimSpace(q.AttachName); name != "" {
		v.Set("attachment_filename", name)
	}
	if !q.After.IsZero() {
		v.Set("min_id", tools.Snowflake(q.After))
	}
	if !q.Before.IsZero() {
		v.Set("max_id", tools.Snowflake(q.Before))
	}
	return v
}

func spreadOffsets(total, pages int) []int {
	if pages < 1 {
		pages = 1
	}
	maxOff := total - 1
	if maxOff > searchOffsetMax {
		maxOff = searchOffsetMax
	}
	if maxOff < 0 {
		maxOff = 0
	}
	if pages == 1 || maxOff == 0 {
		return []int{0}
	}
	seen := map[int]bool{}
	out := make([]int, 0, pages)
	for i := 0; i < pages; i++ {
		off := maxOff * i / (pages - 1)
		if seen[off] {
			continue
		}
		seen[off] = true
		out = append(out, off)
	}
	return out
}

func retryAfter(body []byte, hdr http.Header) time.Duration {
	var payload struct {
		RetryAfter float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &payload) == nil && payload.RetryAfter > 0 {
		return time.Duration(payload.RetryAfter * float64(time.Second))
	}
	if hdr != nil {
		if v := hdr.Get("Retry-After"); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
				return time.Duration(f * float64(time.Second))
			}
		}
	}
	return 300 * time.Millisecond
}

func redact(body []byte, token string) string {
	s := strings.ReplaceAll(string(body), "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	if token != "" {
		s = strings.ReplaceAll(s, token, "")
		s = strings.ReplaceAll(s, strings.TrimPrefix(token, "Bot "), "")
	}
	s = tokenInBody.ReplaceAllString(s, "")
	rs := []rune(s)
	if len(rs) > 180 {
		s = string(rs[:180])
	}
	return strings.TrimSpace(s)
}

func logSearchErr(err error) {
	warnDiscord("guild search", err)
}

func warnDiscord(what string, err error) {
	if err == nil {
		return
	}
	var se *tools.StatusError
	if errors.As(err, &se) {
		slog.Warn(what, "status", se.Status, "body", se.Snippet)
		return
	}
	status := 0
	body := redact([]byte(err.Error()), "")
	var rest *discordgo.RESTError
	if errors.As(err, &rest) && rest.Response != nil {
		status = rest.Response.StatusCode
		body = redact(rest.ResponseBody, "")
	}
	slog.Warn(what, "status", status, "body", body)
}

func parseSearchPage(body []byte, guildID string) ([]tools.Hit, int, error) {
	var wrap struct {
		Messages json.RawMessage `json:"messages"`
		Total    int             `json:"total_results"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		return nil, 0, err
	}
	if len(wrap.Messages) == 0 {
		return nil, wrap.Total, nil
	}
	var groups [][]searchMessage
	if err := json.Unmarshal(wrap.Messages, &groups); err != nil {
		var flat []searchMessage
		if err2 := json.Unmarshal(wrap.Messages, &flat); err2 != nil {
			return nil, 0, err
		}
		groups = [][]searchMessage{flat}
	}
	hits := make([]tools.Hit, 0, len(groups))
	for _, group := range groups {
		if h, ok := pickHit(group, guildID); ok {
			hits = append(hits, h)
		}
	}
	return hits, wrap.Total, nil
}

type searchMessage struct {
	ID        string    `json:"id"`
	ChannelID string    `json:"channel_id"`
	GuildID   string    `json:"guild_id"`
	Content   string    `json:"content"`
	Timestamp time.Time `json:"timestamp"`
	Hit       bool      `json:"hit"`
	Author    struct {
		Username   string `json:"username"`
		GlobalName string `json:"global_name"`
	} `json:"author"`
}

func pickHit(group []searchMessage, guildID string) (tools.Hit, bool) {
	if len(group) == 0 {
		return tools.Hit{}, false
	}
	chosen := &group[0]
	for i := range group {
		if group[i].Hit {
			chosen = &group[i]
			break
		}
	}
	if chosen.ID == "" {
		return tools.Hit{}, false
	}
	author := strings.TrimSpace(chosen.Author.GlobalName)
	if author == "" {
		author = chosen.Author.Username
	}
	gid := chosen.GuildID
	if gid == "" {
		gid = guildID
	}
	return tools.Hit{
		GuildID:   gid,
		ChannelID: chosen.ChannelID,
		MessageID: chosen.ID,
		Author:    author,
		Excerpt:   chosen.Content,
		At:        chosen.Timestamp,
	}, true
}

func dedupeHits(in []tools.Hit) []tools.Hit {
	seen := map[string]bool{}
	out := make([]tools.Hit, 0, len(in))
	for _, h := range in {
		if h.MessageID == "" || seen[h.MessageID] {
			continue
		}
		seen[h.MessageID] = true
		out = append(out, h)
	}
	return out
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

func digits(s string) bool {
	if s == "" || len(s) > 22 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func denied(err error) bool {
	var rest *discordgo.RESTError
	if !errors.As(err, &rest) || rest == nil || rest.Response == nil {
		return false
	}
	switch rest.Response.StatusCode {
	case http.StatusForbidden, http.StatusUnauthorized, http.StatusNotFound:
		return true
	}
	if rest.Message != nil && (rest.Message.Code == 50001 || rest.Message.Code == 50013) {
		return true
	}
	return false
}

// MissingAccess は投稿権限が無くて送るのをやめるときの印。
func MissingAccess(err error) bool {
	return denied(err)
}

// MemberView は要求者がチャンネルを見られるかと、判定できたかを返す。
// メンバーが state に無く、取得にも失敗したときは知らない、として検索自体は止めない。
func (b *Bot) MemberView(userID, channelID string) (bool, bool) {
	if b == nil || b.Session == nil || userID == "" || channelID == "" {
		return false, false
	}
	perm, err := b.Session.UserChannelPermissions(userID, channelID)
	if err != nil {
		return false, false
	}
	return perm&discordgo.PermissionViewChannel != 0, true
}

// MemberCanView は要求者がそのチャンネルを見られるときだけ真。分からなければ偽。
func (b *Bot) MemberCanView(userID, channelID string) bool {
	view, known := b.MemberView(userID, channelID)
	return known && view
}

// ChannelNSFW は state 上で NSFW と分かるチャンネル。
func (b *Bot) ChannelNSFW(channelID string) bool {
	if b == nil || b.Session == nil || b.Session.State == nil || channelID == "" {
		return false
	}
	ch, err := b.Session.State.Channel(channelID)
	if err != nil || ch == nil {
		return false
	}
	return ch.NSFW
}

// ChannelNames はギルドのチャンネル名。state が空なら空。
func (b *Bot) ChannelNames(guildID string) []tools.ChannelName {
	if b == nil || b.Session == nil || b.Session.State == nil || guildID == "" {
		return nil
	}
	b.Session.State.RLock()
	defer b.Session.State.RUnlock()
	var guild *discordgo.Guild
	for _, g := range b.Session.State.Guilds {
		if g != nil && g.ID == guildID {
			guild = g
			break
		}
	}
	if guild == nil {
		return nil
	}
	out := make([]tools.ChannelName, 0, len(guild.Channels))
	for _, ch := range guild.Channels {
		if ch == nil || ch.Name == "" {
			continue
		}
		out = append(out, tools.ChannelName{ID: ch.ID, Name: ch.Name})
	}
	return out
}

// IdentifyIntents はゲートウェイに出すインテント。
// 検索で本文を受け取るには MESSAGE_CONTENT が要る。履歴を読む権限はインテントではなくチャンネル権限。
func IdentifyIntents() discordgo.Intent {
	return discordgo.IntentsGuilds | discordgo.IntentsGuildMessages | discordgo.IntentGuildMessageReactions | discordgo.IntentMessageContent
}
