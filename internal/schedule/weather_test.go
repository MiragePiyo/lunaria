package schedule

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRainUsesTodayPopOnly(t *testing.T) {
	today := time.Date(2026, 11, 29, 7, 0, 0, 0, tokyo)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "370000"):
			_, _ = w.Write([]byte(popJSON("香川県", today, "60", "10")))
		case strings.Contains(r.URL.Path, "130000"):
			_, _ = w.Write([]byte(popJSON("東京都", today, "20", "90")))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	w := &Weather{
		Base: srv.URL + "/",
		Now:  func() time.Time { return today },
		Lookup: func(name string) (Office, bool) {
			switch name {
			case "香川":
				return Office{Code: "370000", Label: "香川", Needles: []string{"香川"}}, true
			case "東京":
				return Office{Code: "130000", Label: "東京", Needles: []string{"東京"}}, true
			default:
				return Office{}, false
			}
		},
	}
	note, speak, err := w.Check(ctx(), "weather", []byte(`{"places":["香川","東京"],"min_pop":50}`))
	if err != nil || !speak {
		t.Fatalf("speak %v %s %v", speak, note, err)
	}
	if !strings.Contains(note, "香川 60%") || strings.Contains(note, "東京") || strings.Contains(note, "90") {
		t.Fatalf("note %s", note)
	}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(popJSON("香川県", today, "30", "80")))
	}))
	defer srv2.Close()
	w.Base = srv2.URL + "/"
	note, speak, err = w.Check(ctx(), "weather", []byte(`{"places":["香川"],"min_pop":50}`))
	if err != nil || speak || note != "" {
		t.Fatalf("quiet day %v %s %v", speak, note, err)
	}
}

func TestAlwaysUsesForecastFacts(t *testing.T) {
	w := &Weather{
		Facts: func(_ context.Context, place string) (string, bool) {
			if place == "沖ノ鳥島" {
				return "沖ノ鳥島 くもり 26度", true
			}
			return "", false
		},
	}
	note, speak, err := w.Check(ctx(), "weather", []byte(`{"places":["沖ノ鳥島"],"condition":"always"}`))
	if err != nil || !speak || note != "沖ノ鳥島 くもり 26度" {
		t.Fatalf("always %v %q %v", speak, note, err)
	}
	if strings.Contains(note, "%") {
		t.Fatal(note)
	}
	_, speak, err = w.Check(ctx(), "weather", []byte(`{"places":["存在しない島"],"condition":"always"}`))
	if err == nil || speak {
		t.Fatalf("missing fact speak %v err %v", speak, err)
	}
	rain := &Weather{
		Facts: func(_ context.Context, place string) (string, bool) {
			return place + " 雨 20度", true
		},
		Now: func() time.Time { return time.Date(2026, 11, 29, 7, 0, 0, 0, tokyo) },
		Lookup: func(name string) (Office, bool) {
			return Office{}, false
		},
	}
	note, speak, err = rain.Check(ctx(), "weather", []byte(`{"places":["香川"],"condition":"rain","min_pop":50}`))
	if err == nil || speak || note != "" {
		t.Fatalf("rain without pop %v %q %v", speak, note, err)
	}
}

func TestRainFetchFailureStaysQuiet(t *testing.T) {
	w := &Weather{
		Base: "http://127.0.0.1:1/",
		Now:  func() time.Time { return time.Date(2026, 11, 29, 7, 0, 0, 0, tokyo) },
		Lookup: func(name string) (Office, bool) {
			return Office{Code: "370000", Label: name, Needles: []string{name}}, true
		},
	}
	_, speak, err := w.Check(ctx(), "weather", []byte(`{"places":["香川"],"min_pop":50}`))
	if err == nil || speak {
		t.Fatalf("speak %v err %v", speak, err)
	}
}

func popJSON(area string, today time.Time, todayPop, tomorrowPop string) string {
	day := today.Format("2006-01-02")
	next := today.AddDate(0, 0, 1).Format("2006-01-02")
	return `[{"timeSeries":[{"timeDefines":["` + day + `T06:00:00+09:00","` + next + `T06:00:00+09:00"],"areas":[{"area":{"name":"` + area + `"},"pops":["` + todayPop + `","` + tomorrowPop + `"]}]}]}]`
}

func ctx() context.Context { return context.Background() }
