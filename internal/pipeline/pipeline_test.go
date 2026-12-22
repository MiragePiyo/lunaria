package pipeline

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/internal/decision"
	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/ratelimit"
	"github.com/MiragePiyo/lunaria/internal/relationship"
	"github.com/MiragePiyo/lunaria/internal/text"
	"github.com/MiragePiyo/lunaria/internal/tools"
	"github.com/MiragePiyo/lunaria/internal/window"
	"github.com/MiragePiyo/lunaria/prompts"
)

type scriptLLM struct {
	calls []llm.Request
	fn    func(llm.Request) (llm.Response, error)
}

func (s *scriptLLM) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	s.calls = append(s.calls, req)
	return s.fn(req)
}

type memSink struct {
	mu      sync.Mutex
	texts   []string
	replies []string
	reacts  []string
	files   [][]text.File
	typing  int
}

func (m *memSink) Send(_ context.Context, _, replyTo, text string) error {
	m.texts = append(m.texts, text)
	m.replies = append(m.replies, replyTo)
	return nil
}

func (m *memSink) SendFile(_ context.Context, _, replyTo, text string, files []text.File) error {
	m.texts = append(m.texts, text)
	m.replies = append(m.replies, replyTo)
	m.files = append(m.files, files)
	return nil
}
func (m *memSink) Typing(context.Context, string) error {
	m.mu.Lock()
	m.typing++
	m.mu.Unlock()
	return nil
}

func (m *memSink) typingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.typing
}
func (m *memSink) React(_ context.Context, _, messageID, emoji string) error {
	m.reacts = append(m.reacts, messageID+":"+emoji)
	return nil
}

func testPrompts(t *testing.T) prompts.Set {
	t.Helper()
	set, err := prompts.Load("")
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func history() []window.Message {
	return []window.Message{
		{ID: "m1", AuthorID: "u1", AuthorName: "花子", Text: "19時だよ", At: time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)},
		{ID: "m2", AuthorID: "u2", AuthorName: "太郎", Text: "<@bot> 確認して", At: time.Date(2026, 11, 29, 14, 5, 0, 0, time.UTC), ReplyTo: "m1"},
	}
}

func TestAIErrorIsInline(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(llm.Request) (llm.Response, error) {
			return llm.Response{}, &llm.StatusError{Code: 504}
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", Content: "確認して", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 {
		t.Fatalf("texts %#v", sink.texts)
	}
	got := sink.texts[0]
	if !strings.Contains(got, "待ち時間") || !strings.Contains(got, "`AI呼び出しエラー（タイムアウト）`") || strings.Contains(got, "回線") {
		t.Fatalf("notice = %q", got)
	}
	if strings.Contains(got, "goroutine") || strings.Contains(got, "http 504") {
		t.Fatalf("raw error leaked: %q", got)
	}
}

func TestReplyIndexBecomesDiscordReply(t *testing.T) {
	sink := &memSink{}
	var system string
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "reply" && len(req.Messages) > 0 {
				system = req.Messages[0].Content
				user := userText(req)
				if !strings.Contains(user, "段階: 通常") || !strings.Contains(user, "発言者 太郎") {
					t.Fatalf("relationship missing from volatile prompt:\n%s", user)
				}
				if strings.Contains(system, "段階:") || strings.Contains(system, "親密度") {
					t.Fatal("relationship leaked into the stable prefix")
				}
			}
			if strings.Contains(userText(req), "朝の話") {
				t.Fatal("hard gap leaked into the reply prompt")
			}
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"addressee_name":"花子","text":"19時です。"}`}, nil
		}},
		Sink: sink,
	}
	old := window.Message{ID: "old", AuthorID: "u9", AuthorName: "太郎", Text: "朝の話", At: time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)}
	hist := append([]window.Message{old}, history()...)
	// 8:00 to 14:00 is a hard gap. The reply parent m1 is kept because m2 replies to it.
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", BotID: "bot", Content: "<@bot> 確認して", History: hist,
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.replies) != 1 || sink.replies[0] != "m1" {
		t.Fatalf("reply target %#v text %#v", sink.replies, sink.texts)
	}
	if !strings.Contains(sink.texts[0], "19時です") || strings.Contains(sink.texts[0], "。") {
		t.Fatalf("text %q", sink.texts[0])
	}
	if !strings.Contains(system, "## 人格") || !strings.Contains(system, "ルナリア") || !strings.Contains(system, "行末の句点") {
		t.Fatalf("prefix missing persona or style:\n%s", system)
	}
	user := ""
	if len(p.LLM.(*scriptLLM).calls) > 0 {
		user = userText(p.LLM.(*scriptLLM).calls[len(p.LLM.(*scriptLLM).calls)-1])
	}
	if !strings.Contains(user, "## 口調の維持") || !strings.Contains(user, "一人称はあたし") {
		t.Fatalf("voice reminder missing:\n%s", user)
	}
	if strings.Contains(system, "確認して") {
		t.Fatal("request leaked into the stable prefix")
	}
}

func TestWindowFailureDoesNotPrefixAnswer(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: true, Router: false, GapSoft: 30 * time.Minute, GapHard: time.Hour},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "window" {
				return llm.Response{}, contextDeadline()
			}
			return llm.Response{Content: `{"mode":"reply","reply_to_message_id":"m2","addressee_id":"u2","text":"午後の件です。"}`}, nil
		}},
		Sink: sink,
	}
	hist := []window.Message{
		{ID: "a", AuthorID: "u1", AuthorName: "花子", Text: "前", At: time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)},
		{ID: "m2", AuthorID: "u2", AuthorName: "太郎", Text: "45分後", At: time.Date(2026, 11, 29, 14, 45, 0, 0, time.UTC)},
	}
	if err := p.Respond(context.Background(), Turn{ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: hist}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 {
		t.Fatalf("%#v", sink.texts)
	}
	if strings.Contains(sink.texts[0], "AI呼び出しエラー") || !strings.Contains(sink.texts[0], "午後の件です") || strings.Contains(sink.texts[0], "午後の件です。") {
		t.Fatalf("got %q", sink.texts[0])
	}
}

func TestEmptyRouterDoesNotPrefixAnswer(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools: &fakeTools{},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "router" {
				return llm.Response{}, &llm.EmptyError{Finish: "length", ReasoningTokens: 300, CompletionTokens: 300}
			}
			return llm.Response{Content: `{"mode":"reply","reply_to_message_id":"m2","text":"はいはい、話し相手くらいなら付き合いますよ"}`}, nil
		}},
		Sink: sink,
	}
	hist := []window.Message{{ID: "m2", AuthorID: "u2", AuthorName: "太郎", Text: "お話ししよ", At: time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)}}
	if err := p.Respond(context.Background(), Turn{ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: hist}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 || strings.Contains(sink.texts[0], "AI呼び出しエラー") || strings.Contains(sink.texts[0], "空っぽ") {
		t.Fatalf("%#v", sink.texts)
	}
	if !strings.Contains(sink.texts[0], "話し相手くらいなら付き合いますよ") {
		t.Fatalf("got %q", sink.texts[0])
	}
}

func TestFinalEmptyIsOnlyTheError(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: true, Router: false, GapSoft: 30 * time.Minute, GapHard: time.Hour},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "window" {
				return llm.Response{}, &llm.EmptyError{Finish: "length"}
			}
			return llm.Response{}, &llm.EmptyError{Finish: "length", ReasoningTokens: 800}
		}},
		Sink: sink,
	}
	hist := []window.Message{
		{ID: "a", AuthorID: "u1", AuthorName: "花子", Text: "前", At: time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)},
		{ID: "m2", AuthorID: "u2", AuthorName: "太郎", Text: "45分後", At: time.Date(2026, 11, 29, 14, 45, 0, 0, time.UTC)},
	}
	if err := p.Respond(context.Background(), Turn{ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: hist}); err != nil {
		t.Fatal(err)
	}
	want := llm.FormatCallError("出力上限")
	if len(sink.texts) != 1 || sink.texts[0] != want {
		t.Fatalf("%#v", sink.texts)
	}
	if strings.Contains(sink.texts[0], "出力上限") || strings.Contains(sink.texts[0], "AI呼び出しエラー") {
		t.Fatalf("raw limit wording %q", sink.texts[0])
	}
}

func TestTaskLoopHidesReasoning(t *testing.T) {
	sink := &memSink{}
	step := 0
	tools := &fakeTools{}
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true, MaxToolLoops: 5},
		Tools: tools,
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			step++
			switch req.Kind {
			case "router":
				return llm.Response{Content: `{"kind":"task","ack":"","plan":"検索する"}`}, nil
			default:
				if step == 2 {
					return llm.Response{
						Reasoning: "hidden-trace",
						ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "web_search", Arguments: `{"query":"会合"}`}},
					}, nil
				}
				return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"19時です。"}`}, nil
			}
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(sink.texts, "\n")
	if strings.Contains(joined, "hidden-trace") {
		t.Fatalf("reasoning posted: %s", joined)
	}
	if len(sink.texts) != 2 || !relationship.IsAck(sink.texts[0]) {
		t.Fatalf("texts %#v", sink.texts)
	}
	if len(sink.replies) != 2 || sink.replies[0] != "" || sink.replies[1] != "" {
		t.Fatalf("replies %#v", sink.replies)
	}
	if !tools.called {
		t.Fatal("tool was not run")
	}
}

func TestAckFollowsSpeakerTier(t *testing.T) {
	cases := []struct {
		scores relationship.Scores
	}{
		{relationship.Scores{}},
		{relationship.Scores{Affinity: 50, Trust: 70}},
		{relationship.Scores{Affinity: 80, Trust: 90, Nickname: "たろ"}},
		{relationship.Scores{Exasperation: 55}},
		{relationship.Scores{Aversion: 70}},
	}
	for _, tc := range cases {
		sink := &memSink{}
		p := &Pipeline{
			Opt:    Options{Prompts: testPrompts(t), WindowLLM: false, Router: true, MaxToolLoops: 1},
			Memory: relMem{scores: map[string]relationship.Scores{"u2": tc.scores}},
			Tools:  &fakeTools{},
			LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
				if req.Kind == "router" {
					return llm.Response{Content: `{"kind":"task","ack":"モデルの文","plan":"検索する"}`}, nil
				}
				user := userText(req)
				if tc.scores.Affinity >= 75 && !strings.Contains(user, "段階: 最親密") {
					t.Fatalf("dearest missing from volatile prompt:\n%s", user)
				}
				return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"調べた。"}`}, nil
			}},
			Sink: sink,
		}
		if err := p.Respond(context.Background(), Turn{
			ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: history(),
		}); err != nil {
			t.Fatal(err)
		}
		if len(sink.texts) != 2 || !relationship.IsAck(sink.texts[0]) {
			t.Fatalf("scores %+v texts %#v", tc.scores, sink.texts)
		}
	}
}

type relMem struct {
	scores map[string]relationship.Scores
}

func (relMem) PromptContext(context.Context, string, time.Time, []string) (string, string, string, error) {
	return "", "", "", nil
}
func (relMem) LogUsage(context.Context, string, string, string, llm.Usage, time.Duration) error {
	return nil
}
func (m relMem) LoadRelations(_ context.Context, ids []string) (map[string]relationship.Scores, error) {
	out := map[string]relationship.Scores{}
	for _, id := range ids {
		if s, ok := m.scores[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}
func (relMem) ListKnownRelations(context.Context) ([]relationship.Known, error) {
	return nil, nil
}
func (relMem) RelationSpent(context.Context, string, time.Time) (relationship.Spent, error) {
	return relationship.Spent{}, nil
}
func (relMem) SaveRelation(context.Context, string, string, relationship.Scores, relationship.Scores, relationship.Delta, string) error {
	return nil
}

type fakeTools struct{ called bool }

func (f *fakeTools) Definitions() []llm.ToolDef {
	return []llm.ToolDef{{Name: "web_search", Description: "search"}}
}
func (f *fakeTools) Run(context.Context, string, string) string {
	f.called = true
	return "1. 会合\nhttps://example.com\n19時"
}

func TestTaskFailureAfterAckIsPlain(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true, MaxToolLoops: 2},
		Tools: &fakeTools{},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "router" {
				return llm.Response{Content: `{"kind":"task","plan":"検索"}`}, nil
			}
			return llm.Response{}, &llm.StatusError{Code: 500}
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.replies) != 2 || sink.replies[0] != "" || sink.replies[1] != "" {
		t.Fatalf("replies %#v texts %#v", sink.replies, sink.texts)
	}
	if !strings.Contains(sink.texts[1], "サーバエラー") {
		t.Fatalf("notice %q", sink.texts[1])
	}
}

type pickModels struct{}

func (pickModels) Resolve(kind string) (string, string) {
	return "m-" + kind, "high"
}

func TestResolveModelByKind(t *testing.T) {
	var got []llm.Request
	p := &Pipeline{
		Opt:    Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		Models: pickModels{},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			got = append(got, req)
			return llm.Response{Content: `{"mode":"silent"}`}, nil
		}},
		Sink: &memSink{},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Model != "m-reply" || !got[0].EffortSet || got[0].Effort != "high" {
		t.Fatalf("%+v", got)
	}
}

func TestRelationDeltaIsClampedToStepAndDay(t *testing.T) {
	mem := &recordingMem{scores: map[string]relationship.Scores{
		"u2": {Affinity: 72, Trust: 80, Impression: "夜更かし"},
	}}
	p := &Pipeline{
		Opt:    Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		Memory: mem,
		LLM: &scriptLLM{fn: func(llm.Request) (llm.Response, error) {
			return llm.Response{Content: `{"mode":"reply","reply_to_message_id":"m2","text":"調べた","relationship":{"affinity":9,"trust":1,"reason":"長城の話"}}`}, nil
		}},
		Sink: &memSink{},
	}
	turn := Turn{ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: history()}
	if err := p.Respond(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	if len(mem.saved) != 1 || mem.saved[0].Affinity != 5 || mem.saved[0].Trust != 1 {
		t.Fatalf("saved %+v", mem.saved)
	}
	if mem.after[0].Affinity != 77 || mem.after[0].Impression != "夜更かし" {
		t.Fatalf("after %+v", mem.after[0])
	}
	if relationship.Derive(mem.scores["u2"]) != relationship.TierDearest {
		t.Fatalf("tier %s", relationship.Derive(mem.scores["u2"]))
	}

	mem.saved = nil
	mem.spent = relationship.Spent{Affinity: 14, Trust: 15}
	p.LLM = &scriptLLM{fn: func(llm.Request) (llm.Response, error) {
		return llm.Response{Content: `{"mode":"reply","reply_to_message_id":"m2","text":"まだ","relationship":{"affinity":5,"trust":5,"reason":"続き"}}`}, nil
	}}
	if err := p.Respond(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	if len(mem.saved) != 1 || mem.saved[0].Affinity != 1 || mem.saved[0].Trust != 0 {
		t.Fatalf("daily %+v", mem.saved)
	}
}

func TestLatestFlowIsPlainAndBuriedTriggerReplies(t *testing.T) {
	plain := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		LLM: &scriptLLM{fn: func(llm.Request) (llm.Response, error) {
			return llm.Response{Content: `{"mode":"reply","reply_to_message_id":"m2","text":"今の話ですね"}`}, nil
		}},
		Sink: plain,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(plain.replies) != 1 || plain.replies[0] != "" {
		t.Fatalf("latest %#v", plain.replies)
	}

	buried := &memSink{}
	p.Sink = buried
	hist := history()
	hist = append(hist,
		window.Message{ID: "m3", AuthorID: "u3", AuthorName: "次郎", Text: "横から", At: time.Date(2026, 11, 29, 14, 6, 0, 0, time.UTC)},
		window.Message{ID: "m4", AuthorID: "u4", AuthorName: "花", Text: "もう一つ", At: time.Date(2026, 11, 29, 14, 7, 0, 0, time.UTC)},
	)
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: hist,
	}); err != nil {
		t.Fatal(err)
	}
	if len(buried.replies) != 1 || buried.replies[0] != "m2" {
		t.Fatalf("buried %#v", buried.replies)
	}
	if messageAnchor(hist, "m2", "m1", 2) != "m1" {
		t.Fatal("older target")
	}
	if messagesAfter(hist, "m2") != 2 {
		t.Fatalf("after %d", messagesAfter(hist, "m2"))
	}
}

func TestThinkLeakRetriesThenPostsOnlyTheAnswer(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	sink := &memSink{}
	n := 0
	leak := "モデルの中身までは教えられませんよ\n\nこのサーバーの専属メイド、ルナリアって呼んでください\n\nこのサーバーの専属メイド、もう一度\nRUNAの変更点は、1つずつ丁寧に見ていきましょうか\n\n---\n\n</think>{"
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		LLM: &scriptLLM{fn: func(llm.Request) (llm.Response, error) {
			n++
			if n == 1 {
				return llm.Response{FinishReason: "length", Content: leak, Usage: llm.Usage{ReasoningTokens: 400, CompletionTokens: 800}}, nil
			}
			return llm.Response{FinishReason: "stop", Content: `{"mode":"reply","reply_to_message_id":"m2","text":"モデルの中身は教えられない"}`}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 || sink.texts[0] != "モデルの中身は教えられない" {
		t.Fatalf("%#v", sink.texts)
	}
	log := buf.String()
	if !strings.Contains(log, "finish_reason=length") || !strings.Contains(log, "reasoning_tokens=400") {
		t.Fatalf("log %s", log)
	}
}

func TestThinkLeakFinalIsOnlyTheError(t *testing.T) {
	sink := &memSink{}
	leak := "モデルの中身までは教えられませんよ\n\nこのサーバーの専属メイド、ルナリアって呼んでください\n\nこのサーバーの専属メイド、もう一度\nRUNAの変更点は、1つずつ丁寧に見ていきましょうか\n\n---\n\n</think>{"
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		LLM: &scriptLLM{fn: func(llm.Request) (llm.Response, error) {
			return llm.Response{FinishReason: "length", Content: leak}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	want := llm.FormatCallError("応答の形式")
	if len(sink.texts) != 1 || sink.texts[0] != want {
		t.Fatalf("%#v", sink.texts)
	}
	if strings.Contains(sink.texts[0], "RUNA") || strings.Contains(sink.texts[0], "</think>") || strings.Contains(sink.texts[0], "専属") {
		t.Fatalf("leak posted %q", sink.texts[0])
	}
}

func TestUnsolicitedOverCapStaysQuiet(t *testing.T) {
	sink := &memSink{}
	limits := &ratelimit.Limiter{UserCap: 1, GlobalCap: 10}
	if !limits.Allow("u2", time.Now()) {
		t.Fatal("seed")
	}
	p := &Pipeline{
		Opt:    Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		Limits: limits,
		LLM: &scriptLLM{fn: func(llm.Request) (llm.Response, error) {
			t.Fatal("model should not be called")
			return llm.Response{}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", Unsolicited: true, History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 0 {
		t.Fatalf("texts %#v", sink.texts)
	}
}

type recordingMem struct {
	scores map[string]relationship.Scores
	spent  relationship.Spent
	saved  []relationship.Delta
	after  []relationship.Scores
}

func (m *recordingMem) PromptContext(context.Context, string, time.Time, []string) (string, string, string, error) {
	return "", "", "", nil
}
func (m *recordingMem) LogUsage(context.Context, string, string, string, llm.Usage, time.Duration) error {
	return nil
}
func (m *recordingMem) LoadRelations(_ context.Context, ids []string) (map[string]relationship.Scores, error) {
	out := map[string]relationship.Scores{}
	for _, id := range ids {
		if s, ok := m.scores[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}
func (m *recordingMem) ListKnownRelations(context.Context) ([]relationship.Known, error) {
	return nil, nil
}
func (m *recordingMem) RelationSpent(context.Context, string, time.Time) (relationship.Spent, error) {
	return m.spent, nil
}
func (m *recordingMem) SaveRelation(_ context.Context, discordID, _ string, _, after relationship.Scores, applied relationship.Delta, _ string) error {
	m.saved = append(m.saved, applied)
	m.after = append(m.after, after)
	if m.scores == nil {
		m.scores = map[string]relationship.Scores{}
	}
	m.scores[discordID] = after
	m.spent.Affinity += abs(applied.Affinity)
	m.spent.Trust += abs(applied.Trust)
	m.spent.Exasperation += abs(applied.Exasperation)
	m.spent.Aversion += abs(applied.Aversion)
	return nil
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func userText(req llm.Request) string {
	var b strings.Builder
	for _, m := range req.Messages {
		if m.Role == "user" {
			b.WriteString(m.Content)
		}
	}
	return b.String()
}

func contextDeadline() error { return context.DeadlineExceeded }

func TestFastCalcSkipsReplyModel(t *testing.T) {
	sink := &memSink{}
	llmStub := &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
		if req.Kind != "router" {
			t.Fatalf("reply model called: %s", req.Kind)
		}
		return llm.Response{Content: `{"kind":"fast","tool":"calc","args":{"expr":"302+300"}}`, Model: "hy4-flash-free"}, nil
	}}
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools: &tools.Registry{},
		LLM:   llmStub,
		Sink:  sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", Content: "302+300は？", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 || sink.texts[0] != "答えは602よ" {
		t.Fatalf("%#v", sink.texts)
	}
	if len(llmStub.calls) != 1 {
		t.Fatalf("calls %d", len(llmStub.calls))
	}
}

func TestFastDoubtFallsBackToReply(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools: &tools.Registry{},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "router" {
				return llm.Response{Content: `{"kind":"fast","tool":"calc","args":{"expr":"now()"}}`}, nil
			}
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"それは式じゃないよ"}`}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", Content: "いま何時？", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 || sink.texts[0] != "それは式じゃないよ" {
		t.Fatalf("%#v", sink.texts)
	}
}

func TestLocalFastSkipsAck(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 11, 29, 15, 36, 0, 0, loc)
	reg := &tools.Registry{
		Remind: &okRemind{},
		Now:    func() time.Time { return now },
		Loc:    loc,
	}
	sink := &memSink{}
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true, Loc: loc},
		Tools: reg,
		Now:   func() time.Time { return now },
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			t.Fatalf("model called on fast path: %s", req.Kind)
			return llm.Response{}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "ルナリアちゃん、タイマー30秒", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 || relationship.IsAck(sink.texts[0]) || !strings.Contains(sink.texts[0], "秒後") {
		t.Fatalf("%#v", sink.texts)
	}
}

type okRemind struct{}

func (okRemind) Pending(context.Context, string) (int, error) { return 0, nil }
func (okRemind) Add(context.Context, string, string, string, string, time.Time) error {
	return nil
}

func TestMetaLeakIsNotPosted(t *testing.T) {
	samples := []string{
		`{"mode":"reply","addressee_name":"taro","reactions":[]} いや、正しくはこうです / 落ち着いて、JSON 一つだけ出します`,
		`{"mode":"reply","addressee_name":"member_c","reactions":[]} いや、余計なものを混ぜてました、正しくは一つだけです`,
		`{"mode":"reply","reply_to_index":1,"text":"{\"mode\":\"reply\",\"addressee_name\":\"taro\",\"reactions\":[]} いや、正しくはこうです / 落ち着いて、JSON 一つだけ出します"}`,
	}
	for _, sample := range samples {
		sink := &memSink{}
		llm := &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "reply" && req.MaxTokens != 800 {
				t.Fatalf("reply tokens %d", req.MaxTokens)
			}
			return llm.Response{Content: sample}, nil
		}}
		p := &Pipeline{
			Opt:  Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
			LLM:  llm,
			Sink: sink,
		}
		if err := p.Respond(context.Background(), Turn{
			ChannelID: "c", AuthorID: "u2", AuthorName: "taro", MessageID: "m2", History: history(),
		}); err != nil {
			t.Fatal(err)
		}
		if len(sink.texts) != 0 {
			t.Fatalf("posted %q", sink.texts)
		}
	}
}

func TestSpokenMetaSeparatesSpeech(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(llm.Request) (llm.Response, error) {
			return llm.Response{Content: "あたしがやる\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1,\"addressee_name\":\"taro\"}"}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "taro", MessageID: "m2", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 || sink.texts[0] != "あたしがやる" {
		t.Fatalf("%#v", sink.texts)
	}
}

func TestFocusAndRecallFailureStillReplies(t *testing.T) {
	mem := &focusMem{recallErr: context.DeadlineExceeded}
	sink := &memSink{}
	var saw string
	p := &Pipeline{
		Opt:    Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		Memory: mem,
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			saw = req.Messages[0].Content
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"淡いのが好きな人、いるよね"}`}, nil
		}},
		Sink: sink,
	}
	hist := []window.Message{
		{ID: "m1", AuthorID: "u1", AuthorName: "花子", Text: "見た目どうしたの", At: time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)},
		{ID: "m2", AuthorID: "u2", AuthorName: "taro", Text: "AIで見た目も作ったの？", At: time.Date(2026, 11, 29, 14, 5, 0, 0, time.UTC), ReplyTo: "m1"},
		{ID: "old", AuthorID: "u9", AuthorName: "次郎", Text: "別の話", At: time.Date(2026, 11, 29, 13, 0, 0, 0, time.UTC)},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "taro", MessageID: "m2",
		Content: "AIで見た目も作ったの？", MentionIDs: []string{"u8"}, History: hist,
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 || strings.Contains(sink.texts[0], "{") {
		t.Fatalf("texts %#v", sink.texts)
	}
	if !strings.Contains(saw, "花子: スプラ") {
		t.Fatalf("profile missing\n%s", saw)
	}
	joined := strings.Join(mem.focus, ",")
	for _, id := range []string{"u2", "u1", "u8"} {
		if !strings.Contains(joined, id) {
			t.Fatalf("focus %s missing %s", joined, id)
		}
	}
	if mem.recallN != 1 {
		t.Fatalf("recall calls %d", mem.recallN)
	}
}

func TestRecallFalseSkipsSearch(t *testing.T) {
	mem := &focusMem{}
	p := &Pipeline{
		Opt:    Options{Prompts: testPrompts(t), WindowLLM: false, Router: true, MaxTokens: 800},
		Memory: mem,
		Tools:  &tools.Registry{},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "router" {
				return llm.Response{Content: `{"kind":"chat","recall":false}`}, nil
			}
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"うん"}`}, nil
		}},
		Sink: &memSink{},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", Content: "うん", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if mem.recallN != 0 {
		t.Fatalf("recall calls %d", mem.recallN)
	}
}

type focusMem struct {
	focus     []string
	recallN   int
	recallErr error
}

func (m *focusMem) PromptContext(_ context.Context, _ string, _ time.Time, focus []string) (string, string, string, error) {
	m.focus = append([]string{}, focus...)
	return "共有", "花子: スプラ", "", nil
}
func (m *focusMem) Recall(_ context.Context, _ string, _ []string) (string, error) {
	m.recallN++
	return "", m.recallErr
}
func (m *focusMem) LogUsage(context.Context, string, string, string, llm.Usage, time.Duration) error {
	return nil
}
func (m *focusMem) LoadRelations(context.Context, []string) (map[string]relationship.Scores, error) {
	return map[string]relationship.Scores{}, nil
}
func (m *focusMem) ListKnownRelations(context.Context) ([]relationship.Known, error) {
	return nil, nil
}
func (m *focusMem) RelationSpent(context.Context, string, time.Time) (relationship.Spent, error) {
	return relationship.Spent{}, nil
}
func (m *focusMem) SaveRelation(context.Context, string, string, relationship.Scores, relationship.Scores, relationship.Delta, string) error {
	return nil
}

func TestDSMLIsNotPosted(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		LLM: &scriptLLM{fn: func(llm.Request) (llm.Response, error) {
			return llm.Response{Content: `{"mode":"reply","reply_to_index":1,"text":"見るね\n<｜DSML｜invoke name=\"web_search\">"}`}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 || strings.Contains(sink.texts[0], "DSML") || !strings.Contains(sink.texts[0], "応答の形式") {
		t.Fatalf("%#v", sink.texts)
	}
}

type routerModels struct{}

func (routerModels) Resolve(kind string) (string, string) {
	if kind == "router" || kind == "window" || kind == "summary" {
		return "hy4-flash-free", "none"
	}
	return "deepseek-v4.1-flash", "medium"
}

func TestRouterFallsBackOn400(t *testing.T) {
	sink := &memSink{}
	llmClient := &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
		if req.Kind == "router" && req.Model == "hy4-flash-free" {
			return llm.Response{}, &llm.StatusError{Code: 400}
		}
		if req.Kind == "router" {
			if req.Model != "deepseek-v4.1-flash" || req.Effort != "low" {
				t.Fatalf("fallback request model %s effort %s", req.Model, req.Effort)
			}
			return llm.Response{Content: `{"kind":"chat"}`}, nil
		}
		return llm.Response{Content: "愛知の天気ね\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
	}}
	p := &Pipeline{
		Opt:                  Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools:                &fakeTools{},
		LLM:                  llmClient,
		Sink:                 sink,
		Models:               routerModels{},
		RouterFallback:       "deepseek-v4.1-flash",
		RouterFallbackEffort: "low",
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", Content: "最新の天気おしえて", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	routers := 0
	for _, req := range llmClient.calls {
		if req.Kind == "router" {
			routers++
		}
	}
	if routers != 2 || len(sink.texts) != 1 || strings.Contains(sink.texts[0], "調べてくる") {
		t.Fatalf("routers %d texts %#v", routers, sink.texts)
	}
}

func decisionAnswers(kind string, kindP float64) decision.Result {
	noul := func(p float64) decision.Answer {
		return decision.Answer{Type: "noul", Noul: p, Confidence: max(p, 1-p)}
	}
	return decision.Result{Answers: map[string]decision.Answer{
		"interject":       noul(0.05),
		"kind":            {Type: "choice", Choice: kind, Confidence: kindP},
		"intent_weather":  noul(0.05),
		"intent_search":   noul(0.05),
		"intent_remind":   noul(0.05),
		"intent_schedule": noul(0.05),
		"recall":          noul(0.05),
		"scene":           {Type: "choice", Choice: "none", Confidence: 0.9},
		"mood":            {Type: "choice", Choice: "neutral", Confidence: 0.9},
	}, Usage: decision.Usage{TotalInputTokens: 80}}
}

func TestLiveDecisionSkipsRouter(t *testing.T) {
	sink := &memSink{}
	llmClient := &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
		if req.Kind == "router" {
			t.Fatal("live decision should skip the llm router")
		}
		return llm.Response{Content: "うん\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
	}}
	hint := decision.NewReady("live", decision.Input{Content: "こんにちは"}, decisionAnswers("chat", 0.91), nil, 0.8)
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools: &fakeTools{},
		LLM:   llmClient,
		Sink:  sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", Content: "こんにちは", History: history(), Hint: hint,
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.texts) != 1 {
		t.Fatalf("%#v", sink.texts)
	}
}

func TestHTMLSkillOnlyForHTML(t *testing.T) {
	cases := []struct {
		content string
		want    bool
	}{
		{"HTMLで簡単な自己紹介を書いて", true},
		{"静的なWebページにして", true},
		{"こんにちは", false},
		{"猫の画像を描いて", true},
		{"SVGで三日月を描いて", true},
	}
	for _, tc := range cases {
		var system string
		p := &Pipeline{
			Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
			LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
				if req.Kind == "reply" {
					for _, m := range req.Messages {
						if m.Role == "system" {
							system = m.Content
						}
					}
				}
				return llm.Response{Content: "うん\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
			}},
			Sink: &memSink{},
		}
		if err := p.Respond(context.Background(), Turn{
			ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
			Content: tc.content, History: history(),
		}); err != nil {
			t.Fatal(err)
		}
		got := strings.Contains(system, "--ln-bg: #F7F6F2")
		if got != tc.want || (!tc.want && strings.Contains(system, "デザイントークン")) {
			t.Fatalf("%q want %v got %v", tc.content, tc.want, got)
		}
		if !strings.Contains(system, "## 人格") || !strings.Contains(system, "一人称") {
			t.Fatalf("persona dropped %q", tc.content)
		}
		if tc.want != strings.Contains(system, "HTMLの外の台詞は一文だけ") {
			t.Fatalf("caption rule %q", tc.content)
		}
	}
}

func TestCodeRequestUsesFullBudget(t *testing.T) {
	sink := &memSink{}
	var caps []int
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "reply" {
				caps = append(caps, req.MaxTokens)
			}
			return llm.Response{Content: "```html\n<p>ルナリアよ</p>\n```\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "HTMLで簡単な自己紹介を書いて", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(caps) != 1 || caps[0] != 800 {
		t.Fatalf("caps %#v", caps)
	}
	if len(sink.files) != 1 || sink.files[0][0].Name != "index.html" || !strings.Contains(string(sink.files[0][0].Body), "<p>ルナリアよ</p>") {
		t.Fatalf("%#v", namesOf(sink))
	}
	if len(sink.texts) != 1 || strings.Contains(sink.texts[0], "<p>") || !strings.Contains(sink.texts[0], "しといた") {
		t.Fatalf("%#v", sink.texts)
	}
}

func TestReplyAttachesRequestedFile(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			return llm.Response{Content: "ほら\n```html\n<p>ルナリアよ</p>\n```\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
	}
	p.Shot = &fakeShot{png: []byte("\x89PNG\r\n\x1a\nok")}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "自己紹介をHTMLファイルで", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.files) != 1 || len(sink.files[0]) != 2 || sink.files[0][0].Name != "image.png" || sink.files[0][1].Name != "index.html" {
		t.Fatalf("%#v", namesOf(sink))
	}
	if string(sink.files[0][1].Body) != "<p>ルナリアよ</p>\n" {
		t.Fatalf("%q", sink.files[0][1].Body)
	}
	if len(sink.texts) != 1 || sink.texts[0] != "ほら" || strings.Contains(sink.texts[0], "```") || strings.Contains(sink.texts[0], "しといた") {
		t.Fatalf("%#v", sink.texts)
	}
}

func TestImageReplyAttachesPNG(t *testing.T) {
	sink := &memSink{}
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect width="16" height="16" fill="#111"/></svg>`
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			return llm.Response{Content: "描いたわ\n```svg\n" + svg + "\n```\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
		Shot: &fakeShot{png: []byte("\x89PNG\r\n\x1a\ncat")},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "猫の画像を描いて", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.files) != 1 || len(sink.files[0]) != 1 || sink.files[0][0].Name != "image.png" {
		t.Fatalf("%#v", namesOf(sink))
	}
	if !strings.HasPrefix(string(sink.files[0][0].Body), "\x89PNG") {
		t.Fatal("png")
	}
	if len(sink.texts) != 1 || sink.texts[0] != "描いたわ" {
		t.Fatalf("%#v", sink.texts)
	}
}

func TestImageKeepsSVGWhenAsked(t *testing.T) {
	sink := &memSink{}
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect width="16" height="16" fill="#111"/></svg>`
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			return llm.Response{Content: "```svg\n" + svg + "\n```\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
		Shot: &fakeShot{png: []byte("\x89PNG\r\n\x1a\ncat")},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "猫の画像をSVGでもちょうだい", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.files) != 1 || len(sink.files[0]) != 2 {
		t.Fatalf("%#v", namesOf(sink))
	}
	if sink.files[0][0].Name != "image.png" || sink.files[0][1].Name != "index.html" || !strings.Contains(string(sink.files[0][1].Body), "<svg") {
		t.Fatalf("%s %s", sink.files[0][0].Name, sink.files[0][1].Name)
	}
	if len(sink.texts) != 1 || !text.IsAskedLine(sink.texts[0]) || strings.Contains(sink.texts[0], "しといた") || strings.Contains(sink.texts[0], "。") {
		t.Fatalf("%#v", sink.texts)
	}
}

func namesOf(sink *memSink) []string {
	var names []string
	for _, batch := range sink.files {
		for _, f := range batch {
			names = append(names, f.Name)
		}
	}
	return names
}

func TestOpenFenceRetriesOnce(t *testing.T) {
	sink := &memSink{}
	var caps []int
	n := 0
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind != "reply" {
				return llm.Response{Content: "うん"}, nil
			}
			caps = append(caps, req.MaxTokens)
			n++
			if n == 1 {
				return llm.Response{FinishReason: "length", Content: "途中まで"}, nil
			}
			return llm.Response{Content: "完成したわ\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "こんにちは", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(caps) != 2 || caps[0] != 800 || caps[1] != 1600 {
		t.Fatalf("caps %#v", caps)
	}
	if len(sink.texts) != 1 || !strings.Contains(sink.texts[0], "完成") || strings.Contains(sink.texts[0], "途中") {
		t.Fatalf("%#v", sink.texts)
	}
}

func TestLowConfidenceDecisionUsesRouter(t *testing.T) {
	sink := &memSink{}
	routers := 0
	llmClient := &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
		if req.Kind == "router" {
			routers++
			return llm.Response{Content: `{"kind":"chat"}`}, nil
		}
		return llm.Response{Content: "うん\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
	}}
	hint := decision.NewReady("live", decision.Input{Content: "こんにちは"}, decisionAnswers("chat", 0.4), nil, 0.8)
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true},
		Tools: &fakeTools{},
		LLM:   llmClient,
		Sink:  sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", Content: "こんにちは", History: history(), Hint: hint,
	}); err != nil {
		t.Fatal(err)
	}
	if routers != 1 || len(sink.texts) != 1 {
		t.Fatalf("routers %d texts %#v", routers, sink.texts)
	}
}

type fakeShot struct {
	png  []byte
	err  error
	html string
}

func (f *fakeShot) Screenshot(_ context.Context, html string) ([]byte, error) {
	f.html = html
	if f.err != nil {
		return nil, f.err
	}
	return f.png, nil
}

func TestClockAndLocaleAreJapan(t *testing.T) {
	var system, user string
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		Now: func() time.Time { return time.Date(2026, 12, 8, 9, 54, 0, 0, time.UTC) },
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "reply" {
				for _, m := range req.Messages {
					if m.Role == "system" {
						system = m.Content
					}
					if m.Role == "user" {
						user = m.Content
					}
				}
			}
			return llm.Response{Content: "うん\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: &memSink{},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "こんにちは", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(system, "金額は円") || !strings.Contains(user, "2026-12-08 18:54 JST") {
		t.Fatalf("system %v user %q", strings.Contains(system, "金額は円"), user)
	}
}

func TestInlineDrawingBecomesPNG(t *testing.T) {
	sink := &memSink{}
	shot := &fakeShot{png: []byte("\x89PNGcat")}
	html := "<!DOCTYPE html><html><body><svg viewBox=\"0 0 720 460\"></svg></body></html>"
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			return llm.Response{Content: "今度はちゃんと描けましたよ、見てくださいね```html\n" + html + "```\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
		Shot: shot,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "ルナリア、もう一回猫の絵を試して", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.files) != 1 || sink.files[0][0].Name != "image.png" || shot.html != html {
		t.Fatalf("files %#v html %q", namesOf(sink), shot.html)
	}
	if !text.IsAskedLine(sink.texts[0]) || strings.Contains(sink.texts[0], "<") || strings.Contains(sink.texts[0], "ました") || strings.Contains(sink.texts[0], "。") {
		t.Fatalf("speech %q", sink.texts[0])
	}
}

func TestHTMLBecomesPNGUnlessSourceAsked(t *testing.T) {
	sink := &memSink{}
	shot := &fakeShot{png: []byte("\x89PNGpage")}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			return llm.Response{Content: "まとめたわ\n```html\n<p>ニュース</p>\n```\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
		Shot: shot,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "最新のニュースをHTMLでまとめて", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.files) != 1 || len(sink.files[0]) != 1 || sink.files[0][0].Name != "image.png" {
		t.Fatalf("%#v", namesOf(sink))
	}
	if !strings.Contains(shot.html, "ニュース") || sink.texts[0] != "まとめたわ" || strings.Contains(sink.texts[0], "しといた") {
		t.Fatalf("speech %#v html %q", sink.texts, shot.html)
	}
}

func TestMissingRendererSendsHTML(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			return llm.Response{Content: "まとめたわ\n```html\n<p>ニュース</p>\n```\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "HTMLでまとめて", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if len(sink.files) != 1 || sink.files[0][0].Name != "index.html" || !strings.Contains(string(sink.files[0][0].Body), "ニュース") {
		t.Fatalf("%#v", namesOf(sink))
	}
	if !strings.Contains(sink.texts[0], "しといた") || strings.Contains(sink.texts[0], "。") || !strings.Contains(sink.texts[0], "まとめたわ") {
		t.Fatalf("%q", sink.texts[0])
	}
}

func TestAskedFileWithoutRendererSkipsUnaskedLine(t *testing.T) {
	sink := &memSink{}
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800},
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			return llm.Response{Content: "ほら\n```html\n<p>x</p>\n```\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "HTMLをファイルで", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if sink.files[0][0].Name != "index.html" || strings.Contains(sink.texts[0], "しといた") || !strings.Contains(sink.texts[0], "ならなかった") {
		t.Fatalf("%q %#v", sink.texts[0], namesOf(sink))
	}
}

type ctxLLM struct {
	fn func(context.Context, llm.Request) (llm.Response, error)
}

func (c ctxLLM) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	return c.fn(ctx, req)
}

func TestDrawingStaysOnHTMLPath(t *testing.T) {
	sink := &memSink{}
	var kinds []string
	var system string
	var streamed bool
	p := &Pipeline{
		Opt:   Options{Prompts: testPrompts(t), WindowLLM: false, Router: true, MaxTokens: 800, LongTimeout: 180 * time.Second},
		Tools: &fakeTools{},
		LLM: ctxLLM{fn: func(ctx context.Context, req llm.Request) (llm.Response, error) {
			kinds = append(kinds, req.Kind)
			if req.Kind == "router" {
				return llm.Response{Content: `{"kind":"task","tool":"guild_search"}`}, nil
			}
			if req.Kind != "reply" || !req.Long || !req.Stream {
				t.Fatalf("reply %#v", req)
			}
			dl, ok := ctx.Deadline()
			if !ok || time.Until(dl) < 2*time.Minute {
				t.Fatalf("deadline %v ok %v", time.Until(dl), ok)
			}
			streamed = true
			for _, m := range req.Messages {
				if m.Role == "system" {
					system = m.Content
				}
			}
			return llm.Response{Content: "描いたわ\n```html\n<p>猫</p>\n```\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
		Shot: &fakeShot{png: []byte("\x89PNGcat")},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "猫の絵描いてみて", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
	if !streamed || !strings.Contains(system, "--ln-bg") {
		t.Fatalf("kinds %v system html %v", kinds, strings.Contains(system, "--ln-bg"))
	}
	for _, k := range kinds {
		if k == "tool" || k == "think" {
			t.Fatalf("routed %v", kinds)
		}
	}
	if len(sink.files) != 1 || sink.files[0][0].Name != "image.png" {
		t.Fatalf("%#v", namesOf(sink))
	}
}

func TestReplyPromptIncludesOtherMemberImpressions(t *testing.T) {
	sink := &memSink{}
	var user string
	mem := &compareMem{
		scores: map[string]relationship.Scores{
			"u2": {Affinity: 10, Trust: 10, Impression: "発言者の印象"},
		},
		known: []relationship.Known{
			{ID: "u2", Name: "太郎", Scores: relationship.Scores{Affinity: 10, Trust: 10, Impression: "発言者の印象"}},
			{ID: "u1", Name: "花子", Scores: relationship.Scores{Affinity: 47, Trust: 80, Impression: "からかってくる"}},
			{ID: "u3", Name: "次郎", Scores: relationship.Scores{Exasperation: 61, Impression: "頼みごとが多い"}},
		},
	}
	p := &Pipeline{
		Opt:    Options{Prompts: testPrompts(t), WindowLLM: false, Router: false},
		Memory: mem,
		LLM: &scriptLLM{fn: func(req llm.Request) (llm.Response, error) {
			if req.Kind == "reply" {
				user = userText(req)
			}
			return llm.Response{Content: "見ておく\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: sink,
	}
	hist := []window.Message{
		{ID: "m1", AuthorID: "u1", AuthorName: "花子", Text: "またからかうよ", At: time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)},
		{ID: "m2", AuthorID: "u2", AuthorName: "太郎", Text: "<@bot> 誰がいちばん面倒？", At: time.Date(2026, 11, 29, 14, 5, 0, 0, time.UTC)},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2", BotID: "bot",
		Content: "誰がいちばん面倒？", History: hist,
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(user, "発言者 太郎") || !strings.Contains(user, "ほかのメンバー") {
		t.Fatalf("comparative memo missing:\n%s", user)
	}
	if !strings.Contains(user, "花子") || !strings.Contains(user, "からかってくる") {
		t.Fatalf("recent member impression missing:\n%s", user)
	}
	if !strings.Contains(user, "次郎") || !strings.Contains(user, "頼みごとが多い") {
		t.Fatalf("known member impression missing:\n%s", user)
	}
	others := user[strings.Index(user, "ほかのメンバー"):]
	if strings.Contains(others, "発言者の印象") || strings.Contains(others, "- 太郎:") {
		t.Fatalf("speaker repeated in other-members block:\n%s", others)
	}
	for _, leak := range []string{"47", "80", "61"} {
		if strings.Contains(others, leak) {
			t.Fatalf("score %s leaked:\n%s", leak, others)
		}
	}
}

type compareMem struct {
	scores map[string]relationship.Scores
	known  []relationship.Known
}

func (m *compareMem) PromptContext(context.Context, string, time.Time, []string) (string, string, string, error) {
	return "", "", "", nil
}
func (m *compareMem) LogUsage(context.Context, string, string, string, llm.Usage, time.Duration) error {
	return nil
}
func (m *compareMem) LoadRelations(_ context.Context, ids []string) (map[string]relationship.Scores, error) {
	out := map[string]relationship.Scores{}
	for _, id := range ids {
		if s, ok := m.scores[id]; ok {
			out[id] = s
		}
	}
	for _, row := range m.known {
		for _, id := range ids {
			if row.ID == id {
				out[id] = row.Scores
			}
		}
	}
	return out, nil
}
func (m *compareMem) ListKnownRelations(context.Context) ([]relationship.Known, error) {
	return append([]relationship.Known{}, m.known...), nil
}
func (m *compareMem) RelationSpent(context.Context, string, time.Time) (relationship.Spent, error) {
	return relationship.Spent{}, nil
}
func (m *compareMem) SaveRelation(context.Context, string, string, relationship.Scores, relationship.Scores, relationship.Delta, string) error {
	return nil
}

func TestChatReplyKeepsShortDeadline(t *testing.T) {
	p := &Pipeline{
		Opt: Options{Prompts: testPrompts(t), WindowLLM: false, Router: false, MaxTokens: 800, LongTimeout: 180 * time.Second},
		LLM: ctxLLM{fn: func(ctx context.Context, req llm.Request) (llm.Response, error) {
			if req.Kind != "reply" {
				return llm.Response{Content: "うん"}, nil
			}
			if req.Long || req.Stream {
				t.Fatal("short chat streamed")
			}
			dl, ok := ctx.Deadline()
			left := time.Until(dl)
			if !ok || left > time.Minute || left < 20*time.Second {
				t.Fatalf("deadline %v", left)
			}
			return llm.Response{Content: "うん\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1}"}, nil
		}},
		Sink: &memSink{},
	}
	if err := p.Respond(context.Background(), Turn{
		ChannelID: "c", AuthorID: "u2", AuthorName: "太郎", MessageID: "m2",
		Content: "こんにちは", History: history(),
	}); err != nil {
		t.Fatal(err)
	}
}
