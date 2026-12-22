package memory

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSaveImpressionPatchesExistingRow(t *testing.T) {
	var patched string
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "companion_relationships"):
			_, _ = w.Write([]byte(`[{"discord_id":"u1","affinity":12,"trust":20,"exasperation":3,"aversion":0,"impression":"前の印象","nickname":"はな","address":""}]`))
		case r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "companion_relationships"):
			b, _ := io.ReadAll(r.Body)
			patched = string(b)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	s := &Store{BaseURL: srv.URL, Key: "service", HTTP: srv.Client()}
	if err := s.SaveImpression(context.Background(), "u1", "花子", "からかってくる。少し呆れている"); err != nil {
		t.Fatal(err)
	}
	if patched == "" || !strings.Contains(patched, `"impression":"からかってくる。少し呆れている"`) {
		t.Fatalf("patch %s methods %#v", patched, methods)
	}
	if strings.Contains(patched, "affinity") || strings.Contains(patched, "nickname") {
		t.Fatalf("patch rewrote scores: %s", patched)
	}
}

func TestSaveImpressionInsertsMissingRow(t *testing.T) {
	var posted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		posted = append(posted, r.URL.Path+" "+string(b))
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	s := &Store{BaseURL: srv.URL, Key: "service", HTTP: srv.Client()}
	if err := s.SaveImpression(context.Background(), "u2", "次郎", "頼みごとが多い"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(posted, "\n")
	if !strings.Contains(joined, "companion_members") || !strings.Contains(joined, "companion_relationships") {
		t.Fatalf("inserts %s", joined)
	}
	if !strings.Contains(joined, `"impression":"頼みごとが多い"`) {
		t.Fatalf("impression missing %s", joined)
	}
}

func TestSaveImpressionRejectsEmpty(t *testing.T) {
	s := &Store{BaseURL: "http://example.invalid", Key: "service"}
	if err := s.SaveImpression(context.Background(), "u1", "花子", "  "); err == nil {
		t.Fatal("empty impression accepted")
	}
}

func TestListRelationEventsAndKnownRelations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "companion_relationship_events"):
			_, _ = w.Write([]byte(`[{"reason":"からかわれた","affinity_delta":0,"trust_delta":-1,"exasperation_delta":2,"aversion_delta":0}]`))
		case strings.Contains(r.URL.Path, "companion_relationships"):
			_, _ = w.Write([]byte(`[{"discord_id":"u1","affinity":47,"trust":80,"exasperation":0,"aversion":0,"impression":"からかってくる","nickname":"","address":""}]`))
		case strings.Contains(r.URL.Path, "companion_members"):
			_, _ = w.Write([]byte(`[{"discord_id":"u1","display_name":"花子"}]`))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	s := &Store{BaseURL: srv.URL, Key: "service", HTTP: srv.Client()}
	events, err := s.ListRelationEvents(context.Background(), "u1", 8)
	if err != nil || len(events) != 1 || events[0].Reason != "からかわれた" || events[0].Exasperation != 2 {
		t.Fatalf("events %#v %v", events, err)
	}
	known, err := s.ListKnownRelations(context.Background())
	if err != nil || len(known) != 1 || known[0].Name != "花子" || known[0].Scores.Impression != "からかってくる" {
		t.Fatalf("known %#v %v", known, err)
	}
	raw, _ := json.Marshal(known)
	if strings.Contains(string(raw), "service") {
		t.Fatal("store key leaked")
	}
}
