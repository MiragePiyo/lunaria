package prompts

import "strings"
import "testing"

func TestEmbeddedSoul(t *testing.T) {
	set, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(set.Identity, "**一人称**: あたし") {
		t.Fatal("identity missing first person")
	}
	if !strings.Contains(set.Soul, "# Soul") || !strings.Contains(set.Soul, "ツンデレ") || !strings.Contains(set.Soul, "最親密") {
		t.Fatal("soul missing the new persona")
	}
	if strings.Contains(set.Identity, "## 基本性格") {
		t.Fatal("identity should stop before the soul")
	}
	if !strings.Contains(set.Rules, "reply_to_index") || !strings.Contains(set.Rules, "雑談では道具を使わない") {
		t.Fatal("rules missing reply schema or tool rule")
	}
	if !strings.Contains(set.Rules, "<<<meta>>>") || strings.Contains(set.Rules, "は text に書かない") {
		t.Fatal("rules still describe the legacy text field")
	}
	if !strings.Contains(set.Rules, "/relation") || !strings.Contains(set.Identity, "/relation") {
		t.Fatal("missing self-system awareness for relation overrides")
	}
	if !strings.Contains(set.Rules, "本文の無いメンション") || !strings.Contains(set.Identity, "呼び方を変えない") {
		t.Fatal("missing bare-mention or naming consistency guidance")
	}
	if !strings.Contains(set.Rules, "嫌いな人はいません") || !strings.Contains(set.Identity, "嫌いな人はいません") {
		t.Fatal("missing comparative-answer guidance")
	}
	if !strings.Contains(set.Rules, "半角スペースで文をつながない") || strings.Contains(set.Rules, "文の区切りは改行か空白にする") {
		t.Fatal("period rule was not relaxed")
	}
	index := SkillIndex(set.Skills)
	if strings.Contains(index, "\n") || !strings.Contains(index, "calc=") || strings.Contains(index, "式か") {
		t.Fatalf("skill index should be one line without bodies: %s", index)
	}
	if strings.Contains(index, "html=") || strings.Contains(index, "--ln-bg") {
		t.Fatalf("html skill should stay out of the chat index: %s", index)
	}
	if !strings.Contains(HTMLBody(set.Skills), "--ln-bg: #F7F6F2") || !strings.Contains(HTMLBody(set.Skills), "三日月モチーフ") {
		t.Fatal("html skill body missing")
	}
	if !strings.Contains(set.Soul, "決まりなんだから") {
		t.Fatal("soul missing the usual refusal ending")
	}
	if strings.Contains(set.Soul, "休みなよ") || strings.Contains(set.Soul, "寝ちゃいなよ") {
		t.Fatal("imperative sample still in soul")
	}
	for _, hit := range []string{"丸投げ", "なさい"} {
		if strings.Contains(set.Rules, hit) || strings.Contains(set.Identity, hit) {
			t.Fatalf("%s leaked into rules or identity", hit)
		}
	}
	if strings.Count(set.Soul, "なさい") != 2 || !strings.Contains(set.Soul, "命令形「〜なさい」「〜なさいよ」") {
		t.Fatalf("なさい should stay only in the ban line, count=%d", strings.Count(set.Soul, "なさい"))
	}
	if strings.Contains(set.Soul, "## 出だし") || strings.Contains(set.Rules, "## 出だし") || strings.Contains(set.Identity, "## 出だし") {
		t.Fatal("opening rule should live only in the self-intro scene")
	}
	if strings.Contains(set.Soul, "みなさんこんにちは") || strings.Contains(set.Soul, "無理しないのが一番よ") {
		t.Fatal("scene examples should leave soul")
	}
	for _, name := range SceneNames {
		if strings.TrimSpace(set.Scenes[name]) == "" {
			t.Fatalf("missing scene %s", name)
		}
	}
}

func TestSelfIntroScene(t *testing.T) {
	set, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	body := set.Scene("self-intro")
	if strings.Count(set.Soul, "ルナリア、みんなに自己紹介して") != 0 {
		t.Fatal("self-intro example still in soul")
	}
	cases := []struct {
		input    string
		category string
		opening  string
	}{
		{"ルナリア、みんなに自己紹介して", "出だし・全体への挨拶", "みなさんこんにちは！"},
		{"ルナリア、自己紹介して", "出だし・引き受け", "いいわよ"},
		{"ルナリアって何？", "出だし・からかい", "気になるの？"},
	}
	for _, tc := range cases {
		if strings.Count(body, tc.input) != 1 {
			t.Fatalf("%s count=%d", tc.input, strings.Count(body, tc.input))
		}
		block := exampleBlock(body, "**"+tc.category+"**")
		if !strings.Contains(block, "ユーザー: "+tc.input) || !strings.Contains(block, tc.opening) || !strings.Contains(block, "あたし") {
			t.Fatalf("%s block:\n%s", tc.category, block)
		}
		if strings.Contains(block, "。") || strings.Contains(block, "んです？") || strings.Contains(block, "なさい") {
			t.Fatalf("%s breaks tone:\n%s", tc.category, block)
		}
	}
	for _, needle := range []string{"チャンネル全体", "今話している相手", "指示や依頼", "自分のことを聞く質問", "三人称", "しょうがないわね"} {
		if strings.Count(body, needle) != 1 {
			t.Fatalf("%s count=%d\n%s", needle, strings.Count(body, needle), body)
		}
	}
	if set.Scene("none") != "" || set.Scene("unknown") != "" {
		t.Fatal("unknown scene should stay empty")
	}
	if !strings.Contains(set.Scene("comfort"), "無理しないのが一番よ") {
		t.Fatal("comfort scene missing the tired example")
	}
}

func exampleBlock(soul, heading string) string {
	i := strings.Index(soul, heading)
	if i < 0 {
		return ""
	}
	rest := soul[i+len(heading):]
	if j := strings.Index(rest, "\n**"); j >= 0 {
		return rest[:j]
	}
	if j := strings.Index(rest, "\n## "); j >= 0 {
		return rest[:j]
	}
	return rest
}
