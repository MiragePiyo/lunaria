// Package render turns self-contained HTML into a PNG with Cloudflare Browser Rendering.
package render

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	maxHTML    = 400_000
	viewportW  = 900
	viewportH  = 320
	scale      = 2
	rootSel    = "#ln-root"
	maxPNG     = 8 << 20
	shotWait   = 30 * time.Second
	gotoWaitMS = 25000
)

// ErrNotConfigured はアカウントかトークンが空のとき。
var ErrNotConfigured = errors.New("browser rendering is not configured")

// Client calls the screenshot endpoint. The token is never written to logs by this package.
type Client struct {
	AccountID string
	Token     string
	HTTP      *http.Client
	Endpoint  string
}

// New returns a client. Empty credentials still return a client; Screenshot fails closed.
func New(accountID, token string) *Client {
	return &Client{
		AccountID: strings.TrimSpace(accountID),
		Token:     strings.TrimSpace(token),
	}
}

type shotBody struct {
	HTML              string         `json:"html"`
	Selector          string         `json:"selector"`
	Viewport          viewport       `json:"viewport"`
	ScreenshotOptions shotOpts       `json:"screenshotOptions"`
	GotoOptions       map[string]any `json:"gotoOptions"`
}

type viewport struct {
	Width             int `json:"width"`
	Height            int `json:"height"`
	DeviceScaleFactor int `json:"deviceScaleFactor"`
}

type shotOpts struct {
	Type     string `json:"type"`
	Encoding string `json:"encoding"`
}

// Screenshot posts the HTML and returns PNG bytes. It does not touch the disk.
func (c *Client) Screenshot(ctx context.Context, html string) ([]byte, error) {
	if c == nil || c.AccountID == "" || c.Token == "" {
		return nil, ErrNotConfigured
	}
	if len(html) > maxHTML {
		return nil, errors.New("html too large")
	}
	ctx, cancel := context.WithTimeout(ctx, shotWait)
	defer cancel()
	png, status, err := c.once(ctx, html)
	if status == http.StatusTooManyRequests {
		png, _, err = c.once(ctx, html)
	}
	return png, err
}

func (c *Client) once(ctx context.Context, html string) ([]byte, int, error) {
	payload, err := json.Marshal(shotBody{
		HTML:              prepareHTML(html),
		Selector:          rootSel,
		Viewport:          viewport{Width: viewportW, Height: viewportH, DeviceScaleFactor: scale},
		ScreenshotOptions: shotOpts{Type: "png", Encoding: "binary"},
		GotoOptions:       map[string]any{"waitUntil": "load", "timeout": gotoWaitMS},
	})
	if err != nil {
		return nil, 0, err
	}
	url := c.Endpoint
	if url == "" {
		url = "https://api.cloudflare.com/client/v4/accounts/" + c.AccountID + "/browser-rendering/screenshot"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "lunaria-bot/1.0")
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: shotWait}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPNG+1))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if len(body) > maxPNG {
		return nil, resp.StatusCode, errors.New("screenshot too large")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, resp.StatusCode, errors.New("browser rendering: 429")
	}
	if png, ok := asPNG(body); ok && resp.StatusCode < 300 {
		return png, resp.StatusCode, nil
	}
	if resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("browser rendering: %d", resp.StatusCode)
	}
	return nil, resp.StatusCode, errors.New("browser rendering: not a png")
}

func asPNG(body []byte) ([]byte, bool) {
	if bytes.HasPrefix(body, []byte("\x89PNG")) {
		return body, true
	}
	var wrap struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
	}
	if json.Unmarshal(body, &wrap) != nil || !wrap.Success || len(wrap.Result) == 0 {
		return nil, false
	}
	var direct string
	if json.Unmarshal(wrap.Result, &direct) == nil {
		if png, ok := decodePNG(direct); ok {
			return png, true
		}
	}
	var obj struct {
		Screenshot string `json:"screenshot"`
	}
	if json.Unmarshal(wrap.Result, &obj) == nil {
		if png, ok := decodePNG(obj.Screenshot); ok {
			return png, true
		}
	}
	return nil, false
}

func decodePNG(s string) ([]byte, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(s)
	}
	if err != nil || !bytes.HasPrefix(raw, []byte("\x89PNG")) {
		return nil, false
	}
	return raw, true
}
