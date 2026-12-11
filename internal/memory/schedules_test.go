package memory

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/internal/schedule"
)

func TestScheduleMigrationIsIdempotent(t *testing.T) {
	b, err := os.ReadFile("../../migrations/009_schedules.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(b)
	for _, needle := range []string{
		"begin;",
		"commit;",
		"create table if not exists public.companion_schedules",
		"create index if not exists companion_schedules_due",
		"create unique index if not exists companion_schedules_one_system_check",
		"enable row level security",
		"revoke all on public.companion_schedules from anon, authenticated",
		"grant select, insert, update, delete on public.companion_schedules to service_role",
		"human",
		"member",
		"system",
	} {
		if !strings.Contains(sql, needle) {
			t.Fatalf("missing %s", needle)
		}
	}
	if strings.Contains(sql, "delete from") || strings.Contains(sql, "truncate") {
		t.Fatal("migration must not remove rows")
	}
}

func TestEnsureMorningRainLeavesExisting(t *testing.T) {
	var posted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[{"id":1}]`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		posted = string(body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	store := &Store{BaseURL: srv.URL, Key: "test", HTTP: srv.Client()}
	if err := store.EnsureMorningRain(context.Background(), "new"); err != nil {
		t.Fatal(err)
	}
	if posted != "" {
		t.Fatal(posted)
	}
}

func TestEnsureMorningRainSeedsOnce(t *testing.T) {
	var posted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		posted = string(body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	store := &Store{BaseURL: srv.URL, Key: "test", HTTP: srv.Client()}
	if err := store.EnsureMorningRain(context.Background(), "new"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(posted, `"channel_id":"new"`) || !strings.Contains(posted, schedule.MorningPrompt()) || !strings.Contains(posted, schedule.OwnerID) || !strings.Contains(posted, `"source":"human"`) {
		t.Fatal(posted)
	}
	if strings.Contains(posted, `"source":"system"`) {
		t.Fatal(posted)
	}
}

func TestScheduleMigrationsDoNotTouchRows(t *testing.T) {
	for _, name := range []string{"011_schedule_recurrence.sql", "012_schedule_spec.sql"} {
		b, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		sql := strings.ToLower(string(b))
		for _, bad := range []string{"update public", "insert into", "delete from", "truncate", "voice_sessions", "pinned_messages"} {
			if strings.Contains(sql, bad) {
				t.Fatalf("%s must not contain %q", name, bad)
			}
		}
	}
	b, err := os.ReadFile("../../migrations/012_schedule_spec.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"begin;", "commit;", "add column if not exists spec jsonb", "notify pgrst, 'reload schema'"} {
		if !strings.Contains(string(b), needle) {
			t.Fatalf("missing %s", needle)
		}
	}
}

func TestClaimScheduleRequiresSameNext(t *testing.T) {
	next := time.Date(2026, 11, 29, 21, 0, 0, 0, time.UTC)
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query().Get("next_run_at"))
		if r.URL.Query().Get("next_run_at") == "eq."+next.Format(time.RFC3339) {
			_, _ = w.Write([]byte(`[{"id":7}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	store := &Store{BaseURL: srv.URL, Key: "test", HTTP: srv.Client()}
	ok, err := store.ClaimSchedule(context.Background(), schedule.Row{ID: 7, NextRunAt: next}, next.Add(time.Hour))
	if err != nil || !ok {
		t.Fatalf("claim %v %v", ok, err)
	}
	raw := "2026-11-29T21:00:00.123456+00:00"
	ok, err = store.ClaimSchedule(context.Background(), schedule.Row{ID: 7, NextRaw: raw, NextRunAt: next}, next.Add(time.Hour))
	if err != nil || ok {
		t.Fatalf("raw claim %v %v queries %v", ok, err, queries)
	}
	if queries[1] != "eq."+raw {
		t.Fatalf("raw filter %q", queries[1])
	}
	ok, err = store.ClaimSchedule(context.Background(), schedule.Row{ID: 7, NextRunAt: next.Add(time.Minute)}, next.Add(time.Hour))
	if err != nil || ok {
		t.Fatalf("second claim %v %v queries %v", ok, err, queries)
	}
}
