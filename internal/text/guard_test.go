package text

import "testing"

func TestGuardDropsDSML(t *testing.T) {
	raw := "調べるね\n<｜DSML｜tool_calls>\n<｜DSML｜invoke name=\"web_search\">"
	out, leak := Guard(raw)
	if !leak || out != "" {
		t.Fatalf("leak=%v out=%q", leak, out)
	}
	plain := "今日は晴れだよ"
	out, leak = Guard(plain)
	if leak || out != plain {
		t.Fatalf("plain leak=%v out=%q", leak, out)
	}
}

func TestGuardMasksSecrets(t *testing.T) {
	raw := "鍵は sk-abcdefghijklmnopqrstuvwxyz だよ"
	out, leak := Guard(raw)
	if leak || stringsContains(out, "sk-abc") || !stringsContains(out, "***") {
		t.Fatalf("out %q leak %v", out, leak)
	}
}

func stringsContains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || (len(s) > 0 && contains(s, sub)))
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
