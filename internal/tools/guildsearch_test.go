package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestParseSearchPhrases(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 11, 29, 15, 0, 0, 0, loc)
	q, ok := ParseSearch("先週スプラの話してたのいつ？", now, loc, nil)
	if !ok || q.Content != "スプラ" || q.SortBy != "timestamp" {
		t.Fatalf("%+v %v", q, ok)
	}
	if !q.After.Equal(time.Date(2026, 11, 16, 0, 0, 0, 0, loc)) || !q.Before.Equal(time.Date(2026, 11, 23, 0, 0, 0, 0, loc)) {
		t.Fatalf("week %s %s", q.After, q.Before)
	}
	q, ok = ParseSearch("@miragepiyo が前に貼ってたリンク探して", now, loc, map[string]string{"miragepiyo": "100000000000000001"})
	if !ok || q.Content != "" || q.AuthorID != "100000000000000001" || len(q.Has) != 1 || q.Has[0] != "link" {
		t.Fatalf("%+v", q)
	}
	if !q.After.IsZero() || !q.Before.IsZero() {
		t.Fatal("unbounded")
	}
	tool, _, ok := RouteFast("先週スプラの話してたのいつ？", now, loc)
	if !ok || tool != "guild_search" {
		t.Fatalf("route %s %v", tool, ok)
	}
	if tool, _, ok := RouteFast("大阪の天気", now, loc); !ok || tool != "weather" {
		t.Fatal("weather stolen")
	}
	if _, _, ok := RouteFast("いつもの話だね", now, loc); ok {
		t.Fatal("chat routed as search")
	}
}

func TestSearchHidesMentionsAndInvisibleChannels(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	hits := VisibleHits([]Hit{
		{GuildID: "g", ChannelID: "hidden", MessageID: "1", Author: "a", Excerpt: "<@123> 秘密"},
		{GuildID: "g", ChannelID: "nsfw", MessageID: "2", NSFW: true, Excerpt: "no"},
		{GuildID: "g", ChannelID: "ok", MessageID: "3", Author: "miragepiyo", Excerpt: "<@999> スプラやった", At: time.Date(2026, 11, 20, 21, 4, 0, 0, time.UTC)},
	}, func(id string) bool { return id == "ok" || id == "nsfw" })
	if len(hits) != 1 || hits[0].MessageID != "3" {
		t.Fatalf("%+v", hits)
	}
	got := FormatSearch(hits, loc)
	if strings.Contains(got, "<@") || strings.Contains(got, "@everyone") || !strings.Contains(got, "https://discord.com/channels/g/ok/3") {
		t.Fatal(got)
	}
	if !strings.Contains(got, "スプラやった") || !strings.Contains(got, "miragepiyo") {
		t.Fatal(got)
	}
}

func TestSnowflakeAndEmptySearch(t *testing.T) {
	at := time.UnixMilli(discordEpochMs + 1).UTC()
	if Snowflake(at) != "4194304" {
		t.Fatal(Snowflake(at))
	}
	line, ok := (&Registry{Loc: time.UTC}).Try(WithCaller(context.Background(), Caller{GuildID: "g"}), "guild_search", json.RawMessage(`{"text":"スプラ探して"}`))
	if !ok || line != "今は検索できないよ" {
		t.Fatalf("%s %v", line, ok)
	}
}

type fakeSearch struct{ page Page }

func (f fakeSearch) Search(context.Context, string, string, Query) (Page, error) {
	return f.page, nil
}

func TestSearchLineUsesOnlyHits(t *testing.T) {
	r := &Registry{
		Messages: fakeSearch{page: Page{Total: 1, Hits: []Hit{{
			GuildID: "g", ChannelID: "c", MessageID: "m", Author: "miragepiyo", Excerpt: "スプラやった",
			At: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
		}}}},
		Loc: time.FixedZone("JST", 9*3600),
	}
	ctx := WithCaller(context.Background(), Caller{GuildID: "g", AuthorID: "u"})
	line, ok := r.Try(ctx, "guild_search", json.RawMessage(`{"text":"スプラ探して"}`))
	if !ok || !strings.Contains(line, "https://discord.com/channels/g/c/m") || strings.Contains(line, "たぶん") {
		t.Fatal(line)
	}
	if !strings.Contains(line, "全1件中1件を見た") {
		t.Fatal(line)
	}
}

func TestParseBareSnowflakeDefaultsChannel(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	rec := &recordingSearch{page: Page{Total: 61186, Hits: []Hit{{
		GuildID: "g", ChannelID: "100000000000000003", MessageID: "m", Author: "花", Excerpt: "やあ",
		At: time.Date(2026, 12, 8, 0, 41, 0, 0, time.UTC),
	}}}}
	r := &Registry{Messages: rec, Loc: loc}
	ctx := WithCaller(context.Background(), Caller{GuildID: "g", ChannelID: "100000000000000003", AuthorID: "u"})
	line, ok := r.Try(ctx, "guild_search", json.RawMessage(`{"text":"このチャンネルで、ID 100000000000000002のユーザーの発言で一番面白いのを出して"}`))
	if !ok {
		t.Fatal(line)
	}
	if rec.q.AuthorID != "100000000000000002" || rec.q.ChannelID != "100000000000000003" || !rec.q.Sample || rec.q.Limit != 100 {
		t.Fatalf("%+v", rec.q)
	}
	if !strings.Contains(line, "全61186件中1件を見た") || !strings.Contains(line, "2026-12-08 09:41") || !strings.Contains(line, "花") {
		t.Fatal(line)
	}
	rec.q = Query{}
	line, ok = r.Try(ctx, "guild_search", json.RawMessage(`{"author":"<@100000000000000002>","channel":"all","sort":"oldest","count":"10"}`))
	if !ok || rec.q.AuthorID != "100000000000000002" || rec.q.ChannelID != "" || !rec.q.AllChannels || rec.q.SortOrder != "asc" || rec.q.Limit != 10 {
		t.Fatalf("%s %+v", line, rec.q)
	}
}

func TestSearchResolvesDisplayName(t *testing.T) {
	rec := &recordingSearch{page: Page{Total: 2, Hits: []Hit{{
		GuildID: "g", ChannelID: "c", MessageID: "m", Author: "花", Excerpt: "やあ",
	}}}}
	r := &Registry{Messages: rec, Members: fakeMembers{id: "100000000000000002"}, Loc: time.FixedZone("JST", 9*3600)}
	ctx := WithCaller(context.Background(), Caller{GuildID: "g", ChannelID: "c"})
	if _, ok := r.Try(ctx, "guild_search", json.RawMessage(`{"author":"@花子"}`)); !ok || rec.q.AuthorID != "100000000000000002" {
		t.Fatalf("%+v", rec.q)
	}
}

func TestSearchFailureFallsBackAndLogsStatus(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	rec := &recordingSearch{err: &StatusError{Status: 401, Snippet: `{"message":"401: Unauthorized"} Bot supersecret.token`}}
	var scanned string
	r := &Registry{
		Messages: rec,
		HistoryScan: func(_ context.Context, channelID, query string, limit int) (string, error) {
			scanned = channelID + ":" + query
			if limit != 100 {
				t.Fatalf("limit %d", limit)
			}
			return "花: やあ", nil
		},
		Loc: time.FixedZone("JST", 9*3600),
	}
	ctx := WithCaller(context.Background(), Caller{GuildID: "g", ChannelID: "100000000000000003"})
	line, ok := r.Try(ctx, "guild_search", json.RawMessage(`{"author":"100000000000000002"}`))
	if !ok || !strings.Contains(line, "検索は使えなかった") || !strings.Contains(line, "花: やあ") {
		t.Fatal(line)
	}
	if scanned != "100000000000000003:100000000000000002" {
		t.Fatal(scanned)
	}
	logged := buf.String()
	if !strings.Contains(logged, "401") || strings.Contains(logged, "supersecret") {
		t.Fatal(logged)
	}
}

func TestSearchResultKeepsTokenBudget(t *testing.T) {
	hits := make([]Hit, 80)
	long := strings.Repeat("あ", 500)
	for i := range hits {
		hits[i] = Hit{GuildID: "g", ChannelID: "c", MessageID: "m", Author: "花", Excerpt: long, At: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)}
	}
	got := FormatSearchResult(61186, 80, hits, time.FixedZone("JST", 9*3600))
	if !strings.Contains(got, "全61186件中80件を見た") {
		t.Fatal(got)
	}
	if len([]rune(got)) > searchBudgetRunes+80 {
		t.Fatalf("runes %d", len([]rune(got)))
	}
}

func TestDateRangeIsJSTSnowflake(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	q, ok := searchQuery(json.RawMessage(`{"author":"100000000000000002","after":"2026-12-01","before":"2026-12-08"}`), time.Now(), loc, nil)
	if !ok {
		t.Fatal("query")
	}
	if !q.After.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, loc)) || !q.Before.Equal(time.Date(2026, 12, 9, 0, 0, 0, 0, loc)) {
		t.Fatalf("%s %s", q.After, q.Before)
	}
}

type recordingSearch struct {
	q    Query
	page Page
	err  error
}

func (r *recordingSearch) Search(_ context.Context, _, _ string, q Query) (Page, error) {
	r.q = q
	return r.page, r.err
}

type fakeMembers struct{ id string }

func (f fakeMembers) FindMember(context.Context, string, string) (string, string, bool) {
	return f.id, "花", true
}
