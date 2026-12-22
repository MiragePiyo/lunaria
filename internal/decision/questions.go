package decision

import (
	"strings"
	"unicode/utf8"
)

// Questions is the single batch scored for every incoming message.
// Instructions are Japanese and name the decision themselves.
// The model does not see the map keys.
func Questions() map[string]Question {
	noul := func(q, yes, no string) Question {
		return Question{
			Type:         "noul",
			Instructions: q,
			Criteria: map[string]string{
				"true_description":  yes,
				"false_description": no,
			},
		}
	}
	return map[string]Question{
		"interject": noul(
			"ルナリアはこの発言に返事するべきか。入り方が continuation のときは、直前のルナリアの返事の直後かどうかを見る。",
			"メンション、このボットへの返信、名前での呼びかけ、直前のルナリアの返事への短い続き。地名だけの返事（「じゃあ愛知で」）も、直前がルナリアの質問ならはい。入り方が continuation なら、やり直しの依頼、冗談への反応、会話の最中に三人称でルナリアをからかう・コメントする短い発言もはい。",
			"他の人同士の会話。名前が出ただけの噂や説明。話題が別の人に移った続き。ルナリアの話題でも人間に向けた質問。他のメンバー同士の無関係な横道の会話。迷ったらいいえ。",
		),
		"kind": {
			Type:         "choice",
			Instructions: "この発言へのルナリアの動きはどれか。雑談と依頼を分ける。",
			Criteria: map[string]string{
				"chat":  "雑談、相槌、感想、挨拶。道具も長い考察も要らない。",
				"task":  "検索、ページの取得、記憶の参照など道具が要るが、引数がこの文だけでは一つに決まらない依頼。",
				"fast":  "計算、天気、時間のわかる声かけ、直前の短い要約、候補から一つ選ぶ、タイマーや予約で、式や場所や時刻や原文がこの発言で足りている。",
				"think": "論理パズル、数学の証明、問題を解いてと頼まれている。",
			},
		},
		"intent_weather": noul(
			"天気を聞いているか。直前のルナリアが場所を聞いていて、今の文が地名だけ（「愛知で」「じゃあ愛知で」）のときもはい。",
			"天気予報、今の天気、場所を指定した天気、天気の続きで地名だけを返した。",
			"天気という言葉が感想や比喩だけ。場所の話だが天気ではない。",
		),
		"intent_search": noul(
			"過去の会話・リンク・発言を探す、またはネットで調べる必要があるか。天気、タイマー・リマインド、計算、要約は「いいえ」。事実の誤りを指摘されたときや、現実の参照・作品の元ネタを聞かれたときは、雑談に見えても調べる。",
			"過去ログ、リンク、誰かの発言を探す。今の文だけでは足りず、検索かネットが要る。事実の誤りを指摘された。現実の出来事、作品、出典、元ネタを聞かれた。ルナリアの直前の説明が間違っていると言われた。",
			"天気、タイマー、リマインド、計算、要約。調べずに答えられる雑談や相槌。",
		),
		"intent_remind": noul(
			"短い時間のあとに声をかけるタイマーの依頼か。",
			"秒や分後に声をかけて、タイマーを測って、という単発のremind。",
			"時刻を指定した予定や、毎日の定期。それは予約であってタイマーではない。",
		),
		"intent_schedule": noul(
			"時刻を指定した予約、毎朝・毎日・毎週・毎月・毎年の繰り返し、天気の定期連絡、予約の一覧・変更・取り消しか。",
			"何時に呼ぶ、明日の朝にリマインド、毎朝7時に知らせて、毎週月曜、予約を見せて、予約を変えて、予約を消して。",
			"数十秒後のタイマーだけ。雑談。",
		),
		"recall": noul(
			"返事に、この人の好みや過去の話など長い記憶の参照が要るか。",
			"誰かの好み、前にした約束、以前の話題を思い出さないと答えが薄くなる。",
			"相槌、計算、天気、タイマー、今の文だけで足りる返事。",
		),
		"scene": {
			Type:         "choice",
			Instructions: "この発言の場面はどれか。どれでもなければ none。",
			Criteria: map[string]string{
				"none":          "特別な場面ではない。",
				"self-intro":    "ルナリアの自己紹介を求めている。",
				"comfort":       "慰め、疲れ、落ち込み。",
				"teased":        "ルナリアがからかわれている。",
				"praised":       "ルナリアが褒められている、感謝されている。",
				"mediate-fight": "メンバー同士の言い合いを収めたい。",
				"greetings":     "朝や夜の挨拶。",
			},
		},
		"mood": {
			Type:         "choice",
			Instructions: "ルナリアへの態度はどれか。",
			Criteria: map[string]string{
				"neutral": "褒めても貶してもいない。",
				"praise":  "ルナリアを褒める、感謝する。",
				"insult":  "ルナリアを貶す、馬鹿にする、雑に当たる。",
			},
		},
	}
}

// Input is the compact state for one message. Recent is already a short log.
type Input struct {
	Kind    string
	Author  string
	Content string
	Recent  string
	PrevBot string
}

// State keeps the last 6 log lines, the current message, and a little context.
func State(in Input) string {
	var b strings.Builder
	b.WriteString("入り方: ")
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = "direct"
	}
	b.WriteString(kind)
	b.WriteString("\n発言者: ")
	b.WriteString(clip(in.Author, 40))
	b.WriteString("\n直前のルナリア: ")
	prev := strings.TrimSpace(in.PrevBot)
	if prev == "" {
		b.WriteString("（なし）")
	} else {
		b.WriteString(clip(prev, 160))
	}
	b.WriteString("\n直近:\n")
	lines := lastLines(in.Recent, 6)
	if lines == "" {
		b.WriteString("（なし）\n")
	} else {
		b.WriteString(lines)
		b.WriteByte('\n')
	}
	b.WriteString("今回: ")
	b.WriteString(clip(in.Content, 500))
	return b.String()
}

func lastLines(s string, n int) string {
	s = strings.TrimSpace(s)
	if s == "" || n <= 0 {
		return ""
	}
	parts := strings.Split(s, "\n")
	var lines []string
	for _, line := range parts {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lines = append(lines, clip(line, 160))
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
