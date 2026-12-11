package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeSettings struct {
	rows   map[string]json.RawMessage
	putErr error
	puts   int
}

func (f *fakeSettings) LoadSettings(context.Context) (map[string]json.RawMessage, error) {
	return f.rows, nil
}

func (f *fakeSettings) PutSetting(_ context.Context, key string, value any) error {
	f.puts++
	if f.putErr != nil {
		return f.putErr
	}
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if f.rows == nil {
		f.rows = map[string]json.RawMessage{}
	}
	f.rows[key] = b
	return nil
}

func TestCatalogMapsUnsupportedEffort(t *testing.T) {
	var saw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if v, ok := body["reasoning_effort"].(string); ok {
			saw = v
		} else {
			saw = ""
		}
		if body["model"] != "glm-5.3-flash" || saw != "high" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"model":"glm-5.3-flash","choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4.1-flash", HTTP: srv.Client()}
	store := &fakeSettings{}
	cat := NewCatalog(client, store, "deepseek-v4.1-flash", "deepseek-v4.1-flash", "low", "medium", "medium")
	if err := cat.Set(context.Background(), "reply", "glm-5.3-flash", "medium", true); err != nil {
		t.Fatal(err)
	}
	if saw != "high" {
		t.Fatalf("sent effort %q", saw)
	}
	desc := cat.Describe()
	if !strings.Contains(desc, "reply: glm-5.3-flash / high（指定 medium は非対応）") {
		t.Fatalf("describe:\n%s", desc)
	}
	if !strings.Contains(desc, "tools: deepseek-v4.1-flash / medium") {
		t.Fatalf("describe:\n%s", desc)
	}
	if store.puts != 1 {
		t.Fatalf("puts %d", store.puts)
	}
}

func TestCatalogKeepsOldWhenProbeFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()}
	store := &fakeSettings{}
	cat := NewCatalog(client, store, "deepseek-v4.1-flash", "deepseek-v4.1-flash", "low", "medium", "medium")
	err := cat.Set(context.Background(), "all", "nope-model", "low", true)
	var probe *ProbeError
	if !errors.As(err, &probe) {
		t.Fatalf("err %v", err)
	}
	model, effort := cat.Resolve("reply")
	if model != "deepseek-v4.1-flash" || effort != "medium" {
		t.Fatalf("model %s effort %s", model, effort)
	}
	if store.puts != 0 {
		t.Fatal("saved despite probe failure")
	}
}

func TestAPIEffortsOverrideBuiltin(t *testing.T) {
	var saw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-v4.1-flash","reasoning_options":[{"type":"effort","values":["low","high","max"]},{"type":"toggle"}]}]}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		saw, _ = body["reasoning_effort"].(string)
		_, _ = w.Write([]byte(`{"model":"deepseek-v4.1-flash","choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()}
	cat := NewCatalog(client, nil, "deepseek-v4.1-flash", "deepseek-v4.1-flash", "low", "medium", "medium")
	if err := cat.Set(context.Background(), "reply", "deepseek-v4.1-flash", "medium", true); err != nil {
		t.Fatal(err)
	}
	if saw != "high" {
		t.Fatalf("api options should replace the builtin table, sent %q", saw)
	}
	if !strings.Contains(cat.Describe(), "high（指定 medium は非対応）") {
		t.Fatalf("%s", cat.Describe())
	}
}

func TestParseModelListEfforts(t *testing.T) {
	raw := []byte(`{"data":[
	  {"id":"hy4-flash-free","reasoning_options":[{"type":"effort","values":["none","high"]}]},
	  {"id":"plain-model"}
	]}`)
	list, err := parseModelList(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || !list[0].Known || len(list[0].Efforts) != 2 || list[1].Known {
		t.Fatalf("%+v", list)
	}
}

func TestCatalogLoad(t *testing.T) {
	store := &fakeSettings{rows: map[string]json.RawMessage{
		"models": json.RawMessage(`{"reply":{"model":"glm-5.3-flash","effort":"max"},"tools":{"model":"","effort":""}}`),
	}}
	cat := NewCatalog(nil, store, "deepseek-v4.1-flash", "deepseek-v4.1-flash", "low", "medium", "medium")
	if err := cat.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	model, effort := cat.Resolve("reply")
	if model != "glm-5.3-flash" || effort != "max" {
		t.Fatalf("reply %s %s", model, effort)
	}
	model, effort = cat.Resolve("tool")
	if model != "deepseek-v4.1-flash" || effort != "medium" {
		t.Fatalf("tools %s %s", model, effort)
	}
	model, _ = cat.Resolve("window")
	if model != "deepseek-v4.1-flash" {
		t.Fatalf("window %s", model)
	}
}

func TestCatalogReplacesRetiredRouter(t *testing.T) {
	store := &fakeSettings{rows: map[string]json.RawMessage{
		"models": json.RawMessage(`{"router":{"model":"hy4-flash-free","effort":"none"}}`),
	}}
	cat := NewCatalog(nil, store, "deepseek-v4.1-flash", "hy4-flash-free", "none", "medium", "medium")
	if model, _ := cat.Resolve("router"); model != RetiredRouterModel {
		t.Fatalf("override %s", model)
	}
	if err := cat.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if model, effort := cat.Resolve("router"); model != DefaultRouterModel || effort != "none" {
		t.Fatalf("saved %s %s", model, effort)
	}
}
