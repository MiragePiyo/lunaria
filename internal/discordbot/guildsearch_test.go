package discordbot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MiragePiyo/lunaria/internal/tools"
)

const (
	testAuthor  = "100000000000000002"
	testChannel = "100000000000000003"
)

type searchCall struct {
	url   string
	auth  string
	token string
}

func TestSearchPagesAuthorAndChannel(t *testing.T) {
	var calls []searchCall
	g := &GuildSearch{
		Token: "Bot supersecret.token",
		HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			calls = append(calls, searchCall{url: r.URL.String(), auth: r.Header.Get("Authorization")})
			if r.Body != nil {
				b, _ := io.ReadAll(r.Body)
				if len(b) != 0 {
					t.Fatalf("GET body %q", b)
				}
			}
			off := r.URL.Query().Get("offset")
			id := "m0"
			if off != "" {
				id = "m" + off
			}
			return jsonResponse(http.StatusOK, pageBody(50, id)), nil
		})},
		Cap: 30,
	}
	loc := time.FixedZone("JST", 9*3600)
	after := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	page, err := g.Search(context.Background(), "42", "7", tools.Query{
		AuthorID:  testAuthor,
		ChannelID: testChannel,
		Content:   "猫",
		Has:       []string{"image"},
		After:     after,
		SortBy:    "timestamp",
		SortOrder: "asc",
		AttachExt: "png",
		Limit:     30,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls %d", len(calls))
	}
	raw := calls[0].url
	for _, want := range []string{
		"https://discord.com/api/v10/guilds/42/messages/search?",
		"author_id=" + testAuthor,
		"channel_id=" + testChannel,
		"limit=25",
		"content=%E7%8C%AB",
		"has=image",
		"sort_by=timestamp",
		"sort_order=asc",
		"attachment_extension=png",
		"min_id=" + tools.Snowflake(after),
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %s in %s", want, raw)
		}
	}
	if strings.Contains(raw, "include_nsfw") || strings.Contains(raw, "supersecret") {
		t.Fatal(raw)
	}
	if calls[0].auth != "Bot supersecret.token" {
		t.Fatal(calls[0].auth)
	}
	if !strings.Contains(calls[1].url, "offset=25") {
		t.Fatal(calls[1].url)
	}
	if page.Total != 50 || len(page.Hits) != 30 {
		t.Fatalf("total %d hits %d", page.Total, len(page.Hits))
	}
	if page.Hits[0].GuildID != "42" || page.Hits[0].Author != "表示名" {
		t.Fatalf("%+v", page.Hits[0])
	}
}

func TestSearchTakesFirstHitWhenFlagMissing(t *testing.T) {
	body := `{"messages":[[{"id":"first","channel_id":"` + testChannel + `","content":"先","timestamp":"2026-12-08T01:00:00Z","author":{"username":"a","global_name":"花"}},{"id":"later","channel_id":"` + testChannel + `","content":"後","timestamp":"2026-12-08T09:00:00Z","author":{"username":"a"}}]],"total_results":1}`
	g := testSearch(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, body), nil
	})
	page, err := g.Search(context.Background(), "42", "7", tools.Query{ChannelID: testChannel})
	if err != nil || len(page.Hits) != 1 || page.Hits[0].MessageID != "first" {
		t.Fatalf("%v %+v", err, page.Hits)
	}
}

func TestSearchUsesHitFlag(t *testing.T) {
	body := `{"messages":[[{"id":"ctx","channel_id":"` + testChannel + `","content":"文","author":{"username":"a"}},{"id":"match","channel_id":"` + testChannel + `","content":"本","hit":true,"author":{"username":"a","global_name":"花"}}]],"total_results":1}`
	g := testSearch(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, body), nil
	})
	page, err := g.Search(context.Background(), "42", "7", tools.Query{ChannelID: testChannel, Limit: 1})
	if err != nil || len(page.Hits) != 1 || page.Hits[0].MessageID != "match" || page.Hits[0].Author != "花" {
		t.Fatalf("%v %+v", err, page.Hits)
	}
}

func TestSearchWaitsOnceOn202(t *testing.T) {
	n := 0
	var slept int
	g := testSearch(func(r *http.Request) (*http.Response, error) {
		n++
		if n == 1 {
			return jsonResponse(http.StatusAccepted, `{"code":110000,"message":"Index","documents_indexed":0,"retry_after":1}`), nil
		}
		return jsonResponse(http.StatusOK, pageBody(1, "m")), nil
	})
	g.Sleep = func(d time.Duration) {
		slept++
		if d != time.Second {
			t.Fatalf("wait %s", d)
		}
	}
	page, err := g.Search(context.Background(), "42", "7", tools.Query{Limit: 1})
	if err != nil || len(page.Hits) != 1 || slept != 1 || n != 2 {
		t.Fatalf("err %v hits %d slept %d calls %d", err, len(page.Hits), slept, n)
	}
}

func TestSearchSecond202IsFailure(t *testing.T) {
	n := 0
	slept := 0
	g := testSearch(func(r *http.Request) (*http.Response, error) {
		n++
		return jsonResponse(http.StatusAccepted, `{"retry_after":0}`), nil
	})
	g.Sleep = func(time.Duration) { slept++ }
	_, err := g.Search(context.Background(), "42", "7", tools.Query{Limit: 1})
	var se *tools.StatusError
	if err == nil || n != 2 || slept != 1 || !errors.As(err, &se) || se.Status != http.StatusAccepted {
		t.Fatalf("%v calls %d slept %d", err, n, slept)
	}
}

func TestSearchWaitsOnceOn429(t *testing.T) {
	n := 0
	slept := 0
	g := testSearch(func(r *http.Request) (*http.Response, error) {
		n++
		if n == 1 {
			resp := jsonResponse(http.StatusTooManyRequests, `{"retry_after":0.5,"message":"slow"}`)
			resp.Header.Set("Retry-After", "0.5")
			return resp, nil
		}
		return jsonResponse(http.StatusOK, pageBody(1, "m")), nil
	})
	g.Sleep = func(d time.Duration) {
		slept++
		if d != 500*time.Millisecond {
			t.Fatalf("wait %s", d)
		}
	}
	if _, err := g.Search(context.Background(), "42", "7", tools.Query{Limit: 1}); err != nil || slept != 1 {
		t.Fatalf("%v slept %d", err, slept)
	}
}

func TestSearchDeniedLogsStatusNotToken(t *testing.T) {
	g := testSearch(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusForbidden, `{"message":"Missing Permissions","code":50013} Bot supersecret.token`), nil
	})
	_, err := g.Search(context.Background(), "42", "7", tools.Query{Limit: 1})
	var se *tools.StatusError
	if !errors.As(err, &se) || se.Status != http.StatusForbidden {
		t.Fatal(err)
	}
	if strings.Contains(se.Snippet, "supersecret") || strings.Contains(se.Error(), "supersecret") {
		t.Fatal(se.Snippet)
	}
	if !strings.Contains(se.Snippet, "Missing Permissions") {
		t.Fatal(se.Snippet)
	}
}

func TestSearchKnownHiddenDoesNotCall(t *testing.T) {
	called := false
	g := testSearch(func(r *http.Request) (*http.Response, error) {
		called = true
		return jsonResponse(http.StatusOK, pageBody(1, "m")), nil
	})
	g.Perm = func(_, _ string) (bool, bool) { return false, true }
	_, err := g.Search(context.Background(), "42", "7", tools.Query{ChannelID: testChannel})
	if err != tools.ErrSearchHidden || called {
		t.Fatalf("%v called %v", err, called)
	}
}

func TestSearchUnknownPermissionStillCalls(t *testing.T) {
	called := false
	g := testSearch(func(r *http.Request) (*http.Response, error) {
		called = true
		return jsonResponse(http.StatusOK, pageBody(1, "m")), nil
	})
	g.Perm = func(_, _ string) (bool, bool) { return false, false }
	page, err := g.Search(context.Background(), "42", "7", tools.Query{ChannelID: testChannel, Limit: 1})
	if err != nil || !called || len(page.Hits) != 1 {
		t.Fatalf("%v called %v hits %d", err, called, len(page.Hits))
	}
}

func TestSearchSamplesAcrossOffsetCap(t *testing.T) {
	var offs []string
	g := testSearch(func(r *http.Request) (*http.Response, error) {
		off := r.URL.Query().Get("offset")
		if off == "" {
			off = "0"
		}
		offs = append(offs, off)
		return jsonResponse(http.StatusOK, pageBody(61186, "id"+off)), nil
	})
	g.Cap = 100
	page, err := g.Search(context.Background(), "42", "7", tools.Query{Sample: true, AuthorID: testAuthor, ChannelID: testChannel})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(offs, ",") != "0,3325,6650,9975" {
		t.Fatal(offs)
	}
	if page.Total != 61186 || len(page.Hits) != 100 {
		t.Fatalf("total %d hits %d", page.Total, len(page.Hits))
	}
}

func TestIdentifyIntentsIncludeMessageContent(t *testing.T) {
	got := IdentifyIntents()
	if got&discordgo.IntentMessageContent == 0 {
		t.Fatal("MESSAGE_CONTENT")
	}
	if got&discordgo.IntentsGuildMessages == 0 {
		t.Fatal("GUILD_MESSAGES")
	}
}

func TestChooseMemberPrefersNick(t *testing.T) {
	id, name, ok := chooseMember([]discordgo.Member{
		{Nick: "花", User: &discordgo.User{ID: "1", Username: "hana", GlobalName: "はな"}},
		{Nick: "他", User: &discordgo.User{ID: "2", Username: "member_d"}},
	}, "花")
	if !ok || id != "1" || name != "花" {
		t.Fatalf("%s %s %v", id, name, ok)
	}
	if _, _, ok := chooseMember([]discordgo.Member{
		{Nick: "花", User: &discordgo.User{ID: "1", Username: "a"}},
		{User: &discordgo.User{ID: "2", Username: "花"}},
	}, "花"); ok {
		t.Fatal("ambiguous")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testSearch(rt roundTrip) *GuildSearch {
	return &GuildSearch{
		Token: "Bot supersecret.token",
		HTTP:  &http.Client{Transport: rt},
		Cap:   25,
	}
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Status:        fmt.Sprintf("%d", status),
		Header:        make(http.Header),
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func pageBody(total int, id string) string {
	var b strings.Builder
	b.WriteString(`{"total_results":`)
	b.WriteString(fmt.Sprintf("%d", total))
	b.WriteString(`,"doing_deep_historical_index":false,"messages":[`)
	for i := 0; i < 25; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `[{"id":"%s-%d","channel_id":"%s","content":"本文","hit":true,"timestamp":"2026-12-08T09:00:00Z","author":{"username":"raw","global_name":"表示名"}}]`, id, i, testChannel)
	}
	b.WriteString(`]}`)
	return b.String()
}
