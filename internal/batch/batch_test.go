package batch

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/relationship"
)

func TestApplyNotesKeepMergeDiscardAndCap(t *testing.T) {
	ops := []NoteOp{
		{Action: "keep", Body: "夜更かししがち"},
		{Action: "discard", Body: "一度きりの冗談"},
		{Action: "merge", Body: "コーヒーはブラック"},
		{Action: "keep", Body: "夜更かししがち"},
		{Action: "keep", Body: "四つ目は入らない"},
	}
	got := ApplyNotes(ops, 2)
	if len(got) != 2 || got[0] != "夜更かししがち" || got[1] != "コーヒーはブラック" {
		t.Fatalf("%#v", got)
	}
	again := ApplyNotes([]NoteOp{{Action: "keep", Body: got[0]}, {Action: "keep", Body: got[1]}}, 2)
	if len(again) != 2 || again[0] != got[0] || again[1] != got[1] {
		t.Fatalf("not idempotent %#v", again)
	}
	allDiscard := ApplyNotes([]NoteOp{{Action: "discard", Body: "消す"}}, 8)
	if len(allDiscard) != 0 {
		t.Fatalf("%#v", allDiscard)
	}
}

func TestDueDateAndNextAt(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	early := time.Date(2026, 11, 29, 3, 59, 0, 0, loc)
	if _, ok := DueDate(early, 4, 0); ok {
		t.Fatal("before 04:00 should not be due")
	}
	next := NextAt(early, 4, 0)
	want := time.Date(2026, 11, 29, 4, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("next %s", next)
	}
	at := time.Date(2026, 11, 29, 4, 0, 0, 0, loc)
	day, ok := DueDate(at, 4, 0)
	if !ok || day.Format("2006-01-02") != "2026-11-28" {
		t.Fatalf("day %s ok %v", day, ok)
	}
	if got := NextAt(at, 4, 0); !got.Equal(time.Date(2026, 11, 30, 4, 0, 0, 0, loc)) {
		t.Fatalf("next after slot %s", got)
	}
	afternoon := time.Date(2026, 11, 30, 15, 52, 0, 0, loc)
	days := CatchupDays(afternoon, 4, 0)
	if len(days) != 4 || days[0].Format("2006-01-02") != "2026-11-26" || days[2].Format("2006-01-02") != "2026-11-28" || days[3].Format("2006-01-02") != "2026-11-29" {
		t.Fatalf("catch-up %#v", days)
	}
	before := time.Date(2026, 11, 30, 3, 0, 0, 0, loc)
	beforeDays := CatchupDays(before, 4, 0)
	if beforeDays[len(beforeDays)-1].Format("2006-01-02") != "2026-11-28" {
		t.Fatalf("before slot %#v", beforeDays)
	}
}

type fakeSource struct {
	channels []string
	msgs     map[string][]Message
	reads    int
}

func (f *fakeSource) Channels(context.Context) ([]string, error) { return f.channels, nil }
func (f *fakeSource) Messages(_ context.Context, channelID string, _, _ time.Time) ([]Message, error) {
	f.reads++
	return f.msgs[channelID], nil
}

type fakeMem struct {
	ran         map[string]bool
	summary     map[string]string
	notes       map[string][]string
	relations   map[string]relationship.Scores
	events      map[string][]relationship.Event
	impressions map[string]string
	usage       int
	lastKind    string
	saveImpErr  error
}

func (m *fakeMem) key(kind, channelID, memberID string, day time.Time) string {
	return kind + "|" + channelID + "|" + memberID + "|" + day.Format("2006-01-02")
}

func (m *fakeMem) Ran(_ context.Context, kind, channelID, memberID string, day time.Time) (bool, error) {
	return m.ran[m.key(kind, channelID, memberID, day)], nil
}
func (m *fakeMem) MarkRan(_ context.Context, kind, channelID, memberID string, day time.Time) error {
	if m.ran == nil {
		m.ran = map[string]bool{}
	}
	m.ran[m.key(kind, channelID, memberID, day)] = true
	return nil
}
func (m *fakeMem) PutSummary(_ context.Context, channelID string, day time.Time, body string) error {
	if m.summary == nil {
		m.summary = map[string]string{}
	}
	m.summary[channelID+"|"+day.Format("2006-01-02")] = body
	return nil
}
func (m *fakeMem) Notes(_ context.Context, memberID string) ([]string, error) {
	return m.notes[memberID], nil
}
func (m *fakeMem) ReplaceNotes(_ context.Context, memberID, _ string, bodies []string) error {
	if m.notes == nil {
		m.notes = map[string][]string{}
	}
	m.notes[memberID] = append([]string{}, bodies...)
	return nil
}
func (m *fakeMem) LogUsage(_ context.Context, kind, _, _ string, _ llm.Usage, _ time.Duration) error {
	m.usage++
	m.lastKind = kind
	return nil
}
func (m *fakeMem) LoadRelations(_ context.Context, ids []string) (map[string]relationship.Scores, error) {
	out := map[string]relationship.Scores{}
	for _, id := range ids {
		if s, ok := m.relations[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}
func (m *fakeMem) ListRelationEvents(_ context.Context, discordID string, _ int) ([]relationship.Event, error) {
	return m.events[discordID], nil
}
func (m *fakeMem) SaveImpression(_ context.Context, discordID, _ string, impression string) error {
	if m.saveImpErr != nil {
		return m.saveImpErr
	}
	if m.impressions == nil {
		m.impressions = map[string]string{}
	}
	m.impressions[discordID] = impression
	if m.relations == nil {
		m.relations = map[string]relationship.Scores{}
	}
	cur := m.relations[discordID]
	cur.Impression = impression
	m.relations[discordID] = cur
	return nil
}

type fakeLLM struct {
	calls      int
	notes      llm.Request
	impression llm.Request
}

func (f *fakeLLM) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	f.calls++
	if req.Kind == "memory_notes" {
		f.notes = req
	}
	if req.Kind == "memory_impression" {
		f.impression = req
		return llm.Response{Content: `{"impression":"長城の話で頼ってくる。少し呆れつつも相手をするのは嫌いではない"}`, Model: req.Model, Usage: llm.Usage{PromptTokens: 11, CompletionTokens: 8}}, nil
	}
	if strings.Contains(req.Kind, "summary") || req.SchemaName == "memory_summary" {
		return llm.Response{Content: `{"summary":"万里の長城の話をした"}`, Model: req.Model, Usage: llm.Usage{PromptTokens: 10, CompletionTokens: 4}}, nil
	}
	return llm.Response{Content: `{"notes":[{"action":"keep","body":"歴史が好き"},{"action":"discard","body":"古い冗談"},{"action":"merge","body":"長城に詳しい"}]}`, Model: req.Model, Usage: llm.Usage{PromptTokens: 12, CompletionTokens: 6}}, nil
}

func TestBatchSkipsEmptyAndIsIdempotent(t *testing.T) {
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	src := &fakeSource{channels: []string{"quiet", "c"}}
	mem := &fakeMem{
		notes:     map[string][]string{"u": {"古い冗談"}},
		relations: map[string]relationship.Scores{"u": {Affinity: 12, Trust: 20, Impression: "前の印象"}},
		events:    map[string][]relationship.Event{"u": {{Reason: "長城の質問", Trust: 1}}},
	}
	llm := &fakeLLM{}
	r := &Runner{
		Source: src, Memory: mem, LLM: llm,
		Model: func() string { return "deepseek-v4.1-flash" }, Effort: "low", NoteCap: 8,
	}
	src.msgs = map[string][]Message{
		"c": {
			{AuthorID: "u", AuthorName: "太郎", Text: "万里の長城って誰が作ったの？", At: day.Add(time.Hour)},
			{AuthorID: "bot", AuthorName: "Lunaria", Text: "始皇帝の時代に繋がった話もある", At: day.Add(2 * time.Hour), Bot: true},
		},
	}
	if err := r.Run(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	if llm.calls != 3 {
		t.Fatalf("calls %d", llm.calls)
	}
	if llm.impression.Session != "ses_impression_u" || llm.impression.Kind != "memory_impression" {
		t.Fatalf("impression request %#v", llm.impression)
	}
	if !strings.Contains(llm.impression.Messages[1].Content, "前の印象") || !strings.Contains(llm.impression.Messages[1].Content, "長城の質問") {
		t.Fatalf("impression prompt missing context:\n%s", llm.impression.Messages[1].Content)
	}
	if mem.impressions["u"] != "長城の話で頼ってくる。少し呆れつつも相手をするのは嫌いではない" {
		t.Fatalf("impression %#v", mem.impressions)
	}
	if llm.notes.Session != "ses_notes_u" {
		t.Fatalf("notes session %q", llm.notes.Session)
	}
	if llm.notes.Temperature != nil || llm.notes.JSONSchema != nil || !llm.notes.JSONObject {
		t.Fatalf("notes request temp=%v schema=%v object=%v", llm.notes.Temperature, llm.notes.JSONSchema != nil, llm.notes.JSONObject)
	}
	if llm.notes.Effort != "none" || !llm.notes.EffortSet || llm.notes.MaxTokens < 1500 || llm.notes.Model != "deepseek-v4.1-flash" {
		t.Fatalf("model %s effort %s tokens %d set %v", llm.notes.Model, llm.notes.Effort, llm.notes.MaxTokens, llm.notes.EffortSet)
	}
	if len(llm.notes.Messages) != 2 || strings.TrimSpace(llm.notes.Messages[0].Content) == "" || strings.TrimSpace(llm.notes.Messages[1].Content) == "" || len(llm.notes.Tools) != 0 {
		t.Fatalf("messages %#v tools %d", llm.notes.Messages, len(llm.notes.Tools))
	}
	if mem.summary["c|2026-11-28"] != "万里の長城の話をした" {
		t.Fatalf("summary %#v", mem.summary)
	}
	got := mem.notes["u"]
	if len(got) != 2 || got[0] != "歴史が好き" || got[1] != "長城に詳しい" {
		t.Fatalf("notes %#v", got)
	}
	if mem.usage != 3 || (mem.lastKind != "memory_impression" && mem.lastKind != "memory_notes" && mem.lastKind != "memory_summary") {
		t.Fatalf("usage %d %s", mem.usage, mem.lastKind)
	}
	if !mem.ran["summary|quiet||2026-11-28"] {
		t.Fatal("empty channel was not marked")
	}
	calls := llm.calls
	if err := r.Run(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	if llm.calls != calls {
		t.Fatalf("rerun called the model: %d -> %d", calls, llm.calls)
	}
	if mem.summary["c|2026-11-28"] != "万里の長城の話をした" {
		t.Fatalf("summary changed %#v", mem.summary)
	}
}

func TestRejectedNotesAreNotMarkedAndRetry(t *testing.T) {
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	src := &fakeSource{channels: []string{"c"}, msgs: map[string][]Message{
		"c": {{AuthorID: "u", AuthorName: "太郎", Text: "明日の集合は21時", At: day.Add(time.Hour)}},
	}}
	mem := &fakeMem{ran: map[string]bool{"notes||u|2026-11-28": true}}
	llm := &statusLLM{code: 400}
	r := &Runner{Source: src, Memory: mem, LLM: llm, Effort: "low"}
	if err := r.Run(context.Background(), day); err == nil || !strings.Contains(err.Error(), "failures") {
		t.Fatal(err)
	}
	if mem.ran["member_notes||u|2026-11-28"] {
		t.Fatal("rejected notes were marked done")
	}
	if mem.notes["u"] != nil {
		t.Fatalf("notes written %#v", mem.notes["u"])
	}
	calls := llm.calls
	llm.code = 200
	if err := r.Run(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	if llm.calls <= calls {
		t.Fatalf("rerun did not call the model %d -> %d", calls, llm.calls)
	}
	if len(mem.notes["u"]) != 1 || mem.notes["u"][0] != "歴史が好き" {
		t.Fatalf("notes %#v", mem.notes["u"])
	}
	if !mem.ran["member_notes||u|2026-11-28"] {
		t.Fatal("successful notes were not marked")
	}
}

func TestTransientNoteFailureStaysForNextRun(t *testing.T) {
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	src := &fakeSource{channels: []string{"c"}, msgs: map[string][]Message{
		"c": {{AuthorID: "u", AuthorName: "太郎", Text: "明日の集合は21時", At: day.Add(time.Hour)}},
	}}
	mem := &fakeMem{}
	llm := &statusLLM{code: 503}
	r := &Runner{Source: src, Memory: mem, LLM: llm, Effort: "low"}
	if err := r.Run(context.Background(), day); err == nil || !strings.Contains(err.Error(), "failures") {
		t.Fatal(err)
	}
	if mem.ran["member_notes||u|2026-11-28"] {
		t.Fatal("transient failure was marked done")
	}
	calls := llm.calls
	llm.code = 200
	if err := r.Run(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	if llm.calls <= calls {
		t.Fatalf("did not retry calls %d -> %d", calls, llm.calls)
	}
	if len(mem.notes["u"]) != 1 || mem.notes["u"][0] != "歴史が好き" {
		t.Fatalf("notes %#v", mem.notes["u"])
	}
}

type cutLLM struct {
	calls int
	notes []llm.Request
	fail  bool
}

func (f *cutLLM) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	f.calls++
	if strings.Contains(req.Kind, "summary") {
		return llm.Response{Content: `{"summary":"集合の話"}`, Model: req.Model}, nil
	}
	if req.Kind == "memory_impression" {
		return llm.Response{Content: `{"impression":"集合の連絡をきちんとする"}`, Model: req.Model}, nil
	}
	f.notes = append(f.notes, req)
	if len(f.notes) == 1 || f.fail {
		return llm.Response{Content: `{"notes":[{"action":"keep","body":"途中`, FinishReason: "length"}, nil
	}
	return llm.Response{Content: `{"notes":[{"action":"keep","body":"歴史が好き"}]}`, Model: req.Model}, nil
}

func TestCutOffNotesRetryOnce(t *testing.T) {
	day := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	src := &fakeSource{channels: []string{"c"}, msgs: map[string][]Message{
		"c": {{AuthorID: "100000000000000004", AuthorName: "太郎", Text: "明日の集合は21時", At: day.Add(time.Hour)}},
	}}
	mem := &fakeMem{}
	model := &cutLLM{}
	r := &Runner{Source: src, Memory: mem, LLM: model, Effort: "low"}
	if err := r.Run(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	if len(model.notes) != 2 {
		t.Fatalf("note calls %d", len(model.notes))
	}
	if model.notes[0].Effort != "none" || model.notes[0].MaxTokens < 1500 {
		t.Fatalf("first %#v", model.notes[0].Effort)
	}
	if model.notes[1].Effort != "none" || model.notes[1].MaxTokens <= model.notes[0].MaxTokens {
		t.Fatalf("retry tokens %d then %d", model.notes[0].MaxTokens, model.notes[1].MaxTokens)
	}
	if len(mem.notes["100000000000000004"]) != 1 || !mem.ran["member_notes||100000000000000004|2026-11-29"] {
		t.Fatalf("stored %#v ran %#v", mem.notes, mem.ran)
	}

	mem = &fakeMem{}
	model = &cutLLM{fail: true}
	r.Memory = mem
	r.LLM = model
	if err := r.Run(context.Background(), day); err == nil || !strings.Contains(err.Error(), "failures") {
		t.Fatal(err)
	}
	if mem.ran["member_notes||100000000000000004|2026-11-29"] || mem.notes["100000000000000004"] != nil {
		t.Fatal("failed notes were recorded")
	}
	if len(model.notes) != 2 {
		t.Fatalf("kept retrying: %d", len(model.notes))
	}
}

type statusLLM struct {
	code  int
	calls int
}

func (f *statusLLM) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	f.calls++
	if strings.Contains(req.Kind, "summary") {
		return llm.Response{Content: `{"summary":"集合の話"}`, Model: req.Model}, nil
	}
	if f.code != 200 {
		return llm.Response{}, &llm.StatusError{Code: f.code}
	}
	if req.Kind == "memory_impression" {
		return llm.Response{Content: `{"impression":"集合の連絡をきちんとする"}`, Model: req.Model}, nil
	}
	return llm.Response{Content: `{"notes":[{"action":"keep","body":"歴史が好き"}]}`, Model: req.Model}, nil
}

type impressionLLM struct {
	body  string
	fail  bool
	calls int
}

func (f *impressionLLM) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	f.calls++
	if strings.Contains(req.Kind, "summary") {
		return llm.Response{Content: `{"summary":"集合の話"}`, Model: req.Model}, nil
	}
	if req.Kind == "memory_impression" {
		if f.fail {
			return llm.Response{}, &llm.StatusError{Code: 503}
		}
		return llm.Response{Content: f.body, Model: req.Model}, nil
	}
	return llm.Response{Content: `{"notes":[{"action":"keep","body":"歴史が好き"}]}`, Model: req.Model}, nil
}

func TestImpressionFailureDoesNotAbortNotes(t *testing.T) {
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	src := &fakeSource{channels: []string{"c"}, msgs: map[string][]Message{
		"c": {{AuthorID: "u", AuthorName: "花子", Text: "明日の集合は21時", At: day.Add(time.Hour)}},
	}}
	mem := &fakeMem{relations: map[string]relationship.Scores{"u": {Impression: "前から残っている印象"}}}
	model := &impressionLLM{fail: true}
	r := &Runner{Source: src, Memory: mem, LLM: model, Effort: "low"}
	if err := r.Run(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	if len(mem.notes["u"]) != 1 || mem.notes["u"][0] != "歴史が好き" {
		t.Fatalf("notes %#v", mem.notes["u"])
	}
	if !mem.ran["member_notes||u|2026-11-28"] {
		t.Fatal("notes were not marked after impression failure")
	}
	if mem.impressions["u"] != "" {
		t.Fatalf("failed impression was stored %#v", mem.impressions)
	}
	if mem.relations["u"].Impression != "前から残っている印象" {
		t.Fatalf("existing impression overwritten %#v", mem.relations["u"])
	}
}

func TestEmptyImpressionDoesNotOverwrite(t *testing.T) {
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	src := &fakeSource{channels: []string{"c"}, msgs: map[string][]Message{
		"c": {{AuthorID: "u", AuthorName: "花子", Text: "明日の集合は21時", At: day.Add(time.Hour)}},
	}}
	mem := &fakeMem{relations: map[string]relationship.Scores{"u": {Impression: "前から残っている印象"}}}
	model := &impressionLLM{body: `{"impression":"   "}`}
	r := &Runner{Source: src, Memory: mem, LLM: model, Effort: "low"}
	if err := r.Run(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	if mem.impressions["u"] != "" {
		t.Fatalf("empty impression stored %#v", mem.impressions)
	}
	if mem.relations["u"].Impression != "前から残っている印象" {
		t.Fatalf("existing impression overwritten %#v", mem.relations["u"])
	}
	if !mem.ran["member_notes||u|2026-11-28"] {
		t.Fatal("notes were not marked")
	}
}

func TestImpressionSaveFailureKeepsNotes(t *testing.T) {
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	src := &fakeSource{channels: []string{"c"}, msgs: map[string][]Message{
		"c": {{AuthorID: "u", AuthorName: "花子", Text: "明日の集合は21時", At: day.Add(time.Hour)}},
	}}
	mem := &fakeMem{
		relations:  map[string]relationship.Scores{"u": {Impression: "前から残っている印象"}},
		saveImpErr: errString("write failed"),
	}
	model := &impressionLLM{body: `{"impression":"集合の連絡をきちんとする。頼りになる"}`}
	r := &Runner{Source: src, Memory: mem, LLM: model, Effort: "low"}
	if err := r.Run(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	if mem.relations["u"].Impression != "前から残っている印象" {
		t.Fatalf("existing impression overwritten %#v", mem.relations["u"])
	}
	if !mem.ran["member_notes||u|2026-11-28"] || len(mem.notes["u"]) != 1 {
		t.Fatalf("notes lost %#v %#v", mem.notes, mem.ran)
	}
}

type errString string

func (e errString) Error() string { return string(e) }
