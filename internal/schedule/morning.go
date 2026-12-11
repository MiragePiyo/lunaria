package schedule

// MorningPlaces は朝の雨知らせを初めて置くときの地域。起動時に LUNARIA_MORNING_PLACES から入れる。
// 空なら朝の雨知らせは自動では置かない。置いたあとの地域は表の行が持つ。
var MorningPlaces []string

const morningPrompt = "朝の雨知らせ"

// MorningPrompt は朝の雨知らせの用件。起動時の再作成を避ける印にも使う。
func MorningPrompt() string { return morningPrompt }

const morningCron = "0 7 * * *"

// MorningDraft は毎朝 7:00 JST の雨知らせ。チャンネルが空なら作らない。
// オーナーの普通の予約として置く。起動のたびに作り直さない。
func MorningDraft(channelID string) (Draft, bool) {
	channelID = trim(channelID)
	if channelID == "" || len(MorningPlaces) == 0 {
		return Draft{}, false
	}
	base := Draft{
		ChannelID: channelID,
		MemberID:  OwnerID,
		Prompt:    morningPrompt,
		Cron:      morningCron,
		Timezone:  "Asia/Tokyo",
		Source:    "human",
	}
	draft, err := Materialize(Builtin(), Intent{
		Kind:      KindWeather,
		Places:    append([]string{}, MorningPlaces...),
		Condition: "rain",
		MinPop:    50,
		Subject:   morningPrompt,
	}, base)
	if err != nil {
		return Draft{}, false
	}
	draft.Prompt = morningPrompt
	return draft, true
}

func trim(s string) string {
	i := 0
	j := len(s)
	for i < j && (s[i] == ' ' || s[i] == '\n' || s[i] == '\t') {
		i++
	}
	for j > i && (s[j-1] == ' ' || s[j-1] == '\n' || s[j-1] == '\t') {
		j--
	}
	return s[i:j]
}
