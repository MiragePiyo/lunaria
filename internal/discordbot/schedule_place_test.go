package discordbot

import (
	"testing"

	"github.com/bwmarrin/discordgo"
)

func TestPickScheduleChannel(t *testing.T) {
	guilds := []GuildChoice{
		{ID: "2", SystemChannelID: "sys2", Allowed: 1},
		{ID: "1", SystemChannelID: "sys1", Allowed: 1},
		{ID: "9", SystemChannelID: "", Allowed: 5},
	}
	got, ok := PickScheduleChannel("", guilds, func(string) bool { return true })
	if !ok || got != "sys1" {
		t.Fatalf("tie %s %v", got, ok)
	}
	got, ok = PickScheduleChannel("env", guilds, func(string) bool { return true })
	if !ok || got != "env" {
		t.Fatalf("env %s", got)
	}
	got, ok = PickScheduleChannel("", guilds, func(id string) bool { return id != "sys1" })
	if !ok || got != "sys2" {
		t.Fatalf("skip unwritable %s %v", got, ok)
	}
	if _, ok := PickScheduleChannel("", []GuildChoice{{ID: "1", Allowed: 2}}, func(string) bool { return true }); ok {
		t.Fatal("missing system channel")
	}
	if _, ok := PickScheduleChannel("", nil, nil); ok {
		t.Fatal("empty state")
	}
}

func TestScheduleGuildsCountsAllowlist(t *testing.T) {
	s, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	s.State.Guilds = []*discordgo.Guild{
		{ID: "2", SystemChannelID: "sys2", Channels: []*discordgo.Channel{{ID: "a", GuildID: "2"}}},
		{ID: "1", SystemChannelID: "sys1", Channels: []*discordgo.Channel{{ID: "b", GuildID: "1"}, {ID: "c", GuildID: "1"}}},
	}
	got := ScheduleGuilds(s, map[string]struct{}{"a": {}, "b": {}, "c": {}})
	if len(got) != 2 {
		t.Fatal(len(got))
	}
	byID := map[string]GuildChoice{}
	for _, g := range got {
		byID[g.ID] = g
	}
	if byID["1"].Allowed != 2 || byID["1"].SystemChannelID != "sys1" || byID["2"].Allowed != 1 {
		t.Fatalf("%+v", byID)
	}
	if len(ScheduleGuilds(nil, nil)) != 0 {
		t.Fatal("nil session")
	}
}
