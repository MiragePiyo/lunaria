package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
	"time"
)

func TestJMAFixturesAllOffices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := strings.TrimSuffix(path.Base(r.URL.Path), ".json")
		raw, err := os.ReadFile("testdata/jma/" + code + ".json")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(raw)
	}))
	defer srv.Close()
	w := &Weather{Client: &http.Client{Transport: hostSwap("www.jma.go.jp", srv)}}
	for _, place := range places {
		fc, err := w.Report(context.Background(), place)
		if err != nil {
			t.Fatalf("%s %s %v", place.Name, place.Office, err)
		}
		if fc.Sky == "" || fc.Temp == "" || !strings.Contains(fc.Line(), place.Name) {
			t.Fatalf("%s %s line %q", place.Name, place.Office, fc.Line())
		}
	}
	aichi, _ := LookupPlace("愛知")
	fc, err := w.Report(context.Background(), aichi)
	if err != nil || !strings.Contains(fc.Line(), "西部") || !strings.Contains(fc.Line(), "東部") {
		t.Fatalf("aichi %q %v", fc.Line(), err)
	}
	nago, _ := LookupPlace("名古屋")
	fc, err = w.Report(context.Background(), nago)
	if err != nil || strings.Contains(fc.Line(), "東部") || !strings.Contains(fc.Line(), "名古屋") {
		t.Fatalf("nagoya %q %v", fc.Line(), err)
	}
}

func TestWeatherGeocodesUnknownPlace(t *testing.T) {
	var sawLang bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/search"):
			if r.URL.Query().Get("language") != "ja" {
				t.Errorf("language %s", r.URL.Query().Get("language"))
			}
			sawLang = true
			_, _ = w.Write([]byte(`{"results":[{"name":"Kuroishi","latitude":40.64,"longitude":140.59,"country_code":"JP"}]}`))
		case strings.Contains(r.URL.Path, "bosai"):
			t.Errorf("jma for a place without an office: %s", r.URL.Path)
		default:
			_, _ = w.Write([]byte(`{"current":{"temperature_2m":3.0,"weather_code":71}}`))
		}
	}))
	defer srv.Close()
	reg := &Registry{Weather: &Weather{Client: &http.Client{Transport: roundFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme = "http"
		r.URL.Host = strings.TrimPrefix(srv.URL, "http://")
		return http.DefaultTransport.RoundTrip(r)
	})}}}
	out := reg.Run(context.Background(), "weather", `{"place":"黒石"}`)
	if !sawLang || out != "黒石は雪、3度よ" {
		t.Fatalf("lang %v out %s", sawLang, out)
	}
}

func TestWeatherUnknownPlaceReply(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()
	reg := &Registry{Weather: &Weather{Client: &http.Client{Transport: roundFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme = "http"
		r.URL.Host = strings.TrimPrefix(srv.URL, "http://")
		return http.DefaultTransport.RoundTrip(r)
	})}}}
	out := reg.Run(context.Background(), "weather", `{"place":"架空市"}`)
	if out != unknownPlaceReply {
		t.Fatalf("run %s", out)
	}
	line, ok := reg.Try(context.Background(), "weather", []byte(`{"place":"架空市"}`))
	if !ok || line != unknownPlaceReply {
		t.Fatalf("try %s %v", line, ok)
	}
}

func TestGeocodeTimesOut(t *testing.T) {
	old := geoTimeout
	geoTimeout = 40 * time.Millisecond
	t.Cleanup(func() { geoTimeout = old })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	defer srv.Close()
	w := &Weather{Client: &http.Client{Transport: roundFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme = "http"
		r.URL.Host = strings.TrimPrefix(srv.URL, "http://")
		return http.DefaultTransport.RoundTrip(r)
	})}}
	start := time.Now()
	if _, ok := w.Geocode(context.Background(), "弘前"); ok {
		t.Fatal("geocode returned")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("timeout took %s", time.Since(start))
	}
}
