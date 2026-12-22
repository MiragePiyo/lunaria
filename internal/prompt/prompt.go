// Package prompt builds the cached prefix and the volatile tail.
package prompt

import "strings"

// Inputs is everything the reply call needs. The first six fields are the
// stable prefix; the rest change on every turn.
type Inputs struct {
	Soul       string
	Identity   string
	Rules      string
	Lore       string
	Profiles   string
	Daily      string
	SkillIndex string

	Now         string
	Transcript  string
	Request     string
	Relations   string
	Plan        string
	ToolResults string
	Examples    string
}

// Messages is one system prompt and one user prompt.
type Messages struct {
	System string
	User   string
}

// Assemble puts soul, identity, rules, lore, profiles, and the daily summary
// first, in that order, so the provider can cache the prefix. The conversation
// window and the current request go in the user message.
func Assemble(in Inputs) Messages {
	var system strings.Builder
	writeSection(&system, "人格", in.Soul)
	writeSection(&system, "身元", in.Identity)
	writeSection(&system, "場", localeLine)
	writeSection(&system, "規則", in.Rules)
	writeSection(&system, "共有の記憶", in.Lore)
	writeSection(&system, "メンバー", in.Profiles)
	writeSection(&system, "直近の要約", in.Daily)
	if strings.TrimSpace(in.SkillIndex) != "" {
		writeSection(&system, "技能", in.SkillIndex)
	}

	var user strings.Builder
	writeSection(&user, "いま", in.Now)
	writeSection(&user, "会話", in.Transcript)
	writeSection(&user, "今回", in.Request)
	writeSection(&user, "関係", in.Relations)
	if strings.TrimSpace(in.Plan) != "" {
		writeSection(&user, "計画", in.Plan)
	}
	if strings.TrimSpace(in.ToolResults) != "" {
		writeSection(&user, "ツール結果", in.ToolResults)
	}
	if strings.TrimSpace(in.Examples) != "" {
		writeSection(&user, "好まれた返事", in.Examples)
	}
	user.WriteString(FormatReminder)
	user.WriteByte('\n')
	writeSection(&user, "口調の維持", voiceReminder)
	return Messages{System: system.String(), User: user.String()}
}

// FormatReminder は rules.md と同じ出力形式。台詞を先に書き、<<<meta>>> のあとにメタ JSON を1つ置く。
const FormatReminder = "先に台詞だけを書く。JSON の中に台詞を入れない。最後に空行、`<<<meta>>>` だけの行、その次にメタ情報の JSON を1つだけ。"

// localeLine は常に載せる。別の国を名指しされたら、道具も返事もそちらに従う。
const localeLine = "利用者は日本にいる。ニュース、天気、イベント、物価の既定は日本で、ニュースの検索語は日本語。時刻は日本時間（Asia/Tokyo）で、いまの日時も日本時間で渡される。金額は円。外貨はだいたいの目安にし、為替の正確な数字は作らない。単位はメートル法。別の国や通貨を指定されたらそちらに従う。"

// 安定プレフィックスの人格のあとに置き、出力形式の指示で口調が潰れないようにする。
const voiceReminder = `台詞はルナリア本人の言葉だけにする。一人称はあたし。汎用アシスタントの定型（「何かお手伝いできることはありますか」など）は使わない。育ちがよく人のいい、温かさのあるツンデレメイドとして、関係の段階に沿った口調で話す（親密以上はタメ口、通常は説明をです/ます・感情を柔らかく）。事務的な秘書にはしない。疑問の語尾「〜んです？」は使わない。上から目線の命令や決まった締めで終わらない。例文や過去の返事の文言はそのまま写さず、温度感だけ借りる。関係の数値もキー名も段階の名前も台詞に書かない。誰が嫌いか、誰がいちばん面倒か、のような比較を聞かれたら、「嫌いな人はいません」「みんな好きです」で逃げない。印象メモと最近の出来事から、軽い呆れやからかいへのツッコミで答える。本気の悪意や罵倒はしない。呆れ、照れ、少しむくれる、軽い押し返し、短いぼやきなど、感情の色を自然に出してよい。堅く同じ調子の説明文にはしない。行末の句点「。」はだいたい置かず、文の区切りは改行にする。半角スペースで文をつながない。長い説明の途中なら文中の「。」は使ってよい。返事は短く保ち、雑談は会話の流れに乗った自然な返しを優先する。自己紹介は求められたときだけで一度で済ませる。思考、タグ、JSON の断片は台詞に入れない。関連しそうな記憶は使えるときだけ一句添える。無理に使わない。記憶にない設定は作らない。呼び方は発言ヘッダの名前を会話のあいだ一貫して使い、他の人がチャットで別のあだ名を出しただけでは切り替えない。本文の無いメンションだけなら、直近の流れで誰が何を言ったかを見てから返す。`

func writeSection(b *strings.Builder, title, body string) {
	b.WriteString("## ")
	b.WriteString(title)
	b.WriteByte('\n')
	body = strings.TrimSpace(body)
	if body == "" {
		b.WriteString("（なし）\n\n")
		return
	}
	b.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
}
