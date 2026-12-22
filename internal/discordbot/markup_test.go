package discordbot

import (
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

func TestMarkupRoundTripAndCode(t *testing.T) {
	look := Look{
		User:    func(id string) (string, bool) { return map[string]string{"42": "taro"}[id], id == "42" },
		Role:    func(id string) (string, bool) { return "常連", id == "9" },
		Channel: func(id string) (string, bool) { return "雑談", id == "7" },
		Now:     func() time.Time { return time.Unix(1735689600, 0).Add(2 * time.Hour) },
	}
	in := "ねえ <@42> <#7> <@&9> <:lunaria:99> <a:wave:100> <t:1735689600:F> <t:1735689600:R> <@999>"
	got := Render(in, look)
	for _, want := range []string{"@taro", "#雑談", "@常連", ":lunaria:", ":wave:", "2025年1月1日 09:00 JST", "2時間前", "<@999>"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	code := "そのまま `<@42>` と\n```\n<#7> :smile:\n```\n終わり @taro"
	rendered := Render(code, look)
	if !strings.Contains(rendered, "`<@42>`") || !strings.Contains(rendered, "<#7>") || !strings.Contains(rendered, "終わり @taro") {
		t.Fatal(rendered)
	}
	book := Book{
		Users:    []NameID{{ID: "42", Name: "taro"}},
		Channels: []NameID{{ID: "7", Name: "雑談"}},
		Emojis:   []*discordgo.Emoji{{ID: "99", Name: "lunaria", Available: true}},
	}
	out := Dress("呼ぶ @taro #雑談 :lunaria: :smile: @nobody #無い @everyone", book)
	if !strings.Contains(out, (&discordgo.User{ID: "42"}).Mention()) {
		t.Fatal(out)
	}
	if !strings.Contains(out, (&discordgo.Channel{ID: "7"}).Mention()) {
		t.Fatal(out)
	}
	if !strings.Contains(out, (&discordgo.Emoji{ID: "99", Name: "lunaria"}).MessageFormat()) {
		t.Fatal(out)
	}
	if !strings.Contains(out, "😄") || !strings.Contains(out, "@nobody") || !strings.Contains(out, "#無い") || !strings.Contains(out, "@everyone") {
		t.Fatal(out)
	}
	keptIn := "コード `<@42>` `@taro` `#雑談` `:lunaria:`"
	if kept := Dress(keptIn, book); kept != keptIn {
		t.Fatal(kept)
	}
	again := Dress((&discordgo.Emoji{ID: "99", Name: "lunaria"}).MessageFormat(), book)
	if again != (&discordgo.Emoji{ID: "99", Name: "lunaria"}).MessageFormat() {
		t.Fatal(again)
	}
}

func TestDuplicateDisplayNamesStayPlain(t *testing.T) {
	users := []NameID{{ID: "1", Name: "太郎"}, {ID: "2", Name: "太郎"}}
	plain := Dress("@太郎 へ", Book{Users: users})
	if plain != "@太郎 へ" {
		t.Fatal(plain)
	}
	both := Dress("@太郎", Book{Users: users, Prefer: map[string]struct{}{"1": {}, "2": {}}})
	if both != "@太郎" {
		t.Fatal(both)
	}
	one := Dress("今の @太郎", Book{Users: users, Prefer: map[string]struct{}{"2": {}}})
	if one != "今の "+(&discordgo.User{ID: "2"}).Mention() {
		t.Fatal(one)
	}
	only := Dress("@太郎", Book{Users: []NameID{{ID: "1", Name: "太郎"}, {ID: "2", Name: "花子"}}})
	if only != (&discordgo.User{ID: "1"}).Mention() {
		t.Fatal(only)
	}
}

func TestOutsideCodeUnclosedBackticks(t *testing.T) {
	upper := strings.ToUpper
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "unclosed in the middle", in: "hello `world", want: "HELLO `WORLD"},
		{name: "trailing backtick", in: "hello `", want: "HELLO `"},
		{name: "unclosed before newline", in: "first `line\nsecond `line", want: "FIRST `LINE\nSECOND `LINE"},
		{name: "unclosed fence", in: "```go\nfmt.Println(1)", want: "```go\nfmt.Println(1)"},
		{name: "text before unclosed fence", in: "hello ```go\nfmt.Println(1)", want: "HELLO ```go\nfmt.Println(1)"},
		{name: "valid inline code", in: "hello `code` world", want: "HELLO `code` WORLD"},
		{name: "valid fenced code", in: "hello\n```\ncode\n```\nworld", want: "HELLO\n```\ncode\n```\nWORLD"},
		{name: "lone backtick", in: "`", want: "`"},
		{name: "closed span after unclosed line", in: "open `line\nkeep `code` here", want: "OPEN `LINE\nKEEP `code` HERE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan string, 1)
			go func() {
				done <- outsideCode(tc.in, upper)
			}()
			select {
			case got := <-done:
				if got != tc.want {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("outsideCode did not return")
			}
		})
	}
}

func TestStateFillsMissingMention(t *testing.T) {
	state := discordgo.NewState()
	if err := state.GuildAdd(&discordgo.Guild{
		ID:    "g",
		Roles: []*discordgo.Role{{ID: "9", Name: "常連"}},
		Channels: []*discordgo.Channel{{
			ID: "7", Name: "雑談", GuildID: "g", Type: discordgo.ChannelTypeGuildText,
		}},
		Members: []*discordgo.Member{{
			User: &discordgo.User{ID: "42", Username: "taro"},
		}},
		Emojis: []*discordgo.Emoji{{ID: "99", Name: "lunaria", Available: true}},
	}); err != nil {
		t.Fatal(err)
	}
	s := &discordgo.Session{State: state}
	m := &discordgo.Message{GuildID: "g", ChannelID: "7", Content: "<@42> <#7> <@&9>"}
	got := readable(s, m, m.Content)
	if got != "@taro #雑談 @常連" {
		t.Fatal(got)
	}
	b := &Bot{Session: s, speakers: map[string][]NameID{}}
	b.remember("7", "42", "taro")
	dressed := b.dress("7", "@taro #雑談 :lunaria:")
	if !strings.Contains(dressed, "<@42>") || !strings.Contains(dressed, "<#7>") || !strings.Contains(dressed, "<:lunaria:99>") {
		t.Fatal(dressed)
	}
	if list := b.emojiList(s, "g"); list != ":lunaria:" {
		t.Fatal(list)
	}
}
