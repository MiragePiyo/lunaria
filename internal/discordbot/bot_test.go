package discordbot

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/presence"
	"github.com/MiragePiyo/lunaria/internal/text"
)

func TestSpeakerNameIsUsername(t *testing.T) {
	human := &discordgo.Message{
		Author:  &discordgo.User{ID: "1", Username: "taro", GlobalName: "オーナー"},
		Member:  &discordgo.Member{Nick: "ウォォ‼️ニックネーム‼️"},
		Content: "<@2> おはよう <@!3>",
		Mentions: []*discordgo.User{
			{ID: "2", Username: "member_a", GlobalName: "メンバーA"},
			{ID: "3", Username: "noel", GlobalName: "Noel", Bot: true},
		},
	}
	if displayName(human) != "taro" {
		t.Fatalf("human %q", displayName(human))
	}
	if got := messageText(human); got != "@member_a おはよう @Noel" {
		t.Fatalf("mentions %q", got)
	}
	bot := &discordgo.Message{
		Author: &discordgo.User{ID: "b", Username: "noel", GlobalName: "Noel", Bot: true},
		Member: &discordgo.Member{Nick: "ノエル"},
	}
	if displayName(bot) != "ノエル" {
		t.Fatalf("bot %q", displayName(bot))
	}
	fallback := &discordgo.Message{
		Author: &discordgo.User{ID: "3", GlobalName: "表示だけ"},
		Member: &discordgo.Member{Nick: "ニック"},
	}
	if displayName(fallback) != "ニック" {
		t.Fatalf("fallback %q", displayName(fallback))
	}
}

func TestAllowedMentions(t *testing.T) {
	plain := allowedMentions("こんにちは")
	if plain.RepliedUser || len(plain.Parse) != 0 {
		t.Fatalf("plain %+v", plain)
	}
	user := allowedMentions("ね <@123> と <@!456>")
	if user.RepliedUser || len(user.Parse) != 1 || user.Parse[0] != discordgo.AllowedMentionTypeUsers {
		t.Fatalf("user %+v", user)
	}
	broad := allowedMentions("@everyone @here <@&9>")
	if broad.RepliedUser || len(broad.Parse) != 0 {
		t.Fatalf("broad %+v", broad)
	}
	raw, err := json.Marshal(&discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}})
	if err != nil || !strings.Contains(string(raw), `"parse":[]`) {
		t.Fatalf("quiet %s %v", raw, err)
	}
}

func TestOwnMessageReferenceIsAddressed(t *testing.T) {
	b := &Bot{sent: newSentIDs(8)}
	b.noteSent("her-msg")
	s := &discordgo.Session{State: &discordgo.State{}}
	s.State.User = &discordgo.User{ID: "bot"}
	m := &discordgo.Message{
		ChannelID: "c",
		Author:    &discordgo.User{ID: "u"},
		Content:   "じゃあルナリアを紹介するページを書いて",
		MessageReference: &discordgo.MessageReference{
			MessageID: "her-msg",
			ChannelID: "c",
		},
	}
	mentioned, reply, author, others := b.signals(s, m)
	if mentioned || !reply || author != "" || others {
		t.Fatalf("mentioned=%v reply=%v author=%q others=%v", mentioned, reply, author, others)
	}
	m.MessageReference.MessageID = "someone-else"
	m.ReferencedMessage = &discordgo.Message{Author: &discordgo.User{ID: "bot"}}
	_, reply, author, _ = b.signals(s, m)
	if !reply || author != "bot" {
		t.Fatalf("referenced author reply=%v author=%q", reply, author)
	}
}

func TestOutboundReplyOnlyFirstChunk(t *testing.T) {
	parts := []string{"a", "b"}
	for _, replyTo := range []string{"m1", ""} {
		var refs []string
		for i, part := range parts {
			msg := &discordgo.MessageSend{Content: part, AllowedMentions: allowedMentions(part)}
			if i == 0 && replyTo != "" {
				msg.Reference = &discordgo.MessageReference{MessageID: replyTo}
			}
			id := ""
			if msg.Reference != nil {
				id = msg.Reference.MessageID
			}
			refs = append(refs, id)
			if msg.AllowedMentions.RepliedUser {
				t.Fatal("replied user pinged")
			}
		}
		if replyTo == "" && (refs[0] != "" || refs[1] != "") {
			t.Fatalf("plain refs %v", refs)
		}
		if replyTo == "m1" && (refs[0] != "m1" || refs[1] != "") {
			t.Fatalf("reply refs %v", refs)
		}
	}
}

func TestDiscordFilesStayInMemory(t *testing.T) {
	files := discordFiles([]text.File{{Name: "index.html", Body: []byte("<p>ルナリア</p>")}})
	if len(files) != 1 || files[0].Name != "index.html" {
		t.Fatalf("%#v", files)
	}
	body, err := io.ReadAll(files[0].Reader)
	if err != nil || string(body) != "<p>ルナリア</p>" {
		t.Fatalf("%q %v", body, err)
	}
}

func TestContinuationRejectKeepsBurstOpen(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	g := presence.New(presence.Config{
		Allowed:       map[string]struct{}{"c": {}},
		Window:        3 * time.Minute,
		ChannelWindow: 90 * time.Second,
		Now:           func() time.Time { return now },
	})
	g.NoteReply("c", "u")
	b := &Bot{Gate: g}
	first := &discordgo.Message{ChannelID: "c", Author: &discordgo.User{ID: "u"}, Content: "ちょっと待って"}
	if b.finishInterject(first, presence.KindContinuation, false, "aside", "m", nil) {
		t.Fatal("first reject should not reply")
	}
	if got := g.Classify(presence.Incoming{ChannelID: "c", AuthorID: "u", Content: "今のやり直しで", At: now.Add(2 * time.Second)}); got.Kind != presence.KindContinuation {
		t.Fatalf("second burst message %s %s", got.Kind, got.Reason)
	}
	second := &discordgo.Message{ChannelID: "c", Author: &discordgo.User{ID: "u"}, Content: "今のやり直しで"}
	if b.finishInterject(second, presence.KindContinuation, false, "aside", "m", nil) {
		t.Fatal("second reject should not reply")
	}
	if got := g.Classify(presence.Incoming{ChannelID: "c", AuthorID: "u", Content: "まだ？", At: now.Add(3 * time.Second)}); got.Kind != presence.KindIgnore {
		t.Fatalf("window should close after two rejects %s %s", got.Kind, got.Reason)
	}

	g.NoteReply("c", "u")
	guest := &discordgo.Message{ChannelID: "c", Author: &discordgo.User{ID: "guest"}, Content: "私も気になる"}
	if got := g.Classify(presence.Incoming{ChannelID: "c", AuthorID: "guest", Content: guest.Content, At: now.Add(15 * time.Second)}); got.Kind != presence.KindContinuation {
		t.Fatalf("guest channel window %s %s", got.Kind, got.Reason)
	}
	if b.finishInterject(guest, presence.KindContinuation, true, "follow", "m", nil) != true {
		t.Fatal("accepted continuation")
	}
}

func TestPrevBotLineUsesLunaria(t *testing.T) {
	got := prevBotLine("太郎: 天気は？\nルナリア: どこの天気を見る？\n花子: 別の話", "ルナリア", "Lunaria")
	if got != "どこの天気を見る？" {
		t.Fatalf("%q", got)
	}
}
