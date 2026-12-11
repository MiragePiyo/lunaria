package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/internal/memory"
)

func TestRemindHandlerStoresShortTimers(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 11, 29, 15, 36, 0, 0, loc)
	var posts []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("apikey") != "service" {
			t.Errorf("apikey %s", r.Header.Get("apikey"))
		}
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "companion_reminders"):
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "companion_reminders"):
			raw, _ := io.ReadAll(r.Body)
			var row map[string]any
			if err := json.Unmarshal(raw, &row); err != nil {
				t.Fatal(err)
			}
			posts = append(posts, row)
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	store := &memory.Store{BaseURL: srv.URL, Key: "service", HTTP: srv.Client()}
	reg := &Registry{Remind: store, Now: func() time.Time { return now }, Loc: loc}
	ctx := WithCaller(context.Background(), Caller{AuthorID: "user-1", ChannelID: "chan-1", GuildID: "guild-1"})
	cases := []struct {
		text string
		wait time.Duration
	}{
		{"タイマー30秒", 30 * time.Second},
		{"じゃあ1分で", time.Minute},
		{"1分測って", time.Minute},
		{"30分後に声かけて", 30 * time.Minute},
	}
	for _, tc := range cases {
		out := reg.Run(ctx, "remind", `{"text":"`+tc.text+`"}`)
		if strings.Contains(out, "覚えられません") {
			t.Fatalf("%s -> %s", tc.text, out)
		}
		if !strings.Contains(out, "声かけ") {
			t.Fatalf("%s -> %s", tc.text, out)
		}
	}
	if len(posts) != len(cases) {
		t.Fatalf("posts %d", len(posts))
	}
	for i, tc := range cases {
		row := posts[i]
		if row["discord_id"] != "user-1" || row["channel_id"] != "chan-1" || row["guild_id"] != "guild-1" {
			t.Fatalf("row %#v", row)
		}
		at, err := time.Parse(time.RFC3339, row["fire_at"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if !at.Equal(now.Add(tc.wait).UTC()) {
			t.Fatalf("%s fire %s", tc.text, at)
		}
	}
	if out := reg.Run(ctx, "remind", `{"text":"5秒"}`); !strings.Contains(out, "覚えられません") {
		t.Fatalf("short %s", out)
	}
}

func TestWeatherHandlerUsesJMAThenFallback(t *testing.T) {
	jma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "lunaria-bot/1.0" {
			t.Errorf("ua %s", r.Header.Get("User-Agent"))
		}
		if strings.Contains(r.URL.Path, "270000") {
			_, _ = w.Write([]byte(`[{"timeSeries":[
				{"areas":[{"area":{"name":"大阪府"},"weathers":["晴れ　夜のはじめ頃　くもり"]}]},
				{"areas":[{"area":{"name":"大阪"},"temps":["18"]}]}
			]}]`))
			return
		}
		http.Error(w, "blocked", http.StatusForbidden)
	}))
	defer jma.Close()
	meteo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"current":{"temperature_2m":12.5,"weather_code":3}}`))
	}))
	defer meteo.Close()
	w := &Weather{Client: &http.Client{Transport: swapHosts(jma, meteo)}}
	reg := &Registry{Weather: w}
	out := reg.Run(context.Background(), "weather", `{"place":"大阪"}`)
	if out != "大阪は晴れ、18度よ" {
		t.Fatalf("osaka %s", out)
	}
	out = reg.Run(context.Background(), "weather", `{"place":""}`)
	if out != "東京はくもり、12.5度よ" {
		t.Fatalf("tokyo fallback %s", out)
	}
}

func TestRouteFastJapanese(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 11, 29, 15, 36, 0, 0, loc)
	cases := []struct {
		text string
		tool string
		frag string
	}{
		{"ルナリアちゃん、タイマー30秒", "remind", "タイマー30秒"},
		{"じゃあ1分で", "remind", "1分で"},
		{"1分測って", "remind", "1分測って"},
		{"30分後に声かけて", "remind", "30分後に声かけて"},
		{"天気は？", "weather", `"place":""`},
		{"大阪の天気", "weather", `"place":"大阪"`},
		{"青森の天気を教えて", "weather", `"place":"青森"`},
		{"東京都の天気", "weather", `"place":"東京"`},
	}
	for _, tc := range cases {
		tool, args, ok := RouteFast(tc.text, now, loc)
		if !ok || tool != tc.tool || !strings.Contains(string(args), tc.frag) {
			t.Fatalf("%s -> %s %s %v", tc.text, tool, args, ok)
		}
	}
	if _, _, ok := RouteFast("そのうちでいい", now, loc); ok {
		t.Fatal("vague reminder routed")
	}
	if _, _, ok := RouteFast("今日はいい天気だね", now, loc); ok {
		t.Fatal("chat routed as weather")
	}
}
