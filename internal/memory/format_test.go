package memory

import "strings"
import "testing"

func TestFormatProfilesStableOrder(t *testing.T) {
	got := formatProfiles(
		[]member{{DiscordID: "2", DisplayName: "花子"}, {DiscordID: "1", DisplayName: "太郎"}},
		[]note{{MemberID: "1", Body: "夜更かしはしない"}, {MemberID: "2", Body: strings.Repeat("あ", 30)}},
		10,
	)
	taro := strings.Index(got, "太郎（1）")
	hanako := strings.Index(got, "花子（2）")
	if taro < 0 || hanako < 0 || taro > hanako {
		t.Fatalf("order:\n%s", got)
	}
	if !strings.Contains(got, "夜更かしはしない") {
		t.Fatal(got)
	}
	if !strings.Contains(got, "…") {
		t.Fatal("expected per-member cap")
	}
}
