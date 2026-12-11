package tools

import (
	"errors"
	"regexp"
	"strings"
)

// Place は予報に使う地点。Area は気象庁の一次細分（西部など）。空なら県全体。
type Place struct {
	Name    string
	Office  string
	Area    string
	Country string
	Lat     float64
	Lon     float64
}

// errUnknownPlace は表にもジオコーディングにも無い地名。
var errUnknownPlace = errors.New("unknown place")

const unknownPlaceReply = "その場所は知らないよ"

// places は47都道府県。Office は気象庁の予報区コード。
// 北海道の支庁は札幌の 016000、鹿児島は奄美を含む 460100、沖縄本島は 471000。
var places = []Place{
	{Name: "北海道", Office: "016000", Lat: 43.064, Lon: 141.347},
	{Name: "青森", Office: "020000", Lat: 40.824, Lon: 140.740},
	{Name: "岩手", Office: "030000", Lat: 39.703, Lon: 141.153},
	{Name: "宮城", Office: "040000", Lat: 38.268, Lon: 140.869},
	{Name: "秋田", Office: "050000", Lat: 39.719, Lon: 140.103},
	{Name: "山形", Office: "060000", Lat: 38.240, Lon: 140.363},
	{Name: "福島", Office: "070000", Lat: 37.750, Lon: 140.468},
	{Name: "茨城", Office: "080000", Lat: 36.341, Lon: 140.447},
	{Name: "栃木", Office: "090000", Lat: 36.566, Lon: 139.883},
	{Name: "群馬", Office: "100000", Lat: 36.391, Lon: 139.061},
	{Name: "埼玉", Office: "110000", Lat: 35.857, Lon: 139.649},
	{Name: "千葉", Office: "120000", Lat: 35.605, Lon: 140.123},
	{Name: "東京", Office: "130000", Lat: 35.681, Lon: 139.767},
	{Name: "神奈川", Office: "140000", Lat: 35.444, Lon: 139.638},
	{Name: "新潟", Office: "150000", Lat: 37.916, Lon: 139.036},
	{Name: "富山", Office: "160000", Lat: 36.696, Lon: 137.211},
	{Name: "石川", Office: "170000", Lat: 36.561, Lon: 136.656},
	{Name: "福井", Office: "180000", Lat: 36.065, Lon: 136.222},
	{Name: "山梨", Office: "190000", Lat: 35.664, Lon: 138.568},
	{Name: "長野", Office: "200000", Lat: 36.651, Lon: 138.181},
	{Name: "岐阜", Office: "210000", Lat: 35.391, Lon: 136.722},
	{Name: "静岡", Office: "220000", Lat: 34.976, Lon: 138.383},
	{Name: "愛知", Office: "230000", Lat: 35.181, Lon: 136.906},
	{Name: "三重", Office: "240000", Lat: 34.730, Lon: 136.509},
	{Name: "滋賀", Office: "250000", Lat: 35.004, Lon: 135.869},
	{Name: "京都", Office: "260000", Lat: 35.021, Lon: 135.756},
	{Name: "大阪", Office: "270000", Lat: 34.702, Lon: 135.496},
	{Name: "兵庫", Office: "280000", Lat: 34.691, Lon: 135.183},
	{Name: "奈良", Office: "290000", Lat: 34.685, Lon: 135.833},
	{Name: "和歌山", Office: "300000", Lat: 34.226, Lon: 135.168},
	{Name: "鳥取", Office: "310000", Lat: 35.504, Lon: 134.238},
	{Name: "島根", Office: "320000", Lat: 35.472, Lon: 133.051},
	{Name: "岡山", Office: "330000", Lat: 34.662, Lon: 133.935},
	{Name: "広島", Office: "340000", Lat: 34.396, Lon: 132.460},
	{Name: "山口", Office: "350000", Lat: 34.186, Lon: 131.471},
	{Name: "徳島", Office: "360000", Lat: 34.066, Lon: 134.559},
	{Name: "香川", Office: "370000", Lat: 34.340, Lon: 134.043},
	{Name: "愛媛", Office: "380000", Lat: 33.842, Lon: 132.766},
	{Name: "高知", Office: "390000", Lat: 33.560, Lon: 133.531},
	{Name: "福岡", Office: "400000", Lat: 33.590, Lon: 130.401},
	{Name: "佐賀", Office: "410000", Lat: 33.249, Lon: 130.299},
	{Name: "長崎", Office: "420000", Lat: 32.745, Lon: 129.874},
	{Name: "熊本", Office: "430000", Lat: 32.790, Lon: 130.742},
	{Name: "大分", Office: "440000", Lat: 33.238, Lon: 131.613},
	{Name: "宮崎", Office: "450000", Lat: 31.911, Lon: 131.424},
	{Name: "鹿児島", Office: "460100", Lat: 31.560, Lon: 130.558},
	{Name: "沖縄", Office: "471000", Lat: 26.212, Lon: 127.681},
}

// cities は県名と違う都市。Area は一次細分。空なら県の予報から地名で選ぶ。
var cities = []struct{ Name, Pref, Area string }{
	{"札幌", "北海道", "石狩"}, {"函館", "北海道", "渡島"}, {"旭川", "北海道", "上川"}, {"釧路", "北海道", "釧路"},
	{"帯広", "北海道", "十勝"}, {"北見", "北海道", "網走"}, {"稚内", "北海道", "宗谷"}, {"小樽", "北海道", "後志"},
	{"苫小牧", "北海道", "胆振"}, {"室蘭", "北海道", "胆振"},
	{"道央", "北海道", ""}, {"道南", "北海道", ""}, {"道北", "北海道", ""}, {"道東", "北海道", ""},
	{"石狩", "北海道", "石狩"}, {"空知", "北海道", "空知"}, {"後志", "北海道", "後志"}, {"渡島", "北海道", "渡島"},
	{"胆振", "北海道", "胆振"}, {"日高", "北海道", "日高"}, {"上川", "北海道", "上川"}, {"留萌", "北海道", "留萌"},
	{"宗谷", "北海道", "宗谷"}, {"オホーツク", "北海道", "網走"}, {"十勝", "北海道", "十勝"}, {"根室", "北海道", "根室"},
	{"弘前", "青森", "津軽"}, {"八戸", "青森", "三八上北"}, {"盛岡", "岩手", "内陸"}, {"宮古", "岩手", "沿岸北部"},
	{"仙台", "宮城", "東部"}, {"石巻", "宮城", "東部"}, {"郡山", "福島", "中通り"}, {"いわき", "福島", "浜通り"},
	{"水戸", "茨城", "北部"}, {"土浦", "茨城", "南部"}, {"宇都宮", "栃木", "南部"}, {"前橋", "群馬", "南部"},
	{"さいたま", "埼玉", "南部"}, {"熊谷", "埼玉", "北部"}, {"船橋", "千葉", "北西部"},
	{"横浜", "神奈川", "東部"}, {"川崎", "神奈川", "東部"}, {"相模原", "神奈川", "北部"}, {"小田原", "神奈川", "西部"},
	{"長岡", "新潟", "中越"}, {"金沢", "石川", "加賀"}, {"甲府", "山梨", "中・西部"},
	{"浜松", "静岡", "西部"}, {"名古屋", "愛知", "西部"}, {"豊橋", "愛知", "東部"},
	{"岡崎", "愛知", "西部"}, {"豊田", "愛知", "西部"}, {"半田", "愛知", "西部"}, {"一宮", "愛知", "西部"},
	{"春日井", "愛知", "西部"}, {"豊川", "愛知", "東部"}, {"蒲郡", "愛知", "東部"}, {"刈谷", "愛知", "西部"},
	{"四日市", "三重", "北中部"}, {"津", "三重", "北中部"}, {"大津", "滋賀", "南部"},
	{"神戸", "兵庫", "南部"}, {"姫路", "兵庫", "南部"},
	{"松江", "島根", "東部"}, {"下関", "山口", "西部"}, {"高松", "香川", ""}, {"松山", "愛媛", "中予"},
	{"北九州", "福岡", "北九州"}, {"久留米", "福岡", "筑後"},
	{"佐世保", "長崎", "北部"}, {"奄美", "鹿児島", "奄美"}, {"那覇", "沖縄", "本島中南部"},
}

type placeAlias struct {
	Canon string
	Label string
	Area  string
}

var aliases map[string]placeAlias

func init() {
	aliases = make(map[string]placeAlias, len(places)*2+len(cities))
	for _, p := range places {
		bindAlias(p.Name, p.Name, p.Name, "")
		switch p.Name {
		case "北海道":
		case "東京":
			bindAlias("東京都", p.Name, p.Name, "")
		case "大阪", "京都":
			bindAlias(p.Name+"府", p.Name, p.Name, "")
		default:
			bindAlias(p.Name+"県", p.Name, p.Name, "")
		}
	}
	for _, c := range cities {
		bindAlias(c.Name, c.Pref, c.Name, c.Area)
	}
}

func bindAlias(alias, canon, label, area string) {
	if prev, ok := aliases[alias]; ok {
		if prev.Canon != canon || prev.Label != label {
			panic("place alias " + alias)
		}
		return
	}
	aliases[alias] = placeAlias{Canon: canon, Label: label, Area: area}
}

func canonPlace(name string) (Place, bool) {
	for _, p := range places {
		if p.Name == name {
			return p, true
		}
	}
	return Place{}, false
}

// LookupPlace は都道府県・都市・「県/府/都/市」付きの名前を同じ表で引く。
func LookupPlace(name string) (Place, bool) {
	name = strings.TrimSpace(name)
	hit, ok := aliases[name]
	if !ok && strings.HasSuffix(name, "市") {
		hit, ok = aliases[strings.TrimSuffix(name, "市")]
	}
	if !ok {
		return Place{}, false
	}
	p, ok := canonPlace(hit.Canon)
	if !ok {
		return Place{}, false
	}
	p.Name = hit.Label
	p.Area = hit.Area
	return p, true
}

var englishPref = map[string]string{
	"hokkaido": "北海道", "aomori": "青森", "iwate": "岩手", "miyagi": "宮城", "akita": "秋田",
	"yamagata": "山形", "fukushima": "福島", "ibaraki": "茨城", "tochigi": "栃木", "gunma": "群馬",
	"saitama": "埼玉", "chiba": "千葉", "tokyo": "東京", "kanagawa": "神奈川", "niigata": "新潟",
	"toyama": "富山", "ishikawa": "石川", "fukui": "福井", "yamanashi": "山梨", "nagano": "長野",
	"gifu": "岐阜", "shizuoka": "静岡", "aichi": "愛知", "mie": "三重", "shiga": "滋賀",
	"kyoto": "京都", "osaka": "大阪", "hyogo": "兵庫", "nara": "奈良", "wakayama": "和歌山",
	"tottori": "鳥取", "shimane": "島根", "okayama": "岡山", "hiroshima": "広島", "yamaguchi": "山口",
	"tokushima": "徳島", "kagawa": "香川", "ehime": "愛媛", "kochi": "高知", "fukuoka": "福岡",
	"saga": "佐賀", "nagasaki": "長崎", "kumamoto": "熊本", "oita": "大分", "miyazaki": "宮崎",
	"kagoshima": "鹿児島", "okinawa": "沖縄",
}

// AdminPlace はジオコーディングの admin1 を都道府県の予報区にする。
func AdminPlace(admin string) (Place, bool) {
	admin = strings.TrimSpace(admin)
	if admin == "" {
		return Place{}, false
	}
	if p, ok := LookupPlace(admin); ok && p.Area == "" && canonName(p.Name) {
		return p, true
	}
	folded := strings.ToLower(admin)
	for en, jp := range englishPref {
		if strings.Contains(folded, en) {
			return LookupPlace(jp)
		}
	}
	for _, p := range places {
		if strings.Contains(admin, p.Name) {
			return LookupPlace(p.Name)
		}
	}
	return Place{}, false
}

func canonName(name string) bool {
	_, ok := canonPlace(name)
	return ok
}

// MentionedPrefecture は文に含まれる都道府県名。長い名前を優先する。
func MentionedPrefecture(text string) string {
	best := ""
	for _, p := range places {
		forms := []string{p.Name + "県", p.Name + "府", p.Name + "都", p.Name}
		if p.Name == "北海道" {
			forms = []string{"北海道"}
		}
		for _, form := range forms {
			if strings.Contains(text, form) && len([]rune(form)) > len([]rune(best)) {
				best = p.Name
			}
		}
	}
	return best
}

// DefaultPlace は東京。
func DefaultPlace() Place {
	p, _ := LookupPlace("東京")
	return p
}

var homePhrase = regexp.MustCompile(`(?:地域|場所)は\s*([^\s、。!！?？]{1,12})`)

// ParseHome は「あたしの地域は大阪」を地名にする。知らない地名は ok=false。
func ParseHome(text string) (string, bool) {
	m := homePhrase.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	p, ok := LookupPlace(m[1])
	if !ok {
		return "", false
	}
	return p.Name, true
}
