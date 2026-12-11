package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/schedule"
)

// ScheduleBook は会話から足す予約。
type ScheduleBook interface {
	AddSchedule(ctx context.Context, d schedule.Draft) (schedule.Row, error)
	ListSchedules(ctx context.Context, channelID, memberID string) ([]schedule.Row, error)
	GetSchedule(ctx context.Context, id int64) (schedule.Row, error)
	UpdateSchedule(ctx context.Context, actor string, id int64, d schedule.Draft) (schedule.Row, error)
	CancelSchedule(ctx context.Context, actor string, id int64) (bool, error)
	MemberIDByName(ctx context.Context, name string) (string, bool, error)
}

var (
	schedClock   = regexp.MustCompile(`(?:(今日|明日|明後日)の?)?(?:(朝|昼|夜|晩))?(\d{1,2})時(?:(\d{1,2})分)?`)
	schedMention = regexp.MustCompile(`<@!?(\d+)>|@([A-Za-z0-9_.]+)`)
	schedCancel  = regexp.MustCompile(`(\d+)`)
)

type scheduleIn struct {
	Action       string          `json:"action"`
	Text         string          `json:"text"`
	ID           json.RawMessage `json:"id"`
	Prompt       string          `json:"prompt"`
	Repeat       string          `json:"repeat"`
	Time         string          `json:"time"`
	Weekdays     []string        `json:"weekdays"`
	DayOfMonth   json.RawMessage `json:"day_of_month"`
	Month        json.RawMessage `json:"month"`
	Kind         string          `json:"kind"`
	Places       []string        `json:"places"`
	PlacesAdd    []string        `json:"places_add"`
	PlacesRemove []string        `json:"places_remove"`
	Condition    string          `json:"condition"`
	MinPop       int             `json:"min_pop"`
}

func (r *Registry) scheduleLine(ctx context.Context, raw json.RawMessage) (string, error) {
	if r == nil || r.Sched == nil {
		return "今は予約を使えないよ", nil
	}
	in := decodeSchedule(raw)
	action := strings.TrimSpace(in.Action)
	if action == "" {
		action = scheduleAction(in.Text)
	}
	who := CallerFrom(ctx)
	switch action {
	case "list":
		rows, err := r.Sched.ListSchedules(ctx, who.ChannelID, who.AuthorID)
		if err != nil {
			slog.Warn("schedule list", "err", err)
			return "今は一覧を出せないよ", nil
		}
		return formatScheduleList(rows, who.AuthorID, r.loc()), nil
	case "confirm":
		return r.confirmSchedule(ctx, who)
	case "discard":
		r.dropHold(who)
		return "その予約はやめたよ", nil
	case "cancel":
		id := scheduleID(in.Text)
		if id == 0 {
			id = flexInt(in.ID)
		}
		if id == 0 {
			return "消す番号を教えて", nil
		}
		ok, err := r.Sched.CancelSchedule(ctx, who.AuthorID, id)
		if errors.Is(err, schedule.ErrDenied) {
			return "その予約は触れないよ", nil
		}
		if err != nil {
			slog.Warn("schedule cancel", "err", err)
			return "今は消せないよ", nil
		}
		if !ok {
			return "その予約は見つからないよ", nil
		}
		return "その予約は消したよ", nil
	case "edit":
		return r.editSchedule(ctx, in, who)
	default:
		return r.addSchedule(ctx, in, who)
	}
}

func (r *Registry) addSchedule(ctx context.Context, in scheduleIn, who Caller) (string, error) {
	text := strings.TrimSpace(in.Text)
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		prompt = text
	}
	draft := schedule.Draft{
		ChannelID: who.ChannelID,
		GuildID:   who.GuildID,
		MemberID:  who.AuthorID,
		Prompt:    prompt,
		Source:    "human",
		Timezone:  "Asia/Tokyo",
	}
	mentionID, mentionName := mentionOf(foldDigits(text), who.Mentions)
	if mentionName != "" && mentionID == "" && r.Sched != nil {
		id, found, err := r.Sched.MemberIDByName(ctx, mentionName)
		if err != nil {
			slog.Warn("schedule member", "err", err)
		} else if found {
			mentionID = id
		}
	}
	if mentionName != "" && mentionID == "" {
		return "その人は見つからないよ", nil
	}
	draft.MentionID = mentionID
	day, month := flexInt(in.DayOfMonth), flexInt(in.Month)
	rep, repeated, err := schedule.FromInput(in.Repeat, in.Time, in.Weekdays, int(day), int(month))
	if err != nil {
		return "その繰り返しは受け取れないよ", nil
	}
	if repeated {
		cron, err := rep.Cron()
		if err != nil {
			return "その繰り返しは受け取れないよ", nil
		}
		draft.Cron = cron
	} else if req, ok := parseSchedule(text, r.now(), r.loc(), who.Mentions); ok {
		draft.Cron = req.cron
		draft.RunAt = req.at
		if strings.TrimSpace(in.Prompt) == "" {
			draft.Prompt = req.prompt
		}
		if draft.MentionID == "" {
			draft.MentionID = req.mentionID
		}
		if mentionName == "" {
			mentionName = req.mentionName
		}
	} else if at, ok := schedule.OnceFromClock(in.Time, r.now(), r.loc()); ok {
		draft.RunAt = at
	}
	if draft.Cron == "" && draft.RunAt.IsZero() {
		return "", errors.New("unparsed schedule")
	}
	if draft.Prompt == "" {
		draft.Prompt = text
	}
	draft, err = r.materialize(ctx, in, draft)
	if msg, ok := placeMessage(err); ok {
		return msg, nil
	}
	if errors.Is(err, schedule.ErrInvalid) {
		return "その予約は受け取れないよ", nil
	}
	if err != nil {
		slog.Warn("schedule compile", "err", err)
		return "今は覚えられなかった", nil
	}
	r.saveHold(who, draft)
	return schedule.Readback(draft, r.loc()), nil
}

func (r *Registry) confirmSchedule(ctx context.Context, who Caller) (string, error) {
	draft, ok := r.peekHold(who)
	if !ok {
		return "確認待ちの予約は無いよ", nil
	}
	row, err := r.Sched.AddSchedule(ctx, draft)
	if errors.Is(err, schedule.ErrCap) {
		return "今はこれ以上覚えられないよ", nil
	}
	if errors.Is(err, schedule.ErrInvalid) || errors.Is(err, schedule.ErrPlace) {
		return "その予約は受け取れないよ", nil
	}
	if err != nil {
		slog.Warn("schedule add", "err", err)
		return "今は覚えられなかった", nil
	}
	r.dropHold(who)
	return ackSchedule(row, "", r.loc()), nil
}

func (r *Registry) materialize(ctx context.Context, in scheduleIn, draft schedule.Draft) (schedule.Draft, error) {
	request := strings.TrimSpace(draft.Prompt)
	intent := schedule.Interpret(request, r.catalog())
	if r != nil && r.Compile != nil {
		if got, err := r.Compile(ctx, request); err == nil && got.Kind != "" {
			intent = mergeIntent(intent, got)
		}
	}
	if k := strings.TrimSpace(in.Kind); k != "" {
		intent.Kind = k
	}
	if len(cleanPlaces(in.Places)) > 0 {
		intent.Places = cleanPlaces(in.Places)
	}
	if c := strings.TrimSpace(in.Condition); c != "" {
		intent.Condition = c
	}
	if in.MinPop > 0 {
		intent.MinPop = in.MinPop
	}
	if strings.TrimSpace(in.Prompt) != "" && intent.Kind == schedule.KindReminder {
		intent.Subject = strings.TrimSpace(in.Prompt)
	}
	if intent.Kind == schedule.KindLive {
		return schedule.Draft{}, schedule.ErrInvalid
	}
	return schedule.Materialize(r.catalog(), intent, draft)
}

func (r *Registry) editWeather(_ context.Context, in scheduleIn, draft schedule.Draft, row schedule.Row) (schedule.Draft, error) {
	spec := schedule.ParseSpec(row.Spec)
	places := make([]string, 0, len(spec.Places))
	cond, min := spec.Condition, spec.MinPop
	if spec.Kind == "" {
		var cur struct {
			Places    []string `json:"places"`
			Condition string   `json:"condition"`
			MinPop    int      `json:"min_pop"`
		}
		_ = json.Unmarshal(row.CheckArgs, &cur)
		places = append(places, cur.Places...)
		cond, min = cur.Condition, cur.MinPop
	} else {
		for _, p := range spec.Places {
			places = append(places, p.Name)
		}
	}
	if len(cleanPlaces(in.Places)) > 0 {
		places = cleanPlaces(in.Places)
	}
	if len(in.PlacesAdd) > 0 {
		places = append(places, cleanPlaces(in.PlacesAdd)...)
	}
	if len(in.PlacesRemove) > 0 {
		drop := map[string]struct{}{}
		for _, name := range in.PlacesRemove {
			drop[strings.TrimSpace(name)] = struct{}{}
		}
		kept := places[:0]
		for _, name := range places {
			if _, ok := drop[strings.TrimSpace(name)]; ok {
				continue
			}
			kept = append(kept, name)
		}
		places = kept
	}
	intent := schedule.Intent{
		Kind:      schedule.KindWeather,
		Places:    places,
		Condition: cond,
		MinPop:    min,
		Warning:   spec.Warning,
		Subject:   spec.Subject,
		Templates: spec.Templates,
	}
	if c := strings.TrimSpace(in.Condition); c != "" {
		intent.Condition = c
	}
	if in.MinPop > 0 {
		intent.MinPop = in.MinPop
	}
	base := draft
	base.Prompt = spec.Request
	if strings.TrimSpace(base.Prompt) == "" {
		base.Prompt = row.Prompt
	}
	base.MemberID = row.MemberID
	next, err := schedule.Materialize(r.catalog(), intent, base)
	if err != nil {
		return schedule.Draft{}, err
	}
	next.Cron = draft.Cron
	next.RunAt = draft.RunAt
	if spec.Subject != "" {
		kept := schedule.ParseSpec(next.Spec)
		kept.Subject = spec.Subject
		kept.Request = spec.Request
		if kept.Request == "" {
			kept.Request = row.Prompt
		}
		next.Spec = keptBytes(kept)
		if schedule.ParseSpec(row.Spec).Kind != "" && row.Prompt != "" {
			next.Prompt = row.Prompt
		}
	}
	return next, nil
}

func keptBytes(spec schedule.Spec) []byte {
	raw, err := json.Marshal(spec)
	if err != nil {
		return []byte(`{}`)
	}
	return raw
}

func mergeIntent(base, got schedule.Intent) schedule.Intent {
	if got.Kind != "" {
		base.Kind = got.Kind
	}
	if len(got.Places) > 0 {
		base.Places = got.Places
	}
	if got.Condition != "" {
		base.Condition = got.Condition
	}
	if got.MinPop > 0 {
		base.MinPop = got.MinPop
	}
	if got.Warning != "" {
		base.Warning = got.Warning
	}
	if got.Subject != "" {
		base.Subject = got.Subject
	}
	if len(got.Templates) > 0 {
		base.Templates = got.Templates
	}
	return base
}

func (r *Registry) catalog() *schedule.Catalog {
	if r != nil && r.Places != nil {
		return r.Places
	}
	return schedule.Builtin()
}

func holdKey(who Caller) string { return who.ChannelID + "\n" + who.AuthorID }

func (r *Registry) saveHold(who Caller, d schedule.Draft) {
	if r == nil {
		return
	}
	r.holdMu.Lock()
	defer r.holdMu.Unlock()
	if r.hold == nil {
		r.hold = map[string]schedule.Draft{}
	}
	r.hold[holdKey(who)] = d
}

func (r *Registry) peekHold(who Caller) (schedule.Draft, bool) {
	if r == nil {
		return schedule.Draft{}, false
	}
	r.holdMu.Lock()
	defer r.holdMu.Unlock()
	d, ok := r.hold[holdKey(who)]
	return d, ok
}

func (r *Registry) dropHold(who Caller) {
	if r == nil {
		return
	}
	r.holdMu.Lock()
	defer r.holdMu.Unlock()
	delete(r.hold, holdKey(who))
}

// PendingSchedule は、この人の確認待ちがあるとき真。
func (r *Registry) PendingSchedule(channelID, authorID string) bool {
	_, ok := r.peekHold(Caller{ChannelID: channelID, AuthorID: authorID})
	return ok
}

func placeMessage(err error) (string, bool) {
	var pe *schedule.PlaceError
	if errors.As(err, &pe) {
		if pe.Name == "" {
			return "場所が空だから覚えられないよ", true
		}
		return pe.Name + "は場所を決められないよ", true
	}
	return "", false
}

// Agreed は確認への短い同意。
func Agreed(text string) bool {
	text = strings.Trim(strings.TrimSpace(text), " 　!！。.?？~〜")
	switch strings.ToLower(text) {
	case "うん", "はい", "いいよ", "いい", "お願い", "おねがい", "覚えて", "それで", "ok", "よろしく", "頼む":
		return true
	default:
		return false
	}
}

// Declined は確認をやめる短い返事。
func Declined(text string) bool {
	text = strings.Trim(strings.TrimSpace(text), " 　!！。.?？")
	switch text {
	case "やめて", "やめとく", "違う", "いや", "キャンセル", "いらない", "やめる":
		return true
	default:
		return false
	}
}

func (r *Registry) editSchedule(ctx context.Context, in scheduleIn, who Caller) (string, error) {
	id := flexInt(in.ID)
	if id == 0 {
		id = scheduleID(in.Text)
	}
	if id == 0 {
		return "変える番号を教えて", nil
	}
	row, err := r.Sched.GetSchedule(ctx, id)
	if errors.Is(err, schedule.ErrMissing) || row.ID == 0 {
		return "その予約は見つからないよ", nil
	}
	if err != nil {
		slog.Warn("schedule get", "err", err)
		return "今は変えられないよ", nil
	}
	if !schedule.CanManage(row.MemberID, who.AuthorID) {
		return "その予約は触れないよ", nil
	}
	draft := schedule.Draft{
		Prompt:    row.Prompt,
		MentionID: row.MentionID,
		Timezone:  "Asia/Tokyo",
		CheckKind: row.CheckKind,
		CheckArgs: row.CheckArgs,
		Spec:      row.Spec,
		MemberID:  row.MemberID,
	}
	if p := strings.TrimSpace(in.Prompt); p != "" {
		draft.Prompt = p
	} else if strings.TrimSpace(in.Text) != "" && scheduleAction(in.Text) == "add" {
		draft.Prompt = strings.TrimSpace(in.Text)
	}
	day, month := flexInt(in.DayOfMonth), flexInt(in.Month)
	if strings.TrimSpace(in.Repeat) != "" || strings.TrimSpace(in.Time) != "" {
		rep, repeated, err := schedule.FromInput(in.Repeat, in.Time, in.Weekdays, int(day), int(month))
		if err != nil {
			return "その繰り返しは受け取れないよ", nil
		}
		if repeated {
			cron, err := rep.Cron()
			if err != nil {
				return "その繰り返しは受け取れないよ", nil
			}
			draft.Cron = cron
		} else if at, ok := schedule.OnceFromClock(in.Time, r.now(), r.loc()); ok {
			draft.RunAt = at
		} else if req, ok := parseSchedule(in.Text, r.now(), r.loc(), who.Mentions); ok {
			draft.Cron = req.cron
			draft.RunAt = req.at
		}
	}
	if touchedWeather(in) || draft.CheckKind == schedule.KindWeather || schedule.ParseSpec(row.Spec).Kind == schedule.KindWeather {
		next, err := r.editWeather(ctx, in, draft, row)
		if msg, ok := placeMessage(err); ok {
			return msg, nil
		}
		if errors.Is(err, schedule.ErrInvalid) || errors.Is(err, schedule.ErrPlace) {
			return "その予約は受け取れないよ", nil
		}
		if err != nil {
			slog.Warn("schedule edit", "err", err)
			return "今は変えられないよ", nil
		}
		draft = next
	}
	updated, err := r.Sched.UpdateSchedule(ctx, who.AuthorID, id, draft)
	if errors.Is(err, schedule.ErrDenied) {
		return "その予約は触れないよ", nil
	}
	if errors.Is(err, schedule.ErrMissing) {
		return "その予約は見つからないよ", nil
	}
	if errors.Is(err, schedule.ErrInvalid) {
		return "その予約は受け取れないよ", nil
	}
	if err != nil {
		slog.Warn("schedule edit", "err", err)
		return "今は変えられないよ", nil
	}
	return ackSchedule(updated, "", r.loc()), nil
}

type parsedSchedule struct {
	at          time.Time
	cron        string
	prompt      string
	mentionID   string
	mentionName string
}

func parseSchedule(text string, now time.Time, loc *time.Location, mentions map[string]string) (parsedSchedule, bool) {
	if loc == nil {
		loc = time.FixedZone("JST", 9*3600)
	}
	now = now.In(loc)
	original := strings.TrimSpace(text)
	text = foldDigits(original)
	mentionID, mentionName := mentionOf(text, mentions)
	if rep, ok := schedule.ParseRepeat(text); ok {
		cron, err := rep.Cron()
		if err != nil || original == "" {
			return parsedSchedule{}, false
		}
		return parsedSchedule{cron: cron, prompt: original, mentionID: mentionID, mentionName: mentionName}, true
	}
	m := schedClock.FindStringSubmatch(text)
	if m == nil {
		return parsedSchedule{}, false
	}
	hour, _ := strconv.Atoi(m[3])
	min := 0
	if m[4] != "" {
		min, _ = strconv.Atoi(m[4])
	}
	switch m[2] {
	case "夜", "晩":
		if hour < 12 {
			hour += 12
		}
	}
	if hour > 23 || min > 59 {
		return parsedSchedule{}, false
	}
	day := now
	switch m[1] {
	case "明日":
		day = now.AddDate(0, 0, 1)
	case "明後日":
		day = now.AddDate(0, 0, 2)
	}
	at := time.Date(day.Year(), day.Month(), day.Day(), hour, min, 0, 0, loc)
	if m[1] == "" && !at.After(now) {
		at = at.AddDate(0, 0, 1)
	}
	if !at.After(now) {
		return parsedSchedule{}, false
	}
	if utf8.RuneCountInString(original) > schedule.MaxPromptRunes {
		return parsedSchedule{}, false
	}
	return parsedSchedule{at: at, prompt: original, mentionID: mentionID, mentionName: mentionName}, true
}

func mentionOf(text string, mentions map[string]string) (string, string) {
	hit := schedMention.FindStringSubmatch(text)
	if hit == nil {
		return "", ""
	}
	if hit[1] != "" {
		return hit[1], ""
	}
	name := hit[2]
	if id, ok := mentions[strings.ToLower(name)]; ok {
		return id, name
	}
	if strings.EqualFold(name, "miragepiyo") && schedule.OwnerID != "" {
		return schedule.OwnerID, name
	}
	return "", name
}

func scheduleAction(text string) string {
	if strings.Contains(text, "予約") && (strings.Contains(text, "一覧") || strings.Contains(text, "リスト") || strings.Contains(text, "見せて")) {
		return "list"
	}
	if strings.Contains(text, "予約") && (strings.Contains(text, "取り消") || strings.Contains(text, "キャンセル") || strings.Contains(text, "消して")) {
		return "cancel"
	}
	if strings.Contains(text, "予約") && (strings.Contains(text, "変更") || strings.Contains(text, "変えて")) {
		return "edit"
	}
	return "add"
}

func scheduleID(text string) int64 {
	m := schedCancel.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	return n
}

func formatScheduleList(rows []schedule.Row, viewer string, loc *time.Location) string {
	if len(rows) == 0 {
		return "予約は無いよ"
	}
	if loc == nil {
		loc = time.FixedZone("JST", 9*3600)
	}
	var b strings.Builder
	b.WriteString("今覚えてるのはこれだよ")
	for _, row := range rows {
		b.WriteString("\n#")
		b.WriteString(strconv.FormatInt(row.ID, 10))
		b.WriteByte(' ')
		b.WriteString(scheduleWhen(row, loc))
		b.WriteByte(' ')
		b.WriteString(row.Prompt)
		if extra := scheduleBlurb(row); extra != "" {
			b.WriteByte(' ')
			b.WriteString(extra)
		}
		b.WriteString(" 次は")
		b.WriteString(row.NextRunAt.In(loc).Format("1/2 15:04"))
		b.WriteByte(' ')
		b.WriteString(ownerLabel(row.MemberID, viewer))
	}
	return b.String()
}

func scheduleWhen(row schedule.Row, loc *time.Location) string {
	if d := schedule.Describe(row.Cron); d != "" {
		return d
	}
	if !row.NextRunAt.IsZero() {
		return row.NextRunAt.In(loc).Format("1/2 15:04")
	}
	return "一回"
}

func ownerLabel(memberID, viewer string) string {
	switch {
	case memberID != "" && memberID == viewer:
		return "あなた"
	case schedule.IsOwner(memberID):
		return "オーナー"
	case memberID == "":
		return "共有"
	default:
		return memberID
	}
}

func scheduleBlurb(row schedule.Row) string {
	spec := schedule.ParseSpec(row.Spec)
	if spec.Kind == schedule.KindWeather && len(spec.Places) > 0 {
		names := make([]string, 0, len(spec.Places))
		seen := map[string]struct{}{}
		for _, p := range spec.Places {
			if p.Name == "" {
				continue
			}
			if _, ok := seen[p.Name]; ok {
				continue
			}
			seen[p.Name] = struct{}{}
			names = append(names, p.Name)
		}
		return strings.Join(names, "、") + " " + condLabel(spec.Condition, spec.MinPop)
	}
	return weatherLabel(row.CheckArgs)
}

func condLabel(cond string, min int) string {
	switch cond {
	case "always":
		return "いつも"
	case "warning":
		return "大雨のとき"
	default:
		if min <= 0 {
			min = 50
		}
		return "雨のとき" + strconv.Itoa(min) + "%"
	}
}

func weatherLabel(raw []byte) string {
	var in struct {
		Places    []string `json:"places"`
		Condition string   `json:"condition"`
		MinPop    int      `json:"min_pop"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return ""
	}
	if len(in.Places) == 0 && in.Condition == "" {
		return ""
	}
	cond := "いつも"
	if in.Condition != "always" {
		min := in.MinPop
		if min <= 0 {
			min = 50
		}
		cond = "雨のとき" + strconv.Itoa(min) + "%"
	}
	if len(in.Places) == 0 {
		return cond
	}
	return strings.Join(in.Places, "、") + " " + cond
}

func ackSchedule(row schedule.Row, name string, loc *time.Location) string {
	if loc == nil {
		loc = time.FixedZone("JST", 9*3600)
	}
	label := scheduleWhen(row, loc)
	if name != "" {
		return label + "に" + name + "を呼ぶの、覚えたよ"
	}
	return label + "に" + row.Prompt + "って覚えたよ"
}

func (r *Registry) loc() *time.Location {
	if r != nil && r.Loc != nil {
		return r.Loc
	}
	return time.FixedZone("JST", 9*3600)
}

func scheduleAsk(text string) (json.RawMessage, bool) {
	body := stripCall(text)
	if body == "" || utf8.RuneCountInString(body) > 180 {
		return nil, false
	}
	action := scheduleAction(body)
	if action == "list" || action == "cancel" || action == "edit" {
		raw, err := json.Marshal(map[string]string{"action": action, "text": body})
		if err != nil {
			return nil, false
		}
		return raw, true
	}
	if !wantsSchedule(body) {
		return nil, false
	}
	folded := foldDigits(body)
	if afterSec.MatchString(folded) || strings.Contains(folded, "分後") || strings.Contains(folded, "時間後") {
		return nil, false
	}
	if !schedClock.MatchString(folded) {
		if _, ok := schedule.ParseRepeat(folded); !ok {
			return nil, false
		}
	}
	raw, err := json.Marshal(map[string]string{"action": "add", "text": body})
	if err != nil {
		return nil, false
	}
	return raw, true
}

func wantsSchedule(body string) bool {
	for _, word := range []string{"呼び出", "呼んで", "リマインド", "毎朝", "毎日", "毎晩", "毎夜", "毎週", "毎月", "毎年", "天気を知"} {
		if strings.Contains(body, word) {
			return true
		}
	}
	if strings.Contains(body, "@") || strings.Contains(body, "<@") {
		return strings.Contains(body, "覚え") || strings.Contains(body, "時")
	}
	return false
}

func decodeSchedule(raw json.RawMessage) scheduleIn {
	var in scheduleIn
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &in)
	}
	return in
}

func flexInt(raw json.RawMessage) int64 {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return 0
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return 0
		}
		n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return n
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		return int64(f)
	}
	return 0
}

func touchedWeather(in scheduleIn) bool {
	return strings.TrimSpace(in.Kind) != "" || strings.TrimSpace(in.Condition) != "" || len(in.Places) > 0 || len(in.PlacesAdd) > 0 || len(in.PlacesRemove) > 0
}

func weatherSpec(in scheduleIn, prompt string, prev *schedule.Row) (string, []byte) {
	var cur struct {
		Places    []string `json:"places"`
		Condition string   `json:"condition"`
		MinPop    int      `json:"min_pop"`
	}
	if prev != nil && len(prev.CheckArgs) > 0 {
		_ = json.Unmarshal(prev.CheckArgs, &cur)
	}
	places := cleanPlaces(in.Places)
	if len(places) == 0 {
		places = append([]string{}, cur.Places...)
	}
	if len(in.PlacesAdd) > 0 {
		places = append(places, cleanPlaces(in.PlacesAdd)...)
	}
	if len(in.PlacesRemove) > 0 {
		drop := map[string]struct{}{}
		for _, name := range in.PlacesRemove {
			drop[strings.TrimSpace(name)] = struct{}{}
		}
		kept := places[:0]
		for _, name := range places {
			if _, ok := drop[name]; ok {
				continue
			}
			kept = append(kept, name)
		}
		places = kept
	}
	cond := strings.TrimSpace(in.Condition)
	kind := strings.TrimSpace(in.Kind)
	if len(in.Places) == 0 && len(places) == 0 {
		places = guessPlaces(prompt)
	}
	if kind == "" && cond == "" && len(in.Places) == 0 && len(in.PlacesAdd) == 0 && prev == nil {
		if k, c, ok := weatherHint(prompt); ok {
			kind, cond = k, c
		}
	}
	if prev != nil && kind == "" {
		kind = prev.CheckKind
	}
	if cond == "" {
		cond = cur.Condition
	}
	if kind == "" && (len(places) > 0 || cond != "") {
		kind = "weather"
	}
	if kind != "weather" {
		if prev != nil {
			return prev.CheckKind, prev.CheckArgs
		}
		return "", nil
	}
	if len(places) == 0 {
		places = guessPlaces(prompt)
	}
	if cond == "" {
		if _, c, ok := weatherHint(prompt); ok {
			cond = c
		} else {
			cond = "always"
		}
	}
	spec := map[string]any{"places": places, "condition": cond}
	if cond != "always" {
		min := in.MinPop
		if min <= 0 {
			min = cur.MinPop
		}
		if min <= 0 {
			min = 50
		}
		spec["min_pop"] = min
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return "", nil
	}
	return "weather", raw
}

func weatherHint(text string) (string, string, bool) {
	if strings.Contains(text, "天気") {
		cond := "always"
		if strings.Contains(text, "雨") && (strings.Contains(text, "だけ") || strings.Contains(text, "とき") || strings.Contains(text, "なら") || strings.Contains(text, "降り")) {
			cond = "rain"
		}
		return "weather", cond, true
	}
	if strings.Contains(text, "雨") {
		return "weather", "rain", true
	}
	return "", "", false
}

func guessPlaces(text string) []string {
	i := strings.Index(text, "の天気")
	if i < 0 {
		i = strings.Index(text, "の雨")
	}
	if i <= 0 {
		return nil
	}
	head := text[:i]
	if j := strings.LastIndex(head, "に"); j >= 0 && j+len("に") < len(head) {
		head = head[j+len("に"):]
	}
	return splitPlaces(head)
}

func splitPlaces(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '、' || r == ',' || r == '・' || r == 'と' || r == ' ' || r == '　'
	})
	return cleanPlaces(parts)
}

func cleanPlaces(in []string) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, name := range in {
		name = strings.Trim(strings.TrimSpace(name), " 　、,。をはがのに")
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}
