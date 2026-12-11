package discordbot

import (
	"context"
	"testing"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/memory"
)

type fakeLook struct {
	msg      *discordgo.Message
	reactors map[string][]string
	before   []memory.ExampleLine
}

func (f fakeLook) Message(string, string) (*discordgo.Message, error) { return f.msg, nil }

func (f fakeLook) Reactors(_, _, emoji string) ([]string, error) {
	if f.reactors == nil {
		return nil, nil
	}
	return f.reactors[emoji], nil
}

func (f fakeLook) Before(string, string, int) ([]memory.ExampleLine, error) { return f.before, nil }

type fakeBook struct {
	saved   *memory.Example
	deleted string
	embeds  int
}

func (f *fakeBook) SaveExample(_ context.Context, ex memory.Example) error {
	f.saved = &ex
	return nil
}
func (f *fakeBook) DeleteExample(_ context.Context, messageID string) error {
	f.deleted = messageID
	return nil
}
func (f *fakeBook) Embed(context.Context, string) ([]float64, error) {
	f.embeds++
	return nil, context.Canceled
}

func reaction(user, emoji string) *discordgo.MessageReaction {
	return &discordgo.MessageReaction{
		UserID: user, MessageID: "m", ChannelID: "c", GuildID: "g",
		Emoji: discordgo.Emoji{Name: emoji},
	}
}

func lunariaMessage() *discordgo.Message {
	return &discordgo.Message{Content: "いいわよ、あたしはルナリア", Author: &discordgo.User{ID: "bot"}}
}

func TestSelfReactionIsIgnored(t *testing.T) {
	book := &fakeBook{}
	err := (&Bot{}).noteReaction(context.Background(), fakeLook{
		msg:      lunariaMessage(),
		reactors: map[string][]string{"👍": {"bot", "u1"}},
	}, book, "bot", reaction("bot", "👍"))
	if err != nil || book.saved != nil || book.deleted != "" || book.embeds != 0 {
		t.Fatalf("err=%v saved=%v deleted=%q embeds=%d", err, book.saved, book.deleted, book.embeds)
	}
}

func TestReactionAddAndRemoveCountsOthers(t *testing.T) {
	book := &fakeBook{}
	look := fakeLook{
		msg: lunariaMessage(),
		before: []memory.ExampleLine{
			{Author: "花子", Text: "ルナリア、自己紹介して"},
			{Author: "太郎", Text: "聞いてる"},
		},
		reactors: map[string][]string{"👍": {"bot", "u1"}, "❤️": {"u1"}, "😂": {"u2"}},
	}
	if err := (&Bot{}).noteReaction(context.Background(), look, book, "bot", reaction("u2", "😂")); err != nil {
		t.Fatal(err)
	}
	if book.saved == nil || book.saved.Label != "good" || book.saved.Score != 3 || book.deleted != "" {
		t.Fatalf("saved %+v deleted %q", book.saved, book.deleted)
	}
	if len(book.saved.Context) != 2 || book.embeds != 1 {
		t.Fatalf("context %d embeds %d", len(book.saved.Context), book.embeds)
	}
	book.saved = nil
	look.reactors = map[string][]string{}
	if err := (&Bot{}).noteReaction(context.Background(), look, book, "bot", reaction("u1", "👍")); err != nil {
		t.Fatal(err)
	}
	if book.deleted != "m" || book.saved != nil {
		t.Fatalf("deleted %q saved %+v", book.deleted, book.saved)
	}
}

func TestBadReactionAndSkips(t *testing.T) {
	book := &fakeBook{}
	look := fakeLook{
		msg:      lunariaMessage(),
		reactors: map[string][]string{"👎": {"u1"}},
	}
	if err := (&Bot{}).noteReaction(context.Background(), look, book, "bot", reaction("u1", "👎")); err != nil {
		t.Fatal(err)
	}
	if book.saved == nil || book.saved.Label != "bad" || book.saved.Score != 1 {
		t.Fatalf("%+v", book.saved)
	}
	book.saved = nil
	dm := reaction("u1", "👎")
	dm.GuildID = ""
	if err := (&Bot{}).noteReaction(context.Background(), look, book, "bot", dm); err != nil || book.saved != nil {
		t.Fatalf("dm err=%v saved=%v", err, book.saved)
	}
	look.msg = &discordgo.Message{Content: "鍵は sk-abcdefghijklmnopqrstuvwxyz", Author: &discordgo.User{ID: "bot"}}
	if err := (&Bot{}).noteReaction(context.Background(), look, book, "bot", reaction("u1", "👍")); err != nil || book.saved != nil {
		t.Fatalf("secret err=%v saved=%v", err, book.saved)
	}
	look.msg = &discordgo.Message{Content: "他人の発言", Author: &discordgo.User{ID: "human"}}
	if err := (&Bot{}).noteReaction(context.Background(), look, book, "bot", reaction("u1", "👍")); err != nil || book.saved != nil {
		t.Fatalf("other err=%v saved=%v", err, book.saved)
	}
}
