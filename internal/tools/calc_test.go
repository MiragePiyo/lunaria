package tools

import "testing"

func TestEvalExprAndOp(t *testing.T) {
	got, ok := Eval("302+300")
	if !ok || got != "602" {
		t.Fatalf("expr %q %v", got, ok)
	}
	got, ok = Eval("add 302 300")
	if !ok || got != "602" {
		t.Fatalf("op %q %v", got, ok)
	}
	got, ok = Eval("sqrt(9)")
	if !ok || got != "3" {
		t.Fatalf("sqrt %q %v", got, ok)
	}
}

func TestEvalRejectsBuiltinsAndScripts(t *testing.T) {
	for _, raw := range []string{"now()", "len('ab')", "sprintf('%s', 'x')", "os.Exit(1)", "1; 2", ""} {
		if _, ok := Eval(raw); ok {
			t.Fatalf("accepted %q", raw)
		}
	}
}
