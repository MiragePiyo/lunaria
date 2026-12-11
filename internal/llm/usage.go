package llm

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// Snapshot is a cached read of the Go usage meters.
type Snapshot struct {
	RollingPercent int
	RollingLimited bool
	WeeklyLimited  bool
	MonthlyLimited bool
	Fetched        time.Time
	Err            error
}

// HeavyAllowed reports whether window and task calls should still run.
// The design stops those once the 5-hour meter is over the cutoff.
func (s Snapshot) HeavyAllowed(cutoff int) bool {
	if s.Err != nil || s.RollingLimited || s.WeeklyLimited || s.MonthlyLimited {
		if s.Err != nil {
			return true
		}
		return false
	}
	if cutoff <= 0 {
		cutoff = 50
	}
	return s.RollingPercent <= cutoff
}

// ChatAllowed is false only when a meter is already exhausted.
// A failed usage lookup still allows the chat call.
func (s Snapshot) ChatAllowed() bool {
	if s.Err != nil {
		return true
	}
	return !s.RollingLimited && !s.WeeklyLimited && !s.MonthlyLimited
}

// ParseUsage reads the Go usage endpoint body.
func ParseUsage(body []byte) (Snapshot, error) {
	var wire struct {
		Usage struct {
			Rolling meter `json:"rolling"`
			Weekly  meter `json:"weekly"`
			Monthly meter `json:"monthly"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{
		RollingPercent: wire.Usage.Rolling.Percent,
		RollingLimited: wire.Usage.Rolling.limited(),
		WeeklyLimited:  wire.Usage.Weekly.limited(),
		MonthlyLimited: wire.Usage.Monthly.limited(),
	}, nil
}

type meter struct {
	Status  string `json:"status"`
	Percent int    `json:"percent"`
}

func (m meter) limited() bool {
	return m.Status == "rate-limited" || m.Percent >= 100
}

// UsageGate caches the usage endpoint for a short time.
type UsageGate struct {
	URL       string
	APIKey    string
	UserAgent string
	HTTP      *http.Client
	TTL       time.Duration

	mu   sync.Mutex
	last Snapshot
}

// Current returns the latest snapshot, refreshing when the cache is old.
func (g *UsageGate) Current(ctx context.Context) Snapshot {
	if g == nil || g.URL == "" {
		return Snapshot{Err: nil}
	}
	ttl := g.TTL
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.last.Fetched.IsZero() && time.Since(g.last.Fetched) < ttl {
		return g.last
	}
	snap, err := g.fetch(ctx)
	if err != nil {
		slog.Warn("usage lookup failed", "err", err)
		snap.Err = err
	}
	snap.Fetched = time.Now()
	g.last = snap
	return snap
}

func (g *UsageGate) fetch(ctx context.Context) (Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.URL, nil)
	if err != nil {
		return Snapshot{}, err
	}
	req.Header.Set("Authorization", "Bearer "+g.APIKey)
	req.Header.Set("Accept", "application/json")
	ua := g.UserAgent
	if ua == "" {
		ua = "lunaria-bot/1.0"
	}
	req.Header.Set("User-Agent", ua)
	client := g.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Snapshot{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Snapshot{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Snapshot{}, &StatusError{Code: resp.StatusCode}
	}
	return ParseUsage(body)
}
