package llm

import "testing"

func TestAdjustEffort(t *testing.T) {
	hy4 := builtinEffort["hy4-flash-free"]
	glm := builtinEffort["glm-5.3-flash"]
	ds := builtinEffort["deepseek-v4.1-flash"]
	cases := []struct {
		name      string
		req       string
		supported []string
		known     bool
		want      string
		changed   bool
	}{
		{"hy4 low", "low", hy4, true, "none", true},
		{"hy4 medium", "medium", hy4, true, "high", true},
		{"hy4 max", "max", hy4, true, "high", true},
		{"hy4 high", "high", hy4, true, "high", false},
		{"glm none", "none", glm, true, "low", true},
		{"glm medium", "medium", glm, true, "high", true},
		{"glm max", "max", glm, true, "max", false},
		{"deepseek medium", "medium", ds, true, "medium", false},
		{"unknown", "medium", nil, false, "medium", false},
		{"omit request", "", hy4, true, "", false},
		{"empty options", "low", nil, true, "", true},
	}
	for _, tc := range cases {
		got, changed := AdjustEffort(tc.req, tc.supported, tc.known)
		if got != tc.want || changed != tc.changed {
			t.Fatalf("%s: got %q changed %v", tc.name, got, changed)
		}
	}
}

func TestParseEffort(t *testing.T) {
	if v, ok := ParseEffort(" HIGH "); !ok || v != "high" {
		t.Fatalf("%q %v", v, ok)
	}
	if _, ok := ParseEffort("omit"); ok {
		t.Fatal("omit is not an env value")
	}
	if v, ok := ParseEffort(""); !ok || v != "" {
		t.Fatal("empty should omit")
	}
}

func TestShiftEffort(t *testing.T) {
	cases := []struct {
		cur   string
		delta int
		want  string
	}{
		{"low", 1, "medium"},
		{"medium", 1, "high"},
		{"max", 1, "max"},
		{"high", -1, "medium"},
		{"none", -1, "none"},
		{"", 1, "high"},
		{"", -1, "low"},
		{"low", 0, "low"},
		{"weird", 1, "weird"},
	}
	for _, tc := range cases {
		if got := ShiftEffort(tc.cur, tc.delta); got != tc.want {
			t.Fatalf("ShiftEffort(%q, %d) = %q, want %q", tc.cur, tc.delta, got, tc.want)
		}
	}
}
