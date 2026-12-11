package discordmsg

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

func TestDecodeMessagesKeepsUnknownComponents(t *testing.T) {
	body := []byte(`[{
		"id": "111",
		"channel_id": "100000000000000003",
		"content": "本文だよ",
		"timestamp": "2026-12-11T10:00:00Z",
		"author": {"id": "100000000000000002", "username": "hana", "bot": false},
		"attachments": [{"id": "att", "filename": "cat.png", "size": 12, "url": "https://cdn.example/cat.png", "proxy_url": "https://cdn.example/cat.png"}],
		"embeds": [{"title": "埋め込み"}],
		"mentions": [{"id": "999", "username": "taro"}],
		"components": [{"type": 20, "id": 1}],
		"referenced_message": {
			"id": "222",
			"channel_id": "100000000000000003",
			"content": "引用本文",
			"timestamp": "2026-12-11T09:00:00Z",
			"author": {"id": "333", "username": "jiro"},
			"attachments": [{"id": "att2", "filename": "note.txt", "size": 4, "url": "https://cdn.example/note.txt", "proxy_url": "https://cdn.example/note.txt"}],
			"components": [{"type": 20, "id": 2}]
		},
		"message_snapshots": [{
			"message": {
				"content": "転送",
				"components": [{"type": 20, "id": 3}]
			}
		}]
	}]`)

	var direct []*discordgo.Message
	if err := json.Unmarshal(body, &direct); err == nil || !strings.Contains(err.Error(), "unknown component type") {
		t.Fatalf("discordgo should reject type 20, got %v", err)
	}

	msgs, err := DecodeMessages(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0] == nil {
		t.Fatalf("%d messages", len(msgs))
	}
	m := msgs[0]
	if m.Content != "本文だよ" || m.Author == nil || m.Author.ID != "100000000000000002" || m.Author.Username != "hana" {
		t.Fatalf("author %+v content %q", m.Author, m.Content)
	}
	if !m.Timestamp.Equal(time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)) {
		t.Fatal(m.Timestamp)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].Filename != "cat.png" {
		t.Fatalf("attachments %+v", m.Attachments)
	}
	if len(m.Embeds) != 1 || m.Embeds[0].Title != "埋め込み" {
		t.Fatalf("embeds %+v", m.Embeds)
	}
	if len(m.Mentions) != 1 || m.Mentions[0].Username != "taro" {
		t.Fatalf("mentions %+v", m.Mentions)
	}
	if len(m.Components) != 0 {
		t.Fatalf("components kept %+v", m.Components)
	}
	ref := m.ReferencedMessage
	if ref == nil || ref.Content != "引用本文" || ref.Author == nil || ref.Author.Username != "jiro" {
		t.Fatalf("ref %+v", ref)
	}
	if !ref.Timestamp.Equal(time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)) {
		t.Fatal(ref.Timestamp)
	}
	if len(ref.Attachments) != 1 || ref.Attachments[0].Filename != "note.txt" {
		t.Fatalf("ref attachments %+v", ref.Attachments)
	}
	if len(ref.Components) != 0 {
		t.Fatal(ref.Components)
	}
}

func TestDecodeMessageOne(t *testing.T) {
	body := []byte(`{"id":"1","content":"ひとつ","timestamp":"2026-12-11T10:00:00Z","author":{"id":"2","username":"hana"},"components":[{"type":20,"id":1}]}`)
	msg, err := DecodeMessage(body)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Content != "ひとつ" || msg.Author.Username != "hana" {
		t.Fatalf("%+v", msg)
	}
}
