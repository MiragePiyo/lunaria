package budget

import (
	"testing"
	"time"

	"github.com/MiragePiyo/lunaria/internal/llm"
)

func TestFreeModelDoesNotSpend(t *testing.T) {
	l := &Ledger{Turn: 0.02, Daily: 0.50, InPerM: 1, OutPerM: 1, Loc: time.UTC}
	l.BeginTurn()
	l.Charge("tool", "hy4-flash-free", llm.Usage{PromptTokens: 100000, CompletionTokens: 100000})
	if !l.Allow("tool") {
		t.Fatal("free model blocked the day")
	}
}

func TestThinkRaisesTurnCap(t *testing.T) {
	l := &Ledger{Turn: 0.02, Think: 0.01, InPerM: 0, OutPerM: 1000, Loc: time.UTC}
	l.BeginTurn()
	l.Charge("reply", "deepseek-v4.1-flash", llm.Usage{CompletionTokens: 25})
	if l.Allow("reply") {
		t.Fatal("turn cap should stop a normal call")
	}
	if !l.Allow("think") {
		t.Fatal("think budget should raise the turn cap")
	}
	l.Charge("think", "deepseek-v4.1-flash", llm.Usage{CompletionTokens: 10})
	if l.Allow("think") {
		t.Fatal("think cap should stop the next think call")
	}
}

func TestThinkBudgetCovers16kOutput(t *testing.T) {
	// 16000 tokens at $0.28/Mtok is $0.00448, inside the $0.01 think allowance.
	l := &Ledger{Turn: 0.02, Think: 0.01, OutPerM: 0.28, Loc: time.UTC}
	l.BeginTurn()
	l.Charge("reply", "deepseek-v4.1-flash", llm.Usage{CompletionTokens: 72000})
	if l.Allow("reply") {
		t.Fatal("normal turn cap should be spent")
	}
	if !l.Allow("think") {
		t.Fatal("think allowance should still be open")
	}
	l.Charge("think", "deepseek-v4.1-flash", llm.Usage{CompletionTokens: 16000})
	if !l.Allow("think") {
		t.Fatal("16000 output tokens should fit in the think allowance")
	}
}

func TestTurnAndDailyCaps(t *testing.T) {
	l := &Ledger{Turn: 0.02, Daily: 0.05, InPerM: 1000, OutPerM: 0, Loc: time.UTC}
	l.BeginTurn()
	l.Charge("tool", "deepseek-v4.1-flash", llm.Usage{PromptTokens: 60})
	if l.Allow("reply") {
		t.Fatal("turn budget should stop the next call")
	}
	l.BeginTurn()
	if !l.Allow("reply") {
		t.Fatal("new turn should reset the turn total")
	}
	if l.Allow("tool") {
		t.Fatal("daily tool budget should still be spent")
	}
}
