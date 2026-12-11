package budget

import (
	"strings"
	"sync"
	"time"

	"github.com/MiragePiyo/lunaria/internal/llm"
)

// Ledger は1ターンと、道具の1日の金額を見る。
type Ledger struct {
	Turn    float64
	Think   float64
	Daily   float64
	InPerM  float64
	OutPerM float64
	Loc     *time.Location

	mu        sync.Mutex
	day       string
	spentDay  float64
	spentTurn float64
}

// BeginTurn は新しい発言の累計をゼロに戻す。
func (l *Ledger) BeginTurn() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.spentTurn = 0
	l.roll(l.now())
}

// Allow は次のモデル呼び出しを出していいか。
func (l *Ledger) Allow(kind string) bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll(l.now())
	limit := l.Turn
	if kind == "think" && l.Turn > 0 && l.Think > 0 {
		limit += l.Think
	}
	if limit > 0 && l.spentTurn >= limit {
		return false
	}
	if kind == "tool" && l.Daily > 0 && l.spentDay >= l.Daily {
		return false
	}
	return true
}

// Charge は呼び出し後のトークンから足す。名前に free を含むモデルは0。
func (l *Ledger) Charge(kind, model string, usage llm.Usage) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cost := 0.0
	if !strings.Contains(strings.ToLower(model), "free") {
		cost = float64(usage.PromptTokens)/1e6*l.InPerM + float64(usage.CompletionTokens)/1e6*l.OutPerM
	}
	l.spentTurn += cost
	if kind == "tool" {
		l.spentDay += cost
	}
}

func (l *Ledger) now() time.Time {
	now := time.Now()
	if l.Loc != nil {
		return now.In(l.Loc)
	}
	return now
}

func (l *Ledger) roll(now time.Time) {
	day := now.Format("2006-01-02")
	if l.day != day {
		l.day = day
		l.spentDay = 0
	}
}
