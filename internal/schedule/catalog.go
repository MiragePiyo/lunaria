package schedule

import (
	"context"
	"embed"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed area_snapshot.json
var areaSnapshot embed.FS

const areaURL = "https://www.jma.go.jp/bosai/common/const/area.json"

// Area は一次細分区域。
type Area struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Place は登録時に決めた地点。気象庁か Open-Meteo のどちらか。
type Place struct {
	Name   string  `json:"name"`
	Source string  `json:"source"`
	Office string  `json:"office,omitempty"`
	Areas  []Area  `json:"areas,omitempty"`
	Lat    float64 `json:"lat,omitempty"`
	Lon    float64 `json:"lon,omitempty"`
}

type officeRec struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Areas []Area `json:"areas"`
	Short string `json:"-"`
}

// Catalog は気象庁の区域一覧。スナップショットを持ち、30分ごとに取り直す。
type Catalog struct {
	HTTP *fetcher
	Geo  func(ctx context.Context, name string) (lat, lon float64, ok bool)

	mu      sync.Mutex
	offices []officeRec
	at      time.Time
}

// Builtin は同梱の区域一覧。通信が無くても都道府県は引ける。
func Builtin() *Catalog {
	c := &Catalog{}
	c.use(snapshotOffices())
	return c
}

// SetClient は区域一覧を30分ごとに取り直す。失敗したときは同梱の一覧を使う。
func (c *Catalog) SetClient(client *http.Client) {
	if c == nil {
		return
	}
	c.HTTP = &fetcher{HTTP: client}
}

// Resolve は地名を予報区か緯度経度にする。曖昧な「西部」だけでは決めない。
func (c *Catalog) Resolve(ctx context.Context, name string) (Place, bool) {
	name = strings.TrimSpace(name)
	if name == "" || c == nil {
		return Place{}, false
	}
	c.refresh(ctx)
	if p, ok := c.special(name); ok {
		return p, true
	}
	c.mu.Lock()
	offices := c.offices
	c.mu.Unlock()
	if p, ok := matchPlace(name, offices); ok {
		return p, true
	}
	if c.Geo != nil {
		lat, lon, ok := c.Geo(ctx, name)
		if ok && (lat != 0 || lon != 0) {
			return Place{Name: name, Source: "open-meteo", Lat: lat, Lon: lon}, true
		}
	}
	return Place{}, false
}

// Mentioned は文に含まれる地点名。長い名前を優先する。
func (c *Catalog) Mentioned(text string) []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	offices := c.offices
	c.mu.Unlock()
	type phrase struct {
		text string
		n    int
	}
	var phrases []phrase
	add := func(s string) {
		s = strings.TrimSpace(s)
		if len([]rune(s)) < 2 {
			return
		}
		phrases = append(phrases, phrase{s, len([]rune(s))})
	}
	add("沖ノ鳥島")
	add("北海道")
	add("札幌")
	add("沖縄")
	seenArea := map[string]int{}
	for _, o := range offices {
		add(o.Short)
		add(o.Name)
		for _, a := range o.Areas {
			seenArea[a.Name]++
			if o.Short != "" && a.Name != "" {
				add(o.Short + a.Name)
			}
		}
	}
	for _, o := range offices {
		for _, a := range o.Areas {
			if seenArea[a.Name] == 1 {
				add(a.Name)
			}
		}
	}
	var hits []string
	used := map[string]struct{}{}
	for len(phrases) > 0 {
		best := 0
		for i := 1; i < len(phrases); i++ {
			if phrases[i].n > phrases[best].n {
				best = i
			}
		}
		p := phrases[best]
		phrases = append(phrases[:best], phrases[best+1:]...)
		if _, ok := used[p.text]; ok {
			continue
		}
		if !strings.Contains(text, p.text) {
			continue
		}
		skip := false
		for _, prev := range hits {
			if strings.Contains(prev, p.text) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		used[p.text] = struct{}{}
		hits = append(hits, p.text)
	}
	return hits
}

func (c *Catalog) special(name string) (Place, bool) {
	switch name {
	case "沖ノ鳥島":
		return Place{Name: name, Source: "open-meteo", Lat: 20.425, Lon: 136.081}, true
	case "北海道", "札幌":
		return Place{Name: name, Source: "jma", Office: "016000", Areas: []Area{{Code: "016010", Name: "石狩地方"}}}, true
	case "沖縄":
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, o := range c.offices {
			if o.Code == "471000" {
				return Place{Name: name, Source: "jma", Office: o.Code, Areas: append([]Area(nil), o.Areas...)}, true
			}
		}
		return Place{Name: name, Source: "jma", Office: "471000", Areas: []Area{
			{Code: "471010", Name: "本島中南部"},
			{Code: "471020", Name: "本島北部"},
			{Code: "471030", Name: "久米島"},
		}}, true
	default:
		return Place{}, false
	}
}

func (c *Catalog) refresh(ctx context.Context) {
	if c == nil || c.HTTP == nil {
		return
	}
	c.mu.Lock()
	fresh := !c.at.IsZero() && time.Since(c.at) < 30*time.Minute
	c.mu.Unlock()
	if fresh {
		return
	}
	body, err := c.HTTP.get(ctx, areaURL)
	if err != nil {
		return
	}
	offices, ok := parseArea(body)
	if !ok {
		return
	}
	c.use(offices)
}

func (c *Catalog) use(offices []officeRec) {
	c.mu.Lock()
	c.offices = offices
	c.at = time.Now()
	c.mu.Unlock()
}

func matchPlace(name string, offices []officeRec) (Place, bool) {
	for _, o := range offices {
		if name != o.Short && name != o.Name {
			continue
		}
		return Place{Name: name, Source: "jma", Office: o.Code, Areas: areasFor(o, o.Short)}, true
	}
	for _, o := range offices {
		if o.Short == "" || !strings.HasPrefix(name, o.Short) {
			continue
		}
		rest := strings.TrimPrefix(name, o.Short)
		rest = strings.TrimPrefix(rest, "県")
		rest = strings.TrimPrefix(rest, "府")
		rest = strings.TrimPrefix(rest, "都")
		if rest == "" {
			continue
		}
		for _, a := range o.Areas {
			if a.Name == rest {
				return Place{Name: name, Source: "jma", Office: o.Code, Areas: []Area{a}}, true
			}
		}
	}
	var found []Place
	for _, o := range offices {
		for _, a := range o.Areas {
			if a.Name != name {
				continue
			}
			found = append(found, Place{Name: name, Source: "jma", Office: o.Code, Areas: []Area{a}})
		}
	}
	if len(found) == 1 {
		return found[0], true
	}
	return Place{}, false
}

func areasFor(o officeRec, short string) []Area {
	var hit []Area
	for _, a := range o.Areas {
		if short != "" && strings.Contains(a.Name, short) {
			hit = append(hit, a)
		}
	}
	if len(hit) > 0 {
		return hit
	}
	return append([]Area(nil), o.Areas...)
}

func snapshotOffices() []officeRec {
	b, err := areaSnapshot.ReadFile("area_snapshot.json")
	if err != nil {
		return nil
	}
	offices, _ := parseArea(b)
	return offices
}

func parseArea(body []byte) ([]officeRec, bool) {
	var snap struct {
		Offices []officeRec `json:"offices"`
	}
	if json.Unmarshal(body, &snap) == nil && len(snap.Offices) > 0 && snap.Offices[0].Code != "" {
		for i := range snap.Offices {
			snap.Offices[i].Short = shortAdmin(snap.Offices[i].Name)
		}
		return snap.Offices, true
	}
	var raw struct {
		Offices map[string]struct {
			Name     string   `json:"name"`
			Children []string `json:"children"`
		} `json:"offices"`
		Class10s map[string]struct {
			Name string `json:"name"`
		} `json:"class10s"`
	}
	if json.Unmarshal(body, &raw) != nil || len(raw.Offices) == 0 {
		return nil, false
	}
	var offices []officeRec
	for code, o := range raw.Offices {
		rec := officeRec{Code: code, Name: o.Name, Short: shortAdmin(o.Name)}
		for _, child := range o.Children {
			a, ok := raw.Class10s[child]
			if !ok {
				continue
			}
			rec.Areas = append(rec.Areas, Area{Code: child, Name: a.Name})
		}
		offices = append(offices, rec)
	}
	return offices, len(offices) > 0
}

func shortAdmin(name string) string {
	for _, suf := range []string{"県", "府", "都", "道"} {
		if strings.HasSuffix(name, suf) && len([]rune(name)) > 1 {
			return strings.TrimSuffix(name, suf)
		}
	}
	return name
}
