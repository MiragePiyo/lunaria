package discordbot

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/text"
)

func TestSpeakerNameIsUsername(t *testing.T) {
	human := &discordgo.Message{
		Author:  &discordgo.User{ID: "1", Username: "miragepiyo", GlobalName: "オーナー"},
		Member:  &discordgo.Member{Nick: "ウォォ‼️ニックネーム‼️"},
		Content: "<@2> おはよう <@!3>",
		Mentions: []*discordgo.User{
			{ID: "2", Username: "member_a", GlobalName: "メンバーA"},
			{ID: "3", Username: "noel", GlobalName: "Noel", Bot: true},
		},
	}
	if displayName(human) != "miragepiyo" {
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

func TestPrevBotLineUsesLunaria(t *testing.T) {
	got := prevBotLine("太郎: 天気は？\nルナリア: どこの天気を見る？\n花子: 別の話", "ルナリア", "Lunaria")
	if got != "どこの天気を見る？" {
		t.Fatalf("%q", got)
	}
}
