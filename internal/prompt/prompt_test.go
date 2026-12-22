package prompt

import (
	"strings"
	"testing"
)

func TestAssembleStablePrefixOrder(t *testing.T) {
	got := Assemble(Inputs{
		Soul:        "SOUL_MARK",
		Identity:    "IDENTITY_MARK",
		Rules:       "RULES_MARK",
		Lore:        "LORE_MARK",
		Profiles:    "PROFILE_MARK",
		Daily:       "DAILY_MARK",
		Now:         "NOW_MARK",
		Transcript:  "[14:08 花子] 19時",
		Request:     "REQUEST_MARK",
		Relations:   "RELATION_MARK",
		Plan:        "PLAN_MARK",
		ToolResults: "TOOL_MARK",
	})
	order := []string{"## 人格", "SOUL_MARK", "## 身元", "IDENTITY_MARK", "## 規則", "RULES_MARK", "## 共有の記憶", "LORE_MARK", "## メンバー", "PROFILE_MARK", "## 直近の要約", "DAILY_MARK"}
	pos := 0
	for _, part := range order {
		i := strings.Index(got.System[pos:], part)
		if i < 0 {
			t.Fatalf("system missing %q after %d\n%s", part, pos, got.System)
		}
		pos += i + len(part)
	}
	for _, leak := range []string{"NOW_MARK", "REQUEST_MARK", "RELATION_MARK", "PLAN_MARK", "TOOL_MARK", "[14:08 花子]"} {
		if strings.Contains(got.System, leak) {
			t.Fatalf("volatile %q leaked into the prefix", leak)
		}
	}
	userOrder := []string{"## いま", "NOW_MARK", "## 会話", "[14:08 花子]", "## 今回", "REQUEST_MARK", "## 関係", "RELATION_MARK", "## 計画", "PLAN_MARK", "## ツール結果", "TOOL_MARK"}
	pos = 0
	for _, part := range userOrder {
		i := strings.Index(got.User[pos:], part)
		if i < 0 {
			t.Fatalf("user missing %q\n%s", part, got.User)
		}
		pos += i + len(part)
	}
	formatAt := strings.Index(got.User, FormatReminder)
	voiceAt := strings.Index(got.User, "## 口調の維持")
	if formatAt < 0 || voiceAt < formatAt {
		t.Fatalf("voice reminder should follow the format line:\n%s", got.User)
	}
	if !strings.Contains(got.User, "<<<meta>>>") || strings.Contains(got.User, "JSON オブジェクトだけ") || strings.Contains(got.User, "text 以外は Discord") {
		t.Fatalf("format reminder still uses the legacy JSON-only text field:\n%s", got.User)
	}
	if !strings.Contains(got.User, "一人称はあたし") || !strings.Contains(got.User, "何かお手伝いできることはありますか") || !strings.Contains(got.User, "〜んです？") {
		t.Fatalf("reminder missing:\n%s", got.User)
	}
	if !strings.Contains(got.User, "嫌いな人はいません") || !strings.Contains(got.User, "半角スペースで文をつながない") {
		t.Fatalf("voice reminder missing comparative or period guidance:\n%s", got.User)
	}
	if strings.Contains(got.User, "text はルナリア") || strings.Contains(got.User, "JSON の断片は text") {
		t.Fatalf("voice reminder still talks about a text field:\n%s", got.User)
	}
}

func TestEmptySectionsStayInOrder(t *testing.T) {
	got := Assemble(Inputs{Soul: "魂"})
	if !strings.Contains(got.System, "## 共有の記憶\n（なし）") {
		t.Fatalf("empty lore not stable:\n%s", got.System)
	}
	if strings.Contains(got.System, "## いま") {
		t.Fatal("clock belongs in the user message")
	}
	if !strings.Contains(got.System, "## 場") || !strings.Contains(got.System, "Asia/Tokyo") || !strings.Contains(got.System, "円") {
		t.Fatalf("locale missing:\n%s", got.System)
	}
}
