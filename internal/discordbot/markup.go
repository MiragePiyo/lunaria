package discordbot

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
)

// jst はタイムスタンプを読むときの基準。
var jst = time.FixedZone("JST", 9*3600)

// Look は受信した ID を、モデルが読める名前へ替える。
type Look struct {
	User    func(id string) (string, bool)
	Role    func(id string) (string, bool)
	Channel func(id string) (string, bool)
	Now     func() time.Time
}

// NameID は送信時に名前から引く人、チャンネル、絵文字。
type NameID struct {
	ID   string
	Name string
}

// Book はモデルが書いた @名前 #チャンネル :name: を Discord の記法に戻す。
type Book struct {
	Users    []NameID
	Prefer   map[string]struct{}
	Channels []NameID
	Emojis   []*discordgo.Emoji
}

var (
	reUserIn  = regexp.MustCompile(`<@!?(\d+)>`)
	reRoleIn  = regexp.MustCompile(`<@&(\d+)>`)
	reChanIn  = regexp.MustCompile(`<#(\d+)>`)
	reEmojiIn = regexp.MustCompile(`<a?:([A-Za-z0-9_~]+):\d+>`)
	reTimeIn  = regexp.MustCompile(`<t:(-?\d+)(?::([tTdDfFR]))?>`)
	reAtName  = regexp.MustCompile(`(^|[\s（(])@([^\s@#:<>,、。！？!?]{1,32})`)
	reHash    = regexp.MustCompile(`(^|[\s（(])#([^\s#<]{1,100})`)
	reShort   = regexp.MustCompile(`:([A-Za-z0-9_+\-]{1,32}):`)
)

// unicodeShort はクライアントだけが変換する短い符号。サーバー絵文字が無いときだけ使う。
var unicodeShort = map[string]string{
	"smile":            "😄",
	"joy":              "😂",
	"heart":            "❤️",
	"thumbsup":         "👍",
	"+1":               "👍",
	"thumbsdown":       "👎",
	"-1":               "👎",
	"wave":             "👋",
	"fire":             "🔥",
	"star":             "⭐",
	"warning":          "⚠️",
	"white_check_mark": "✅",
	"x":                "❌",
	"sob":              "😭",
	"thinking":         "🤔",
	"eyes":             "👀",
	"tada":             "🎉",
	"100":              "💯",
	"clap":             "👏",
	"pray":             "🙏",
	"sweat_smile":      "😅",
	"skull":            "💀",
	"ok_hand":          "👌",
}

// Render はモデルへ渡す前の本文。コードの中は触らない。名前が取れなければ印を残す。
func Render(text string, look Look) string {
	return outsideCode(text, func(s string) string {
		s = reUserIn.ReplaceAllStringFunc(s, func(raw string) string {
			id := reUserIn.FindStringSubmatch(raw)
			if len(id) != 2 || look.User == nil {
				return raw
			}
			name, ok := look.User(id[1])
			if !ok || strings.TrimSpace(name) == "" {
				return raw
			}
			return "@" + strings.TrimSpace(name)
		})
		s = reRoleIn.ReplaceAllStringFunc(s, func(raw string) string {
			id := reRoleIn.FindStringSubmatch(raw)
			if len(id) != 2 || look.Role == nil {
				return raw
			}
			name, ok := look.Role(id[1])
			if !ok || strings.TrimSpace(name) == "" {
				return raw
			}
			return "@" + strings.TrimSpace(name)
		})
		s = reChanIn.ReplaceAllStringFunc(s, func(raw string) string {
			id := reChanIn.FindStringSubmatch(raw)
			if len(id) != 2 || look.Channel == nil {
				return raw
			}
			name, ok := look.Channel(id[1])
			if !ok || strings.TrimSpace(name) == "" {
				return raw
			}
			return "#" + strings.TrimSpace(name)
		})
		s = reEmojiIn.ReplaceAllString(s, ":$1:")
		s = reTimeIn.ReplaceAllStringFunc(s, func(raw string) string {
			m := reTimeIn.FindStringSubmatch(raw)
			if len(m) < 2 {
				return raw
			}
			var unix int64
			if _, err := fmt.Sscan(m[1], &unix); err != nil {
				return raw
			}
			style := "f"
			if len(m) > 2 && m[2] != "" {
				style = m[2]
			}
			return formatStamp(unix, style, look.Now)
		})
		return s
	})
}

// Dress は投稿前の本文。コードの中は触らない。決まらない名前はそのまま残す。
func Dress(text string, book Book) string {
	return outsideCode(text, func(s string) string {
		s = replaceShortcodes(s, func(name string) (string, bool) {
			if e := findEmoji(book.Emojis, name); e != nil {
				return e.MessageFormat(), true
			}
			if u, ok := unicodeShort[strings.ToLower(name)]; ok {
				return u, true
			}
			return "", false
		})
		s = reHash.ReplaceAllStringFunc(s, func(raw string) string {
			m := reHash.FindStringSubmatch(raw)
			if len(m) != 3 {
				return raw
			}
			ch, ok := pickName(m[2], book.Channels, nil)
			if !ok {
				return raw
			}
			return m[1] + (&discordgo.Channel{ID: ch.ID}).Mention()
		})
		s = reAtName.ReplaceAllStringFunc(s, func(raw string) string {
			m := reAtName.FindStringSubmatch(raw)
			if len(m) != 3 {
				return raw
			}
			if strings.EqualFold(m[2], "everyone") || strings.EqualFold(m[2], "here") {
				return raw
			}
			who, ok := pickName(m[2], book.Users, book.Prefer)
			if !ok {
				return raw
			}
			return m[1] + (&discordgo.User{ID: who.ID}).Mention()
		})
		return s
	})
}

func findEmoji(emojis []*discordgo.Emoji, name string) *discordgo.Emoji {
	var hit *discordgo.Emoji
	for _, e := range emojis {
		if e == nil || e.ID == "" || !strings.EqualFold(e.Name, name) {
			continue
		}
		if e.Available || hit == nil {
			hit = e
			if e.Available {
				return e
			}
		}
	}
	return hit
}

func pickName(name string, list []NameID, prefer map[string]struct{}) (NameID, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return NameID{}, false
	}
	seen := map[string]struct{}{}
	var hits []NameID
	for _, item := range list {
		if item.ID == "" || !strings.EqualFold(strings.TrimSpace(item.Name), name) {
			continue
		}
		if _, ok := seen[item.ID]; ok {
			continue
		}
		seen[item.ID] = struct{}{}
		hits = append(hits, item)
	}
	if len(hits) == 1 {
		return hits[0], true
	}
	if len(hits) < 2 || len(prefer) == 0 {
		return NameID{}, false
	}
	var chosen []NameID
	for _, hit := range hits {
		if _, ok := prefer[hit.ID]; ok {
			chosen = append(chosen, hit)
		}
	}
	if len(chosen) == 1 {
		return chosen[0], true
	}
	return NameID{}, false
}

func replaceShortcodes(s string, fn func(name string) (string, bool)) string {
	locs := reShort.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, loc := range locs {
		start, end := loc[0], loc[1]
		if start > 0 && (s[start-1] == '<' || (s[start-1] == 'a' && start >= 2 && s[start-2] == '<')) {
			continue
		}
		repl, ok := fn(s[loc[2]:loc[3]])
		if !ok {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString(repl)
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

func formatStamp(unix int64, style string, now func() time.Time) string {
	at := time.Unix(unix, 0).In(jst)
	switch style {
	case "t":
		return at.Format("15:04")
	case "T":
		return at.Format("15:04:05")
	case "d":
		return at.Format("2006/01/02")
	case "D":
		return at.Format("2006年1月2日")
	case "F":
		return at.Format("2006年1月2日 15:04 JST")
	case "R":
		if now == nil {
			now = time.Now
		}
		return relative(at, now().In(jst))
	default:
		return at.Format("2006/01/02 15:04 JST")
	}
}

func relative(at, now time.Time) string {
	d := now.Sub(at)
	future := d < 0
	if future {
		d = -d
	}
	var n int
	var unit string
	switch {
	case d < time.Minute:
		return "たった今"
	case d < time.Hour:
		n, unit = int(d/time.Minute), "分"
	case d < 24*time.Hour:
		n, unit = int(d/time.Hour), "時間"
	case d < 30*24*time.Hour:
		n, unit = int(d/(24*time.Hour)), "日"
	case d < 365*24*time.Hour:
		n, unit = int(d/(30*24*time.Hour)), "か月"
	default:
		n, unit = int(d/(365*24*time.Hour)), "年"
	}
	if n < 1 {
		n = 1
	}
	if future {
		return fmt.Sprintf("%d%s後", n, unit)
	}
	return fmt.Sprintf("%d%s前", n, unit)
}

// outsideCode は ``` と、行をまたがない ` ` の外側だけを fn に渡す。
func outsideCode(s string, fn func(string) string) string {
	if s == "" || !strings.Contains(s, "`") {
		return fn(s)
	}
	var b strings.Builder
	i := 0
	for i < len(s) {
		if strings.HasPrefix(s[i:], "```") {
			end := strings.Index(s[i+3:], "```")
			if end < 0 {
				b.WriteString(s[i:])
				return b.String()
			}
			end = i + 3 + end + 3
			b.WriteString(s[i:end])
			i = end
			continue
		}
		if s[i] == '`' {
			j := i + 1
			for j < len(s) && s[j] != '`' && s[j] != '\n' {
				j++
			}
			if j < len(s) && s[j] == '`' {
				b.WriteString(s[i : j+1])
				i = j + 1
				continue
			}
			// 閉じない ` は本文として扱い、次の文字から走査を続ける。
			j = i + 1
			for j < len(s) && s[j] != '`' {
				j++
			}
			b.WriteString(fn(s[i:j]))
			i = j
			continue
		}
		j := i
		for j < len(s) && s[j] != '`' {
			j++
		}
		b.WriteString(fn(s[i:j]))
		i = j
	}
	return b.String()
}

func lookFrom(s *discordgo.Session, m *discordgo.Message) Look {
	users := map[string]string{}
	roles := map[string]string{}
	channels := map[string]string{}
	if m != nil {
		for _, u := range m.Mentions {
			if u == nil || u.ID == "" {
				continue
			}
			var member *discordgo.Member
			if m.Author != nil && m.Author.ID == u.ID {
				member = m.Member
			}
			name := accountName(u, member)
			if u.Bot {
				name = botName(u, member)
			}
			if name != "" {
				users[u.ID] = name
			}
		}
		for _, ch := range m.MentionChannels {
			if ch != nil && ch.ID != "" && strings.TrimSpace(ch.Name) != "" {
				channels[ch.ID] = strings.TrimSpace(ch.Name)
			}
		}
	}
	guildID := ""
	if m != nil {
		guildID = m.GuildID
	}
	return Look{
		User: func(id string) (string, bool) {
			if name, ok := users[id]; ok {
				return name, true
			}
			if s == nil || s.State == nil || guildID == "" {
				return "", false
			}
			member, err := s.State.Member(guildID, id)
			if err != nil || member == nil || member.User == nil {
				return "", false
			}
			name := accountName(member.User, member)
			if member.User.Bot {
				name = botName(member.User, member)
			}
			return name, name != ""
		},
		Role: func(id string) (string, bool) {
			if name, ok := roles[id]; ok {
				return name, true
			}
			if s == nil || s.State == nil || guildID == "" {
				return "", false
			}
			role, err := s.State.Role(guildID, id)
			if err != nil || role == nil || strings.TrimSpace(role.Name) == "" {
				return "", false
			}
			return strings.TrimSpace(role.Name), true
		},
		Channel: func(id string) (string, bool) {
			if name, ok := channels[id]; ok {
				return name, true
			}
			if s == nil || s.State == nil {
				return "", false
			}
			ch, err := s.State.Channel(id)
			if err != nil || ch == nil || strings.TrimSpace(ch.Name) == "" {
				return "", false
			}
			return strings.TrimSpace(ch.Name), true
		},
	}
}

func (b *Bot) dress(channelID, text string) string {
	if b == nil || strings.TrimSpace(text) == "" || !needsDress(text) {
		return text
	}
	return Dress(text, b.book(channelID))
}

func needsDress(text string) bool {
	return strings.Contains(text, "@") || strings.Contains(text, "#") || strings.Contains(text, ":")
}

func (b *Bot) book(channelID string) Book {
	book := Book{Prefer: map[string]struct{}{}}
	if b == nil {
		return book
	}
	b.speakMu.Lock()
	for _, who := range b.speakers[channelID] {
		book.Users = append(book.Users, who)
		book.Prefer[who.ID] = struct{}{}
	}
	b.speakMu.Unlock()
	s := b.Session
	if s == nil || s.State == nil || channelID == "" {
		return book
	}
	ch, err := s.State.Channel(channelID)
	if err != nil || ch == nil || ch.GuildID == "" {
		return book
	}
	g, err := s.State.Guild(ch.GuildID)
	if err != nil || g == nil {
		return book
	}
	for _, member := range g.Members {
		if member == nil || member.User == nil || member.User.ID == "" {
			continue
		}
		name := accountName(member.User, member)
		if member.User.Bot {
			name = botName(member.User, member)
		}
		if name == "" {
			continue
		}
		book.Users = append(book.Users, NameID{ID: member.User.ID, Name: name})
	}
	for _, ch := range g.Channels {
		if ch == nil || ch.ID == "" || strings.TrimSpace(ch.Name) == "" {
			continue
		}
		if ch.Type == discordgo.ChannelTypeGuildCategory {
			continue
		}
		book.Channels = append(book.Channels, NameID{ID: ch.ID, Name: ch.Name})
	}
	book.Emojis = g.Emojis
	return book
}

func (b *Bot) remember(channelID, userID, name string) {
	if b == nil || channelID == "" || userID == "" || strings.TrimSpace(name) == "" {
		return
	}
	who := NameID{ID: userID, Name: strings.TrimSpace(name)}
	b.speakMu.Lock()
	defer b.speakMu.Unlock()
	if b.speakers == nil {
		b.speakers = map[string][]NameID{}
	}
	list := b.speakers[channelID]
	for i, cur := range list {
		if cur.ID == userID {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	list = append(list, who)
	if len(list) > 24 {
		list = list[len(list)-24:]
	}
	b.speakers[channelID] = list
}

func (b *Bot) emojiList(s *discordgo.Session, guildID string) string {
	if s == nil || s.State == nil || guildID == "" {
		return ""
	}
	g, err := s.State.Guild(guildID)
	if err != nil || g == nil || len(g.Emojis) == 0 {
		return ""
	}
	var names []string
	seen := map[string]struct{}{}
	for _, e := range g.Emojis {
		if e == nil || e.Name == "" || e.ID == "" {
			continue
		}
		if _, ok := seen[e.Name]; ok {
			continue
		}
		seen[e.Name] = struct{}{}
		names = append(names, ":"+e.Name+":")
		if len(names) == 40 {
			break
		}
	}
	if len(names) == 0 {
		return ""
	}
	list := strings.Join(names, " ")
	if utf8.RuneCountInString(list) > 400 {
		list = string([]rune(list)[:400]) + "…"
	}
	return list
}
