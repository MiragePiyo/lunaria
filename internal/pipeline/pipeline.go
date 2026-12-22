// Package pipeline turns a fetched history into one Discord reply.
package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MiragePiyo/lunaria/internal/budget"
	"github.com/MiragePiyo/lunaria/internal/decision"
	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/prompt"
	"github.com/MiragePiyo/lunaria/internal/ratelimit"
	"github.com/MiragePiyo/lunaria/internal/relationship"
	"github.com/MiragePiyo/lunaria/internal/schema"
	"github.com/MiragePiyo/lunaria/internal/text"
	"github.com/MiragePiyo/lunaria/internal/tools"
	"github.com/MiragePiyo/lunaria/internal/window"
	"github.com/MiragePiyo/lunaria/prompts"
)

const (
	capNotice       = "今日はもう十分返事した。日付が変わってからまた呼びなさい。"
	defaultThinkTok = 16000
	defaultMaxTok   = 16000
	longTimeout     = 180 * time.Second
	moodTTL         = 10 * time.Minute
	moodCap         = 256
)

// Sink posts to Discord.
type Sink interface {
	Send(ctx context.Context, channelID, replyTo, text string) error
	SendFile(ctx context.Context, channelID, replyTo, text string, files []text.File) error
	Typing(ctx context.Context, channelID string) error
	React(ctx context.Context, channelID, messageID, emoji string) error
}

// Completer is the chat-completions client.
type Completer interface {
	Complete(ctx context.Context, req llm.Request) (llm.Response, error)
}

// ToolRunner executes model-named tools.
type ToolRunner interface {
	Definitions() []llm.ToolDef
	Run(ctx context.Context, name, args string) string
}

// ModelPicker は役割ごとのモデルと、指定された推論の強さを返す。
type ModelPicker interface {
	Resolve(kind string) (model, effort string)
}

// Memory reads the stable prompt blocks and stores usage.
type Memory interface {
	PromptContext(ctx context.Context, channelID string, now time.Time, focus []string) (lore, profiles, daily string, err error)
	LogUsage(ctx context.Context, kind, channelID, model string, usage llm.Usage, latency time.Duration) error
	LoadRelations(ctx context.Context, ids []string) (map[string]relationship.Scores, error)
	ListKnownRelations(ctx context.Context) ([]relationship.Known, error)
	RelationSpent(ctx context.Context, discordID string, since time.Time) (relationship.Spent, error)
	SaveRelation(ctx context.Context, discordID, displayName string, before, after relationship.Scores, applied relationship.Delta, source string) error
}

// Options is the per-process behaviour that is not a secret.
type Options struct {
	Prompts      prompts.Set
	Loc          *time.Location
	GapSoft      time.Duration
	GapHard      time.Duration
	MaxTokens    int
	MaxToolLoops int
	WindowLLM    bool
	Router       bool
	UsageCutoff  int
	// ReplyGap は、これ以上の件数がトリガーの後にあるときだけ Discord の返信にする。0 は 2。
	ReplyGap int
	// ThinkTokens は kind=think の max_tokens。0 なら 16000。
	ThinkTokens int
	// LongTimeout は HTML や道具など長い出力の待ち。0 なら 180 秒。
	LongTimeout time.Duration
}

// Turn is one mention or reply that passed the allowlist.
type Turn struct {
	ChannelID  string
	AuthorID   string
	AuthorName string
	MessageID  string
	Content    string
	BotID      string
	GuildID    string
	History    []window.Message
	// Unsolicited はメンション以外の割り込み。上限のときは黙る。
	Unsolicited bool
	// MentionIDs は本文で名指しされた人。ボット自身は含まない。
	MentionIDs []string
	// Mentions はユーザー名（小文字）から Discord ID。
	Mentions map[string]string
	// CustomEmoji はこのサーバーで使える :名前: の一覧。
	CustomEmoji string
	// Hint はこのメッセージの Decisions 結果。shadow は制御に使わない。
	Hint *decision.Hint
}

// Pipeline is the passive reply path.
type Pipeline struct {
	Opt    Options
	LLM    Completer
	Tools  ToolRunner
	Memory Memory
	Usage  func(ctx context.Context) llm.Snapshot
	Limits *ratelimit.Limiter
	Sink   Sink
	Models ModelPicker
	// RouterFallback は振り分け・窓・要約が失敗したときのモデル。空ならやり直さない。
	RouterFallback       string
	RouterFallbackEffort string
	Budget               *budget.Ledger
	Now                  func() time.Time
	OnSpoke              func(channelID, authorID string)
	Examples             ExampleSource
	// Shot は HTML を PNG にする。nil や失敗のときは HTML をファイルで渡す。
	Shot PageShot

	moodMu sync.Mutex
	moods  map[string]moodState
}

type moodState struct {
	delta   int
	expires time.Time
}

// ExampleSource fetches liked replies similar to the current message.
// A failure must not stop the reply.
type ExampleSource interface {
	SimilarExamples(ctx context.Context, query string) (string, error)
}

// Respond runs the window, optional router, and the reply or tool loop.
func (p *Pipeline) Respond(ctx context.Context, turn Turn) error {
	if p.Budget != nil {
		p.Budget.BeginTurn()
	}
	now := p.now()
	if p.Limits != nil && !p.Limits.Allow(turn.AuthorID, now) {
		if turn.Unsolicited {
			return nil
		}
		return p.Sink.Send(ctx, turn.ChannelID, p.anchor(turn), capNotice)
	}
	snap := p.snapshot(ctx)
	if !snap.ChatAllowed() {
		if turn.Unsolicited {
			return nil
		}
		return p.Sink.Send(ctx, turn.ChannelID, p.anchor(turn), llm.FormatCallError("利用上限"))
	}
	if line, ok := p.rememberHome(ctx, turn); ok {
		return p.postLine(ctx, turn, line, false)
	}
	heavy := snap.HeavyAllowed(p.Opt.UsageCutoff)

	cut := window.Cut(turn.History, window.Options{
		Soft:      p.Opt.GapSoft,
		Hard:      p.Opt.GapHard,
		TriggerID: turn.MessageID,
	})
	if line, quiet, ok := p.localFast(ctx, turn, cut); ok {
		if quiet {
			return p.postLine(ctx, turn, line, true)
		}
		return p.postLine(ctx, turn, line, false)
	}
	if cut.NeedLLM && p.Opt.WindowLLM && heavy {
		next, err := p.askWindow(ctx, turn, cut)
		if err != nil {
			slog.Warn("window model failed", "err", err, "kind", llm.KindOf(err), "channel", turn.ChannelID)
		} else {
			cut = next
		}
	}

	focus := focusIDs(turn, cut)
	lore, profiles, daily := "", "", ""
	if p.Memory != nil {
		var err error
		lore, profiles, daily, err = p.Memory.PromptContext(ctx, turn.ChannelID, now.In(p.loc()), focus)
		if err != nil {
			slog.Warn("memory read failed", "err", err, "channel", turn.ChannelID)
		}
	}

	think := WantsThink(turn.Content)
	scene := ""
	var decision schema.Router
	routerOK := false
	useTools := heavy && p.Opt.Router && p.Tools != nil && len(p.Tools.Definitions()) > 0
	if useTools {
		var err error
		if routed, ok := routerFromHint(turn); ok {
			decision = routed
		} else {
			decision, err = p.askRouter(ctx, turn, cut)
			noteRouterHint(turn, decision, err)
		}
		if err != nil {
			slog.Warn("router failed", "err", err, "kind", llm.KindOf(err), "channel", turn.ChannelID)
			if line, quiet, ok := p.localFast(ctx, turn, cut); ok {
				if quiet {
					return p.postLine(ctx, turn, line, true)
				}
				return p.postLine(ctx, turn, line, false)
			}
		} else {
			routerOK = true
			scene = decision.Scene
			p.noteMood(turn.AuthorID, decision.Mood, now)
			if text.AsksImage(turn.Content) && decision.Kind != "chat" {
				slog.Info("drawing stays on the html path", "from", decision.Kind, "channel", turn.ChannelID)
				decision.Kind = "chat"
				think = false
			}
			if decision.Kind == "fast" && !think {
				if line, ok := p.tryFast(ctx, turn, cut, decision); ok {
					p.logScene(turn.ChannelID, scene)
					return p.postLine(ctx, turn, line, decision.Tool == "guild_search")
				}
				slog.Info("fast path declined", "tool", decision.Tool, "channel", turn.ChannelID)
			} else if decision.Kind == "think" {
				think = true
			}
		}
	}
	var recall *bool
	query := ""
	if routerOK {
		recall = decision.Recall
		query = decision.RecallQuery
	}
	profiles = p.withRecall(ctx, turn, cut, focus, profiles, recall, query)
	base := p.promptBase(lore, profiles, daily, p.relationText(ctx, turn, cut), now, turn, cut)
	if useTools && !routerOK {
		base.user += "\n道具は使えない。調べてくる、待ってて、すぐ調べる、とは書かない。足りない地名や条件があれば一文で聞く。調べていないことは答えない。\n"
	}
	if routerOK && decision.Kind == "task" && !think {
		p.logScene(turn.ChannelID, scene)
		effortDelta := p.moodDelta(turn.AuthorID, now)
		return p.runTask(ctx, turn, cut, p.withScene(ctx, base, scene, turn), decision, effortDelta)
	}
	p.logScene(turn.ChannelID, scene)
	base = p.withScene(ctx, base, scene, turn)
	if think {
		return p.runThink(ctx, turn, cut, base)
	}

	effortDelta := p.moodDelta(turn.AuthorID, now)
	reply, err := p.askReply(ctx, turn, base, effortDelta)
	if err != nil {
		return p.Sink.Send(ctx, turn.ChannelID, p.anchor(turn), llm.FormatCallError(llm.KindOf(err)))
	}
	return p.deliver(ctx, turn, cut, reply, false)
}

// memoryRecaller is optional. A search failure must not stop the reply.
type memoryRecaller interface {
	Recall(ctx context.Context, query string, exclude []string) (string, error)
}

const logPeople = 4

func focusIDs(turn Turn, cut window.Result) []string {
	seen := map[string]struct{}{}
	var ids []string
	add := func(id string) {
		if id == "" || id == turn.BotID {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	add(turn.AuthorID)
	for _, id := range turn.MentionIDs {
		add(id)
	}
	if turn.MessageID != "" {
		for _, m := range cut.Ordered {
			if m.ID == turn.MessageID && m.ReplyTo != "" {
				for _, parent := range cut.Ordered {
					if parent.ID == m.ReplyTo {
						add(parent.AuthorID)
					}
				}
			}
		}
	}
	extra := 0
	for i := len(cut.Ordered) - 1; i >= 0 && extra < logPeople; i-- {
		id := cut.Ordered[i].AuthorID
		if _, ok := seen[id]; ok {
			continue
		}
		before := len(ids)
		add(id)
		if len(ids) > before {
			extra++
		}
	}
	return ids
}

func (p *Pipeline) withRecall(ctx context.Context, turn Turn, cut window.Result, focus []string, profiles string, recall *bool, query string) string {
	standing := utf8.RuneCountInString(profiles)
	if recall != nil && !*recall {
		slog.Info("memory prompt", "channel", turn.ChannelID, "focus", len(focus), "standing_runes", standing, "recall", "skipped")
		return profiles
	}
	rec, ok := p.Memory.(memoryRecaller)
	if !ok {
		slog.Info("memory prompt", "channel", turn.ChannelID, "focus", len(focus), "standing_runes", standing, "recall", "unsupported")
		return profiles
	}
	if strings.TrimSpace(query) == "" {
		query = recallQuery(turn, cut)
	}
	block, err := rec.Recall(ctx, query, focus)
	if err != nil {
		slog.Warn("memory recall", "err", err, "channel", turn.ChannelID)
		slog.Info("memory prompt", "channel", turn.ChannelID, "focus", len(focus), "standing_runes", standing, "recall", "failed")
		return profiles
	}
	recalled := utf8.RuneCountInString(block)
	slog.Info("memory prompt", "channel", turn.ChannelID, "focus", len(focus), "standing_runes", standing, "recall_runes", recalled, "approx_tokens", (standing+recalled)/2)
	if strings.TrimSpace(block) == "" {
		return profiles
	}
	if strings.TrimSpace(profiles) == "" {
		return block
	}
	return profiles + "\n\n" + block
}

func recallQuery(turn Turn, cut window.Result) string {
	var b strings.Builder
	b.WriteString(turn.Content)
	n := 0
	for i := len(cut.Ordered) - 1; i >= 0 && n < 4; i-- {
		text := strings.TrimSpace(cut.Ordered[i].Text)
		if text == "" || cut.Ordered[i].ID == turn.MessageID {
			continue
		}
		b.WriteByte('\n')
		b.WriteString(text)
		n++
	}
	return b.String()
}

func (p *Pipeline) runTask(ctx context.Context, turn Turn, cut window.Result, base promptParts, decision schema.Router, effortDelta int) error {
	ctx = withQuietBox(ctx)
	stopTyping := p.keepTyping(ctx, turn.ChannelID)
	defer stopTyping()
	ack := relationship.Ack(relationship.Derive(p.speakerScores(ctx, turn.AuthorID)))
	if err := p.Sink.Send(ctx, turn.ChannelID, p.anchor(turn), ack); err != nil {
		return err
	}
	user := base.user
	if decision.Plan != "" {
		user += "\n## 計画\n" + decision.Plan + "\n"
	}
	msgs := []llm.Message{
		{Role: "system", Content: base.system},
		{Role: "user", Content: user},
	}
	loops := p.Opt.MaxToolLoops
	if loops <= 0 {
		loops = 6
	}
	for i := 0; i < loops; i++ {
		_ = p.Sink.Typing(ctx, turn.ChannelID)
		choice := "auto"
		if i == loops-1 {
			choice = "none"
		}
		res, err := p.completeWithMood(ctx, turn.ChannelID, "tool", effortDelta, llm.Request{
			Kind:       "tool",
			Session:    turn.ChannelID,
			Messages:   msgs,
			MaxTokens:  p.maxTokens(),
			Tools:      p.Tools.Definitions(),
			ToolChoice: choice,
		})
		if err != nil {
			if err == errBudget {
				return p.Sink.Send(ctx, turn.ChannelID, "", "今日の調べものはここまでにするよ")
			}
			return p.Sink.Send(ctx, turn.ChannelID, "", llm.FormatCallError(llm.KindOf(err)))
		}
		if len(res.ToolCalls) == 0 || choice == "none" {
			reply, perr := acceptReply(res.Content, turn.MessageID)
			if perr != nil {
				reply, perr = p.regenerateReply(ctx, turn, msgs, res)
			}
			if perr != nil {
				return p.Sink.Send(ctx, turn.ChannelID, "", llm.FormatCallError("応答の形式"))
			}
			return p.deliver(ctx, turn, cut, reply, true)
		}
		msgs = append(msgs, llm.Message{
			Role:      "assistant",
			Content:   res.Content,
			Reasoning: res.Reasoning,
			ToolCalls: res.ToolCalls,
		})
		callCtx := tools.WithCaller(ctx, p.caller(turn, cut))
		for _, tc := range res.ToolCalls {
			if tc.Name == "guild_search" {
				callCtx = quietMentions(callCtx)
			}
			out := p.Tools.Run(callCtx, tc.Name, tc.Arguments)
			msgs = append(msgs, llm.Message{Role: "tool", ToolCallID: tc.ID, Content: out})
		}
	}
	return p.Sink.Send(ctx, turn.ChannelID, "", llm.FormatCallError("応答の形式"))
}

func (p *Pipeline) runThink(ctx context.Context, turn Turn, cut window.Result, base promptParts) error {
	stopTyping := p.keepTyping(ctx, turn.ChannelID)
	defer stopTyping()
	if err := p.Sink.Send(ctx, turn.ChannelID, p.anchor(turn), relationship.Think()); err != nil {
		return err
	}
	res, err := p.complete(ctx, turn.ChannelID, "think", llm.Request{
		Kind:    "think",
		Session: turn.ChannelID,
		Messages: []llm.Message{
			{Role: "system", Content: base.system},
			{Role: "user", Content: base.user},
		},
		MaxTokens: p.thinkTokens(),
	})
	if err != nil {
		if err == errBudget {
			return p.Sink.Send(ctx, turn.ChannelID, "", "今日の考える枠はここまでにするよ")
		}
		return p.Sink.Send(ctx, turn.ChannelID, p.anchor(turn), llm.FormatCallError(llm.KindOf(err)))
	}
	reply, perr := acceptReply(text.StripThink(res.Content), turn.MessageID)
	if perr != nil {
		slog.Warn("reply parse failed", "finish_reason", res.FinishReason, "reasoning_tokens", res.Usage.ReasoningTokens, "completion_tokens", res.Usage.CompletionTokens, "channel", turn.ChannelID)
		reply, perr = p.regenerateReply(ctx, turn, []llm.Message{
			{Role: "system", Content: base.system},
			{Role: "user", Content: base.user},
		}, res)
	}
	if perr != nil {
		return p.Sink.Send(ctx, turn.ChannelID, p.anchor(turn), llm.FormatCallError(llm.KindOf(perr)))
	}
	return p.deliver(ctx, turn, cut, reply, true)
}

func (p *Pipeline) askReply(ctx context.Context, turn Turn, base promptParts, effortDelta int) (schema.Reply, error) {
	stopTyping := p.keepTyping(ctx, turn.ChannelID)
	defer stopTyping()
	msgs := []llm.Message{
		{Role: "system", Content: base.system},
		{Role: "user", Content: base.user},
	}
	res, err := p.completeReply(ctx, turn, msgs, effortDelta)
	if err != nil {
		return schema.Reply{}, err
	}
	reply, err := acceptReply(text.StripThink(res.Content), turn.MessageID)
	if err == nil {
		return reply, nil
	}
	slog.Warn("reply parse failed", "finish_reason", res.FinishReason, "reasoning_tokens", res.Usage.ReasoningTokens, "completion_tokens", res.Usage.CompletionTokens, "channel", turn.ChannelID)
	return p.regenerateReply(ctx, turn, msgs, res)
}

func (p *Pipeline) regenerateReply(ctx context.Context, turn Turn, msgs []llm.Message, prev llm.Response) (schema.Reply, error) {
	msgs = append(append([]llm.Message{}, msgs...),
		llm.Message{Role: "assistant", Content: prev.Content, Reasoning: prev.Reasoning},
		llm.Message{Role: "user", Content: "前の出力は読めませんでした。台詞だけを先に書く。説明や訂正は書かない。最後に <<<meta>>> だけの行と、mode、reply_to_index、relationship だけのJSONを1つ。relationship は {\"affinity\":0,\"trust\":0,\"exasperation\":0,\"aversion\":0,\"reason\":\"\"}。一人称はあたし。"},
	)
	res, err := p.complete(ctx, turn.ChannelID, "reply", llm.Request{
		Kind:      "reply",
		Session:   turn.ChannelID,
		Messages:  msgs,
		MaxTokens: p.replyBudget(turn.Content),
		Long:      wantsRoom(turn.Content),
	})
	if err != nil {
		return schema.Reply{}, err
	}
	reply, err := acceptReply(text.StripThink(res.Content), turn.MessageID)
	if err == nil {
		return reply, nil
	}
	slog.Warn("reply parse failed", "finish_reason", res.FinishReason, "reasoning_tokens", res.Usage.ReasoningTokens, "completion_tokens", res.Usage.CompletionTokens, "channel", turn.ChannelID)
	return plainFallback(res.Content, turn.MessageID)
}

func routerFromHint(turn Turn) (schema.Router, bool) {
	if turn.Hint == nil {
		return schema.Router{}, false
	}
	view, ok := turn.Hint.Router()
	if !ok {
		return schema.Router{}, false
	}
	turn.Hint.SetRouterSource("decision")
	return view.Router, true
}

func noteRouterHint(turn Turn, decision schema.Router, err error) {
	if turn.Hint == nil {
		return
	}
	turn.Hint.SetRouterSource("llm")
	turn.Hint.NoteRouter(decision.Kind, decision.Tool, decision.Recall, err)
}

func (p *Pipeline) askRouter(ctx context.Context, turn Turn, cut window.Result) (schema.Router, error) {
	zero := 0.0
	req := llm.Request{
		Kind:    "router",
		Session: turn.ChannelID,
		Messages: []llm.Message{
			{Role: "system", Content: "絵、画像、イラスト、描いて、は kind=chat。調べものにも think にもしない。雑談なら kind=chat。検索やページ取得や記憶の参照が要る依頼なら kind=task。計算、天気、時間のわかる声かけ、直前の3行要約、候補から一つ選ぶ、が式や時刻や候補まで確定しているときだけ kind=fast と tool と args。tool は calc, weather, remind, schedule, guild_search, summary, pick。論理パズル、数学の証明、問題を解く依頼は kind=think。例: 「問題解いてみて」「考えて」。迷ったら chat。雑談では道具を使わない。scene は self-intro, comfort, teased, praised, mediate-fight, greetings のいずれか。自己紹介は self-intro、慰めや疲れは comfort、からかわれたときは teased、褒められたときは praised、メンバーの言い合いは mediate-fight、朝や夜の挨拶は greetings。どれでもなければ none。mood は praise, insult, neutral のいずれか。ルナリアを褒める・感謝するなら praise、貶す・馬鹿にする・雑に当たるなら insult、それ以外は neutral。誰かの好みや過去の話が返事に役立ちそうなら recall=true と短い recall_query。相槌や計算だけなら recall=false。JSONだけ。例: 「タイマー30秒」「1分測って」「30分後に声かけて」は remind で text は原文。「天気は？」は weather で place は空。「大阪の天気」は weather で place は大阪。10秒以上の秒単位も remind。「21時に人を呼ぶ」「明日の朝8時にリマインド」「毎朝7時に天気を知らせて」「毎週月曜9時」「毎月1日」「毎年12月24日」は schedule で text は原文。repeat は none, daily, weekly, monthly, yearly。時刻は time。天気の定期は kind=weather と places と condition（always, rain, warning）。豪雨は warning。add は保存せず確認文を返す。同意されたら action=confirm。予約の一覧、変更、取り消しも schedule。「先週の話いつ」「リンク探して」は guild_search で text は原文。このチャンネルの過去の発言も guild_search。author はIDか名前、channel は空なら今のチャンネル。サーバー全体のときだけ channel は all。"},
			{Role: "user", Content: tailLog(cut, p.loc(), 6) + "\n今回: " + strings.TrimSpace(turn.Content)},
		},
		MaxTokens:   300,
		Temperature: &zero,
		JSONSchema:  schema.RouterSchema(),
		SchemaName:  "router",
	}
	var decision schema.Router
	_, err := p.completeRouter(ctx, turn.ChannelID, "router", req, func(res llm.Response) error {
		parsed, perr := schema.ParseRouter(res.Content)
		if perr != nil {
			return perr
		}
		decision = parsed
		return nil
	})
	return decision, err
}

func (p *Pipeline) askWindow(ctx context.Context, turn Turn, cut window.Result) (window.Result, error) {
	var b strings.Builder
	for i, m := range cut.Ordered {
		if i > cut.Trigger {
			break
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(window.FormatIndexed(i, m.At, m.AuthorName, m.Text, p.loc()))
	}
	zero := 0.0
	req := llm.Request{
		Kind:    "window",
		Session: turn.ChannelID,
		Messages: []llm.Message{
			{Role: "system", Content: "番号付きログのうち、今回の会話が始まる start_index をJSONで返してください。それより前は別の話題です。"},
			{Role: "user", Content: b.String()},
		},
		MaxTokens:   200,
		Temperature: &zero,
		JSONSchema:  schema.WindowSchema(),
		SchemaName:  "window",
	}
	var idx int
	_, err := p.completeRouter(ctx, turn.ChannelID, "window", req, func(res llm.Response) error {
		n, perr := schema.ParseStartIndex(res.Content)
		if perr != nil {
			return perr
		}
		idx = n
		return nil
	})
	if err != nil {
		return cut, err
	}
	return cut.ApplyStart(idx), nil
}

func (p *Pipeline) deliver(ctx context.Context, turn Turn, cut window.Result, reply schema.Reply, followUp bool) error {
	resolved, _ := resolveTarget(cut, reply, turn.MessageID)
	target := ""
	if !followUp {
		target = messageAnchor(turn.History, turn.MessageID, resolved, p.replyGap())
	}
	var err error
	switch reply.Mode {
	case "silent":
		slog.Info("silent", "channel", turn.ChannelID, "message", turn.MessageID)
	case "react":
		for _, emoji := range reply.Reactions {
			if rerr := p.Sink.React(ctx, turn.ChannelID, resolved, emoji); rerr != nil {
				slog.Warn("react failed", "err", rerr)
			}
		}
	default:
		body := present(reply.Text)
		if strings.TrimSpace(body) == "" {
			slog.Info("silent", "channel", turn.ChannelID, "message", turn.MessageID, "reason", "empty")
			break
		}
		var leak bool
		body, leak = text.Guard(body)
		if leak || strings.TrimSpace(body) == "" {
			err = p.Sink.Send(ctx, turn.ChannelID, target, llm.FormatCallError("応答の形式"))
		} else {
			err = p.emit(ctx, turn.ChannelID, target, body, turn.Content)
		}
	}
	if err != nil {
		return err
	}
	if p.OnSpoke != nil && reply.Mode != "silent" {
		p.OnSpoke(turn.ChannelID, turn.AuthorID)
	}
	p.noteRelation(ctx, turn, reply)
	return nil
}

var errBudget = errors.New("budget")

func (p *Pipeline) complete(ctx context.Context, channelID, kind string, req llm.Request) (llm.Response, error) {
	return p.completeWithMood(ctx, channelID, kind, 0, req)
}

// completeRouter は振り分け役の呼び出し。失敗か、accept が拒否したら代替モデルで一度だけやり直す。
func (p *Pipeline) completeRouter(ctx context.Context, channelID, kind string, req llm.Request, accept func(llm.Response) error) (llm.Response, error) {
	res, err := p.complete(ctx, channelID, kind, req)
	if err == nil && accept != nil {
		err = accept(res)
	}
	if err == nil {
		return res, nil
	}
	fb := ""
	if p != nil {
		fb = strings.TrimSpace(p.RouterFallback)
	}
	if fb == "" || ctx.Err() != nil {
		return res, err
	}
	primary := ""
	if p.Models != nil {
		primary, _ = p.Models.Resolve(kind)
	}
	if fb == primary {
		return res, err
	}
	slog.Warn("router fallback", "kind", kind, "model", primary, "fallback", fb, "channel", channelID, "err", err)
	effort := "low"
	if p != nil && strings.TrimSpace(p.RouterFallbackEffort) != "" {
		effort = p.RouterFallbackEffort
	}
	req.Model = fb
	req.Effort = effort
	req.EffortSet = true
	res2, err2 := p.completePinned(ctx, channelID, kind, req)
	if err2 != nil {
		return res2, err2
	}
	if accept != nil {
		if aerr := accept(res2); aerr != nil {
			return res2, aerr
		}
	}
	return res2, nil
}

func (p *Pipeline) completePinned(ctx context.Context, channelID, kind string, req llm.Request) (llm.Response, error) {
	return p.finishComplete(ctx, channelID, kind, 0, req, true)
}

func (p *Pipeline) completeWithMood(ctx context.Context, channelID, kind string, effortDelta int, req llm.Request) (llm.Response, error) {
	return p.finishComplete(ctx, channelID, kind, effortDelta, req, false)
}

func (p *Pipeline) finishComplete(ctx context.Context, channelID, kind string, effortDelta int, req llm.Request, pin bool) (llm.Response, error) {
	if p.Budget != nil && !p.Budget.Allow(kind) {
		return llm.Response{}, errBudget
	}
	if p.Models != nil && !pin {
		model, effort := p.Models.Resolve(kind)
		req.Model = model
		req.Effort = effort
		req.EffortSet = true
	}
	if (kind == "reply" || kind == "tool") && effortDelta != 0 {
		shifted := llm.ShiftEffort(req.Effort, effortDelta)
		if shifted != req.Effort {
			slog.Info("mood effort", "channel", channelID, "kind", kind, "delta", effortDelta, "from", req.Effort, "to", shifted)
			req.Effort = shifted
			req.EffortSet = true
		}
	}
	if strings.TrimSpace(req.Session) == "" {
		req.Session = channelID
	}
	if kind == "think" {
		req.Effort = "high"
		req.EffortSet = true
		if req.MaxTokens < p.thinkTokens() {
			req.MaxTokens = p.thinkTokens()
		}
	}
	timeout := 50 * time.Second
	switch kind {
	case "window", "router", "summary", "interject":
		timeout = 25 * time.Second
	}
	if kind == "tool" || kind == "think" || (kind == "reply" && req.Long) {
		timeout = p.longTimeout()
		req.Stream = true
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	res, err := p.LLM.Complete(cctx, req)
	if err != nil {
		return llm.Response{}, err
	}
	if p.Memory != nil {
		if logErr := p.Memory.LogUsage(ctx, kind, channelID, res.Model, res.Usage, time.Since(start)); logErr != nil {
			slog.Warn("usage log failed", "err", logErr)
		}
	}
	if p.Budget != nil {
		model := res.Model
		if model == "" {
			model = req.Model
		}
		p.Budget.Charge(kind, model, res.Usage)
	}
	return res, nil
}

func (p *Pipeline) logScene(channelID, scene string) {
	if scene == "" {
		scene = "none"
	}
	slog.Info("scene", "channel", channelID, "scene", scene)
}

func (p *Pipeline) withScene(ctx context.Context, base promptParts, scene string, turn Turn) promptParts {
	base.system = prompts.InjectScene(base.system, p.Opt.Prompts.Scene(scene))
	if p.Examples == nil {
		return base
	}
	block, err := p.Examples.SimilarExamples(ctx, turn.Content)
	if err != nil {
		slog.Warn("examples", "err", err, "channel", turn.ChannelID)
		return base
	}
	if strings.TrimSpace(block) == "" {
		return base
	}
	base.user = insertExamples(base.user, block)
	return base
}

func insertExamples(user, block string) string {
	const mark = prompt.FormatReminder
	section := "## 好まれた返事\n" + strings.TrimSpace(block) + "\n\n"
	if i := strings.Index(user, mark); i >= 0 {
		return user[:i] + section + user[i:]
	}
	return user + section
}

func (p *Pipeline) promptBase(lore, profiles, daily, relations string, now time.Time, turn Turn, cut window.Result) promptParts {
	loc := p.loc()
	rules := p.Opt.Prompts.Rules
	if names := strings.TrimSpace(turn.CustomEmoji); names != "" {
		rules = strings.TrimSpace(rules) + "\n- このサーバーの絵文字: " + names
	}
	msg := prompt.Assemble(prompt.Inputs{
		Soul:       p.Opt.Prompts.Soul,
		Identity:   p.Opt.Prompts.Identity,
		Rules:      rules,
		Lore:       lore,
		Profiles:   profiles,
		Daily:      daily,
		SkillIndex: prompts.SkillIndex(p.Opt.Prompts.Skills),
		Now:        now.In(loc).Format("2006-01-02 15:04 MST") + "\nchannel: " + turn.ChannelID,
		Transcript: window.Transcript(cut, loc),
		Request:    requestLine(turn),
		Relations:  relations,
	})
	system := msg.System
	if wantsHTML(turn.Content) {
		if body := prompts.HTMLBody(p.Opt.Prompts.Skills); body != "" {
			system = strings.TrimRight(system, "\n") + "\n\n## HTML\n" + body +
				"\n\nこのHTMLは中身の大きさの画像になる。main#ln-root を一つだけ置き、その中に全部書く。min-height や 100vh、縦の中央寄せ、固定の高さ、左右の大きな余白は付けない。幅はおよそ720〜900px、外側の余白は24px。絵は中のSVGで描く。ファイルを頼まれたとき以外、操作できる要素は要らない。HTMLの外の台詞は一文だけ。一人称はあたし。タメ口で、句点は付けない。丁寧語にしない。\n"
		}
	}
	return promptParts{system: system, user: msg.User}
}

func (p *Pipeline) speakerScores(ctx context.Context, id string) relationship.Scores {
	if p.Memory == nil || id == "" {
		return relationship.Scores{}
	}
	loaded, err := p.Memory.LoadRelations(ctx, []string{id})
	if err != nil {
		slog.Warn("relationship read failed", "err", err)
		return relationship.Scores{}
	}
	return loaded[id]
}

func (p *Pipeline) relationText(ctx context.Context, turn Turn, cut window.Result) string {
	speaker := relationship.Person{Role: "発言者", ID: turn.AuthorID, Name: turn.AuthorName}
	var other relationship.Person
	if turn.MessageID != "" {
		for _, m := range cut.Ordered {
			if m.ID == turn.MessageID && m.ReplyTo != "" {
				for _, parent := range cut.Ordered {
					if parent.ID == m.ReplyTo && parent.AuthorID != "" && parent.AuthorID != turn.AuthorID {
						other = relationship.Person{Role: "宛先", ID: parent.AuthorID, Name: parent.AuthorName}
					}
				}
			}
		}
	}
	ids := []string{speaker.ID}
	if other.ID != "" {
		ids = append(ids, other.ID)
	}
	if p.Memory != nil {
		loaded, err := p.Memory.LoadRelations(ctx, ids)
		if err != nil {
			slog.Warn("relationship read failed", "err", err)
		} else {
			if s, ok := loaded[speaker.ID]; ok {
				speaker.Scores = s
			}
			if other.ID != "" {
				if s, ok := loaded[other.ID]; ok {
					other.Scores = s
				}
			}
		}
	}
	text := relationship.Format(speaker)
	if other.ID != "" {
		text = relationship.Format(speaker, other)
	}
	if extra := p.otherImpressions(ctx, turn, cut, speaker.ID, other.ID); extra != "" {
		return text + "\n" + extra
	}
	return text
}

func (p *Pipeline) otherImpressions(ctx context.Context, turn Turn, cut window.Result, speakerID, addresseeID string) string {
	if p.Memory == nil {
		return ""
	}
	known, err := p.Memory.ListKnownRelations(ctx)
	if err != nil {
		slog.Warn("relationship list failed", "err", err)
		known = nil
	}
	recent := recentKnown(turn, cut, speakerID, addresseeID)
	known = p.mergeRecentRelations(ctx, recent, known)
	skip := speakerID
	picked := relationship.PickOthers(skip, recent, known, relationship.OtherCap)
	if addresseeID != "" {
		filtered := picked[:0]
		for _, ppl := range picked {
			if ppl.ID != addresseeID {
				filtered = append(filtered, ppl)
			}
		}
		picked = filtered
	}
	return relationship.FormatOthers(picked)
}

func (p *Pipeline) mergeRecentRelations(ctx context.Context, recent []relationship.Known, known []relationship.Known) []relationship.Known {
	if p.Memory == nil || len(recent) == 0 {
		return known
	}
	have := map[string]bool{}
	for _, row := range known {
		have[row.ID] = true
	}
	var missing []string
	names := map[string]string{}
	for _, row := range recent {
		if row.ID == "" || have[row.ID] {
			continue
		}
		missing = append(missing, row.ID)
		names[row.ID] = row.Name
	}
	if len(missing) == 0 {
		return known
	}
	loaded, err := p.Memory.LoadRelations(ctx, missing)
	if err != nil {
		slog.Warn("relationship read failed", "err", err)
		return known
	}
	for _, id := range missing {
		scores, ok := loaded[id]
		if !ok {
			continue
		}
		name := names[id]
		if name == "" {
			name = id
		}
		known = append(known, relationship.Known{ID: id, Name: name, Scores: scores})
	}
	return known
}

func recentKnown(turn Turn, cut window.Result, speakerID, addresseeID string) []relationship.Known {
	seen := map[string]bool{}
	if speakerID != "" {
		seen[speakerID] = true
	}
	if addresseeID != "" {
		seen[addresseeID] = true
	}
	if turn.BotID != "" {
		seen[turn.BotID] = true
	}
	var out []relationship.Known
	for i := len(cut.Ordered) - 1; i >= 0; i-- {
		m := cut.Ordered[i]
		if m.AuthorID == "" || seen[m.AuthorID] {
			continue
		}
		seen[m.AuthorID] = true
		name := strings.TrimSpace(m.AuthorName)
		out = append(out, relationship.Known{ID: m.AuthorID, Name: name})
	}
	return out
}

func (p *Pipeline) noteRelation(ctx context.Context, turn Turn, reply schema.Reply) {
	if p.Memory == nil || reply.Relationship == nil {
		return
	}
	proposal := relationship.Delta{
		Affinity: reply.Relationship.Affinity, Trust: reply.Relationship.Trust,
		Exasperation: reply.Relationship.Exasperation, Aversion: reply.Relationship.Aversion,
		Reason: reply.Relationship.Reason,
	}
	if proposal.Zero() {
		return
	}
	if strings.TrimSpace(proposal.Reason) == "" {
		proposal.Reason = "会話からの提案"
	}
	loc := p.loc()
	now := p.now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	cur := relationship.Scores{}
	loaded, err := p.Memory.LoadRelations(ctx, []string{turn.AuthorID})
	if err != nil {
		slog.Warn("relationship read failed", "err", err)
		return
	}
	if s, ok := loaded[turn.AuthorID]; ok {
		cur = s
	}
	spent, err := p.Memory.RelationSpent(ctx, turn.AuthorID, start)
	if err != nil {
		slog.Warn("relationship budget failed", "err", err)
		return
	}
	beforeTier := relationship.Derive(cur)
	next, applied, _ := relationship.Apply(cur, proposal, spent)
	next.Impression, next.Nickname, next.Address = cur.Impression, cur.Nickname, cur.Address
	if applied.Zero() {
		slog.Info("relationship clamped", "member", turn.AuthorID, "tier", string(beforeTier))
		return
	}
	applied.Reason = proposal.Reason
	afterTier := relationship.Derive(next)
	slog.Info("relationship update",
		"member", turn.AuthorID,
		"affinity", applied.Affinity,
		"trust", applied.Trust,
		"exasperation", applied.Exasperation,
		"aversion", applied.Aversion,
		"tier", string(beforeTier),
		"tier_next", string(afterTier),
	)
	if err := p.Memory.SaveRelation(ctx, turn.AuthorID, turn.AuthorName, cur, next, applied, "model"); err != nil {
		slog.Warn("relationship save failed", "err", err)
	}
}

func (p *Pipeline) rememberHome(ctx context.Context, turn Turn) (string, bool) {
	place, ok := tools.ParseHome(turn.Content)
	if !ok {
		return "", false
	}
	reg, ok := p.Tools.(*tools.Registry)
	if !ok {
		return "", false
	}
	line, err := reg.Remember(ctx, turn.AuthorID, place)
	if err != nil {
		slog.Info("skip", "channel", turn.ChannelID, "user", turn.AuthorID, "reason", "home")
		return "", false
	}
	return line, true
}

func lastBotText(cut window.Result, botID, triggerID string) string {
	if botID == "" {
		return ""
	}
	for i := len(cut.Ordered) - 1; i >= 0; i-- {
		m := cut.Ordered[i]
		if m.ID == triggerID {
			continue
		}
		if m.AuthorID == botID {
			return m.Text
		}
	}
	return ""
}

func (p *Pipeline) localFast(ctx context.Context, turn Turn, cut window.Result) (string, bool, bool) {
	reg, ok := p.Tools.(*tools.Registry)
	if !ok {
		return "", false, false
	}
	if reg.PendingSchedule(turn.ChannelID, turn.AuthorID) {
		switch {
		case tools.Agreed(turn.Content):
			line, ok := p.tryFast(ctx, turn, cut, schema.Router{Kind: "fast", Tool: "schedule", Args: json.RawMessage(`{"action":"confirm"}`)})
			return line, false, ok
		case tools.Declined(turn.Content):
			line, ok := p.tryFast(ctx, turn, cut, schema.Router{Kind: "fast", Tool: "schedule", Args: json.RawMessage(`{"action":"discard"}`)})
			return line, false, ok
		}
	}
	tool, args, ok := tools.RouteContext(turn.Content, lastBotText(cut, turn.BotID, turn.MessageID), p.now(), p.loc())
	if !ok {
		return "", false, false
	}
	line, ok := p.tryFast(ctx, turn, cut, schema.Router{Kind: "fast", Tool: tool, Args: args})
	if !ok {
		slog.Info("fast path declined", "tool", tool, "channel", turn.ChannelID)
		return "", false, false
	}
	return line, tool == "guild_search", true
}

func (p *Pipeline) tryFast(ctx context.Context, turn Turn, cut window.Result, decision schema.Router) (string, bool) {
	reg, ok := p.Tools.(*tools.Registry)
	if !ok {
		return "", false
	}
	ctx = tools.WithCaller(ctx, p.caller(turn, cut))
	ctx = tools.WithSummarizer(ctx, func(ctx context.Context, recent string) (string, bool) {
		return p.summarize(ctx, turn.ChannelID, recent)
	})
	return reg.Try(ctx, decision.Tool, decision.Args)
}

func (p *Pipeline) summarize(ctx context.Context, channelID, recent string) (string, bool) {
	zero := 0.0
	res, err := p.completeRouter(ctx, channelID, "summary", llm.Request{
		Kind:    "summary",
		Session: channelID,
		Messages: []llm.Message{
			{Role: "system", Content: "直近の会話を3行の日本語にまとめる。無い事実は足さない。道具の印やJSONは書かない。"},
			{Role: "user", Content: recent},
		},
		MaxTokens:   200,
		Temperature: &zero,
	}, nil)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(res.Content), true
}

func (p *Pipeline) caller(turn Turn, cut window.Result) tools.Caller {
	return tools.Caller{
		AuthorID:   turn.AuthorID,
		AuthorName: turn.AuthorName,
		ChannelID:  turn.ChannelID,
		GuildID:    turn.GuildID,
		Recent:     tailLog(cut, p.loc(), 12),
		Mentions:   turn.Mentions,
	}
}

func (p *Pipeline) postLine(ctx context.Context, turn Turn, body string, quiet bool) error {
	body, leak := text.Guard(present(body))
	if leak || strings.TrimSpace(body) == "" {
		return p.Sink.Send(ctx, turn.ChannelID, p.anchor(turn), llm.FormatCallError("応答の形式"))
	}
	sendCtx := ctx
	if quiet {
		sendCtx = quietMentions(ctx)
	}
	if err := p.emit(sendCtx, turn.ChannelID, p.anchor(turn), body, turn.Content); err != nil {
		return err
	}
	if p.OnSpoke != nil {
		p.OnSpoke(turn.ChannelID, turn.AuthorID)
	}
	return nil
}

type quietBox struct{ on bool }

type quietKey struct{}

func withQuietBox(ctx context.Context) context.Context {
	return context.WithValue(ctx, quietKey{}, &quietBox{})
}

func quietMentions(ctx context.Context) context.Context {
	if box, ok := ctx.Value(quietKey{}).(*quietBox); ok {
		box.on = true
		return ctx
	}
	return context.WithValue(ctx, quietKey{}, &quietBox{on: true})
}

func mentionsQuiet(ctx context.Context) bool {
	box, ok := ctx.Value(quietKey{}).(*quietBox)
	return ok && box.on
}

type quietSender interface {
	SendQuiet(ctx context.Context, channelID, replyTo, text string) error
}

type quietFileSender interface {
	SendFileQuiet(ctx context.Context, channelID, replyTo, text string, files []text.File) error
}

// PageShot は自己完結の HTML を PNG のバイト列にする。
type PageShot interface {
	Screenshot(ctx context.Context, html string) ([]byte, error)
}

var errNoShot = errors.New("screenshot is not configured")

func (p *Pipeline) emit(ctx context.Context, channelID, replyTo, body, request string) error {
	speech, files := text.TakeFiles(request, body)
	speech, files = p.presentPages(ctx, request, speech, files)
	if len(files) > 0 {
		if mentionsQuiet(ctx) {
			if q, ok := p.Sink.(quietFileSender); ok {
				return q.SendFileQuiet(ctx, channelID, replyTo, speech, files)
			}
		}
		return p.Sink.SendFile(ctx, channelID, replyTo, speech, files)
	}
	if mentionsQuiet(ctx) {
		if q, ok := p.Sink.(quietSender); ok {
			return q.SendQuiet(ctx, channelID, replyTo, speech)
		}
	}
	return p.Sink.Send(ctx, channelID, replyTo, speech)
}

func (p *Pipeline) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Pipeline) loc() *time.Location {
	if p.Opt.Loc != nil {
		return p.Opt.Loc
	}
	return time.FixedZone("JST", 9*3600)
}

func (p *Pipeline) snapshot(ctx context.Context) llm.Snapshot {
	if p.Usage == nil {
		return llm.Snapshot{}
	}
	return p.Usage(ctx)
}

func (p *Pipeline) longTimeout() time.Duration {
	if p != nil && p.Opt.LongTimeout > 0 {
		return p.Opt.LongTimeout
	}
	return longTimeout
}

func (p *Pipeline) thinkTokens() int {
	if p != nil && p.Opt.ThinkTokens > 0 {
		return p.Opt.ThinkTokens
	}
	return defaultThinkTok
}

// keepTyping は入力中を約8秒ごとに出し直し、長い思考でも表示が切れないようにする。
func (p *Pipeline) keepTyping(ctx context.Context, channelID string) func() {
	if p == nil || p.Sink == nil {
		return func() {}
	}
	_ = p.Sink.Typing(ctx, channelID)
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		pulse := typingPulse
		if pulse <= 0 {
			pulse = 8 * time.Second
		}
		tick := time.NewTicker(pulse)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if ctx.Err() != nil {
				return
			}
			_ = p.Sink.Typing(ctx, channelID)
		}
	}()
	return cancel
}

// replyBudget は出力の暴走止め。短さはプロンプトで保つ。
func (p *Pipeline) replyBudget(string) int {
	return p.maxTokens()
}

func (p *Pipeline) biggerBudget(prev int) int {
	next := prev * 2
	if next > 32768 {
		next = 32768
	}
	if next <= prev {
		return prev
	}
	return next
}

func (p *Pipeline) completeReply(ctx context.Context, turn Turn, msgs []llm.Message, effortDelta int) (llm.Response, error) {
	budget := p.replyBudget(turn.Content)
	res, err := p.completeWithMood(ctx, turn.ChannelID, "reply", effortDelta, llm.Request{
		Kind:      "reply",
		Session:   turn.ChannelID,
		Messages:  msgs,
		MaxTokens: budget,
		Long:      wantsRoom(turn.Content),
	})
	if err != nil {
		return res, err
	}
	next := p.biggerBudget(budget)
	if next <= budget || !cutOff(res) {
		return res, nil
	}
	slog.Info("reply length retry", "channel", turn.ChannelID, "from", budget, "to", next, "finish_reason", res.FinishReason, "reasoning_tokens", res.Usage.ReasoningTokens)
	res2, err2 := p.completeWithMood(ctx, turn.ChannelID, "reply", effortDelta, llm.Request{
		Kind:      "reply",
		Session:   turn.ChannelID,
		Messages:  msgs,
		MaxTokens: next,
	})
	if err2 != nil {
		return res, nil
	}
	return res2, nil
}

func cutOff(res llm.Response) bool {
	switch res.FinishReason {
	case "length", "max_tokens":
		return true
	default:
		return false
	}
}

func wantsRoom(s string) bool {
	if wantsHTML(s) {
		return true
	}
	s = strings.ToLower(s)
	for _, k := range []string{
		"html", "svg", "css", "javascript", "コード", "ソース",
		"ファイル", "添付", "ダウンロード", "download",
		"画像", "絵", "png", "イラスト", "描いて",
	} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// wantsHTML は HTML、静的なウェブページ、画像の依頼。絵も HTML の中の SVG で描く。
func wantsHTML(s string) bool {
	if text.AsksImage(s) {
		return true
	}
	s = strings.ToLower(s)
	for _, k := range []string{
		"html",
		"webページ", "ウェブページ", "web page", "webpage",
		"静的ページ", "静的なページ", "静的なweb",
		"ホームページ",
	} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

func present(s string) string {
	return text.StripMetaLeak(text.Polish(text.CloseFence(text.StripThink(s))))
}

func (p *Pipeline) maxTokens() int {
	if p.Opt.MaxTokens <= 0 {
		return defaultMaxTok
	}
	return p.Opt.MaxTokens
}

func (p *Pipeline) presentPages(ctx context.Context, request, speech string, files []text.File) (string, []text.File) {
	var out []text.File
	failed := false
	n := 0
	for _, f := range files {
		if !f.Page {
			out = append(out, f)
			continue
		}
		png, err := p.screenshot(ctx, string(f.Body))
		if err != nil || len(png) == 0 {
			slog.Warn("page screenshot failed", "err", err)
			failed = true
			out = append(out, text.File{Name: f.Name, Body: f.Body})
			continue
		}
		out = append(out, text.File{Name: pngName(n), Body: png})
		n++
		if text.WantsSource(request) {
			out = append(out, text.File{Name: f.Name, Body: f.Body})
		}
	}
	if failed {
		speech = text.NoteImageFailed(speech, text.WantsSource(request))
	}
	return speech, out
}

func (p *Pipeline) screenshot(ctx context.Context, html string) ([]byte, error) {
	if p.Shot == nil {
		return nil, errNoShot
	}
	return p.Shot.Screenshot(ctx, html)
}

func pngName(n int) string {
	if n == 0 {
		return "image.png"
	}
	return "image-" + strconv.Itoa(n+1) + ".png"
}

type promptParts struct {
	system string
	user   string
}

func resolveTarget(cut window.Result, reply schema.Reply, triggerID string) (string, string) {
	if reply.ReplyToMessageID != "" {
		return reply.ReplyToMessageID, reply.AddresseeID
	}
	if reply.ReplyToIndex != nil && *reply.ReplyToIndex >= 0 && *reply.ReplyToIndex < len(cut.Ordered) {
		m := cut.Ordered[*reply.ReplyToIndex]
		id := reply.AddresseeID
		if id == "" {
			id = m.AuthorID
		}
		return m.ID, id
	}
	return triggerID, reply.AddresseeID
}

func acceptReply(content, triggerID string) (schema.Reply, error) {
	raw := content
	content = text.StripThink(content)
	reply, err := schema.ParseSpoken(content)
	if err != nil {
		if text.LooksLikeMetaLeak(raw) || text.LooksLikeMetaLeak(content) {
			return schema.Reply{Mode: "silent"}, nil
		}
		return schema.Reply{}, err
	}
	reply.Text = text.StripMetaLeak(reply.Text)
	if reply.Mode == "reply" && strings.TrimSpace(reply.Text) == "" {
		return schema.Reply{Mode: "silent"}, nil
	}
	if reply.Mode == "reply" && reply.ReplyToMessageID == "" && reply.ReplyToIndex == nil {
		reply.ReplyToMessageID = triggerID
	}
	return reply, nil
}

func plainFallback(content, triggerID string) (schema.Reply, error) {
	raw := content
	content = text.StripMetaLeak(text.StripThink(content))
	if strings.TrimSpace(content) == "" {
		if text.LooksLikeMetaLeak(raw) {
			return schema.Reply{Mode: "silent"}, nil
		}
		return schema.Reply{}, llm.ErrEmpty
	}
	if uncleanReply(content) || strings.Contains(content, "goroutine ") || strings.Contains(content, "panic:") {
		return schema.Reply{}, llm.ErrFormat
	}
	content = text.CloseFence(strings.TrimSpace(content))
	if content == "" {
		return schema.Reply{}, llm.ErrEmpty
	}
	return schema.Reply{Mode: "reply", Text: content, ReplyToMessageID: triggerID}, nil
}

func uncleanReply(s string) bool {
	if strings.Contains(s, "<think>") || strings.Contains(s, "</think>") || strings.Contains(s, "\n---") || strings.Contains(s, "{") {
		return true
	}
	return strings.Count(s, "\n\n") >= 4
}

func (p *Pipeline) replyGap() int {
	if p != nil && p.Opt.ReplyGap > 0 {
		return p.Opt.ReplyGap
	}
	return 2
}

func (p *Pipeline) anchor(turn Turn) string {
	return messageAnchor(turn.History, turn.MessageID, "", p.replyGap())
}

// messageAnchor は普段の流れなら空。トリガーの後に gap 件以上あるか、
// 答え先がトリガーと違うメッセージなら、その ID を返す。
func messageAnchor(hist []window.Message, triggerID, targetID string, gap int) string {
	if gap <= 0 {
		gap = 2
	}
	if targetID != "" && targetID != triggerID {
		return targetID
	}
	if triggerID != "" && messagesAfter(hist, triggerID) >= gap {
		return triggerID
	}
	return ""
}

func messagesAfter(hist []window.Message, triggerID string) int {
	if triggerID == "" || len(hist) == 0 {
		return 0
	}
	ordered := append([]window.Message(nil), hist...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].At.Equal(ordered[j].At) {
			return ordered[i].ID < ordered[j].ID
		}
		return ordered[i].At.Before(ordered[j].At)
	})
	idx := -1
	for i := range ordered {
		if ordered[i].ID == triggerID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 0
	}
	return len(ordered) - idx - 1
}

func tailLog(cut window.Result, loc *time.Location, n int) string {
	lines := strings.Split(window.Transcript(cut, loc), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func requestLine(turn Turn) string {
	text := turn.Content
	if turn.BotID != "" {
		text = strings.ReplaceAll(text, "<@"+turn.BotID+">", "")
		text = strings.ReplaceAll(text, "<@!"+turn.BotID+">", "")
	}
	text = strings.TrimSpace(text)
	return turn.AuthorName + ": " + text
}

func (p *Pipeline) noteMood(authorID, mood string, now time.Time) {
	if authorID == "" || mood == "" {
		return
	}
	delta := 0
	switch mood {
	case "praise":
		delta = 1
	case "insult":
		delta = -1
	default:
		return
	}
	p.moodMu.Lock()
	defer p.moodMu.Unlock()
	if p.moods == nil {
		p.moods = map[string]moodState{}
	}
	for id, st := range p.moods {
		if !now.Before(st.expires) {
			delete(p.moods, id)
		}
	}
	if _, exists := p.moods[authorID]; !exists && len(p.moods) >= moodCap {
		return
	}
	p.moods[authorID] = moodState{delta: delta, expires: now.Add(moodTTL)}
}

func (p *Pipeline) moodDelta(authorID string, now time.Time) int {
	if authorID == "" {
		return 0
	}
	p.moodMu.Lock()
	defer p.moodMu.Unlock()
	st, ok := p.moods[authorID]
	if !ok {
		return 0
	}
	if !now.Before(st.expires) {
		delete(p.moods, authorID)
		return 0
	}
	return st.delta
}
