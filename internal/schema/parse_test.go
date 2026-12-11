package schema

import "testing"

func TestParseSpokenKeepsSpeechOutsideMeta(t *testing.T) {
	raw := "あたしがやる\n\n<<<meta>>>\n{\"mode\":\"reply\",\"reply_to_index\":1,\"addressee_name\":\"miragepiyo\"}"
	got, err := ParseSpoken(raw)
	if err != nil || got.Text != "あたしがやる" || got.AddresseeName != "miragepiyo" || got.ReplyToIndex == nil || *got.ReplyToIndex != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestParseReplyIndexForm(t *testing.T) {
	raw := `{
	  "mode": "reply",
	  "reply_to_index": 13,
	  "addressee_name": "花子",
	  "text": "花子さんの発言どおり、19時です。",
	  "reactions": []
	}`
	got, err := ParseReply(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "reply" || got.AddresseeName != "花子" || got.Text == "" {
		t.Fatalf("%+v", got)
	}
	if got.ReplyToIndex == nil || *got.ReplyToIndex != 13 {
		t.Fatalf("index %+v", got.ReplyToIndex)
	}
}

func TestParseReplyIDForm(t *testing.T) {
	raw := "説明は捨てる {\"mode\":\"reply\",\"addressee_id\":\"42\",\"reply_to_message_id\":\"99\",\"text\":\"了解です。\"} 以上"
	got, err := ParseReply(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.AddresseeID != "42" || got.ReplyToMessageID != "99" || got.Text != "了解です。" {
		t.Fatalf("%+v", got)
	}
}

func TestParseReplyFenceAndStringIndex(t *testing.T) {
	raw := "```json\n{\"mode\":\"reply\",\"reply_to_index\":\"7\",\"text\":\"はい。\"}\n```"
	got, err := ParseReply(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.ReplyToIndex == nil || *got.ReplyToIndex != 7 {
		t.Fatalf("%+v", got)
	}
}

func TestParseReplyModes(t *testing.T) {
	silent, err := ParseReply(`{"mode":"silent","text":""}`)
	if err != nil || silent.Mode != "silent" {
		t.Fatalf("%v %+v", err, silent)
	}
	react, err := ParseReply(`{"mode":"react","reactions":["👍"]}`)
	if err != nil || len(react.Reactions) != 1 {
		t.Fatalf("%v %+v", err, react)
	}
	if _, err := ParseReply(`{"mode":"reply","text":"だけ"}`); err == nil {
		t.Fatal("reply without a target should fail")
	}
	if _, err := ParseReply(`{"mode":"nope"}`); err == nil {
		t.Fatal("bad mode should fail")
	}
	if _, err := ParseReply("ただの文章"); err == nil {
		t.Fatal("prose should fail")
	}
	withDelta, err := ParseReply(`{"mode":"react","reactions":["👍"],"relationship":{"affinity":2,"trust":"1","reason":"短い礼"}}`)
	if err != nil || withDelta.Relationship == nil || withDelta.Relationship.Affinity != 2 || withDelta.Relationship.Trust != 1 {
		t.Fatalf("%v %+v", err, withDelta)
	}
}

func TestParseRouterAndWindow(t *testing.T) {
	r, err := ParseRouter("```json\n{\"kind\":\"task\",\"ack\":\"ちょっと待って、今見てくる\",\"plan\":\"検索する\"}\n```")
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "task" || r.Ack != "ちょっと待って、今見てくる" || r.Plan != "検索する" {
		t.Fatalf("%+v", r)
	}
	if _, err := ParseRouter(`{"kind":"sing"}`); err == nil {
		t.Fatal("bad kind")
	}
	think, err := ParseRouter(`{"kind":"think"}`)
	if err != nil || think.Kind != "think" || think.Scene != "" {
		t.Fatalf("think %+v %v", think, err)
	}
	intro, err := ParseRouter(`{"kind":"chat","scene":"self-intro"}`)
	if err != nil || intro.Kind != "chat" || intro.Scene != "self-intro" {
		t.Fatalf("scene %+v %v", intro, err)
	}
	none, err := ParseRouter(`{"kind":"chat","scene":null}`)
	if err != nil || none.Scene != "" {
		t.Fatalf("null scene %+v %v", none, err)
	}
	unknown, err := ParseRouter(`{"kind":"chat","scene":"dance"}`)
	if err != nil || unknown.Scene != "" {
		t.Fatalf("unknown scene should be core only: %+v %v", unknown, err)
	}
	praised, err := ParseRouter(`{"kind":"chat","scene":"praised"}`)
	if err != nil || praised.Mood != "praise" {
		t.Fatalf("praised scene should imply praise mood: %+v %v", praised, err)
	}
	insult, err := ParseRouter(`{"kind":"task","mood":"insult"}`)
	if err != nil || insult.Mood != "insult" {
		t.Fatalf("insult mood: %+v %v", insult, err)
	}
	neutral, err := ParseRouter(`{"kind":"chat","mood":"neutral"}`)
	if err != nil || neutral.Mood != "" {
		t.Fatalf("neutral mood should normalize to empty: %+v %v", neutral, err)
	}
	n, err := ParseStartIndex(`{"start_index":17,"reason":"午後の話題"}`)
	if err != nil || n != 17 {
		t.Fatalf("%d %v", n, err)
	}
	if _, err := ParseStartIndex(`{"reason":"missing"}`); err == nil {
		t.Fatal("missing index")
	}
}
