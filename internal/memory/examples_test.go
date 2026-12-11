package memory

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestSimilarExamplesFailOpenAndShortSkip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusBadGateway)
	}))
	defer srv.Close()
	s := &Store{BaseURL: srv.URL, Key: "service", HTTP: srv.Client()}
	if _, err := s.SimilarExamples(context.Background(), "ルナリアって何者なの"); err == nil {
		t.Fatal("embed failure should surface so the caller can skip examples")
	}
	block, err := s.SimilarExamples(context.Background(), "短い")
	if err != nil || block != "" {
		t.Fatalf("short query block=%q err=%v", block, err)
	}
	block, err = s.SimilarExamples(context.Background(), "鍵は sk-abcdefghijklmnopqrstuvwxyz だよ")
	if err != nil || block != "" {
		t.Fatalf("secret query block=%q err=%v", block, err)
	}
}

func TestFormatLikedSkipsEmpty(t *testing.T) {
	got := formatLiked([]exampleHit{{Reply: "  "}, {Context: []ExampleLine{{Author: "花子", Text: "自己紹介して"}}, Reply: "いいわよ"}})
	if !strings.Contains(got, "感じだけ合わせ") || !strings.Contains(got, "いいわよ") || strings.Contains(got, "bad") {
		t.Fatalf("%s", got)
	}
}

func TestExamplesMigrationLocksServiceRole(t *testing.T) {
	b, err := os.ReadFile("../../supabase/migrations/lunaria_006_examples.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(b)
	for _, needle := range []string{
		"companion_examples",
		"message_id text not null unique",
		"embedding extensions.vector(384)",
		"label in ('good', 'bad')",
		"enable row level security",
		"revoke all on public.companion_examples from anon, authenticated",
		"grant select, insert, update, delete on public.companion_examples",
		"to service_role",
		"create extension if not exists vector",
		"security definer",
		"label = 'good'",
		"match_companion_examples",
		"revoke all on function public.match_companion_examples",
		"from public, anon, authenticated",
	} {
		if !strings.Contains(sql, needle) {
			t.Fatalf("migration missing %s", needle)
		}
	}
}
