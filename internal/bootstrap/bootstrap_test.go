package bootstrap

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/llm"
)

type fakeHist struct {
	channels []Channel
	pages    map[string][][]Msg
	n        map[string]int
}

func (f *fakeHist) Channels(context.Context, string) ([]Channel, error) { return f.channels, nil }

func (f *fakeHist) Page(_ context.Context, channelID, _ string, _ int) ([]Msg, error) {
	if f.n == nil {
		f.n = map[string]int{}
	}
	i := f.n[channelID]
	f.n[channelID] = i + 1
	pages := f.pages[channelID]
	if i >= len(pages) {
		return nil, nil
	}
	return pages[i], nil
}

type fakeModel struct {
	facts []string
	usage llm.Usage
	seen  []string
	calls int
}

func (f *fakeModel) Summarize(_ context.Context, _ string, lines []string) ([]string, llm.Usage, error) {
	f.calls++
	f.seen = append(f.seen, strings.Join(lines, "\n"))
	return f.facts, f.usage, nil
}

type fakeNotes struct {
	have     map[string][]string
	upserts  []string
	inserted map[string][]string
}

func (f *fakeNotes) Existing(_ context.Context, memberID string) ([]string, error) {
	if f.have == nil {
		return nil, nil
	}
	return f.have[memberID], nil
}

func (f *fakeNotes) UpsertMember(_ context.Context, discordID, displayName string) error {
	f.upserts = append(f.upserts, discordID+"="+displayName)
	return nil
}

func (f *fakeNotes) Insert(_ context.Context, memberID string, bodies []string) error {
	if f.inserted == nil {
		f.inserted = map[string][]string{}
	}
	f.inserted[memberID] = append(f.inserted[memberID], bodies...)
	if f.have == nil {
		f.have = map[string][]string{}
	}
	f.have[memberID] = append(f.have[memberID], bodies...)
	return nil
}

func lines(id, name string, n int, at time.Time) []Msg {
	out := make([]Msg, 0, n)
	for i := n; i >= 1; i-- {
		out = append(out, Msg{
			ID: id + "-" + itoa(i), ChannelID: "c", AuthorID: id, AuthorName: name,
			At: at.Add(-time.Duration(i) * time.Minute), Text: name + "の発言 " + itoa(i),
		})
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestDryRunAddsNothingAndSkipsBotsAndShortHistory(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	hist := &fakeHist{
		channels: []Channel{{ID: "c", Name: "general"}, {ID: "dm", Name: "secret"}},
		pages: map[string][][]Msg{
			"c": {append(append(lines("u1", "花子", 20, now), Msg{
				ID: "bot1", AuthorID: "bot", AuthorName: "Lunaria", Bot: true, At: now, Text: "ボット",
			}), Msg{
				ID: "old", AuthorID: "u1", AuthorName: "花子", At: now.Add(-100 * 24 * time.Hour), Text: "古すぎる",
			})},
			"dm": {lines("u9", "DMの人", 30, now)},
		},
	}
	model := &fakeModel{
		facts: []string{"スプラトゥーンを遊ぶ", "住所は東京都渋谷", "スプラトゥーンを遊ぶ", "呼び方はハナ"},
		usage: llm.Usage{PromptTokens: 1000, CompletionTokens: 100},
	}
	notes := &fakeNotes{have: map[string][]string{"u1": {"呼び方はハナ"}}}
	var buf bytes.Buffer
	rep, err := Run(context.Background(), Options{
		GuildID: "g", Channels: []string{"c"}, PerMember: 300, Lookback: 90 * 24 * time.Hour,
		MinMsgs: 20, CostCap: 0.10, InPerM: 0.14, OutPerM: 0.28, Apply: false, Now: now,
		Out: &buf, History: hist, Model: model, Notes: notes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 || notes.inserted != nil || len(notes.upserts) != 0 {
		t.Fatalf("calls %d inserted %#v upserts %#v", model.calls, notes.inserted, notes.upserts)
	}
	if rep.Added != 1 || rep.Duplicate != 1 || !strings.Contains(buf.String(), "dry-run: wrote nothing") {
		t.Fatalf("rep %+v\n%s", rep, buf.String())
	}
	if strings.Contains(model.seen[0], "古すぎる") || strings.Contains(model.seen[0], "ボット") || strings.Contains(buf.String(), "住所は東京都渋谷") {
		t.Fatalf("prompt or output leaked:\n%s\n%s", model.seen[0], buf.String())
	}
	if !strings.Contains(buf.String(), "+ スプラトゥーンを遊ぶ") || !strings.Contains(buf.String(), "dup 呼び方はハナ") {
		t.Fatalf("output\n%s", buf.String())
	}
}

func TestApplyIsIdempotentAndMasksSecrets(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	msgs := lines("u1", "花子", 20, now)
	msgs[0].Text = "鍵は sk-abcdefghijklmnopqrstuvwxyz だよ"
	hist := &fakeHist{channels: []Channel{{ID: "c", Name: "general"}}, pages: map[string][][]Msg{"c": {msgs}}}
	model := &fakeModel{facts: []string{"スプラが好き"}, usage: llm.Usage{PromptTokens: 100, CompletionTokens: 20}}
	notes := &fakeNotes{}
	opt := Options{
		GuildID: "g", PerMember: 300, Lookback: 90 * 24 * time.Hour, MinMsgs: 20,
		CostCap: 1, InPerM: 0.14, OutPerM: 0.28, Apply: true, Now: now,
		Out: &bytes.Buffer{}, History: hist, Model: model, Notes: notes,
	}
	if _, err := Run(context.Background(), opt); err != nil {
		t.Fatal(err)
	}
	if len(notes.inserted["u1"]) != 1 || notes.upserts[0] != "u1=花子" {
		t.Fatalf("inserted %#v upserts %#v", notes.inserted, notes.upserts)
	}
	if !strings.Contains(model.seen[0], "***") || strings.Contains(model.seen[0], "sk-abc") {
		t.Fatalf("secret not masked: %s", model.seen[0])
	}
	hist.n = nil
	model.calls = 0
	notes.inserted = nil
	notes.upserts = nil
	if _, err := Run(context.Background(), opt); err != nil {
		t.Fatal(err)
	}
	if notes.inserted != nil {
		t.Fatalf("second run wrote %#v", notes.inserted)
	}
	if len(notes.upserts) != 1 {
		t.Fatalf("name upsert %#v", notes.upserts)
	}
}

func TestCostCapStopsBeforeTheNextMember(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	hist := &fakeHist{
		channels: []Channel{{ID: "c", Name: "general"}},
		pages:    map[string][][]Msg{"c": {append(lines("a", "A", 20, now), lines("b", "B", 20, now)...)}},
	}
	model := &fakeModel{facts: []string{"好きなゲームがある"}, usage: llm.Usage{PromptTokens: 500000, CompletionTokens: 200000}}
	var buf bytes.Buffer
	rep, err := Run(context.Background(), Options{
		GuildID: "g", PerMember: 300, Lookback: 90 * 24 * time.Hour, MinMsgs: 20,
		CostCap: 0.10, InPerM: 0.14, OutPerM: 0.28, Now: now,
		Out: &buf, History: hist, Model: model, Notes: &fakeNotes{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 || rep.Stopped != "cost cap" || rep.Considered != 1 {
		t.Fatalf("calls %d rep %+v\n%s", model.calls, rep, buf.String())
	}
}

func TestSummarizeSetsOpenCodeSession(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("x-opencode-session"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"facts\":[{\"fact\":\"スプラが好き\",\"weeks\":[\"2026-W45\",\"2026-W46\"]}]}"}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`))
	}))
	defer srv.Close()
	s := ModelSummarizer{
		Client:  &llm.Client{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4.1-flash", HTTP: srv.Client()},
		Session: "bootstrap-run",
	}
	for i := 0; i < 2; i++ {
		facts, _, err := s.Summarize(context.Background(), "花子", []string{"スプラしたい"})
		if err != nil || len(facts) != 1 {
			t.Fatalf("call %d: %v %v", i, facts, err)
		}
	}
	if len(seen) != 2 || seen[0] != "bootstrap-run" || seen[1] != "bootstrap-run" {
		t.Fatalf("session headers %#v", seen)
	}
}

func TestProfileRequestDoesNotSendTemperature(t *testing.T) {
	req := ProfileRequest("花子", []string{"スプラしたい"})
	if req.Model != "deepseek-v4.1-flash" || req.Effort != "none" || req.MaxTokens != 800 || !req.EffortSet || !req.JSONObject || req.Temperature != nil || req.JSONSchema != nil {
		t.Fatalf("%+v", req)
	}
	sys := req.Messages[0].Content
	for _, needle := range []string{"weeks", "呼び方", "ユーザー名", "になったら"} {
		if !strings.Contains(sys, needle) {
			t.Fatalf("prompt missing %s", needle)
		}
	}
	parsed, err := ParseFacts("```json\n{\"facts\":[{\"fact\":\"スプラが好き\",\"weeks\":[\"2026-W45\",\"2026-W47\"]}]}\n```")
	if err != nil || len(parsed) != 1 || parsed[0].Text != "スプラが好き" || distinctWeeks(parsed[0].Weeks) != 2 {
		t.Fatalf("%v %v", parsed, err)
	}
}

type flakyModel struct {
	left  map[string]int
	facts []string
	calls []string
}

func (f *flakyModel) Summarize(_ context.Context, name string, _ []string) ([]string, llm.Usage, error) {
	f.calls = append(f.calls, name)
	if f.left[name] > 0 {
		f.left[name]--
		return nil, llm.Usage{PromptTokens: 20, CompletionTokens: 5}, fmt.Errorf("unterminated json")
	}
	return f.facts, llm.Usage{PromptTokens: 30, CompletionTokens: 8}, nil
}

func TestMemberParseFailureSkipsAndContinues(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	hist := &fakeHist{
		channels: []Channel{{ID: "c", Name: "general"}},
		pages: map[string][][]Msg{"c": {append(append(
			lines("a", "壊れる", 20, now),
			lines("b", "直る", 20, now)...),
			lines("c", "続く", 20, now)...,
		)}},
	}
	model := &flakyModel{
		left:  map[string]int{"壊れる": 2, "直る": 1},
		facts: []string{"スプラトゥーンが好き"},
	}
	notes := &fakeNotes{}
	var buf bytes.Buffer
	rep, err := Run(context.Background(), Options{
		GuildID: "g", PerMember: 300, Lookback: 90 * 24 * time.Hour, MinMsgs: 20,
		CostCap: 1, InPerM: 0.14, OutPerM: 0.28, Apply: true, Now: now,
		Out: &buf, History: hist, Model: model, Notes: notes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(model.calls, ",") != "壊れる,壊れる,直る,直る,続く" {
		t.Fatalf("calls %v", model.calls)
	}
	if _, wrote := notes.inserted["a"]; wrote {
		t.Fatal("failed member was written")
	}
	if len(notes.inserted["b"]) != 1 || len(notes.inserted["c"]) != 1 || rep.Added != 2 {
		t.Fatalf("inserted %#v added %d", notes.inserted, rep.Added)
	}
	if !strings.Contains(buf.String(), "skip a 壊れる summarize: unterminated json") {
		t.Fatalf("output\n%s", buf.String())
	}
}

func TestFilterDropsPrivateLife(t *testing.T) {
	kept := filterFacts([]string{
		"スプラトゥーンが好き",
		"来月から無職になる（円満退職）",
		"免許を取った",
		"呼び方はハナ",
		"語尾がだわ",
		"大学の成績が悪い",
		"彼氏がいる",
		"来月から東京に引っ越す",
		"年収を気にしている",
		"住所は東京都渋谷",
		"エロいコスプレイヤーをフォロー",
		"丸源ラーメンのアンチ",
		"12月になったらやる",
	}, "", nil)
	want := []string{"スプラトゥーンが好き", "呼び方はハナ", "語尾がだわ"}
	if strings.Join(kept, "|") != strings.Join(want, "|") {
		t.Fatalf("kept %#v", kept)
	}
}

func TestSampleLinesSpreadsAcrossWeeks(t *testing.T) {
	base := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	var in []line
	for w := 0; w < 3; w++ {
		for i := 0; i < 5; i++ {
			in = append(in, line{
				at:   base.AddDate(0, 0, 7*w).Add(time.Duration(i) * time.Hour),
				text: fmt.Sprintf("w%d-%d", w, i),
			})
		}
	}
	got := sampleLines(in, 6)
	var texts []string
	for _, ln := range got {
		texts = append(texts, ln.text)
	}
	want := []string{"w0-3", "w0-4", "w1-3", "w1-4", "w2-3", "w2-4"}
	if strings.Join(texts, ",") != strings.Join(want, ",") {
		t.Fatalf("sampled %v", texts)
	}
	label := formatPromptLine(got[0])
	if !strings.HasPrefix(label, "["+weekKey(got[0].at)+" 2026-11-02] w0-3") {
		t.Fatalf("label %s", label)
	}
	// More weeks than the cap still reaches the oldest week, not only the newest.
	var many []line
	for w := 0; w < 6; w++ {
		many = append(many, line{at: base.AddDate(0, 0, 7*w), text: fmt.Sprintf("only-%d", w)})
	}
	spread := sampleLines(many, 3)
	var which []string
	for _, ln := range spread {
		which = append(which, ln.text)
	}
	if strings.Join(which, ",") != "only-0,only-2,only-5" {
		t.Fatalf("spread %v", which)
	}
}

func TestMinWeeksDropsOneOffs(t *testing.T) {
	kept := stableFacts([]evidence{
		{Text: "スプラトゥーンが好き", Weeks: []string{"2026-W45", "2026-W45", "2026-W47"}},
		{Text: "今日だけ麻雀", Weeks: []string{"2026-W47"}},
		{Text: "12月になったらやる", Weeks: []string{"2026-W45", "2026-W46"}},
		{Text: "スプラが好きになった", Weeks: []string{"2026-W40", "2026-W44"}},
	}, 2)
	if strings.Join(kept, "|") != "スプラトゥーンが好き" {
		t.Fatalf("kept %#v", kept)
	}
	if got := stableFacts([]evidence{{Text: "語尾がだわ", Weeks: []string{"2026-W40"}}}, 1); len(got) != 1 {
		t.Fatalf("min 1: %#v", got)
	}
}

func TestNicknameRules(t *testing.T) {
	kept := filterFacts([]string{
		"呼び方はハナ",
		"呼び方はmember_a",
		"member_aと呼ばれている",
		"呼び方はmember_b",
		"スプラトゥーンが好き",
		"member_bとよく遊ぶ",
		"語尾がだわ",
	}, "member_a", []string{"member_b"})
	want := []string{"呼び方はハナ", "スプラトゥーンが好き", "語尾がだわ"}
	if strings.Join(kept, "|") != strings.Join(want, "|") {
		t.Fatalf("kept %#v", kept)
	}
}

func TestKeepChannelSkipsDMs(t *testing.T) {
	if !KeepChannel(discordgo.ChannelTypeGuildText) || !KeepChannel(discordgo.ChannelTypeGuildNews) {
		t.Fatal("text channels should be kept")
	}
	for _, tpe := range []discordgo.ChannelType{
		discordgo.ChannelTypeDM, discordgo.ChannelTypeGroupDM, discordgo.ChannelTypeGuildVoice,
		discordgo.ChannelTypeGuildPublicThread,
	} {
		if KeepChannel(tpe) {
			t.Fatalf("kept %d", tpe)
		}
	}
}

func TestUnderMinimumIsSkipped(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	model := &fakeModel{facts: []string{"何か"}}
	hist := &fakeHist{channels: []Channel{{ID: "c"}}, pages: map[string][][]Msg{"c": {lines("u1", "花子", 19, now)}}}
	rep, err := Run(context.Background(), Options{
		GuildID: "g", Lookback: 90 * 24 * time.Hour, Now: now, Out: &bytes.Buffer{},
		History: hist, Model: model, Notes: &fakeNotes{}, CostCap: 1, InPerM: 1, OutPerM: 1,
	})
	if err != nil || model.calls != 0 || rep.Considered != 0 {
		t.Fatalf("err %v calls %d rep %+v", err, model.calls, rep)
	}
}
