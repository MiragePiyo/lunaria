package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWeatherFallsBackToOpenMeteo(t *testing.T) {
	jma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusBadGateway)
	}))
	defer jma.Close()
	meteo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "timezone=Asia%2FTokyo") && !strings.Contains(r.URL.RawQuery, "timezone=Asia/Tokyo") {
			t.Fatalf("timezone %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"current":{"temperature_2m":18.2,"weather_code":1}}`))
	}))
	defer meteo.Close()
	w := &Weather{Client: &http.Client{Transport: swapHosts(jma, meteo)}}
	place, _ := LookupPlace("大阪")
	fc, err := w.Report(context.Background(), place)
	if err != nil {
		t.Fatal(err)
	}
	if fc.Line() != "大阪は晴れ、18.2度よ" {
		t.Fatalf("%s", fc.Line())
	}
}

func TestWeatherReadsJMA(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "130000") && !strings.Contains(r.Host, "jma") && !strings.Contains(r.URL.String(), "forecast") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`[{"timeSeries":[{"areas":[{"area":{"name":"東京"},"weathers":["晴れ　朝晩くもり"],"temps":["22"]}]}]}]`))
	}))
	defer srv.Close()
	w := &Weather{Client: &http.Client{Transport: hostSwap("www.jma.go.jp", srv)}}
	place := DefaultPlace()
	fc, err := w.Report(context.Background(), place)
	if err != nil {
		t.Fatal(err)
	}
	if fc.Line() != "東京は晴れ、22度よ" {
		t.Fatalf("%s", fc.Line())
	}
	again, err := w.Report(context.Background(), place)
	if err != nil || again.Line() != fc.Line() {
		t.Fatalf("cache %v %s", err, again.Line())
	}
}

func TestForeignWeatherUsesLocalTimezone(t *testing.T) {
	meteo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "timezone=auto") {
			t.Fatalf("timezone %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"current":{"temperature_2m":4,"weather_code":3}}`))
	}))
	defer meteo.Close()
	w := &Weather{Client: &http.Client{Transport: hostSwap("api.open-meteo.com", meteo)}}
	fc, err := w.Report(context.Background(), Place{Name: "パリ", Country: "FR", Lat: 48.8, Lon: 2.3})
	if err != nil || !strings.Contains(fc.Line(), "パリ") {
		t.Fatalf("%v %s", err, fc.Line())
	}
}

func TestParseHome(t *testing.T) {
	name, ok := ParseHome("あたしの地域は大阪")
	if !ok || name != "大阪" {
		t.Fatalf("%q %v", name, ok)
	}
	if _, ok := ParseHome("今日はいい天気"); ok {
		t.Fatal("plain chat looked like a home")
	}
}

func swapHosts(jma, meteo *httptest.Server) http.RoundTripper {
	return roundFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme = "http"
		if strings.Contains(r.URL.Host, "jma.go.jp") {
			r.URL.Host = strings.TrimPrefix(jma.URL, "http://")
		} else {
			r.URL.Host = strings.TrimPrefix(meteo.URL, "http://")
		}
		return http.DefaultTransport.RoundTrip(r)
	})
}

func hostSwap(host string, srv *httptest.Server) http.RoundTripper {
	return roundFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		if r.URL.Host == host {
			r.URL.Scheme = "http"
			r.URL.Host = strings.TrimPrefix(srv.URL, "http://")
		}
		return http.DefaultTransport.RoundTrip(r)
	})
}

type roundFunc func(*http.Request) (*http.Response, error)

func (f roundFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
