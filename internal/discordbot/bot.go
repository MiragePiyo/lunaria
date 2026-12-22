// Package discordbot connects the pipeline to a Discord gateway session.
package discordbot

import (
	"bytes"
	"context"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/decide"
	"github.com/MiragePiyo/lunaria/internal/decision"
	"github.com/MiragePiyo/lunaria/internal/discordmsg"
	"github.com/MiragePiyo/lunaria/internal/llm"
	"github.com/MiragePiyo/lunaria/internal/memory"
	"github.com/MiragePiyo/lunaria/internal/pipeline"
	"github.com/MiragePiyo/lunaria/internal/presence"
	"github.com/MiragePiyo/lunaria/internal/text"
	"github.com/MiragePiyo/lunaria/internal/window"
)

// Bot replies only when mentioned or replied to, in allowlisted channels.
type Bot struct {
	Session *discordgo.Session
	Pipe    *pipeline.Pipeline
	Store   *memory.Store
	Allowed map[string]struct{}
	History int
	Chain   int
	AdminID string
	GuildID string
	Loc     *time.Location
	// Status はカスタムステータス。空なら出さない。
	Status string
	// TurnLimit は受付から返事までの上限。0 なら 5 分。
	TurnLimit time.Duration
	Models    *llm.Catalog
	Gate      *presence.Gate
	Decide    decide.Decider
	Decisions *decision.Service
	Weather   weatherBook

	morningStore *memory.Store
	morningEnv   string
	morningWait  time.Duration
	morningMu    sync.Mutex
	morningGen   int

	sem      chan struct{}
	dedupe   *seen
	sent     *sentIDs
	speakMu  sync.Mutex
	speakers map[string][]NameID
}

// New prepares handlers. Call Session.Open separately.
func New(session *discordgo.Session, pipe *pipeline.Pipeline, store *memory.Store, allowed map[string]struct{}, history, chain int) *Bot {
	if history <= 0 {
		history = 100
	}
	if chain <= 0 {
		chain = 10
	}
	b := &Bot{
		Session: session,
		Pipe:    pipe,
		Store:   store,
		Allowed: allowed,
		History: history,
		Chain:   chain,
		sem:     make(chan struct{}, 2),
		dedupe:  newSeen(512),
		sent:    newSentIDs(128),
	}
	session.AddHandler(b.onMessage)
	session.AddHandler(b.onReactionAdd)
	session.AddHandler(b.onReactionRemove)
	session.AddHandler(b.onInteraction)
	session.AddHandler(func(s *discordgo.Session, r *discordgo.Ready) {
		if err := b.registerCommands(s, r.User.ID); err != nil {
			slog.Warn("slash commands", "err", err)
		}
		b.pushStatus(s)
	})
	session.AddHandler(func(s *discordgo.Session, _ *discordgo.Resumed) {
		b.pushStatus(s)
	})
	return b
}

func (b *Bot) onMessage(s *discordgo.Session, m *discordgo.MessageCreate) {
	if m == nil || m.Author == nil || m.Author.Bot {
		return
	}
	if s.State != nil && s.State.User != nil && m.Author.ID == s.State.User.ID {
		return
	}
	if !b.dedupe.Add(m.ID) {
		return
	}
	select {
	case b.sem <- struct{}{}:
	default:
		b.dedupe.Forget(m.ID)
		slog.Warn("busy, dropping message", "channel", m.ChannelID, "message", m.ID)
		return
	}
	go func() {
		defer func() { <-b.sem }()
		limit := b.TurnLimit
		if limit <= 0 {
			limit = 5 * time.Minute
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		if err := b.handle(ctx, s, m.Message); err != nil {
			slog.Error("handle failed", "err", err, "channel", m.ChannelID, "message", m.ID)
		}
	}()
}

func (b *Bot) handle(ctx context.Context, s *discordgo.Session, m *discordgo.Message) error {
	_, isThread, parent := b.channel(s, m.ChannelID)
	if !b.allowed(m.ChannelID, parent) {
		return nil
	}
	mentioned, replyToBot, replyAuthor, others := b.signals(s, m)
	unsolicited := false
	var hint *decision.Hint
	defer func() { hint.Report() }()
	if b.Gate == nil {
		if !mentioned && !replyToBot {
			slog.Info("skip", "channel", m.ChannelID, "user", m.Author.ID, "reason", "no name")
			return nil
		}
		hint = b.beginDecision(ctx, s, m, "direct")
	} else {
		verdict := b.Gate.Classify(presence.Incoming{
			ChannelID:       m.ChannelID,
			ParentID:        parent,
			AuthorID:        m.Author.ID,
			AuthorBot:       m.Author.Bot,
			Content:         m.Content,
			MentionedBot:    mentioned,
			ReplyToBot:      replyToBot,
			ReplyToAuthorID: replyAuthor,
			MentionedOthers: others,
			At:              m.Timestamp,
		})
		switch verdict.Kind {
		case presence.KindIgnore:
			slog.Info("skip", "channel", m.ChannelID, "user", m.Author.ID, "reason", verdict.Reason)
			return nil
		case presence.KindMention, presence.KindContinuation:
			hint = b.beginDecision(ctx, s, m, verdict.Kind)
			if !b.askDecide(ctx, s, m, verdict.Kind, hint) {
				return nil
			}
			unsolicited = true
		default:
			slog.Info("accept", "channel", m.ChannelID, "user", m.Author.ID, "reason", verdict.Reason)
			hint = b.beginDecision(ctx, s, m, "direct")
		}
	}
	return b.reply(ctx, s, m, isThread, parent, unsolicited, hint)
}

func (b *Bot) askDecide(ctx context.Context, s *discordgo.Session, m *discordgo.Message, kind string, hint *decision.Hint) bool {
	if hint != nil {
		if respond, ok := hint.Interject(); ok {
			hint.SetInterjectSource("decision")
			return b.finishInterject(m, kind, respond, "decision", b.decisionModel(), nil)
		}
		hint.SetInterjectSource("llm")
	}
	if b.Decide == nil {
		slog.Info("skip", "channel", m.ChannelID, "user", m.Author.ID, "reason", "no judge", "kind", kind)
		return false
	}
	spoken, err := b.Decide.Decide(ctx, decide.Input{
		Kind:       kind,
		ChannelID:  m.ChannelID,
		AuthorID:   m.Author.ID,
		AuthorName: displayName(m),
		Content:    readable(s, m, m.Content),
		Recent:     b.recent(s, m.ChannelID, m.ID, 8),
	})
	if hint != nil && err == nil {
		hint.NoteInterject(spoken.Respond)
	}
	return b.finishInterject(m, kind, spoken.Respond, spoken.Reason, spoken.Model, err)
}

func (b *Bot) finishInterject(m *discordgo.Message, kind string, respond bool, reason, model string, err error) bool {
	if err != nil {
		slog.Warn("interject", "err", err, "channel", m.ChannelID, "user", m.Author.ID, "kind", kind)
		if kind == presence.KindContinuation && b.Gate != nil {
			b.Gate.NoteReject(m.ChannelID, m.Author.ID)
		}
		return false
	}
	slog.Info("interject", "channel", m.ChannelID, "user", m.Author.ID, "kind", kind, "respond", respond, "reason", reason, "model", model)
	if !respond {
		if kind == presence.KindContinuation && b.Gate != nil {
			b.Gate.NoteReject(m.ChannelID, m.Author.ID)
		}
		return false
	}
	if kind == presence.KindContinuation && b.Gate != nil {
		b.Gate.NoteAccept(m.ChannelID, m.Author.ID)
	}
	if kind == presence.KindMention && b.Gate != nil {
		b.Gate.NoteMention(m.ChannelID, m.Author.ID)
	}
	return true
}

func (b *Bot) decisionModel() string {
	if b.Decisions != nil && b.Decisions.Client != nil && strings.TrimSpace(b.Decisions.Client.Model) != "" {
		return b.Decisions.Client.Model
	}
	return "gemini-decision-2"
}

func (b *Bot) beginDecision(ctx context.Context, s *discordgo.Session, m *discordgo.Message, kind string) *decision.Hint {
	if b == nil || b.Decisions == nil || m == nil {
		return nil
	}
	if b.Decisions.Mode == "" || b.Decisions.Mode == "off" {
		return nil
	}
	recent := ""
	if s != nil {
		recent = b.recent(s, m.ChannelID, m.ID, 12)
	}
	return b.Decisions.Start(ctx, decision.Input{
		Kind:    kind,
		Author:  displayName(m),
		Content: readable(s, m, m.Content),
		Recent:  recent,
		PrevBot: prevBotLine(recent, "ルナリア", b.botLabel(s)),
	})
}

func (b *Bot) botLabel(s *discordgo.Session) string {
	if s == nil || s.State == nil || s.State.User == nil {
		return ""
	}
	return botName(s.State.User, nil)
}

func prevBotLine(recent string, names ...string) string {
	if recent == "" {
		return ""
	}
	var last string
	for _, line := range strings.Split(recent, "\n") {
		name, text, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		for _, botName := range names {
			botName = strings.TrimSpace(botName)
			if botName == "" {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(name), botName) {
				last = strings.TrimSpace(text)
			}
		}
	}
	return last
}

func (b *Bot) reply(ctx context.Context, s *discordgo.Session, m *discordgo.Message, isThread bool, parent string, unsolicited bool, hint *decision.Hint) error {
	stopTyping := b.keepTyping(ctx, m.ChannelID)
	defer stopTyping()
	if b.Store != nil && m.Author != nil {
		go func(id, name string) {
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := b.Store.UpsertMember(cctx, id, name); err != nil {
				slog.Debug("member upsert failed", "err", err)
			}
		}(m.Author.ID, displayName(m)) // Discord username, stored in companion_members.display_name
	}
	hist, err := b.history(s, m, isThread, parent)
	if err != nil {
		slog.Warn("history fetch failed", "err", err, "channel", m.ChannelID)
		if unsolicited {
			return nil
		}
		// 履歴が取れなくても、直接のメンションはトリガーの発言だけで返す。
		slog.Warn("history fallback", "channel", m.ChannelID, "fallback", "trigger only")
		hist = []window.Message{b.toWindow(s, m)}
	}
	botID := ""
	if s.State != nil && s.State.User != nil {
		botID = s.State.User.ID
	}
	return b.Pipe.Respond(ctx, pipeline.Turn{
		ChannelID:   m.ChannelID,
		AuthorID:    m.Author.ID,
		AuthorName:  displayName(m),
		MessageID:   m.ID,
		Content:     readable(s, m, m.Content),
		CustomEmoji: b.emojiList(s, m.GuildID),
		BotID:       botID,
		GuildID:     m.GuildID,
		History:     hist,
		Unsolicited: unsolicited,
		MentionIDs:  mentionIDs(m, botID),
		Mentions:    mentionNames(m, botID),
		Hint:        hint,
	})
}

func mentionNames(m *discordgo.Message, botID string) map[string]string {
	if m == nil {
		return nil
	}
	out := map[string]string{}
	for _, u := range m.Mentions {
		if u == nil || u.ID == "" || u.ID == botID || u.Bot {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(u.Username))
		if name == "" {
			continue
		}
		out[name] = u.ID
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mentionIDs(m *discordgo.Message, botID string) []string {
	if m == nil {
		return nil
	}
	var ids []string
	seen := map[string]struct{}{}
	for _, u := range m.Mentions {
		if u == nil || u.ID == "" || u.ID == botID || u.Bot {
			continue
		}
		if _, ok := seen[u.ID]; ok {
			continue
		}
		seen[u.ID] = struct{}{}
		ids = append(ids, u.ID)
	}
	return ids
}

func (b *Bot) signals(s *discordgo.Session, m *discordgo.Message) (mentioned, replyToBot bool, replyAuthor string, others bool) {
	botID := ""
	if s.State != nil && s.State.User != nil {
		botID = s.State.User.ID
	}
	for _, u := range m.Mentions {
		if u == nil || u.ID == "" {
			continue
		}
		if botID != "" && u.ID == botID {
			mentioned = true
			continue
		}
		others = true
	}
	refID := ""
	if m.ReferencedMessage != nil {
		refID = m.ReferencedMessage.ID
		if m.ReferencedMessage.Author != nil {
			replyAuthor = m.ReferencedMessage.Author.ID
		}
	}
	if m.MessageReference != nil && m.MessageReference.MessageID != "" {
		refID = m.MessageReference.MessageID
	}
	if refID != "" && b.ownsMessage(refID) {
		replyToBot = true
	}
	if !replyToBot && replyAuthor == "" && m.MessageReference != nil && m.MessageReference.MessageID != "" {
		ch := m.MessageReference.ChannelID
		if ch == "" {
			ch = m.ChannelID
		}
		ref, err := discordmsg.ChannelMessage(s, ch, m.MessageReference.MessageID)
		if err != nil {
			slog.Info("reply lookup", "channel", m.ChannelID, "user", m.Author.ID, "message", m.MessageReference.MessageID, "err", err)
		} else if ref != nil && ref.Author != nil {
			replyAuthor = ref.Author.ID
		}
	}
	if botID != "" && replyAuthor == botID {
		replyToBot = true
	}
	return mentioned, replyToBot, replyAuthor, others
}

func (b *Bot) recent(s *discordgo.Session, channelID, before string, n int) string {
	if n <= 0 {
		n = 8
	}
	msgs, err := discordmsg.ChannelMessages(s, channelID, n, before, "", "")
	if err != nil {
		slog.Debug("recent", "err", err, "channel", channelID)
		return ""
	}
	var lines []string
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m == nil || m.Author == nil {
			continue
		}
		text := b.line(s, m)
		if text == "" {
			continue
		}
		if len([]rune(text)) > 160 {
			text = string([]rune(text)[:160])
		}
		name := displayName(m)
		if s.State != nil && s.State.User != nil && m.Author.ID == s.State.User.ID {
			name = "ルナリア"
		}
		lines = append(lines, name+": "+text)
	}
	return strings.Join(lines, "\n")
}

func (b *Bot) allowed(channelID, parentID string) bool {
	if len(b.Allowed) == 0 {
		return false
	}
	if _, ok := b.Allowed[channelID]; ok {
		return true
	}
	if parentID != "" {
		_, ok := b.Allowed[parentID]
		return ok
	}
	return false
}

func (b *Bot) channel(s *discordgo.Session, channelID string) (*discordgo.Channel, bool, string) {
	var ch *discordgo.Channel
	var err error
	if s.State != nil {
		ch, err = s.State.Channel(channelID)
	}
	if err != nil || ch == nil {
		ch, err = s.Channel(channelID)
		if err != nil {
			return nil, false, ""
		}
	}
	switch ch.Type {
	case discordgo.ChannelTypeGuildPublicThread, discordgo.ChannelTypeGuildPrivateThread, discordgo.ChannelTypeGuildNewsThread:
		return ch, true, ch.ParentID
	default:
		return ch, false, ch.ParentID
	}
}

func (b *Bot) history(s *discordgo.Session, trigger *discordgo.Message, isThread bool, parentID string) ([]window.Message, error) {
	limit := b.History
	var raw []*discordgo.Message
	before := ""
	for len(raw) < limit {
		n := limit - len(raw)
		if n > 100 {
			n = 100
		}
		batch, err := discordmsg.ChannelMessages(s, trigger.ChannelID, n, before, "", "")
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		raw = append(raw, batch...)
		before = batch[len(batch)-1].ID
		if len(batch) < n {
			break
		}
	}
	if isThread && parentID != "" {
		raw = b.withStarter(s, raw, parentID, trigger.ChannelID, limit)
	}
	raw = appendChain(s, raw, trigger, b.Chain)
	if !containsID(raw, trigger.ID) {
		raw = append(raw, trigger)
	}
	out := make([]window.Message, 0, len(raw))
	for _, m := range raw {
		if m == nil || m.Author == nil {
			continue
		}
		b.remember(m.ChannelID, m.Author.ID, displayName(m))
		out = append(out, b.toWindow(s, m))
	}
	return out, nil
}

func (b *Bot) withStarter(s *discordgo.Session, raw []*discordgo.Message, parentID, threadID string, limit int) []*discordgo.Message {
	if containsID(raw, threadID) {
		return raw
	}
	starter, err := discordmsg.ChannelMessage(s, parentID, threadID)
	if err != nil || starter == nil {
		return raw
	}
	if len(raw) >= limit && len(raw) > 0 {
		// raw is newest-first. Drop the oldest to keep the starter and the recent tail.
		raw = raw[:len(raw)-1]
	}
	return append(raw, starter)
}

func appendChain(s *discordgo.Session, raw []*discordgo.Message, trigger *discordgo.Message, hops int) []*discordgo.Message {
	if hops <= 0 || trigger.MessageReference == nil {
		return raw
	}
	id := trigger.MessageReference.MessageID
	channel := trigger.MessageReference.ChannelID
	if channel == "" {
		channel = trigger.ChannelID
	}
	for n := 0; n < hops && id != ""; n++ {
		var parent *discordgo.Message
		for _, m := range raw {
			if m != nil && m.ID == id {
				parent = m
				break
			}
		}
		if parent == nil {
			fetched, err := discordmsg.ChannelMessage(s, channel, id)
			if err != nil || fetched == nil {
				break
			}
			raw = append(raw, fetched)
			parent = fetched
		}
		if parent.MessageReference == nil {
			break
		}
		id = parent.MessageReference.MessageID
		if parent.MessageReference.ChannelID != "" {
			channel = parent.MessageReference.ChannelID
		}
	}
	return raw
}

func containsID(raw []*discordgo.Message, id string) bool {
	for _, m := range raw {
		if m != nil && m.ID == id {
			return true
		}
	}
	return false
}

func (b *Bot) toWindow(s *discordgo.Session, m *discordgo.Message) window.Message {
	replyTo := ""
	if m.MessageReference != nil {
		replyTo = m.MessageReference.MessageID
	}
	return window.Message{
		ID:         m.ID,
		AuthorID:   m.Author.ID,
		AuthorName: displayName(m),
		Text:       b.line(s, m),
		At:         m.Timestamp,
		ReplyTo:    replyTo,
	}
}

// displayName is the name Lunaria uses for a speaker.
// Humans are Discord usernames. Server nicknames and global names are used
// only when the username is empty. Bots keep the nickname, then the global name.
func displayName(m *discordgo.Message) string {
	if m == nil || m.Author == nil {
		return ""
	}
	if m.Author.Bot {
		return botName(m.Author, m.Member)
	}
	return accountName(m.Author, m.Member)
}

func accountName(u *discordgo.User, member *discordgo.Member) string {
	if u != nil {
		if name := strings.TrimSpace(u.Username); name != "" {
			return name
		}
	}
	if member != nil {
		if name := strings.TrimSpace(member.Nick); name != "" {
			return name
		}
	}
	if u == nil {
		return ""
	}
	if name := strings.TrimSpace(u.GlobalName); name != "" {
		return name
	}
	return u.ID
}

func botName(u *discordgo.User, member *discordgo.Member) string {
	if member != nil && strings.TrimSpace(member.Nick) != "" {
		return strings.TrimSpace(member.Nick)
	}
	if u != nil && strings.TrimSpace(u.GlobalName) != "" {
		return strings.TrimSpace(u.GlobalName)
	}
	if u == nil {
		return ""
	}
	return strings.TrimSpace(u.Username)
}

func messageText(m *discordgo.Message) string {
	return readable(nil, m, rawLine(m))
}

func (b *Bot) line(s *discordgo.Session, m *discordgo.Message) string {
	return readable(s, m, rawLine(m))
}

func rawLine(m *discordgo.Message) string {
	if m == nil {
		return ""
	}
	text := strings.TrimSpace(m.Content)
	if text == "" && len(m.Attachments) > 0 {
		names := make([]string, 0, len(m.Attachments))
		for _, a := range m.Attachments {
			if a != nil && a.Filename != "" {
				names = append(names, a.Filename)
			}
		}
		text = "(添付: " + strings.Join(names, ", ") + ")"
	}
	return text
}

// readable はセッションが無いとき、メッセージに付いたメンションだけを名前にする。
func readable(s *discordgo.Session, m *discordgo.Message, text string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	return Render(text, lookFrom(s, m))
}

// Send は 2000 字で分割する。replyTo があるとき最初の塊だけ返信で、返信先は鳴らさない。
func (b *Bot) Send(_ context.Context, channelID, replyTo, text string) error {
	return b.send(channelID, replyTo, text, false)
}

// SendQuiet は検索結果用。メンションは一切鳴らさない。
func (b *Bot) SendQuiet(_ context.Context, channelID, replyTo, text string) error {
	return b.send(channelID, replyTo, text, true)
}

// SendFile は本文と添付を一通で送る。中身はメモリ上のリーダーで、ディスクには書かない。
func (b *Bot) SendFile(_ context.Context, channelID, replyTo, text string, files []text.File) error {
	return b.sendFiles(channelID, replyTo, text, files, false)
}

// SendFileQuiet は検索結果の添付。メンションは鳴らさない。
func (b *Bot) SendFileQuiet(_ context.Context, channelID, replyTo, text string, files []text.File) error {
	return b.sendFiles(channelID, replyTo, text, files, true)
}

func (b *Bot) sendFiles(channelID, replyTo, text string, files []text.File, quiet bool) error {
	attached := discordFiles(files)
	if len(attached) == 0 {
		return b.send(channelID, replyTo, text, quiet)
	}
	if strings.TrimSpace(text) == "" {
		text = emptyFileLine(channelID)
	}
	parts := textpkgChunk(text)
	for i, part := range parts {
		part = b.dress(channelID, part)
		mentions := allowedMentions(part)
		if quiet {
			mentions = &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}}
		}
		msg := &discordgo.MessageSend{
			Content:         part,
			AllowedMentions: mentions,
		}
		if i == 0 {
			msg.Files = attached
			if replyTo != "" {
				msg.Reference = &discordgo.MessageReference{MessageID: replyTo, ChannelID: channelID}
			}
		}
		sent, err := b.Session.ChannelMessageSendComplex(channelID, msg)
		if err != nil {
			return err
		}
		if sent != nil {
			b.noteSent(sent.ID)
		}
	}
	return nil
}

func discordFiles(files []text.File) []*discordgo.File {
	out := make([]*discordgo.File, 0, len(files))
	for _, f := range files {
		name := strings.TrimSpace(f.Name)
		if name == "" || len(f.Body) == 0 {
			continue
		}
		out = append(out, &discordgo.File{Name: name, Reader: bytes.NewReader(f.Body)})
	}
	return out
}

func (b *Bot) send(channelID, replyTo, text string, quiet bool) error {
	parts := textpkgChunk(text)
	for i, part := range parts {
		part = b.dress(channelID, part)
		mentions := allowedMentions(part)
		if quiet {
			mentions = &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}}
		}
		msg := &discordgo.MessageSend{
			Content:         part,
			AllowedMentions: mentions,
		}
		if i == 0 && replyTo != "" {
			msg.Reference = &discordgo.MessageReference{MessageID: replyTo, ChannelID: channelID}
		}
		sent, err := b.Session.ChannelMessageSendComplex(channelID, msg)
		if err != nil {
			return err
		}
		if sent != nil {
			b.noteSent(sent.ID)
		}
	}
	return nil
}

// keepTyping は受付直後から約8秒ごとに入力中を出し、handling が終わったら止める。
func (b *Bot) keepTyping(ctx context.Context, channelID string) func() {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		tick := time.NewTicker(8 * time.Second)
		defer tick.Stop()
		for {
			if err := b.Typing(ctx, channelID); err != nil && ctx.Err() == nil {
				slog.Debug("typing", "err", err, "channel", channelID)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return cancel
}

var userMention = regexp.MustCompile(`<@!?\d+>`)

// allowedMentions は返信先・everyone・here・ロールを鳴らさない。
// 本文にユーザーメンションがあるときだけ、そのユーザーを鳴らす。
func allowedMentions(text string) *discordgo.MessageAllowedMentions {
	m := &discordgo.MessageAllowedMentions{RepliedUser: false}
	if userMention.MatchString(text) {
		m.Parse = []discordgo.AllowedMentionType{discordgo.AllowedMentionTypeUsers}
	}
	return m
}

// Typing starts the Discord typing indicator.
func (b *Bot) Typing(_ context.Context, channelID string) error {
	return b.Session.ChannelTyping(channelID)
}

// React adds an emoji. Failures are logged by the pipeline.
func (b *Bot) React(_ context.Context, channelID, messageID, emoji string) error {
	return b.Session.MessageReactionAdd(channelID, messageID, emoji)
}

func textpkgChunk(s string) []string { return text.Chunk(s, 2000) }

func emptyFileLine(seed string) string { return text.AskedLine(seed) }

// sentIDs は自分が送ったメッセージ。返信先がこれなら、取得に失敗しても自分宛とみなす。
type sentIDs struct {
	mu  sync.Mutex
	ids []string
	set map[string]struct{}
	cap int
}

func newSentIDs(n int) *sentIDs {
	if n <= 0 {
		n = 128
	}
	return &sentIDs{set: map[string]struct{}{}, cap: n}
}

func (b *Bot) noteSent(id string) {
	if id == "" {
		return
	}
	if b.sent == nil {
		b.sent = newSentIDs(128)
	}
	b.sent.add(id)
}

func (b *Bot) ownsMessage(id string) bool {
	if id == "" || b.sent == nil {
		return false
	}
	return b.sent.has(id)
}

func (s *sentIDs) add(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.set[id]; ok {
		return
	}
	s.set[id] = struct{}{}
	s.ids = append(s.ids, id)
	if len(s.ids) > s.cap {
		drop := s.ids[0]
		s.ids = s.ids[1:]
		delete(s.set, drop)
	}
}

func (s *sentIDs) has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.set[id]
	return ok
}

type seen struct {
	mu  sync.Mutex
	ids []string
	set map[string]struct{}
	cap int
}

func newSeen(n int) *seen {
	return &seen{set: map[string]struct{}{}, cap: n}
}

func (s *seen) Add(id string) bool {
	if id == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.set[id]; ok {
		return false
	}
	s.set[id] = struct{}{}
	s.ids = append(s.ids, id)
	if len(s.ids) > s.cap {
		drop := s.ids[0]
		s.ids = s.ids[1:]
		delete(s.set, drop)
	}
	return true
}

func (s *seen) Forget(id string) {
	if id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.set, id)
	for i, cur := range s.ids {
		if cur == id {
			s.ids = append(s.ids[:i], s.ids[i+1:]...)
			return
		}
	}
}
