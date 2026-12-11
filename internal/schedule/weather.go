package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const jmaForecast = "https://www.jma.go.jp/bosai/forecast/data/forecast/"

// Office は事前チェックが予報を取る地点。
type Office struct {
	Code    string
	Label   string
	Needles []string
}

// Weather は降水確率を見て、閾値未満なら黙る。
type Weather struct {
	Base   string
	HTTP   *http.Client
	Lookup func(name string) (Office, bool)
	Now    func() time.Time
	// Facts は地点名から実況の一文を取る。地名の解決は呼び出し側（気象庁・Open-Meteo・ジオコーディング）。
	Facts func(ctx context.Context, place string) (line string, ok bool)
}

type rainArgs struct {
	Places    []string `json:"places"`
	MinPop    int      `json:"min_pop,omitempty"`
	Condition string   `json:"condition,omitempty"`
}

// Check は kind が weather のときだけ判定する。空の kind は常に話す。
// 取得に失敗したときは話さず、エラーを返す。
func (w *Weather) Check(ctx context.Context, kind string, args []byte) (note string, speak bool, err error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return "", true, nil
	}
	if kind != "weather" || w == nil || (w.Lookup == nil && w.Facts == nil) {
		return "", false, nil
	}
	var in rainArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return "", false, err
		}
	}
	if len(in.Places) == 0 {
		return "", false, nil
	}
	if strings.TrimSpace(in.Condition) == "always" {
		return w.always(ctx, in)
	}
	if in.MinPop <= 0 {
		in.MinPop = 50
	}
	if w.Lookup == nil {
		return "", false, fmt.Errorf("forecast unavailable")
	}
	now := time.Now()
	if w.Now != nil {
		now = w.Now()
	}
	today := now.In(tokyo)
	seen := map[string][]byte{}
	var hits []string
	var fetched bool
	for _, name := range in.Places {
		off, ok := w.Lookup(strings.TrimSpace(name))
		if !ok || off.Code == "" {
			continue
		}
		body, ok := seen[off.Code]
		if !ok {
			body, err = w.get(ctx, off.Code)
			if err != nil {
				continue
			}
			seen[off.Code] = body
			fetched = true
		}
		pop, ok := maxPop(body, off.Needles, today)
		if ok && pop >= in.MinPop {
			label := off.Label
			if label == "" {
				label = name
			}
			hits = append(hits, fmt.Sprintf("%s %d%%", label, pop))
		}
	}
	if !fetched {
		return "", false, fmt.Errorf("forecast unavailable")
	}
	if len(hits) == 0 {
		return "", false, nil
	}
	return strings.Join(hits, "、"), true, nil
}

func (w *Weather) always(ctx context.Context, in rainArgs) (string, bool, error) {
	var lines []string
	for _, name := range in.Places {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if w != nil && w.Facts != nil {
			line, ok := w.Facts(ctx, name)
			if ok && strings.TrimSpace(line) != "" {
				lines = append(lines, strings.TrimSpace(line))
				continue
			}
		}
	}
	if len(lines) == 0 {
		return "", false, fmt.Errorf("forecast unavailable")
	}
	return strings.Join(lines, "\n"), true, nil
}

func (w *Weather) get(ctx context.Context, office string) ([]byte, error) {
	base := w.Base
	if base == "" {
		base = jmaForecast
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+office+".json", nil)
	if err != nil {
		return nil, err
	}
	client := w.HTTP
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("forecast %s", resp.Status)
	}
	return body, nil
}

type jmaDoc struct {
	TimeSeries []struct {
		TimeDefines []string `json:"timeDefines"`
		Areas       []struct {
			Area struct {
				Name string `json:"name"`
			} `json:"area"`
			Pops []string `json:"pops"`
		} `json:"areas"`
	} `json:"timeSeries"`
}

func maxPop(body []byte, needles []string, today time.Time) (int, bool) {
	var docs []jmaDoc
	if err := json.Unmarshal(body, &docs); err != nil {
		var one jmaDoc
		if err := json.Unmarshal(body, &one); err != nil {
			return 0, false
		}
		docs = []jmaDoc{one}
	}
	best := -1
	for _, doc := range docs {
		for _, series := range doc.TimeSeries {
			for _, area := range series.Areas {
				if !areaHit(area.Area.Name, needles) || len(area.Pops) == 0 {
					continue
				}
				if len(series.TimeDefines) != len(area.Pops) {
					continue
				}
				for i, raw := range area.Pops {
					if !slotOpen(series.TimeDefines, i, today) {
						continue
					}
					n, err := strconv.Atoi(strings.TrimSpace(raw))
					if err != nil {
						continue
					}
					if n > best {
						best = n
					}
				}
			}
		}
	}
	if best < 0 {
		return 0, false
	}
	return best, true
}

func areaHit(name string, needles []string) bool {
	for _, n := range needles {
		if n != "" && strings.Contains(name, n) {
			return true
		}
	}
	return false
}
