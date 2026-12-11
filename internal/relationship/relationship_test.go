package relationship

import (
	"strconv"
	"strings"
	"testing"
)

func TestDerive(t *testing.T) {
	cases := []struct {
		name string
		in   Scores
		want Tier
	}{
		{"default", Scores{}, TierNormal},
		{"close", Scores{Affinity: 50, Trust: 70}, TierClose},
		{"dearest", Scores{Affinity: 75, Trust: 80}, TierDearest},
		{"affinity short of dearest", Scores{Affinity: 74, Trust: 80}, TierClose},
		{"trust short of dearest", Scores{Affinity: 75, Trust: 79}, TierClose},
		{"dearest aversion too high", Scores{Affinity: 75, Trust: 80, Aversion: 11}, TierClose},
		{"dearest exasperation too high", Scores{Affinity: 75, Trust: 80, Exasperation: 16}, TierClose},
		{"aversion wins over closeness", Scores{Affinity: 80, Trust: 90, Aversion: 60}, TierAverse},
		{"exasperation", Scores{Exasperation: 55, Affinity: 10, Trust: 40}, TierWary},
		{"cold affinity", Scores{Affinity: -30, Trust: 20}, TierWary},
		{"almost close but trust short", Scores{Affinity: 45, Trust: 59}, TierNormal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Derive(tc.in); got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
}

func TestAckAndDearestAddress(t *testing.T) {
	ackMu.Lock()
	ackLast = -1
	ackMu.Unlock()
	prev := ""
	seen := map[string]int{}
	for i := 0; i < 20; i++ {
		got := Ack(TierNormal)
		if !IsAck(got) {
			t.Fatalf("ack %q", got)
		}
		if i > 0 && got == prev {
			t.Fatalf("repeated %q", got)
		}
		seen[got]++
		prev = got
	}
	if len(seen) < 2 {
		t.Fatalf("only %v", seen)
	}
	text := Format(Person{Role: "発言者", ID: "9", Name: "太郎", Scores: Scores{Affinity: 90, Trust: 90, Nickname: "たろ"}})
	if !strings.Contains(text, "段階: 最親密") || !strings.Contains(text, "たろ、または太郎の呼び捨て。タメ口") {
		t.Fatalf("dearest guidance:\n%s", text)
	}
	if strings.Contains(text, "90") {
		t.Fatalf("score leaked:\n%s", text)
	}
}

func TestApplyClampsStepDailyAndBounds(t *testing.T) {
	cur := Scores{Affinity: 98, Trust: 10}
	next, applied, spent := Apply(cur, Delta{Affinity: 20, Trust: -9, Reason: "大きすぎる提案"}, Spent{})
	if applied.Affinity != 2 || next.Affinity != 100 {
		t.Fatalf("affinity next=%d applied=%d", next.Affinity, applied.Affinity)
	}
	if applied.Trust != -5 || next.Trust != 5 {
		t.Fatalf("trust next=%d applied=%d", next.Trust, applied.Trust)
	}
	if spent.Affinity != 2 || spent.Trust != 5 {
		t.Fatalf("spent %+v", spent)
	}

	// Daily budget already mostly used. A further +5 may only spend what remains.
	next, applied, spent = Apply(next, Delta{Affinity: 5, Trust: 5}, Spent{Affinity: 14, Trust: 15})
	if applied.Affinity != 0 || next.Affinity != 100 {
		t.Fatalf("over daily affinity %+v next %d", applied, next.Affinity)
	}
	if applied.Trust != 0 || spent.Trust != 15 {
		t.Fatalf("trust daily cap applied=%d spent=%d", applied.Trust, spent.Trust)
	}

	// Negative affinity stops at the floor, and the unused proposal is not spent.
	floored, applied, _ := Apply(Scores{Affinity: MinAffinity}, Delta{Affinity: -5}, Spent{})
	if floored.Affinity != MinAffinity || applied.Affinity != 0 {
		t.Fatalf("floor %+v %+v", floored, applied)
	}
}

func TestFormatOmitsNumbers(t *testing.T) {
	text := Format(
		Person{Role: "発言者", ID: "1", Name: "太郎", Scores: Scores{Affinity: 47, Trust: 80, Impression: "夜更かししがち", Nickname: "たろ"}},
		Person{Role: "宛先", ID: "1", Name: "太郎", Scores: Scores{Affinity: 47, Trust: 80}},
		Person{Role: "宛先", ID: "2", Name: "花子", Scores: Scores{Aversion: 70}},
	)
	if strings.Count(text, "発言者 太郎") != 1 {
		t.Fatalf("speaker duplicated:\n%s", text)
	}
	if !strings.Contains(text, "段階: 親密") || !strings.Contains(text, "夜更かししがち") || !strings.Contains(text, "たろ") {
		t.Fatalf("missing guidance:\n%s", text)
	}
	if !strings.Contains(text, "花子さんで固定") {
		t.Fatalf("averse address:\n%s", text)
	}
	for _, n := range []int{47, 80, 70} {
		if strings.Contains(text, strconv.Itoa(n)) {
			t.Fatalf("score %d leaked:\n%s", n, text)
		}
	}
}
