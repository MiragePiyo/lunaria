package memory

import (
	"os"
	"strings"
	"testing"
)

func TestFormatStandingKeepsFocusAndShortOwner(t *testing.T) {
	long := strings.Repeat("あ", 400)
	got := formatStanding(
		[]member{
			{DiscordID: "u2", DisplayName: "花子"},
			{DiscordID: testOwnerID, DisplayName: "miragepiyo"},
			{DiscordID: "u9", DisplayName: "次郎"},
		},
		[]note{
			{MemberID: "u2", Body: "スプラが好き"},
			{MemberID: testOwnerID, Body: long},
			{MemberID: "u9", Body: "深夜アニメ"},
		},
		[]string{"u2"},
		standingRunes,
		testOwnerID,
		20,
	)
	if !strings.Contains(got, "花子（u2）") || !strings.Contains(got, "スプラが好き") {
		t.Fatalf("speaker missing\n%s", got)
	}
	if strings.Contains(got, "次郎") || strings.Contains(got, "深夜") {
		t.Fatalf("unfocused member leaked\n%s", got)
	}
	if !strings.Contains(got, "オーナー要約 miragepiyo") || !strings.Contains(got, "…") {
		t.Fatalf("owner summary\n%s", got)
	}
	if strings.Count(got, "あ") > 20 {
		t.Fatalf("owner not shortened: %d", strings.Count(got, "あ"))
	}
}

func TestFormatRecallCapsAndSkipsSecrets(t *testing.T) {
	got := formatRecall([]recallHit{
		{DisplayName: "member_a", Body: "淡い色の見た目が好き"},
		{DisplayName: "member_c", Body: "鍵は sk-abcdefghijklmnopqrstuvwxyz"},
		{MemberID: "u3", Body: "インディーゲーム"},
	})
	if !strings.Contains(got, "member_a: 淡い色") || !strings.Contains(got, "u3: インディーゲーム") {
		t.Fatalf("%s", got)
	}
	if strings.Contains(got, "sk-") || strings.Contains(got, "member_c") {
		t.Fatalf("secret kept\n%s", got)
	}
}

func TestMemoryEmbeddingMigrationIsIdempotent(t *testing.T) {
	b, err := os.ReadFile("../../migrations/008_memory_embedding.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(b)
	for _, needle := range []string{
		"add column if not exists embedding extensions.vector(384)",
		"create index if not exists companion_memory_entries_embedding",
		"create or replace function public.match_companion_memory",
		"security definer",
		"scope = 'member'",
		"exclude_ids",
		"grant execute on function public.match_companion_memory",
		"to service_role",
		"revoke all on function public.match_companion_memory",
	} {
		if !strings.Contains(sql, needle) {
			t.Fatalf("missing %s", needle)
		}
	}
	if strings.Contains(sql, "delete from") || strings.Contains(sql, "truncate") {
		t.Fatal("migration must not remove rows")
	}
}
