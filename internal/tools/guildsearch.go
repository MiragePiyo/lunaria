package tools

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// ErrSearchLater はインデックスがまだ無く、少し待っても検索できなかった。
	ErrSearchLater = errors.New("search later")
	// ErrSearchDenied は権限が無くて検索できない。
	ErrSearchDenied = errors.New("search denied")
	// ErrSearchHidden は要求者がそのチャンネルを見られない。
	ErrSearchHidden = errors.New("search hidden")
)

// StatusError は Discord の検索が HTTP で失敗したとき。Snippet にトークンは入れない。
type StatusError struct {
	Status  int
	Snippet string
}

func (e *StatusError) Error() string {
	if e == nil {
		return "http"
	}
	return fmt.Sprintf("HTTP %d", e.Status)
}

const discordEpochMs = int64(1420070400000)

// Query はサーバー内メッセージ検索の条件。
type Query struct {
	Content     string
	AuthorID    string
	AuthorName  string
	ChannelID   string
	ChannelHint string
	Has         []string
	After       time.Time
	Before      time.Time
	SortBy      string
	SortOrder   string
	// Limit は取りたい件数。0 なら呼び出し側の既定。
	Limit int
	// Sample は語句が無く、範囲の広いところから拾う。
	Sample bool
	// AllChannels はサーバー全体。チャンネルでは絞らない。
	AllChannels bool
	AttachExt   string
	AttachName  string
}

// Page は検索の1回分。Total は Discord の total_results。
type Page struct {
	Hits  []Hit
	Total int
}

// Hit は検索で見えたメッセージ。NSFW は呼び出し側が埋める。
type Hit struct {
	GuildID   string
	ChannelID string
	MessageID string
	Author    string
	Excerpt   string
	At        time.Time
	NSFW      bool
}

// ChannelName はヒントをチャンネル ID にするための名前。
type ChannelName struct {
	ID   string
	Name string
}

var (
	searchMention = regexp.MustCompile(`<@!?(\d+)>|@([A-Za-z0-9_.]+)`)
	searchChannel = regexp.MustCompile(`#([^\s#]{1,80})|「([^」]{1,40})」(?:チャンネル|で)`)
	snowflakeTok  = regexp.MustCompile(`\d{17,20}`)
	daysAgo       = regexp.MustCompile(`(\d+)\s*日前`)
	bareMention   = regexp.MustCompile(`<@!?\d+>|<@&\d+>|@everyone|@here`)
)

// Snowflake は時刻を Discord の雪片 ID にする。そのミリ秒の先頭になる。
func Snowflake(t time.Time) string {
	ms := t.UnixMilli()
	if ms < discordEpochMs {
		return "0"
	}
	return strconv.FormatUint(uint64(ms-discordEpochMs)<<22, 10)
}

// ParseSearch は「先週スプラの話してたのいつ？」「@name が前に貼ってたリンク探して」を読む。
func ParseSearch(text string, now time.Time, loc *time.Location, mentions map[string]string) (Query, bool) {
	text = strings.TrimSpace(text)
	if text == "" || !searchShaped(text) {
		return Query{}, false
	}
	if loc == nil {
		loc = time.FixedZone("JST", 9*3600)
	}
	now = now.In(loc)
	q := Query{SortBy: "timestamp", SortOrder: "desc"}
	if m := searchMention.FindStringSubmatch(text); m != nil {
		if m[1] != "" {
			q.AuthorID = m[1]
		} else {
			q.AuthorName = m[2]
			if id, ok := mentions[strings.ToLower(q.AuthorName)]; ok {
				q.AuthorID = id
			}
		}
	}
	if m := searchChannel.FindStringSubmatch(text); m != nil {
		if m[1] != "" {
			q.ChannelHint = m[1]
		} else {
			q.ChannelHint = m[2]
		}
	}
	switch {
	case strings.Contains(text, "リンク") || strings.Contains(strings.ToLower(text), "url"):
		q.Has = append(q.Has, "link")
	case strings.Contains(text, "画像") || strings.Contains(text, "写真"):
		q.Has = append(q.Has, "image")
	case strings.Contains(text, "動画"):
		q.Has = append(q.Has, "video")
	case strings.Contains(text, "ファイル") || strings.Contains(text, "添付"):
		q.Has = append(q.Has, "file")
	}
	applySearchPeriod(text, now, loc, &q)
	q.Content = searchContent(text)
	if strings.Contains(text, "いつ") {
		q.SortBy = "timestamp"
	} else if q.Content != "" {
		q.SortBy = "relevance"
	}
	finishAsk(text, &q)
	return q, true
}

// ParseHistoryAsk は検索らしい文と、ID を含む履歴の依頼の両方を読む。
func ParseHistoryAsk(text string, now time.Time, loc *time.Location, mentions map[string]string) (Query, bool) {
	if q, ok := ParseSearch(text, now, loc, mentions); ok {
		return q, true
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return Query{}, false
	}
	if loc == nil {
		loc = time.FixedZone("JST", 9*3600)
	}
	now = now.In(loc)
	q := Query{SortBy: "timestamp", SortOrder: "desc"}
	if m := searchMention.FindStringSubmatch(text); m != nil {
		if m[1] != "" {
			q.AuthorID = m[1]
		} else {
			q.AuthorName = m[2]
			if id, ok := mentions[strings.ToLower(q.AuthorName)]; ok {
				q.AuthorID = id
			}
		}
	}
	if m := searchChannel.FindStringSubmatch(text); m != nil {
		if m[1] != "" {
			q.ChannelHint = m[1]
		} else {
			q.ChannelHint = m[2]
		}
	}
	applySearchPeriod(text, now, loc, &q)
	finishAsk(text, &q)
	if q.AuthorID == "" && q.AuthorName == "" && q.ChannelID == "" && q.ChannelHint == "" && !q.AllChannels && len(q.Has) == 0 && q.After.IsZero() {
		return Query{}, false
	}
	return q, true
}

func finishAsk(text string, q *Query) {
	applySnowflakes(text, q)
	if strings.Contains(text, "サーバー全体") {
		q.AllChannels = true
		q.ChannelID = ""
		q.ChannelHint = ""
	}
	if q.Content == "" && funnyAsk(text) {
		q.Sample = true
	}
}

func funnyAsk(text string) bool {
	return strings.Contains(text, "面白") || strings.Contains(text, "おもしろ") || strings.Contains(text, "笑える")
}

func applySnowflakes(text string, q *Query) {
	for _, span := range snowflakeTok.FindAllStringIndex(text, -1) {
		id := text[span[0]:span[1]]
		before := lastRunes(text[:span[0]], 12)
		after := firstRunes(text[span[1]:], 8)
		authorish := strings.Contains(before, "ユーザー") || strings.Contains(after, "ユーザー") || strings.Contains(before, "ID") || strings.Contains(before, "id") || strings.Contains(before, "発言")
		channelish := strings.Contains(before, "チャンネル") || strings.Contains(after, "チャンネル") || strings.HasSuffix(strings.TrimSpace(text[:span[0]]), "#")
		switch {
		case authorish && q.AuthorID == "":
			q.AuthorID = id
		case channelish && q.ChannelID == "":
			q.ChannelID = id
		case q.AuthorID == "":
			q.AuthorID = id
		}
	}
}

func lastRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func searchShaped(body string) bool {
	if strings.Contains(body, "探して") || strings.Contains(body, "検索して") || strings.Contains(body, "捜して") {
		return true
	}
	when := strings.ReplaceAll(body, "いつも", "")
	if strings.Contains(when, "いつ") && (strings.Contains(body, "話") || strings.Contains(body, "貼") || strings.Contains(body, "言") || strings.Contains(body, "書")) {
		return true
	}
	return false
}

func applySearchPeriod(text string, now time.Time, loc *time.Location, q *Query) {
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	switch {
	case strings.Contains(text, "先週"):
		start := weekStart(day)
		q.After = start.AddDate(0, 0, -7)
		q.Before = start
	case strings.Contains(text, "今週"):
		start := weekStart(day)
		q.After = start
		q.Before = start.AddDate(0, 0, 7)
	case strings.Contains(text, "昨日"):
		q.After = day.AddDate(0, 0, -1)
		q.Before = day
	case strings.Contains(text, "今日"):
		q.After = day
		q.Before = day.AddDate(0, 0, 1)
	case strings.Contains(text, "先月"):
		first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
		q.After = first.AddDate(0, -1, 0)
		q.Before = first
	default:
		if m := daysAgo.FindStringSubmatch(foldDigits(text)); m != nil {
			n, _ := strconv.Atoi(m[1])
			if n > 0 && n < 365 {
				q.After = day.AddDate(0, 0, -n)
				q.Before = q.After.AddDate(0, 0, 1)
			}
		}
	}
}

func weekStart(day time.Time) time.Time {
	wd := int(day.Weekday())
	if wd == 0 {
		wd = 7
	}
	return day.AddDate(0, 0, -(wd - 1))
}

func searchContent(text string) string {
	text = searchChannel.ReplaceAllString(text, " ")
	text = searchMention.ReplaceAllString(text, " ")
	for _, w := range []string{
		"検索して", "捜して", "探して", "話してた", "話して", "話した",
		"貼ってた", "貼った", "先週", "今週", "昨日", "今日", "先月",
		"リンク", "画像", "写真", "ファイル", "添付", "動画", "いつ", "前に",
		"のこと", "の話", "って", "だっけ",
	} {
		text = strings.ReplaceAll(text, w, " ")
	}
	text = snowflakeTok.ReplaceAllString(text, " ")
	text = strings.ReplaceAll(text, "サーバー全体", " ")
	text = strings.Trim(text, " 　?？!！。、のをにはがでって")
	if utf8.RuneCountInString(text) > 200 {
		text = string([]rune(text)[:200])
	}
	return strings.TrimSpace(text)
}

// ResolveChannel はヒントをチャンネル名に合わせる。
func ResolveChannel(hint string, list []ChannelName) (string, bool) {
	hint = strings.TrimSpace(strings.TrimPrefix(hint, "#"))
	if hint == "" {
		return "", false
	}
	for _, ch := range list {
		if strings.EqualFold(strings.TrimSpace(ch.Name), hint) {
			return ch.ID, true
		}
	}
	return "", false
}

// VisibleHits は見られないチャンネルと NSFW を落とす。
func VisibleHits(hits []Hit, canView func(channelID string) bool) []Hit {
	out := make([]Hit, 0, len(hits))
	for _, h := range hits {
		if h.NSFW || h.ChannelID == "" || h.MessageID == "" || h.GuildID == "" {
			continue
		}
		if canView != nil && !canView(h.ChannelID) {
			continue
		}
		out = append(out, h)
	}
	return out
}

// FormatSearch はジャンプリンク付きの短い返事。メンション記法は残さない。
func FormatSearch(hits []Hit, loc *time.Location) string {
	if len(hits) == 0 {
		return "見つからなかったよ"
	}
	if loc == nil {
		loc = time.FixedZone("JST", 9*3600)
	}
	var b strings.Builder
	b.WriteString("見つけたよ")
	for _, h := range hits {
		b.WriteByte('\n')
		if !h.At.IsZero() {
			b.WriteString(h.At.In(loc).Format("1/2 15:04"))
			b.WriteByte(' ')
		}
		author := strings.TrimSpace(h.Author)
		if author == "" {
			author = "だれか"
		}
		b.WriteString(author)
		if ex := clipExcerpt(h.Excerpt, 200); ex != "" {
			b.WriteString(": ")
			b.WriteString(ex)
		}
		b.WriteByte('\n')
		b.WriteString("https://discord.com/channels/")
		b.WriteString(h.GuildID)
		b.WriteByte('/')
		b.WriteString(h.ChannelID)
		b.WriteByte('/')
		b.WriteString(h.MessageID)
	}
	return b.String()
}

const searchBudgetRunes = 8000

// FormatSearchResult は件数と、予算に収めたヒットを返す。
func FormatSearchResult(total, looked int, hits []Hit, loc *time.Location) string {
	if len(hits) == 0 {
		if total > 0 {
			return fmt.Sprintf("全%d件中0件を見た", total)
		}
		return "見つからなかったよ"
	}
	if loc == nil {
		loc = time.FixedZone("JST", 9*3600)
	}
	excerpt := 200
	shown := hits
	var body string
	for {
		body = renderHits(shown, loc, excerpt)
		if utf8.RuneCountInString(body) <= searchBudgetRunes {
			break
		}
		if excerpt > 40 {
			excerpt -= 40
			continue
		}
		if len(shown) > 1 {
			shown = shown[:len(shown)-1]
			continue
		}
		break
	}
	if total < looked {
		total = looked
	}
	head := fmt.Sprintf("全%d件中%d件を見た", total, looked)
	if len(shown) < len(hits) {
		head += "\n文面は" + strconv.Itoa(len(shown)) + "件"
	}
	return head + "\n" + body
}

func renderHits(hits []Hit, loc *time.Location, excerpt int) string {
	var b strings.Builder
	for i, h := range hits {
		if i > 0 {
			b.WriteByte('\n')
		}
		when := ""
		if !h.At.IsZero() {
			when = h.At.In(loc).Format("2006-01-02 15:04") + " "
		}
		author := strings.TrimSpace(h.Author)
		if author == "" {
			author = "だれか"
		}
		b.WriteString(when)
		b.WriteString(author)
		if ex := clipExcerpt(h.Excerpt, excerpt); ex != "" {
			b.WriteString(": ")
			b.WriteString(ex)
		}
		b.WriteByte('\n')
		b.WriteString("https://discord.com/channels/")
		b.WriteString(h.GuildID)
		b.WriteByte('/')
		b.WriteString(h.ChannelID)
		b.WriteByte('/')
		b.WriteString(h.MessageID)
	}
	return b.String()
}

func clipExcerpt(s string, n int) string {
	s = bareMention.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.Join(strings.Fields(s), " ")
	if n < 1 {
		n = 200
	}
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n]) + "…"
	}
	return s
}
