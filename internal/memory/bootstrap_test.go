package memory

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAddBootstrapNotesOnlyInserts(t *testing.T) {
	var bodies []string
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if r.Method == http.MethodDelete {
			t.Fatal("bootstrap must not delete")
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	s := &Store{BaseURL: srv.URL, Key: "service", HTTP: srv.Client()}
	if err := s.AddBootstrapNotes(context.Background(), "u1", []string{"スプラが好き", "  "}); err != nil {
		t.Fatal(err)
	}
	inserts := 0
	for _, method := range methods {
		if method == "DELETE /rest/v1/companion_memory_entries" {
			t.Fatal("bootstrap must not delete")
		}
		if strings.HasPrefix(method, "POST /rest/v1/companion_memory_entries") {
			inserts++
		}
	}
	if inserts != 1 {
		t.Fatalf("methods %#v", methods)
	}
	var posted string
	for i, method := range methods {
		if strings.HasPrefix(method, "POST /rest/v1/companion_memory_entries") {
			posted = bodies[i]
		}
	}
	if !strings.Contains(posted, `"source":"bootstrap"`) || !strings.Contains(posted, `"scope":"member"`) || !strings.Contains(posted, `"member_id":"u1"`) || strings.Contains(posted, "candidate_applied") {
		t.Fatalf("body %s", posted)
	}
}

func TestBootstrapMigrationAddsSource(t *testing.T) {
	b, err := os.ReadFile("../../migrations/007_bootstrap_source.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(b)
	for _, needle := range []string{
		"source in ('human', 'auto', 'candidate_applied', 'bootstrap')",
		"companion_memory_entries",
		"drop constraint if exists companion_memory_entries_source_check",
	} {
		if !strings.Contains(sql, needle) {
			t.Fatalf("missing %s", needle)
		}
	}
	if strings.Contains(sql, "pg_get_constraintdef") || strings.Contains(sql, "ilike") {
		t.Fatal("constraint lookup must use the constraint name")
	}
	if strings.Contains(sql, "delete from") || strings.Contains(sql, "truncate") {
		t.Fatal("migration must not remove rows")
	}
}
