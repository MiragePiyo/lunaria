package presence

import (
	"testing"
	"time"
)

func gateAt(now *time.Time, extra ...string) *Gate {
	return New(Config{
		Allowed:         map[string]struct{}{"c": {}},
		Names:           extra,
		Window:          3 * time.Minute,
		CapWindow:       10 * time.Minute,
		ChannelCap:      4,
		UserCap:         2,
		MentionCooldown: 15 * time.Minute,
		Now:             func() time.Time { return *now },
	})
}

func msg(content, author string, at time.Time) Incoming {
	return Incoming{ChannelID: "c", AuthorID: author, Content: content, At: at}
}

func TestPrefilterSkipsBotsAndOtherChannels(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	g := gateAt(&now)
	if got := g.Classify(Incoming{ChannelID: "c", AuthorID: "b", AuthorBot: true, Content: "ルナリア、自己紹介して", At: now}); got.Kind != KindIgnore {
		t.Fatalf("bot %s", got.Kind)
	}
	if got := g.Classify(Incoming{ChannelID: "elsewhere", AuthorID: "u", Content: "ルナリア、自己紹介して", At: now}); got.Kind != KindIgnore {
		t.Fatalf("channel %s", got.Kind)
	}
	thread := Incoming{ChannelID: "thread", ParentID: "c", AuthorID: "u", Content: "ルナリア、自己紹介して", At: now}
	if got := g.Classify(thread); got.Kind != KindDirect {
		t.Fatalf("parent allow %s", got.Kind)
	}
}

func TestDirectedInstructionAndMereMention(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	g := gateAt(&now, "るな")
	if got := g.Classify(msg("ルナリア、自己紹介して", "u", now)); got.Kind != KindDirect {
		t.Fatalf("directed %s", got.Kind)
	}
	if got := g.Classify(msg("るな、教えて", "u", now)); got.Kind != KindDirect {
		t.Fatalf("alias %s", got.Kind)
	}
	if got := g.Classify(msg("Lunaria?", "u", now)); got.Kind != KindDirect {
		t.Fatalf("call %s", got.Kind)
	}
	if got := g.Classify(msg("ルナリアってDeepSeekで動いてる", "u", now)); got.Kind != KindMention {
		t.Fatalf("mention %s", got.Kind)
	}
	ping := msg("ねえ", "u", now)
	ping.MentionedBot = true
	if got := g.Classify(ping); got.Kind != KindDirect {
		t.Fatalf("discord mention %s", got.Kind)
	}
	reply := msg("続き", "u", now)
	reply.ReplyToBot = true
	if got := g.Classify(reply); got.Kind != KindDirect {
		t.Fatalf("reply to bot %s", got.Kind)
	}
}

func TestMentionCooldownAndCaps(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	g := gateAt(&now)
	g.NoteMention("c", "u")
	if got := g.Classify(msg("ルナリアって速い", "u", now)); got.Kind != KindIgnore {
		t.Fatalf("cooldown %s", got.Kind)
	}
	now = now.Add(16 * time.Minute)
	if got := g.Classify(msg("ルナリアって速い", "u", now)); got.Kind != KindMention {
		t.Fatalf("after cooldown %s", got.Kind)
	}
	// User cap is 2. The call above consumed one. One more is allowed, then stop.
	if got := g.Classify(msg("ルナリアってまだ", "u", now.Add(time.Second))); got.Kind != KindMention {
		t.Fatalf("second %s", got.Kind)
	}
	if got := g.Classify(msg("ルナリアってまた", "u", now.Add(2*time.Second))); got.Kind != KindIgnore {
		t.Fatalf("user cap %s", got.Kind)
	}
	// Directed instructions do not spend a slot and are not capped.
	if got := g.Classify(msg("ルナリア、自己紹介して", "u", now.Add(3*time.Second))); got.Kind != KindDirect {
		t.Fatalf("directed under cap %s", got.Kind)
	}

	now = now.Add(11 * time.Minute)
	g2 := gateAt(&now)
	g2.channelCap = 2
	g2.userCap = 8
	if g2.Classify(msg("ルナリアって1", "a", now)).Kind != KindMention || g2.Classify(msg("ルナリアって2", "b", now)).Kind != KindMention {
		t.Fatal("channel setup")
	}
	if got := g2.Classify(msg("ルナリアって3", "c", now)); got.Kind != KindIgnore {
		t.Fatalf("channel cap %s", got.Kind)
	}
}

func TestContinuationWindowOpenAndClose(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	g := gateAt(&now)
	if got := g.Classify(msg("万里の長城って誰が作ったの？", "u", now)); got.Kind != KindIgnore {
		t.Fatalf("before window %s", got.Kind)
	}
	g.NoteReply("c", "u")
	if got := g.Classify(msg("万里の長城って誰が作ったの？", "u", now.Add(time.Minute))); got.Kind != KindContinuation {
		t.Fatalf("follow-up %s", got.Kind)
	}
	if got := g.Classify(msg("私も気になる", "other", now.Add(30*time.Second))); got.Kind != KindContinuation || got.Reason != "channel window" {
		t.Fatalf("other user inside channel window %s %s", got.Kind, got.Reason)
	}
	if got := g.Classify(msg("私も気になる", "other", now.Add(2*time.Minute))); got.Kind != KindIgnore {
		t.Fatalf("other user after channel window %s", got.Kind)
	}
	aside := msg("それはそう", "u", now.Add(2*time.Minute))
	aside.ReplyToAuthorID = "other"
	if got := g.Classify(aside); got.Kind != KindIgnore {
		t.Fatalf("talking to someone else %s", got.Kind)
	}
	named := msg("ルナリアって速い", "u", now.Add(2*time.Minute))
	named.MentionedOthers = true
	if got := g.Classify(named); got.Kind != KindIgnore {
		t.Fatalf("name while addressing someone else %s", got.Kind)
	}
	if got := g.Classify(msg("で、誰が作ったの？", "u", now.Add(2*time.Minute+time.Second))); got.Kind != KindIgnore {
		t.Fatalf("window should be closed %s", got.Kind)
	}

	g.NoteReply("c", "u")
	g.Close("c", "u")
	if got := g.Classify(msg("まだ続いてる？", "u", now.Add(30*time.Second))); got.Kind != KindIgnore {
		t.Fatalf("explicit close %s", got.Kind)
	}

	now = time.Date(2026, 11, 29, 13, 0, 0, 0, time.UTC)
	g.NoteReply("c", "u")
	if got := g.Classify(msg("続き", "u", now.Add(3*time.Minute-time.Millisecond))); got.Kind != KindContinuation || got.Reason != "window" {
		t.Fatalf("just inside her post %s %s", got.Kind, got.Reason)
	}
	if got := g.Classify(msg("続き", "u", now.Add(3*time.Minute))); got.Kind != KindIgnore || got.Reason != "outside window" {
		t.Fatalf("expired %s %s", got.Kind, got.Reason)
	}
}

func TestChannelContinuationAndRejectBurst(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	g := New(Config{
		Allowed:         map[string]struct{}{"c": {}},
		Window:          3 * time.Minute,
		ChannelWindow:   90 * time.Second,
		CapWindow:       10 * time.Minute,
		ChannelCap:      20,
		UserCap:         20,
		MentionCooldown: 15 * time.Minute,
		Now:             func() time.Time { return now },
	})
	g.NoteReply("c", "u")
	if got := g.Classify(msg("それどういう意味？", "other", now.Add(20*time.Second))); got.Kind != KindContinuation || got.Reason != "channel window" {
		t.Fatalf("channel follow-up %s %s", got.Kind, got.Reason)
	}
	g.NoteReject("c", "other")
	if got := g.Classify(msg("いや、今の冗談の続き", "other", now.Add(25*time.Second))); got.Kind != KindContinuation {
		t.Fatalf("second burst message should still reach the classifier %s %s", got.Kind, got.Reason)
	}
	g.NoteReject("c", "other")
	if got := g.Classify(msg("まだいる？", "other", now.Add(30*time.Second))); got.Kind != KindIgnore {
		t.Fatalf("second consecutive reject should close %s %s", got.Kind, got.Reason)
	}
	if got := g.Classify(msg("本人の続き", "u", now.Add(40*time.Second))); got.Kind != KindContinuation || got.Reason != "window" {
		t.Fatalf("author window stays open %s %s", got.Kind, got.Reason)
	}

	g.NoteReply("c", "u")
	g.NoteReject("c", "u")
	g.NoteAccept("c", "u")
	g.NoteReject("c", "u")
	if got := g.Classify(msg("分割した2通目", "u", now.Add(50*time.Second))); got.Kind != KindContinuation {
		t.Fatalf("accept should reset reject count %s", got.Kind)
	}

	g.NoteReply("c", "u")
	g.Close("c", "u")
	if got := g.Classify(msg("閉じたあとの本人", "u", now.Add(10*time.Second))); got.Kind != KindIgnore {
		t.Fatalf("closed author should not re-enter through the channel window %s", got.Kind)
	}
	if got := g.Classify(msg("別の人の直後", "guest", now.Add(10*time.Second))); got.Kind != KindContinuation || got.Reason != "channel window" {
		t.Fatalf("channel window remains for others %s %s", got.Kind, got.Reason)
	}
}

func TestIntroPageNameAndReply(t *testing.T) {
	now := time.Date(2026, 11, 29, 5, 9, 0, 0, time.UTC)
	g := gateAt(&now)
	greet := g.Classify(msg("ルナリア、調子はどう？", "u", now))
	if greet.Kind != KindMention {
		t.Fatalf("greeting %s %s", greet.Kind, greet.Reason)
	}
	g.NoteMention("c", "u")
	posted := now.Add(5*time.Minute + 47*time.Second)
	now = posted
	g.NoteReply("c", "u")
	page := "じゃあルナリアを紹介するページを書いて"
	inside := g.Classify(msg(page, "u", posted.Add(20*time.Second)))
	if inside.Kind != KindContinuation || inside.Reason != "window" {
		t.Fatalf("inside window %s %s", inside.Kind, inside.Reason)
	}
	past := g.Classify(msg(page, "u", posted.Add(3*time.Minute)))
	if past.Kind != KindIgnore || past.Reason != "cooldown" {
		t.Fatalf("past window %s %s", past.Kind, past.Reason)
	}
	reply := msg(page, "u", posted.Add(3*time.Minute+time.Second))
	reply.ReplyToBot = true
	if got := g.Classify(reply); got.Kind != KindDirect || got.Reason != "reply to her" {
		t.Fatalf("reply to her %s %s", got.Kind, got.Reason)
	}
	later := posted.Add(20 * time.Minute)
	now = later
	got := g.Classify(msg(page, "u", later))
	if got.Kind != KindMention || got.Reason != "name mention" {
		t.Fatalf("name match %s %s", got.Kind, got.Reason)
	}
}
