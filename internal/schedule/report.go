package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	forecastURL = "https://www.jma.go.jp/bosai/forecast/data/forecast/"
	warningURL  = "https://www.jma.go.jp/bosai/warning/data/warning/"
	meteoURL    = "https://api.open-meteo.com/v1/forecast"
)

// Report は実行時の天気。引き金と本文は同じ取得結果だけを使う。
type Report struct {
	Catalog  *Catalog
	HTTP     *http.Client
	Now      func() time.Time
	Forecast string
	Warning  string
	Meteo    string
	fetch    *fetcher
}

func (r *Report) client() *fetcher {
	if r == nil {
		return &fetcher{}
	}
	if r.fetch == nil {
		r.fetch = &fetcher{HTTP: r.HTTP, Now: r.Now}
	}
	return r.fetch
}

// Eval は条件を満たすときだけ事実の文を返す。地点が空なら話さない。
func (r *Report) Eval(ctx context.Context, spec Spec, now time.Time) (string, bool, error) {
	if spec.Kind != KindWeather {
		return "", false, nil
	}
	if len(spec.Places) == 0 {
		return "", false, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	places := spec.Places
	if r != nil && r.Catalog != nil {
		for i, p := range places {
			if p.Source != "" && (p.Office != "" || p.Lat != 0 || p.Lon != 0) {
				continue
			}
			if resolved, ok := r.Catalog.Resolve(ctx, p.Name); ok {
				places[i] = resolved
			}
		}
	}
	switch spec.Condition {
	case "warning":
		return r.warnings(ctx, places, spec.Warning)
	case "always":
		return r.always(ctx, places, now)
	default:
		min := spec.MinPop
		if min <= 0 {
			min = 50
		}
		return r.rain(ctx, places, min, now)
	}
}

func (r *Report) rain(ctx context.Context, places []Place, min int, now time.Time) (string, bool, error) {
	var lines []string
	fetched := false
	var failed error
	for _, p := range places {
		if p.Source == "open-meteo" {
			line, pop, ok, err := r.meteoPop(ctx, p, now)
			if err != nil {
				failed = err
				continue
			}
			fetched = true
			if ok && pop >= min {
				lines = append(lines, line)
			}
			continue
		}
		body, err := r.forecast(ctx, p.Office)
		if err != nil {
			failed = err
			continue
		}
		fetched = true
		if line, pop, ok := popLine(body, p, now); ok && pop >= min {
			lines = append(lines, line)
		}
	}
	if !fetched {
		if failed != nil {
			return "", false, failed
		}
		return "", false, fmt.Errorf("forecast unavailable")
	}
	if len(lines) == 0 {
		return "", false, nil
	}
	return strings.Join(lines, "、"), true, nil
}

func (r *Report) always(ctx context.Context, places []Place, now time.Time) (string, bool, error) {
	var lines []string
	var failed error
	for _, p := range places {
		if p.Source == "open-meteo" {
			line, err := r.meteoSky(ctx, p, now)
			if err != nil {
				failed = err
				continue
			}
			lines = append(lines, line)
			continue
		}
		body, err := r.forecast(ctx, p.Office)
		if err != nil {
			failed = err
			continue
		}
		if line, ok := skyLine(body, p, now); ok {
			lines = append(lines, line)
			continue
		}
		if line, _, ok := popLine(body, p, now); ok {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		if failed != nil {
			return "", false, failed
		}
		return "", false, fmt.Errorf("forecast unavailable")
	}
	return strings.Join(lines, "\n"), true, nil
}

func (r *Report) warnings(ctx context.Context, places []Place, want string) (string, bool, error) {
	if want == "" {
		want = "大雨"
	}
	var lines []string
	fetched := false
	var failed error
	seen := map[string][]byte{}
	for _, p := range places {
		if p.Source != "jma" || p.Office == "" {
			continue
		}
		body, ok := seen[p.Office]
		if !ok {
			var err error
			body, err = r.warning(ctx, p.Office)
			if err != nil {
				failed = err
				continue
			}
			seen[p.Office] = body
			fetched = true
		}
		if line, ok := warningLine(body, p, want); ok {
			lines = append(lines, line)
		}
	}
	if !fetched {
		if failed != nil {
			return "", false, failed
		}
		return "", false, fmt.Errorf("forecast unavailable")
	}
	if len(lines) == 0 {
		return "", false, nil
	}
	return strings.Join(lines, "、"), true, nil
}

func (r *Report) forecast(ctx context.Context, office string) ([]byte, error) {
	base := forecastURL
	if r != nil && r.Forecast != "" {
		base = r.Forecast
	}
	return r.client().get(ctx, base+office+".json")
}

func (r *Report) warning(ctx context.Context, office string) ([]byte, error) {
	base := warningURL
	if r != nil && r.Warning != "" {
		base = r.Warning
	}
	return r.client().get(ctx, base+office+".json")
}

type popDoc struct {
	TimeSeries []struct {
		TimeDefines []string `json:"timeDefines"`
		Areas       []struct {
			Area struct {
				Name string `json:"name"`
				Code string `json:"code"`
			} `json:"area"`
			Pops     []string `json:"pops"`
			Weathers []string `json:"weathers"`
		} `json:"areas"`
	} `json:"timeSeries"`
}

func popLine(body []byte, place Place, now time.Time) (string, int, bool) {
	docs := decodeDocs(body)
	best := -1
	var label, span string
	for _, doc := range docs {
		for _, series := range doc.TimeSeries {
			for _, area := range series.Areas {
				if !areaMatch(area.Area.Code, area.Area.Name, place) || len(area.Pops) == 0 {
					continue
				}
				if len(series.TimeDefines) != len(area.Pops) {
					continue
				}
				for i, raw := range area.Pops {
					if !slotOpen(series.TimeDefines, i, now) {
						continue
					}
					n, err := strconv.Atoi(strings.TrimSpace(raw))
					if err != nil || n < best {
						continue
					}
					if n == best && label != "" {
						continue
					}
					start, _ := time.Parse(time.RFC3339, series.TimeDefines[i])
					end := start.Add(6 * time.Hour)
					if i+1 < len(series.TimeDefines) {
						if next, err := time.Parse(time.RFC3339, series.TimeDefines[i+1]); err == nil && next.After(start) && next.Sub(start) <= 12*time.Hour {
							end = next
						}
					}
					best = n
					label = factLabel(place, area.Area.Name)
					span = clockSpan(start, end)
				}
			}
		}
	}
	if best < 0 {
		return "", 0, false
	}
	return fmt.Sprintf("%s %s %d%%", label, span, best), best, true
}

func skyLine(body []byte, place Place, now time.Time) (string, bool) {
	docs := decodeDocs(body)
	for _, doc := range docs {
		for _, series := range doc.TimeSeries {
			open := 0
			for i := range series.TimeDefines {
				if slotOpen(series.TimeDefines, i, now) {
					open = i
					break
				}
			}
			for _, area := range series.Areas {
				if !areaMatch(area.Area.Code, area.Area.Name, place) {
					continue
				}
				text := ""
				if open < len(area.Weathers) {
					text = firstPhrase(area.Weathers[open])
				}
				if text == "" {
					text = firstPhrase(joinWeather(area.Weathers))
				}
				if text == "" {
					continue
				}
				return factLabel(place, area.Area.Name) + " " + text, true
			}
		}
	}
	return "", false
}

func joinWeather(v []string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func firstPhrase(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if i := strings.IndexAny(s, "　 "); i > 0 {
		return s[:i]
	}
	return s
}

func areaMatch(code, name string, place Place) bool {
	for _, a := range place.Areas {
		if a.Code != "" && code == a.Code {
			return true
		}
		if a.Name != "" && name == a.Name {
			return true
		}
	}
	return false
}

func factLabel(place Place, areaName string) string {
	if areaName != "" && areaName != place.Name && !strings.Contains(place.Name, areaName) && len(place.Areas) > 1 {
		return place.Name + "の" + areaName
	}
	if place.Name != "" {
		return place.Name
	}
	return areaName
}

func decodeDocs(body []byte) []popDoc {
	var docs []popDoc
	if err := json.Unmarshal(body, &docs); err != nil {
		var one popDoc
		if err := json.Unmarshal(body, &one); err != nil {
			return nil
		}
		return []popDoc{one}
	}
	return docs
}

var heavyRain = []struct{ code, label string }{
	{"33", "大雨特別警報"},
	{"03", "大雨警報"},
	{"10", "大雨注意報"},
}

func warningLine(body []byte, place Place, want string) (string, bool) {
	if want != "" && want != "大雨" {
		return "", false
	}
	var doc struct {
		AreaTypes []struct {
			Areas []struct {
				Code     string `json:"code"`
				Warnings []struct {
					Code   string `json:"code"`
					Status string `json:"status"`
				} `json:"warnings"`
			} `json:"areas"`
		} `json:"areaTypes"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return "", false
	}
	codes := map[string]struct{}{}
	for _, a := range place.Areas {
		if a.Code != "" {
			codes[a.Code] = struct{}{}
		}
	}
	best := ""
	for _, kind := range doc.AreaTypes {
		for _, area := range kind.Areas {
			if _, ok := codes[area.Code]; !ok {
				continue
			}
			for _, w := range area.Warnings {
				if !warningActive(w.Status) {
					continue
				}
				for _, item := range heavyRain {
					if w.Code == item.code && (best == "" || rankWarning(item.label) < rankWarning(best)) {
						best = item.label
					}
				}
			}
		}
	}
	if best == "" {
		return "", false
	}
	return place.Name + "は" + best, true
}

func warningActive(status string) bool {
	status = strings.TrimSpace(status)
	if status == "" || status == "解除" || strings.Contains(status, "なし") {
		return false
	}
	return true
}

func rankWarning(label string) int {
	switch label {
	case "大雨特別警報":
		return 0
	case "大雨警報":
		return 1
	default:
		return 2
	}
}

func (r *Report) meteoPop(ctx context.Context, place Place, now time.Time) (string, int, bool, error) {
	doc, err := r.meteo(ctx, place)
	if err != nil {
		return "", 0, false, err
	}
	best := -1
	var hour time.Time
	now = now.In(tokyo)
	end := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, tokyo)
	for i, raw := range doc.Hourly.Time {
		at, ok := parseHour(raw)
		if !ok || !at.Before(end) || at.Add(time.Hour).Before(now) {
			continue
		}
		if i >= len(doc.Hourly.Pop) {
			continue
		}
		n := int(math.Round(doc.Hourly.Pop[i]))
		if n > best {
			best = n
			hour = at
		}
	}
	if best < 0 {
		return "", 0, false, nil
	}
	return fmt.Sprintf("%s %d時 %d%%", place.Name, hour.Hour(), best), best, true, nil
}

func (r *Report) meteoSky(ctx context.Context, place Place, now time.Time) (string, error) {
	doc, err := r.meteo(ctx, place)
	if err != nil {
		return "", err
	}
	now = now.In(tokyo)
	end := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, tokyo)
	for i, raw := range doc.Hourly.Time {
		at, ok := parseHour(raw)
		if !ok || !at.Before(end) || at.Add(time.Hour).Before(now) {
			continue
		}
		sky := "くもり"
		temp := ""
		if i < len(doc.Hourly.Code) {
			sky = skyFrom(int(doc.Hourly.Code[i]))
		}
		if i < len(doc.Hourly.Temp) {
			temp = strconv.Itoa(int(math.Round(doc.Hourly.Temp[i]))) + "度"
		}
		line := place.Name + " " + sky
		if temp != "" {
			line += " " + temp
		}
		return line, nil
	}
	return "", fmt.Errorf("forecast unavailable")
}

type meteoDoc struct {
	Hourly struct {
		Time []string  `json:"time"`
		Pop  []float64 `json:"precipitation_probability"`
		Code []float64 `json:"weather_code"`
		Temp []float64 `json:"temperature_2m"`
	} `json:"hourly"`
}

func (r *Report) meteo(ctx context.Context, place Place) (meteoDoc, error) {
	base := meteoURL
	if r != nil && r.Meteo != "" {
		base = r.Meteo
	}
	url := fmt.Sprintf("%s?latitude=%g&longitude=%g&hourly=precipitation_probability,weather_code,temperature_2m&timezone=Asia%%2FTokyo&forecast_days=2", base, place.Lat, place.Lon)
	body, err := r.client().get(ctx, url)
	if err != nil {
		return meteoDoc{}, err
	}
	var doc meteoDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return meteoDoc{}, err
	}
	return doc, nil
}

func parseHour(raw string) (time.Time, bool) {
	at, err := time.ParseInLocation("2006-01-02T15:04", raw, tokyo)
	if err != nil {
		return time.Time{}, false
	}
	return at, true
}

func skyFrom(code int) string {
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
