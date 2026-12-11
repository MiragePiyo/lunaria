// Package ratelimit counts daily replies in Japan local time.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter enforces per-user and global daily caps. The day rolls over at
// midnight in the provided location.
type Limiter struct {
	UserCap   int
	GlobalCap int
	Loc       *time.Location

	mu     sync.Mutex
	day    string
	users  map[string]int
	global int
}

// Allow reports whether userID may take another reply today and, if so,
// consumes one slot.
func (l *Limiter) Allow(userID string, now time.Time) bool {
	if l == nil {
		return true
	}
	loc := l.Loc
	if loc == nil {
		loc = time.UTC
	}
	day := now.In(loc).Format("2006-01-02")
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.day != day {
		l.day = day
		l.users = map[string]int{}
		l.global = 0
	}
	if l.GlobalCap > 0 && l.global >= l.GlobalCap {
		return false
	}
	if l.UserCap > 0 && l.users[userID] >= l.UserCap {
		return false
	}
	l.users[userID]++
	l.global++
	return true
}
