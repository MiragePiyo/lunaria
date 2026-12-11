package text

import "testing"

func TestStripMetaLeakDropsPostedJSON(t *testing.T) {
	samples := []string{
		`{"mode":"reply","addressee_name":"miragepiyo","reactions":[]} いや、正しくはこうです / 落ち着いて、JSON 一つだけ出します`,
		`{"mode":"reply","addressee_name":"member_c","reactions":[]} いや、余計なものを混ぜてました、正しくは一つだけです`,
	}
	for _, s := range samples {
		if got := StripMetaLeak(s); got != "" {
			t.Fatalf("kept %q from %q", got, s)
		}
		if !LooksLikeMetaLeak(s) {
			t.Fatalf("not a leak %q", s)
		}
	}
	kept := StripMetaLeak("あたしがやる\n" + samples[0])
	if kept != "あたしがやる" {
		t.Fatalf("speech %q", kept)
	}
}
