package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Forecast は地点の短い予報。Parts が2件以上なら一次細分を並べる。
type Forecast struct {
	Place string
	Sky   string
	Temp  string
	Parts []ForecastPart
	Temps string
}

// ForecastPart は一次細分区域の天気。
type ForecastPart struct {
	Name string
	Sky  string
}

// Weather は気象庁を先に見て、ダメなら Open-Meteo。
type Weather struct {
	Client *http.Client
	Now    func() time.Time

	mu    sync.Mutex
	cache map[string]weatherHit
}

type weatherHit struct {
	at  time.Time
	out Forecast
}

// Report は30分キャッシュする。
func (w *Weather) Report(ctx context.Context, place Place) (Forecast, error) {
	if w == nil {
		return Forecast{}, fmt.Errorf("weather is not configured")
	}
	now := time.Now()
	if w.Now != nil {
		now = w.Now()
	}
	w.mu.Lock()
	if w.cache != nil {
		if hit, ok := w.cache[place.Name]; ok && now.Sub(hit.at) < 30*time.Minute {
			w.mu.Unlock()
			return hit.out, nil
		}
	}
	w.mu.Unlock()
	out, err := w.fetch(ctx, place)
	if err != nil {
		return Forecast{}, err
	}
	w.mu.Lock()
	if w.cache == nil {
		w.cache = map[string]weatherHit{}
	}
	w.cache[place.Name] = weatherHit{at: now, out: out}
	w.mu.Unlock()
	return out, nil
}

func (w *Weather) fetch(ctx context.Context, place Place) (Forecast, error) {
	var jerr error
	if place.Office != "" {
		var fc Forecast
		fc, jerr = w.jma(ctx, place)
		if jerr == nil && fc.Line() != "" {
			return fc, nil
		}
	}
	out, merr := w.openMeteo(ctx, place)
	if merr != nil {
		slog.Warn("weather", "place", place.Name, "office", place.Office, "jma", errText(jerr), "meteo", errText(merr))
		return Forecast{}, merr
	}
	if jerr != nil {
		slog.Info("weather fallback", "place", place.Name, "office", place.Office, "jma", errText(jerr))
	}
	return out, nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return shortErr(err)
}

func (w *Weather) jma(ctx context.Context, place Place) (Forecast, error) {
	url := "https://www.jma.go.jp/bosai/forecast/data/forecast/" + place.Office + ".json"
	body, err := w.get(ctx, url)
	if err != nil {
		return Forecast{}, err
	}
	var docs []struct {
		TimeSeries []struct {
			Areas []struct {
				Area     struct{ Name string } `json:"area"`
				Weathers []string              `json:"weathers"`
				Temps    []string              `json:"temps"`
			} `json:"areas"`
		} `json:"timeSeries"`
	}
	if err := json.Unmarshal(body, &docs); err != nil {
		return Forecast{}, err
	}
	if len(docs) == 0 {
		return Forecast{}, fmt.Errorf("jma empty")
	}
	var skies []ForecastPart
	var temps []tempPoint
	for _, series := range docs[0].TimeSeries {
		for _, area := range series.Areas {
			name := strings.TrimSpace(area.Area.Name)
			if s := firstText(area.Weathers); s != "" && name != "" && !hasPart(skies, name) {
				skies = append(skies, ForecastPart{Name: name, Sky: s})
			}
			if t := firstTemp(area.Temps); t != "" && name != "" {
				temps = append(temps, tempPoint{name: name, temp: t})
			}
		}
		if len(skies) > 0 && len(temps) > 0 {
			break
		}
	}
	picked, split := selectSkies(skies, place)
	temp := matchTemp(temps, place)
	if temp == "" && len(temps) > 0 {
		temp = temps[0].temp
	}
	if len(picked) == 0 && temp == "" {
		return Forecast{}, fmt.Errorf("jma empty")
	}
	out := Forecast{Place: place.Name, Temp: temp}
	if split && len(picked) >= 2 {
		out.Parts = picked
		out.Sky = picked[0].Sky
		out.Temps = joinTemps(temps, 3)
		return out, nil
	}
	if len(picked) > 0 {
		out.Sky = picked[0].Sky
	}
	return out, nil
}

func hasPart(parts []ForecastPart, name string) bool {
	for _, p := range parts {
		if p.Name == name {
			return true
		}
	}
	return false
}

func selectSkies(areas []ForecastPart, place Place) ([]ForecastPart, bool) {
	if place.Area != "" {
		for _, a := range areas {
			if a.Name == place.Area || strings.Contains(a.Name, place.Area) {
				return []ForecastPart{a}, false
			}
		}
	}
	var hits []ForecastPart
	for _, a := range areas {
		if strings.Contains(a.Name, place.Name) {
			hits = append(hits, a)
		}
	}
	if len(hits) == 1 {
		return hits, false
	}
	if prefectureQuery(place) && len(areas) >= 2 && len(areas) <= 4 {
		return areas, true
	}
	if len(areas) > 0 {
		return areas[:1], false
	}
	return nil, false
}

func prefectureQuery(place Place) bool {
	base, ok := canonPlace(place.Name)
	return ok && base.Office == place.Office
}

type tempPoint struct {
	name string
	temp string
}

func matchTemp(temps []tempPoint, place Place) string {
	for _, t := range temps {
		if t.name == place.Name || strings.Contains(t.name, place.Name) {
			return t.temp
		}
	}
	return ""
}

func joinTemps(temps []tempPoint, n int) string {
	if n <= 0 || len(temps) == 0 {
		return ""
	}
	var b strings.Builder
	for i, t := range temps {
		if i >= n {
			break
		}
		if i > 0 {
			b.WriteString("、")
		}
		b.WriteString(t.name)
		b.WriteString(t.temp)
		b.WriteString("度")
	}
	return b.String()
}

// geoTimeout は表に無い地名の Open-Meteo ジオコーディングだけ短く切る。
var geoTimeout = 3 * time.Second

// geoCandidate はジオコーディングの候補。テストは HTTP を使わずこれを選ぶ。
type geoCandidate struct {
	Name    string
	Admin1  string
	Country string
	Lat     float64
	Lon     float64
}

// geoQueries は市町村の表記ゆれ。市・町・村を足す。
func geoQueries(name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	out := []string{name}
	if strings.HasSuffix(name, "市") || strings.HasSuffix(name, "町") || strings.HasSuffix(name, "村") || strings.HasSuffix(name, "区") {
		return out
	}
	return append(out, name+"市", name+"町", name+"村")
}

// chooseGeo は日本を優先し、県のヒントがあれば admin1 が合う候補を選ぶ。
func chooseGeo(cands []geoCandidate, hint string) (geoCandidate, bool) {
	var pool []geoCandidate
	for _, c := range cands {
		if c.Lat == 0 && c.Lon == 0 {
			continue
		}
		if c.Country == "JP" {
			pool = append(pool, c)
		}
	}
	if len(pool) == 0 {
		for _, c := range cands {
			if c.Lat != 0 || c.Lon != 0 {
				pool = append(pool, c)
			}
		}
	}
	if hint != "" {
		for _, c := range pool {
			if adminMatches(c.Admin1, hint) {
				return c, true
			}
		}
	}
	if len(pool) == 0 {
		return geoCandidate{}, false
	}
	return pool[0], true
}

func adminMatches(admin, hint string) bool {
	admin = strings.TrimSpace(admin)
	if admin == "" || hint == "" {
		return false
	}
	if strings.Contains(admin, hint) {
		return true
	}
	p, ok := AdminPlace(admin)
	return ok && p.Name == hint
}

func placeFromGeo(name string, hit geoCandidate) Place {
	p := Place{Name: name, Lat: hit.Lat, Lon: hit.Lon, Country: hit.Country}
	if pref, ok := AdminPlace(hit.Admin1); ok {
		p.Office = pref.Office
		if city, ok := LookupPlace(name); ok && city.Office == pref.Office {
			p.Area = city.Area
			p.Name = city.Name
		}
	}
	return p
}

// Geocode は日本語名で緯度経度を探す。県が分かればその気象庁区に寄せる。
func (w *Weather) Geocode(ctx context.Context, name string) (Place, bool) {
	name = strings.TrimSpace(name)
	if w == nil || name == "" || utf8.RuneCountInString(name) > 32 {
		return Place{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, geoTimeout)
	defer cancel()
	hint := MentionedPrefecture(name)
	var all []geoCandidate
	for _, q := range geoQueries(name) {
		rows, err := w.searchGeo(ctx, q)
		if err != nil {
			slog.Info("weather geocode", "place", q, "err", shortErr(err))
			continue
		}
		all = append(all, rows...)
		if hit, ok := chooseGeo(all, hint); ok && hit.Country == "JP" && (hint == "" || hit.Admin1 == "" || adminMatches(hit.Admin1, hint)) {
			return placeFromGeo(name, hit), true
		}
	}
	hit, ok := chooseGeo(all, hint)
	if !ok {
		return Place{}, false
	}
	return placeFromGeo(name, hit), true
}

func (w *Weather) searchGeo(ctx context.Context, name string) ([]geoCandidate, error) {
	q := url.QueryEscape(name)
	body, err := w.get(ctx, "https://geocoding-api.open-meteo.com/v1/search?name="+q+"&count=5&language=ja&format=json")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Results []struct {
			Name    string  `json:"name"`
			Lat     float64 `json:"latitude"`
			Lon     float64 `json:"longitude"`
			Country string  `json:"country_code"`
			Admin1  string  `json:"admin1"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	out := make([]geoCandidate, 0, len(doc.Results))
	for _, row := range doc.Results {
		out = append(out, geoCandidate{Name: row.Name, Admin1: row.Admin1, Country: row.Country, Lat: row.Lat, Lon: row.Lon})
	}
	return out, nil
}

func meteoTimezone(place Place) string {
	if place.Office == "" && place.Country != "" && !strings.EqualFold(place.Country, "JP") {
		return "auto"
	}
	return "Asia%2FTokyo"
}

func (w *Weather) openMeteo(ctx context.Context, place Place) (Forecast, error) {
	url := fmt.Sprintf("https://api.open-meteo.com/v1/forecast?latitude=%g&longitude=%g&current=temperature_2m,weather_code&timezone=%s", place.Lat, place.Lon, meteoTimezone(place))
	body, err := w.get(ctx, url)
	if err != nil {
		return Forecast{}, err
	}
	var doc struct {
		Current struct {
			Temp float64 `json:"temperature_2m"`
			Code int     `json:"weather_code"`
		} `json:"current"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return Forecast{}, err
	}
	return Forecast{Place: place.Name, Sky: skyCode(doc.Current.Code), Temp: formatNum(doc.Current.Temp)}, nil
}

func (w *Weather) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "lunaria-bot/1.0")
	req.Header.Set("Accept", "application/json")
	client := w.Client
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("weather %d", resp.StatusCode)
	}
	return raw, nil
}

func firstText(v []string) string {
	for _, s := range v {
		s = strings.TrimSpace(s)
		if s != "" {
			if i := strings.IndexAny(s, "　 "); i > 0 {
				s = s[:i]
			}
			return s
		}
	}
	return ""
}

func firstTemp(v []string) string {
	for _, s := range v {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, err := strconv.Atoi(s); err == nil {
			return s
		}
	}
	return ""
}

func skyCode(code int) string {
	switch {
	case code == 0 || code == 1:
		return "晴れ"
	case code == 2 || code == 3:
		return "くもり"
	case code >= 51 && code <= 67:
		return "雨"
	case code >= 71 && code <= 77:
		return "雪"
	case code >= 95:
		return "雷"
	default:
		return "くもり"
	}
}

// Line は投稿用の一文。
func (f Forecast) Line() string {
	if len(f.Parts) >= 2 {
		var b strings.Builder
		b.WriteString(f.Place)
		b.WriteString("は")
		for i, part := range f.Parts {
			if i > 0 {
				b.WriteString("、")
			}
			b.WriteString(part.Name)
			b.WriteString("が")
			b.WriteString(part.Sky)
		}
		if f.Temps != "" {
			b.WriteString("（")
			b.WriteString(f.Temps)
			b.WriteString("）")
		}
		b.WriteString("よ")
		return b.String()
	}
	if f.Temp != "" && f.Sky != "" {
		return f.Place + "は" + f.Sky + "、" + f.Temp + "度よ"
	}
	if f.Sky != "" {
		return f.Place + "は" + f.Sky + "よ"
	}
	return ""
}
