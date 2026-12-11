package schedule

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// MaxPromptRunes は予約の本文。
	MaxPromptRunes = 400
	// MemberCap は一人が同時に有効にできる予約。
	MemberCap = 10
	// OwnerCap はオーナーだけ緩い。
	OwnerCap = 40
)

// OwnerID はオーナーの Discord ユーザー ID。起動時に LUNARIA_ADMIN_ID から入れる。空ならオーナーはいない。
var OwnerID string

// IsOwner は id がオーナーかどうか。OwnerID が空なら誰もオーナーではない。
func IsOwner(id string) bool {
	return OwnerID != "" && strings.TrimSpace(id) == OwnerID
}

var (
	// ErrCap は有効な予約が上限に達している。
	ErrCap = errors.New("schedule cap")
	// ErrInvalid は時刻、本文、メンションのいずれかが受け取れない。
	ErrInvalid = errors.New("schedule invalid")
	// ErrMissing は番号の行が無い。
	ErrMissing = errors.New("schedule missing")
	// ErrDenied は作った人でもオーナーでもない。
	ErrDenied = errors.New("schedule denied")
)

var (
	badPing = regexp.MustCompile(`(?i)@everyone|@here|<@&\d+>`)
	userID  = regexp.MustCompile(`^\d{5,22}$`)
	tokyo   = time.FixedZone("JST", 9*3600)
)

// Draft は表へ入れる前の予約。
type Draft struct {
	ChannelID string
	GuildID   string
	MemberID  string
	Prompt    string
	MentionID string
	Cron      string
	Timezone  string
	RunAt     time.Time
	Source    string
	CheckKind string
	CheckArgs []byte
	Spec      []byte
}

// Row は表の一行。
type Row struct {
	ID        int64
	ChannelID string
	GuildID   string
	MemberID  string
	Prompt    string
	MentionID string
	Cron      string
	Timezone  string
	RunAt     time.Time
	NextRunAt time.Time
	// NextRaw は読んだ next_run_at の原文。ロックの比較に使う。
	NextRaw   string
	Enabled   bool
	Source    string
	CheckKind string
	CheckArgs []byte
	Spec      []byte
}

// CanManage は作った人かオーナーだけが変更と取り消しができる。
func CanManage(memberID, actor string) bool {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return false
	}
	if IsOwner(actor) {
		return true
	}
	return actor == strings.TrimSpace(memberID)
}

// Cap はメンバーごとの有効な予約の上限。
func Cap(memberID string) int {
	if IsOwner(memberID) {
		return OwnerCap
	}
	return MemberCap
}

// Prepare は発火時刻を決め、ガードに外れた予約を拒む。
func Prepare(d Draft, now time.Time) (Row, error) {
	d.Prompt = strings.TrimSpace(d.Prompt)
	d.ChannelID = strings.TrimSpace(d.ChannelID)
	d.MentionID = strings.TrimSpace(d.MentionID)
	d.Cron = strings.TrimSpace(d.Cron)
	d.Source = strings.TrimSpace(d.Source)
	if d.Source == "" {
		d.Source = "human"
	}
	if d.ChannelID == "" || d.Prompt == "" || utf8.RuneCountInString(d.Prompt) > MaxPromptRunes {
		return Row{}, ErrInvalid
	}
	if d.Source != "human" && d.Source != "member" && d.Source != "system" {
		return Row{}, ErrInvalid
	}
	if badPing.MatchString(d.Prompt) || badPing.MatchString(d.MentionID) {
		return Row{}, ErrInvalid
	}
	if d.MentionID != "" && !userID.MatchString(d.MentionID) {
		return Row{}, ErrInvalid
	}
	loc := tokyo
	if d.Timezone == "" {
		d.Timezone = "Asia/Tokyo"
	}
	if d.Timezone != "Asia/Tokyo" {
		if loaded, err := time.LoadLocation(d.Timezone); err == nil {
			loc = loaded
		}
	}
	now = now.In(loc)
	var next time.Time
	if d.Cron != "" {
		if !Hourly(d.Cron) {
			return Row{}, ErrInvalid
		}
		at, err := Next(d.Cron, now, loc)
		if err != nil {
			return Row{}, ErrInvalid
		}
		next = at
		d.RunAt = time.Time{}
	} else {
		if d.RunAt.IsZero() || !d.RunAt.After(now) || d.RunAt.Sub(now) > 366*24*time.Hour {
			return Row{}, ErrInvalid
		}
		next = d.RunAt.In(loc)
	}
	args := d.CheckArgs
	if len(args) == 0 {
		args = []byte(`{}`)
	}
	spec := ParseSpec(d.Spec)
	if spec.Kind != "" {
		if err := spec.Validate(); err != nil {
			return Row{}, err
		}
	}
	rawSpec := d.Spec
	if len(rawSpec) == 0 {
		rawSpec = []byte(`{}`)
	}
	return Row{
		ChannelID: d.ChannelID,
		GuildID:   strings.TrimSpace(d.GuildID),
		MemberID:  strings.TrimSpace(d.MemberID),
		Prompt:    d.Prompt,
		MentionID: d.MentionID,
		Cron:      d.Cron,
		Timezone:  d.Timezone,
		RunAt:     d.RunAt,
		NextRunAt: next,
		Enabled:   true,
		Source:    d.Source,
		CheckKind: strings.TrimSpace(d.CheckKind),
		CheckArgs: args,
		Spec:      rawSpec,
	}, nil
}

// Advance は成功または黙ったあとの次の発火。一回きりは無効にする。
func Advance(row Row, now time.Time) (time.Time, bool) {
	if strings.TrimSpace(row.Cron) == "" {
		return now.Add(24 * time.Hour), false
	}
	loc := tokyo
	if row.Timezone != "" && row.Timezone != "Asia/Tokyo" {
		if loaded, err := time.LoadLocation(row.Timezone); err == nil {
			loc = loaded
		}
	}
	next, err := Next(row.Cron, now, loc)
	if err != nil {
		return now.Add(24 * time.Hour), true
	}
	return next, true
}

// Retry は取得や投稿に失敗したときの再試行。元の時刻から2時間を過ぎたらその回は諦める。
func Retry(row Row, now time.Time) (time.Time, bool) {
	if !row.NextRunAt.IsZero() && now.Sub(row.NextRunAt) > 2*time.Hour {
		return Advance(row, now)
	}
	return now.Add(15 * time.Minute), true
}

// Compose は投稿文。ロールと everyone は残さない。ユーザーメンションだけを足す。
func Compose(speech, mentionID string) string {
	speech = badPing.ReplaceAllString(speech, "")
	speech = strings.TrimSpace(speech)
	if speech == "" {
		return ""
	}
	if userID.MatchString(mentionID) {
		return "<@" + mentionID + "> " + speech
	}
	return speech
}
