package ratelimit

import (
	"testing"
	"time"
)

func TestDailyCapsAndReset(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	l := &Limiter{UserCap: 2, GlobalCap: 3, Loc: loc}
	now := time.Date(2026, 11, 29, 14, 0, 0, 0, loc)
	if !l.Allow("a", now) || !l.Allow("a", now) {
		t.Fatal("first two should pass")
	}
	if l.Allow("a", now) {
		t.Fatal("user cap")
	}
	if !l.Allow("b", now) {
		t.Fatal("other user still has room in the global cap")
	}
	if l.Allow("c", now) {
		t.Fatal("global cap")
	}
	next := time.Date(2026, 11, 30, 0, 1, 0, 0, loc)
	if !l.Allow("a", next) {
		t.Fatal("cap should reset at midnight JST")
	}
}
