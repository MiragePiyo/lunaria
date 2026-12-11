package batch

import (
	"context"
	"time"
)

// DueDate reports the calendar day to summarize when now is at or after
// today's schedule. The day is yesterday in loc. Before the slot, due is false.
func DueDate(now time.Time, hour, min int) (time.Time, bool) {
	loc := now.Location()
	slot := time.Date(now.Year(), now.Month(), now.Day(), hour, min, 0, 0, loc)
	if now.Before(slot) {
		return time.Time{}, false
	}
	y, m, d := slot.AddDate(0, 0, -1).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc), true
}

// NextAt is the next schedule instant strictly after now, or today if now is earlier.
func NextAt(now time.Time, hour, min int) time.Time {
	loc := now.Location()
	slot := time.Date(now.Year(), now.Month(), now.Day(), hour, min, 0, 0, loc)
	if now.Before(slot) {
		return slot
	}
	return slot.AddDate(0, 0, 1)
}

// catchupDays is how many finished local days a start or a slot rechecks.
// Four days still includes 11/28 and 11/29 when the process comes back on 12/2.
const catchupDays = 4

// CatchupDays lists finished local days, oldest first.
// After today's slot the newest day is yesterday. Before the slot it is the day before yesterday.
func CatchupDays(now time.Time, hour, min int) []time.Time {
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	end := today.AddDate(0, 0, -1)
	slot := time.Date(now.Year(), now.Month(), now.Day(), hour, min, 0, 0, loc)
	if now.Before(slot) {
		end = end.AddDate(0, 0, -1)
	}
	days := make([]time.Time, 0, catchupDays)
	for i := catchupDays - 1; i >= 0; i-- {
		days = append(days, end.AddDate(0, 0, -i))
	}
	return days
}

// Loop runs the recent finished days on startup, then at each local slot.
// The job must be safe to run twice for the same day.
func Loop(ctx context.Context, loc *time.Location, hour, min int, run func(context.Context, time.Time)) {
	if loc == nil {
		loc = time.UTC
	}
	if run == nil {
		return
	}
	fire := func() {
		for _, day := range CatchupDays(time.Now().In(loc), hour, min) {
			rctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			run(rctx, day)
			cancel()
		}
	}
	fire()
	for {
		next := NextAt(time.Now().In(loc), hour, min)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			fire()
		}
	}
}
