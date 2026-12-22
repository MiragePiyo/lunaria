package config

import (
	"testing"
	"time"
)

func TestParseSet(t *testing.T) {
	got := parseSet("111, 222\n333")
	if len(got) != 3 {
		t.Fatalf("len %d", len(got))
	}
	for _, id := range []string{"111", "222", "333"} {
		if _, ok := got[id]; !ok {
			t.Fatalf("missing %s", id)
		}
	}
}

func TestClampHistory(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", "t")
	t.Setenv("OPENCODE_API_KEY", "k")
	t.Setenv("OPENCODE_MODEL", "deepseek-v4.1-flash")
	t.Setenv("LUNARIA_HISTORY_LIMIT", "10000")
	t.Setenv("LUNARIA_SEARCH_HITS", "9999")
	t.Setenv("LUNARIA_MAX_TOOL_LOOPS", "9")
	t.Setenv("LUNARIA_GAP_SOFT_MINUTES", "30")
	t.Setenv("LUNARIA_GAP_HARD_MINUTES", "60")
	t.Setenv("LUNARIA_TOOLS", "off")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.HistoryLimit != 200 {
		t.Fatalf("history %d", c.HistoryLimit)
	}
	if c.SearchHits != 200 {
		t.Fatalf("search hits %d", c.SearchHits)
	}
	if c.MaxToolLoops != 6 {
		t.Fatalf("loops %d", c.MaxToolLoops)
	}
	if c.Tools || c.Router {
		t.Fatal("tools off should disable the router")
	}
	if c.GapHard != time.Hour || c.GapSoft != 30*time.Minute {
		t.Fatalf("gaps %s %s", c.GapSoft, c.GapHard)
	}
	if c.Model != "deepseek-v4.1-flash" {
		t.Fatalf("model %s", c.Model)
	}
	if c.MaxTokens != 16000 || c.LongTimeout != 180*time.Second || c.IdleTimeout != 30*time.Second || c.CFBRAccountID != "" || c.CFBRAPIToken != "" {
		t.Fatalf("caps %d account %q", c.MaxTokens, c.CFBRAccountID)
	}
	if c.TurnBudgetUSD != 0.02 || c.ThinkBudgetUSD != 0.01 || c.ThinkMaxTokens != 16000 || c.ExampleMinSim != 0.8 {
		t.Fatalf("budgets %v %v tokens %d", c.TurnBudgetUSD, c.ThinkBudgetUSD, c.ThinkMaxTokens)
	}
	if c.EffortRouter != "none" || c.EffortReply != "medium" || c.EffortTools != "medium" || c.EffortMemory != "low" {
		t.Fatalf("effort %s %s %s %s", c.EffortRouter, c.EffortReply, c.EffortTools, c.EffortMemory)
	}
	if c.RouterModel != "deepseek-v4.1-flash" || c.RouterFallbackModel != "deepseek-v4.1-flash" || c.RouterFallbackEffort != "low" {
		t.Fatalf("router %s %s %s", c.RouterModel, c.RouterFallbackModel, c.RouterFallbackEffort)
	}
	if !c.MemoryBatch || !c.Interject || c.MemoryBatchHour != 4 || c.MemoryBatchMinute != 0 || c.MemoryNoteCap != 8 {
		t.Fatalf("batch %+v", c)
	}
	if c.ContinueWindow != 3*time.Minute || c.ChannelContinueWindow != 90*time.Second || c.InterjectUserCap != 8 || c.MentionCooldown != 15*time.Minute {
		t.Fatalf("interject window %s channel %s cap %d cool %s", c.ContinueWindow, c.ChannelContinueWindow, c.InterjectUserCap, c.MentionCooldown)
	}
	if c.DecisionMode != "off" || c.DecisionModel != "gemini-decision-2" || c.DecisionMinConfidence != 0.7 {
		t.Fatalf("decision %s %s %v", c.DecisionMode, c.DecisionModel, c.DecisionMinConfidence)
	}
}

func TestMaxTokensClamp(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", "t")
	t.Setenv("OPENCODE_API_KEY", "k")
	t.Setenv("LUNARIA_MAX_TOKENS", "999999")
	t.Setenv("CF_BR_ACCOUNT_ID", "acct")
	t.Setenv("CF_BR_API_TOKEN", "secret")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxTokens != 32768 || c.CFBRAccountID != "acct" || c.CFBRAPIToken != "secret" {
		t.Fatalf("max %d", c.MaxTokens)
	}
}

func TestDecisionMode(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", "t")
	t.Setenv("OPENCODE_API_KEY", "k")
	t.Setenv("GOOGLE_STUDIO_APIKEY", "studio-key")
	t.Setenv("LUNARIA_DECISION_API_KEY", "old-key")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DecisionMode != "live" || c.DecisionAPIKey != "studio-key" || c.DecisionKeyDeprecated {
		t.Fatalf("%s deprecated %v", c.DecisionMode, c.DecisionKeyDeprecated)
	}
	t.Setenv("GOOGLE_STUDIO_APIKEY", "")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DecisionMode != "live" || c.DecisionAPIKey != "old-key" || !c.DecisionKeyDeprecated {
		t.Fatalf("alias %s deprecated %v", c.DecisionMode, c.DecisionKeyDeprecated)
	}
	t.Setenv("LUNARIA_DECISION_MODE", "shadow")
	t.Setenv("LUNARIA_DECISION_MIN_CONFIDENCE", "0.85")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DecisionMode != "shadow" || c.DecisionMinConfidence != 0.85 {
		t.Fatalf("%s %v", c.DecisionMode, c.DecisionMinConfidence)
	}
	t.Setenv("LUNARIA_DECISION_API_KEY", "")
	t.Setenv("LUNARIA_DECISION_MODE", "live")
	if _, err := Load(); err == nil {
		t.Fatal("live without a key")
	}
	t.Setenv("LUNARIA_DECISION_MODE", "sometimes")
	t.Setenv("GOOGLE_STUDIO_APIKEY", "studio-key")
	if _, err := Load(); err == nil {
		t.Fatal("bad mode")
	}
}

func TestUsageURLEmptyAndMistral(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", "t")
	t.Setenv("OPENCODE_API_KEY", "k")
	t.Setenv("OPENCODE_USAGE_URL", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.UsageURL != "" {
		t.Fatalf("empty usage url kept default: %q", c.UsageURL)
	}
	t.Setenv("OPENCODE_BASE_URL", "https://api.mistral.ai/v1")
	t.Setenv("OPENCODE_MODEL", "deepseek-v4-1-flash-1017")
	t.Setenv("OPENCODE_USAGE_URL", "https://opencode.ai/inference/go/v1/usage")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.UsageURL != "" {
		t.Fatalf("mistral kept opencode usage url: %q", c.UsageURL)
	}
	if c.OpenCodeBaseURL != "https://api.mistral.ai/v1" || c.Model != "deepseek-v4-1-flash-1017" {
		t.Fatalf("base %s model %s", c.OpenCodeBaseURL, c.Model)
	}
}

func TestEffortEnv(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", "t")
	t.Setenv("OPENCODE_API_KEY", "k")
	t.Setenv("LUNARIA_EFFORT_REPLY", "high")
	t.Setenv("LUNARIA_EFFORT_ROUTER", "")
	t.Setenv("LUNARIA_EFFORT_TOOLS", "nope")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid tools effort")
	}
	t.Setenv("LUNARIA_EFFORT_TOOLS", "max")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.EffortReply != "high" || c.EffortRouter != "" || c.EffortTools != "max" {
		t.Fatalf("%s %s %s", c.EffortReply, c.EffortRouter, c.EffortTools)
	}
}
