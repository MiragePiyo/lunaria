package text

import (
	"strings"
	"testing"
)

func TestChunkPlainNewline(t *testing.T) {
	parts := Chunk("12345\n67890\nabc", 10)
	if len(parts) < 2 {
		t.Fatalf("%#v", parts)
	}
	for _, p := range parts {
		if len([]rune(p)) > 10 {
			t.Fatalf("over: %q", p)
		}
	}
	if parts[0] != "12345\n" {
		t.Fatalf("first %q", parts[0])
	}
}

func TestChunkKeepsShortFence(t *testing.T) {
	s := "前置き\n```go\nfmt.Println(1)\n```\nあと"
	parts := Chunk(s, 80)
	if len(parts) != 1 || parts[0] != s {
		t.Fatalf("%#v", parts)
	}
}

func TestChunkSplitsBeforeFence(t *testing.T) {
	fence := "```go\n" + strings.Repeat("y", 30) + "\n```\n"
	s := "hello\n" + fence
	parts := Chunk(s, 40)
	if len(parts) < 2 {
		t.Fatalf("%#v", parts)
	}
	if strings.Contains(parts[0], "```") {
		t.Fatalf("fence started in a short chunk: %#v", parts)
	}
	if !strings.HasPrefix(parts[1], "```go\n") {
		t.Fatalf("next %q", parts[1])
	}
	for _, p := range parts {
		if len([]rune(p)) > 40 {
			t.Fatalf("len %d %q", len([]rune(p)), p)
		}
	}
}

func TestChunkReopensLongFence(t *testing.T) {
	body := "```go\n" + strings.Repeat("x", 100) + "\n```"
	parts := Chunk(body, 40)
	if len(parts) < 2 {
		t.Fatalf("%#v", parts)
	}
	for i, p := range parts {
		if len([]rune(p)) > 40 {
			t.Fatalf("part %d len %d %q", i, len([]rune(p)), p)
		}
		if strings.Count(p, "```") < 2 {
			t.Fatalf("fence not closed in %q", p)
		}
		if !strings.HasPrefix(p, "```go\n") && !strings.HasPrefix(p, "```go\r") {
			t.Fatalf("lang dropped: %q", p)
		}
	}
}
