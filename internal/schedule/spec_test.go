package schedule

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPeriodBecomesNewline(t *testing.T) {
	now := time.Date(2026, 6, 1, 9, 0, 0, 0, tokyo)
	s := Spec{
		Kind:      KindReminder,
		Subject:   "水やり",
		RowID:     7,
		Templates: []string{"{subject}、まだでしょ。あたしが聞いてる"},
	}
	if got := s.Say("", now); got != "水やり、まだでしょ\nあたしが聞いてる" {
		t.Fatalf("mid %q", got)
	}
	s.Templates = []string{"{subject}、終わった。"}
	if got := s.Say("", now); got != "水やり、終わった" {
		t.Fatalf("trailing %q", got)
	}
	s.Templates = []string{"{subject}、終わった。 "}
	if got := s.Say("", now); got != "水やり、終わった" {
		t.Fatalf("trailing space %q", got)
	}

	got := sanitizeTemplates([]string{"まだでしょ。 あたしが。", "  ", "終わった。"}, "")
	if len(got) != 2 || got[0] != "まだでしょ\nあたしが" || got[1] != "終わった" {
		t.Fatalf("sanitize %#v", got)
	}
	got = sanitizeTemplates([]string{"まだでしょ。\n\nあたしが", "まだでしょ 。 あたし"}, "")
	if len(got) != 2 || got[0] != "まだでしょ\nあたしが" || got[1] != "まだでしょ\nあたし" {
		t.Fatalf("collapse %#v", got)
	}
}

func TestSanitizeTemplateCap(t *testing.T) {
	in := make([]string, 15)
	for i := range in {
		in[i] = fmt.Sprintf("水やりを聞いて%d", i+1)
	}
	out := sanitizeTemplates(in, "")
	if len(out) != maxTemplates || maxTemplates != 12 {
		t.Fatalf("cap %d max %d", len(out), maxTemplates)
	}
	if out[0] != "水やりを聞いて1" || out[11] != "水やりを聞いて12" {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(compileSystem, "4つから6つ") || !strings.Contains(compileSystem, "句点は付けない") {
		t.Fatal(compileSystem)
	}
	if strings.Contains(compileSystem, "ひな型を2つ") {
		t.Fatal(compileSystem)
	}
}

func TestPickDoesNotRepeatNextDay(t *testing.T) {
	const days = 60
	tmpls := make([]string, 5)
	for i := range tmpls {
		tmpls[i] = fmt.Sprintf("文%d", i)
	}
	s := Spec{Kind: KindReminder, Templates: tmpls, RowID: 42}
	start := time.Date(2026, 3, 1, 23, 30, 0, 0, tokyo)
	counts := map[string]int{}
	var prev string
	seq := make([]string, 0, days)
	for i := 0; i < days; i++ {
		day := start.AddDate(0, 0, i)
		got := s.Say("", day)
		morning := s.Say("", time.Date(day.Year(), day.Month(), day.Day(), 8, 0, 0, 0, tokyo))
		if got != morning {
			t.Fatalf("same day changed %q %q", got, morning)
		}
		again := s.Say("", day)
		if again != got {
			t.Fatalf("not stable %q %q", got, again)
		}
		if i > 0 && got == prev {
			t.Fatalf("day %d repeated %q", i, got)
		}
		prev = got
		counts[got]++
		seq = append(seq, got)
	}
	if len(counts) != len(tmpls) {
		t.Fatalf("spread %v", counts)
	}
	for k, c := range counts {
		if c < 4 {
			t.Fatalf("%s appeared %d times in %v", k, c, counts)
		}
	}
	other := s
	other.RowID = 99
	same := true
	for i := 0; i < days; i++ {
		if other.Say("", start.AddDate(0, 0, i)) != seq[i] {
			same = false
			break
		}
	}
	if same {
		t.Fatal("row id did not change the sequence")
	}

	s2 := Spec{Kind: KindReminder, Templates: []string{"甲", "乙"}, RowID: 3}
	prev = ""
	c2 := map[string]int{}
	for i := 0; i < days; i++ {
		got := s2.Say("", start.AddDate(0, 0, i))
		if i > 0 && got == prev {
			t.Fatalf("n=2 day %d repeated %q", i, got)
		}
		prev = got
		c2[got]++
	}
	if c2["甲"] < 15 || c2["乙"] < 15 {
		t.Fatalf("n=2 spread %v", c2)
	}

	one := Spec{Kind: KindReminder, Templates: []string{"一つ"}, RowID: 1}
	if one.Say("", start) != "一つ" {
		t.Fatal(one.Say("", start))
	}
}

func TestTemplateIndexStepsOnCollision(t *testing.T) {
	const n = 4
	stepped := 0
	start := time.Date(2026, 4, 1, 0, 0, 0, 0, tokyo)
	for id := int64(1); id <= 30; id++ {
		prev := templateIndex(id, start.AddDate(0, 0, -1), n)
		for i := 0; i < 30; i++ {
			day := start.AddDate(0, 0, i)
			idx := templateIndex(id, day, n)
			raw := hashIndex(id, localDate(day), n)
			if idx == prev {
				t.Fatalf("id %d day %s repeated %d", id, day.Format("2006-01-02"), idx)
			}
			if raw == prev {
				if idx != (raw+1)%n {
					t.Fatalf("id %d day %s raw %d prev %d idx %d", id, day.Format("2006-01-02"), raw, prev, idx)
				}
				stepped++
			} else if idx != raw {
				t.Fatalf("id %d day %s moved without collision raw %d idx %d", id, day.Format("2006-01-02"), raw, idx)
			}
			prev = idx
		}
	}
	if stepped == 0 {
		t.Fatal("no collision in sample")
	}
}

func TestSpecFromRowCarriesID(t *testing.T) {
	row := Row{
		ID:   18,
		Spec: []byte(`{"kind":"reminder","subject":"水やり","templates":["甲","乙"]}`),
	}
	spec := specFromRow(row)
	if spec.RowID != 18 {
		t.Fatalf("id %d", spec.RowID)
	}
	if strings.Contains(string(spec.bytes()), "RowID") {
		t.Fatalf("id leaked %s", spec.bytes())
	}
}
