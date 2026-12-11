package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebSearchDefaultsToJapan(t *testing.T) {
	var got map[string]any
	s := Search{APIKey: "k", HTTP: &http.Client{Transport: roundFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		got = nil
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		_, _ = rec.WriteString(`{"results":[{"title":"天気","url":"https://example.com","content":"晴れ"}]}`)
		return rec.Result(), nil
	})}}
	out, err := s.WebSearch(context.Background(), "今日のニュース", "")
	if err != nil || got["country"] != "japan" || got["query"] != "今日のニュース" {
		t.Fatalf("err %v body %#v out %s", err, got, out)
	}
	if _, err = s.WebSearch(context.Background(), "paris weather", "france"); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["country"]; ok {
		t.Fatalf("foreign boost %#v", got)
	}
}
