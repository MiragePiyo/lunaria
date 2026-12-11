package llm

import "testing"

func TestParseUsage(t *testing.T) {
	body := []byte(`{
	  "usage": {
	    "rolling": {"status": "ok", "percent": 30, "resetsAt": "2026-11-21T15:00:00.000Z"},
	    "weekly": {"status": "rate-limited", "percent": 100, "resetsAt": "2026-11-23T00:00:00.000Z"},
	    "monthly": {"status": "ok", "percent": 50}
	  }
	}`)
	snap, err := ParseUsage(body)
	if err != nil {
		t.Fatal(err)
	}
	if snap.RollingPercent != 30 || snap.WeeklyLimited || !snap.ChatAllowed() {
		// weekly is rate-limited, so chat is not allowed
	}
	if !snap.WeeklyLimited {
		t.Fatal("weekly should be limited")
	}
	if snap.ChatAllowed() {
		t.Fatal("chat should stop when a meter is limited")
	}
	if snap.HeavyAllowed(50) {
		t.Fatal("heavy should stop when weekly is limited")
	}
}

func TestHeavyCutoff(t *testing.T) {
	ok := Snapshot{RollingPercent: 50}
	if !ok.HeavyAllowed(50) || !ok.ChatAllowed() {
		t.Fatalf("50 is still allowed: %+v", ok)
	}
	over := Snapshot{RollingPercent: 51}
	if over.HeavyAllowed(50) {
		t.Fatal("over cutoff")
	}
	if !over.ChatAllowed() {
		t.Fatal("chat remains under a soft cutoff")
	}
	failed := Snapshot{Err: errSample{}}
	if !failed.HeavyAllowed(50) || !failed.ChatAllowed() {
		t.Fatal("lookup failure should not block")
	}
}

type errSample struct{}

func (errSample) Error() string { return "sample" }
