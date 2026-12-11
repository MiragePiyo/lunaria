package schedule

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFuturePopIgnoresEarlierToday(t *testing.T) {
	now := time.Date(2026, 12, 8, 7, 0, 0, 0, tokyo)
	body := popSlots(now, []slot{
		{hour: 0, pop: "90"},
		{hour: 6, pop: "40"},
		{hour: 12, pop: "20"},
	})
	place := Place{Name: "香川", Source: "jma", Office: "370000", Areas: []Area{{Code: "370000", Name: "香川県"}}}
	if _, pop, ok := popLine([]byte(body), place, now); ok && pop >= 50 {
		t.Fatalf("past 90%% still counted %d", pop)
	}
	body = popSlots(now, []slot{
		{hour: 0, pop: "90"},
		{hour: 6, pop: "70"},
		{hour: 12, pop: "20"},
	})
	line, pop, ok := popLine([]byte(body), place, now)
	if !ok || pop != 70 || strings.Contains(line, "90") || !strings.Contains(line, "70%") {
		t.Fatalf("line %q pop %d ok %v", line, pop, ok)
	}
	if !strings.Contains(line, "6時") {
		t.Fatal(line)
	}
}

func TestWarningUsesSameStatus(t *testing.T) {
	place := Place{Name: "静岡西部", Source: "jma", Office: "220000", Areas: []Area{{Code: "220040", Name: "西部"}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != userAgent {
			t.Errorf("ua %s", r.Header.Get("User-Agent"))
		}
		switch {
		case strings.Contains(r.URL.Path, "heavy"):
			_, _ = w.Write([]byte(`{"areaTypes":[{"areas":[{"code":"220040","warnings":[{"code":"03","status":"発表"},{"code":"20","status":"発表"}]}]}]}`))
		case strings.Contains(r.URL.Path, "fog"):
			_, _ = w.Write([]byte(`{"areaTypes":[{"areas":[{"code":"220040","warnings":[{"code":"20","status":"発表"}]}]}]}`))
		case strings.Contains(r.URL.Path, "clear"):
			_, _ = w.Write([]byte(`{"areaTypes":[{"areas":[{"code":"220040","warnings":[{"code":"03","status":"解除"}]}]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	rep := &Report{Warning: srv.URL + "/heavy/"}
	line, speak, err := rep.Eval(context.Background(), Spec{
		Kind: KindWeather, Condition: "warning", Warning: "大雨", Places: []Place{place},
	}, time.Now())
	if err != nil || !speak || line != "静岡西部は大雨警報" {
		t.Fatalf("%v %q %v", speak, line, err)
	}
	rep.Warning = srv.URL + "/fog/"
	rep.fetch = nil
	_, speak, err = rep.Eval(context.Background(), Spec{
		Kind: KindWeather, Condition: "warning", Warning: "大雨", Places: []Place{place},
	}, time.Now())
	if err != nil || speak {
		t.Fatalf("fog speak %v err %v", speak, err)
	}
	rep.Warning = srv.URL + "/clear/"
	rep.fetch = nil
	_, speak, err = rep.Eval(context.Background(), Spec{
		Kind: KindWeather, Condition: "warning", Warning: "大雨", Places: []Place{place},
	}, time.Now())
	if err != nil || speak {
		t.Fatalf("cleared speak %v err %v", speak, err)
	}
}

func TestJMACacheAndUserAgent(t *testing.T) {
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if r.Header.Get("User-Agent") != userAgent {
			t.Errorf("ua %s", r.Header.Get("User-Agent"))
		}
		now := time.Date(2026, 12, 8, 7, 0, 0, 0, tokyo)
		_, _ = w.Write([]byte(popSlots(now, []slot{{hour: 6, pop: "80"}})))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 8, 7, 0, 0, 0, tokyo)
	rep := &Report{Forecast: srv.URL + "/", Now: func() time.Time { return now }}
	spec := Spec{Kind: KindWeather, Condition: "rain", MinPop: 50, Places: []Place{{
		Name: "香川", Source: "jma", Office: "370000", Areas: []Area{{Code: "370000", Name: "香川県"}},
	}}, Templates: []string{"{facts}"}}
	line, speak, err := rep.Eval(context.Background(), spec, now)
	if err != nil || !speak || !strings.Contains(line, "80%") {
		t.Fatalf("%v %q %v", speak, line, err)
	}
	if _, _, err := rep.Eval(context.Background(), spec, now); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("fetches %d", n)
	}
}

func TestEmptyPlaceRejected(t *testing.T) {
	_, err := Materialize(Builtin(), Intent{Kind: KindWeather, Condition: "rain"}, Draft{
		ChannelID: "c", MemberID: "u", Prompt: "雨", Cron: "0 7 * * *",
	})
	if err == nil {
		t.Fatal("empty places saved")
	}
	var pe *PlaceError
	if !errorAs(err, &pe) || pe.Name != "" {
		t.Fatal(err)
	}
	_, err = Materialize(Builtin(), Intent{Kind: KindWeather, Condition: "always", Places: []string{"存在しない島"}}, Draft{
		ChannelID: "c", MemberID: "u", Prompt: "存在しない島の天気", Cron: "0 7 * * *",
	})
	if err == nil || !strings.Contains(err.Error(), "存在しない島") {
		t.Fatal(err)
	}
}

func TestRunDoesNotFeedRequestToModel(t *testing.T) {
	const raw = "毎朝7時に静岡西部が豪雨のときだけ通知に追加してほしい"
	now := time.Date(2026, 12, 8, 7, 0, 0, 0, tokyo)
	spec := Spec{
		Kind: KindWeather, Condition: "warning", Warning: "大雨", Request: raw, Subject: "静岡西部の大雨",
		Places:    []Place{{Name: "静岡西部", Source: "jma", Office: "220000", Areas: []Area{{Code: "220040", Name: "西部"}}}},
		Templates: []string{"{facts}\n気をつけなさいよね"},
	}
	if strings.Contains(spec.Templates[0], raw) {
		t.Fatal("template copied the request")
	}
	rawSpec := spec.bytes()
	book := &fakeBook{rows: []Row{{
		ID: 5, ChannelID: "c", Prompt: "静岡西部の大雨", Cron: "0 7 * * *",
		NextRunAt: now, Spec: rawSpec, CheckKind: KindWeather,
	}}}
	var prompts []string
	var sent []string
	r := Runner{
		Book:   book,
		Report: &Report{Warning: warningServer(t).URL + "/"},
		Speak: speakerFunc(func(prompt, facts string) (string, error) {
			prompts = append(prompts, prompt+"\n"+facts)
			return raw, nil
		}),
		Send: func(_, text string) error {
			sent = append(sent, text)
			return nil
		},
		Now: func() time.Time { return now },
	}
	tick(context.Background(), r)
	if len(prompts) != 0 {
		t.Fatalf("model saw %q", prompts)
	}
	if len(sent) != 1 || strings.Contains(sent[0], raw) || !strings.Contains(sent[0], "大雨警報") {
		t.Fatalf("%#v", sent)
	}
}

func TestCombineSameMinute(t *testing.T) {
	now := time.Date(2026, 12, 8, 7, 0, 0, 0, tokyo)
	later := now.Add(30 * time.Minute)
	rain := []byte(`{"kind":"weather","condition":"always","places":[{"name":"香川","source":"jma","office":"370000","areas":[{"code":"370000","name":"香川県"}]}],"templates":["香川 {facts}"]}`)
	remind := []byte(`{"kind":"reminder","subject":"デイリー","mention_ids":["` + OwnerID + `"],"templates":["{mention} デイリー、終わった？"]}`)
	quiet := []byte(`{"kind":"weather","condition":"warning","warning":"大雨","places":[{"name":"静岡西部","source":"jma","office":"220000","areas":[{"code":"220040","name":"西部"}]}],"templates":["{facts}"]}`)
	book := &fakeBook{rows: []Row{
		{ID: 1, ChannelID: "c", Prompt: "雨", NextRunAt: now, Spec: rain, CheckKind: KindWeather},
		{ID: 5, ChannelID: "c", Prompt: "警報", NextRunAt: now, Spec: quiet, CheckKind: KindWeather},
		{ID: 4, ChannelID: "c", Prompt: "デイリー", NextRunAt: now, Spec: remind, CheckKind: KindReminder, MentionID: OwnerID},
		{ID: 9, ChannelID: "c", Prompt: "あと", NextRunAt: later, Spec: remind},
	}}
	var sent []string
	r := Runner{
		Book: book,
		Report: &Report{
			Forecast: forecastServer(t).URL + "/",
			Warning:  quietServer(t).URL + "/",
		},
		Send: func(_, text string) error {
			sent = append(sent, text)
			return nil
		},
		Now: func() time.Time { return now.Add(time.Minute) },
	}
	tick(context.Background(), r)
	if len(sent) != 2 {
		t.Fatalf("posts %d %#v", len(sent), sent)
	}
	if strings.Contains(sent[0], "静岡") || !strings.Contains(sent[0], "香川") || !strings.Contains(sent[0], "デイリー") {
		t.Fatal(sent[0])
	}
	if strings.Count(sent[0], "\n") < 1 {
		t.Fatal(sent[0])
	}
	if !strings.Contains(sent[1], "デイリー") {
		t.Fatal(sent[1])
	}
}

type slot struct {
	hour int
	pop  string
}

func popSlots(day time.Time, slots []slot) string {
	var times, pops []string
	for _, s := range slots {
		at := time.Date(day.Year(), day.Month(), day.Day(), s.hour, 0, 0, 0, tokyo)
		times = append(times, `"`+at.Format(time.RFC3339)+`"`)
		pops = append(pops, `"`+s.pop+`"`)
	}
	return `[{"timeSeries":[{"timeDefines":[` + strings.Join(times, ",") + `],"areas":[{"area":{"name":"香川県","code":"370000"},"pops":[` + strings.Join(pops, ",") + `]}]}]}]`
}

func warningServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"areaTypes":[{"areas":[{"code":"220040","warnings":[{"code":"03","status":"継続"}]}]}]}`))
	}))
}

func quietServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"areaTypes":[{"areas":[{"code":"220040","warnings":[{"code":"20","status":"発表"}]}]}]}`))
	}))
}

func forecastServer(t *testing.T) *httptest.Server {
	t.Helper()
	now := time.Date(2026, 12, 8, 7, 0, 0, 0, tokyo)
	body := popSlots(now, []slot{{hour: 6, pop: "10"}})
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
}

func errorAs(err error, target **PlaceError) bool {
	if err == nil {
		return false
	}
	pe, ok := err.(*PlaceError)
	if !ok {
		return false
	}
	*target = pe
	return true
}
