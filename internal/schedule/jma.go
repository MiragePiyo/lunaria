package schedule

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

const userAgent = "lunaria-bot/1.0"

type hit struct {
	at   time.Time
	body []byte
}

// fetcher は気象庁への取得を30分覚え、User-Agent を付ける。
type fetcher struct {
	HTTP *http.Client
	Now  func() time.Time

	mu    sync.Mutex
	cache map[string]hit
}

func (f *fetcher) get(ctx context.Context, url string) ([]byte, error) {
	if f == nil {
		return nil, fmt.Errorf("forecast unavailable")
	}
	now := time.Now()
	if f.Now != nil {
		now = f.Now()
	}
	f.mu.Lock()
	if f.cache != nil {
		if prev, ok := f.cache[url]; ok && now.Sub(prev.at) < 30*time.Minute {
			body := prev.body
			f.mu.Unlock()
			return body, nil
		}
	}
	f.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	client := f.HTTP
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("forecast %s", resp.Status)
	}
	f.mu.Lock()
	if f.cache == nil {
		f.cache = map[string]hit{}
	}
	f.cache[url] = hit{at: now, body: body}
	f.mu.Unlock()
	return body, nil
}

// slotOpen は、今日のまだ終わっていない時間帯だけ真。過ぎた枠の降水確率は見ない。
func slotOpen(defines []string, i int, now time.Time) bool {
	if i < 0 || i >= len(defines) {
		return false
	}
	start, err := time.Parse(time.RFC3339, defines[i])
	if err != nil {
		return false
	}
	end := start.Add(6 * time.Hour)
	if i+1 < len(defines) {
		if next, err := time.Parse(time.RFC3339, defines[i+1]); err == nil && next.After(start) && next.Sub(start) <= 12*time.Hour {
			end = next
		}
	}
	if !end.After(now) {
		return false
	}
	sy, sm, sd := start.In(tokyo).Date()
	ny, nm, nd := now.In(tokyo).Date()
	return sy == ny && sm == nm && sd == nd
}

func clockSpan(start, end time.Time) string {
	return clockPart(start, false) + "〜" + clockPart(end, true)
}

func clockPart(t time.Time, end bool) string {
	t = t.In(tokyo)
	if end && t.Hour() == 0 && t.Minute() == 0 {
		return "24時"
	}
	if t.Minute() == 0 {
		return fmt.Sprintf("%d時", t.Hour())
	}
	return t.Format("15:04")
}
