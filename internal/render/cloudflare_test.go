package render

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestScreenshotMissingEnv(t *testing.T) {
	c := New("", "")
	_, err := c.Screenshot(context.Background(), "<p>x</p>")
	if err != ErrNotConfigured {
		t.Fatal(err)
	}
	c = New("acct", "")
	if _, err = c.Screenshot(context.Background(), "<p>x</p>"); err != ErrNotConfigured {
		t.Fatal(err)
	}
}

func TestScreenshotPostsHTML(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfake")
	var got shotBody
	var rawBody []byte
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		rawBody, _ = io.ReadAll(r.Body)
		_ = json.Unmarshal(rawBody, &got)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer srv.Close()
	c := New("acct", "secret-token")
	c.Endpoint = srv.URL
	c.HTTP = srv.Client()
	out, err := c.Screenshot(context.Background(), "<html><body>hi</body></html>")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != string(png) {
		t.Fatalf("%q", out)
	}
	if auth != "Bearer secret-token" || !strings.Contains(got.HTML, "hi") || !strings.Contains(got.HTML, `id="ln-root"`) {
		t.Fatalf("auth %q html %q", auth, got.HTML)
	}
	if got.Selector != "#ln-root" || got.Viewport.Width != 900 || got.Viewport.Height != 320 || got.Viewport.DeviceScaleFactor != 2 {
		t.Fatalf("%s %+v", got.Selector, got.Viewport)
	}
	if got.ScreenshotOptions.Type != "png" || strings.Contains(string(rawBody), `"fullPage"`) {
		t.Fatalf("%s", rawBody)
	}
	if got.GotoOptions["waitUntil"] != "load" {
		t.Fatalf("%v", got.GotoOptions)
	}
}

func TestPrepareHTMLHugsRoot(t *testing.T) {
	got := prepareHTML("<p>ニュース</p>")
	if strings.Count(got, `id="ln-root"`) != 1 || !strings.Contains(got, "padding:24px") || !strings.Contains(got, "ニュース") {
		t.Fatalf("%s", got)
	}
	twice := prepareHTML(`<html><head></head><body><main id="ln-root"><p>x</p></main></body></html>`)
	if strings.Count(twice, `id="ln-root"`) != 1 || !strings.Contains(twice, "ln-shot") {
		t.Fatalf("%s", twice)
	}
	if strings.Contains(twice, `<div id="ln-root"><main`) {
		t.Fatal("wrapped an existing root")
	}
}

func TestScreenshotRetries429(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"success":false}`))
			return
		}
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nok"))
	}))
	defer srv.Close()
	c := New("acct", "tok")
	c.Endpoint = srv.URL
	c.HTTP = srv.Client()
	out, err := c.Screenshot(context.Background(), "<p>x</p>")
	if err != nil || !strings.HasPrefix(string(out), "\x89PNG") || n != 2 {
		t.Fatalf("err %v n %d %q", err, n, out)
	}
}

func TestScreenshotRejectsHugeHTML(t *testing.T) {
	c := New("acct", "tok")
	_, err := c.Screenshot(context.Background(), strings.Repeat("a", maxHTML+1))
	if err == nil || !strings.Contains(err.Error(), "large") {
		t.Fatal(err)
	}
}

func TestScreenshotDecodesBase64(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nb64")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":"` + base64.StdEncoding.EncodeToString(png) + `"}`))
	}))
	defer srv.Close()
	c := New("acct", "tok")
	c.Endpoint = srv.URL
	c.HTTP = srv.Client()
	out, err := c.Screenshot(context.Background(), "<p>x</p>")
	if err != nil || string(out) != string(png) {
		t.Fatalf("err %v %q", err, out)
	}
}
