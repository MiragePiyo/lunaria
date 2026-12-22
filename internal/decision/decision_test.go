package decision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClassifyRequestAndParse(t *testing.T) {
	var gotHeader, gotPath string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("x-goog-api-key")
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{
		  "answers":{
		    "interject":{"type":"noul","noul":0.91,"confidence":0.91},
		    "kind":{"type":"choice","choice":"chat","confidence":0.93,"probabilities":{"chat":0.93,"fast":0.03,"task":0.02,"think":0.02}},
		    "intent_weather":{"type":"noul","noul":0.04,"confidence":0.96},
		    "intent_search":{"type":"noul","noul":0.02,"confidence":0.98},
		    "intent_remind":{"type":"noul","noul":0.02,"confidence":0.98},
		    "intent_schedule":{"type":"noul","noul":0.02,"confidence":0.98},
		    "recall":{"type":"noul","noul":0.08,"confidence":0.92},
		    "scene":{"type":"choice","choice":"none","confidence":0.9,"probabilities":{"none":0.9}},
		    "mood":{"type":"choice","choice":"neutral","confidence":0.9,"probabilities":{"neutral":0.9}}
		  },
		  "usage":{"total_input_tokens":140,"total_output_tokens":0,"total_tokens":140}
		}`))
	}))
	defer srv.Close()
	client := &Client{APIKey: "test-key", Model: "gemini-decision-2", Endpoint: srv.URL + "/v1beta/decisions", Timeout: time.Second}
	res, err := client.Classify(context.Background(), Input{
		Kind: "continuation", Author: "太郎", Content: "じゃあ愛知で",
		Recent: "a\nb\nc\nd\ne\nf\ng", PrevBot: "どこの天気？",
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotHeader != "test-key" || gotPath != "/v1beta/decisions" {
		t.Fatalf("header %s path %s", gotHeader, gotPath)
	}
	if body["model"] != "gemini-decision-2" {
		t.Fatalf("model %v", body["model"])
	}
	input, _ := body["input"].(string)
	if !strings.Contains(input, "じゃあ愛知で") || strings.Contains(input, "\na\n") {
		t.Fatalf("state %q", input)
	}
	qs, _ := body["questions"].(map[string]any)
	for _, key := range []string{"interject", "kind", "intent_weather", "intent_search", "intent_remind", "intent_schedule", "recall", "scene", "mood"} {
		if qs[key] == nil {
			t.Fatalf("missing %s", key)
		}
	}
	kind, _ := qs["kind"].(map[string]any)
	if kind["type"] != "choice" || kind["instructions"] == "" {
		t.Fatalf("kind %#v", kind)
	}
	search, _ := qs["intent_search"].(map[string]any)
	searchInstr, _ := search["instructions"].(string)
	if !strings.Contains(searchInstr, "事実の誤り") || !strings.Contains(searchInstr, "元ネタ") {
		t.Fatalf("search %#v", search["instructions"])
	}
	interject, _ := qs["interject"].(map[string]any)
	interjectYes := ""
	if criteria, ok := interject["criteria"].(map[string]any); ok {
		interjectYes, _ = criteria["true_description"].(string)
	}
	if !strings.Contains(interjectYes, "continuation") || !strings.Contains(interjectYes, "やり直し") {
		t.Fatalf("interject %#v", interject)
	}
	raw, _ := json.Marshal(qs)
	if strings.Contains(string(raw), "none_of_the_above") {
		t.Fatal("catch-all key must not be none_of_the_above")
	}
	if res.Answers["kind"].Choice != "chat" || res.Usage.TotalInputTokens != 140 || res.Usage.TotalOutputTokens != 0 || res.TokenEstimate <= 0 {
		t.Fatalf("%+v", res)
	}
	view := Interpret(res, Input{Content: "じゃあ愛知で"}, 0.8)
	if !view.RouterOK || view.Router.Kind != "chat" || !view.InterjectOK || !view.Respond {
		t.Fatalf("%+v", view)
	}
}

func TestLowConfidenceAndQuota(t *testing.T) {
	low := Answer{Type: "choice", Choice: "fast", Confidence: 0.4, Probabilities: map[string]float64{"fast": 0.4, "chat": 0.3, "task": 0.2, "think": 0.1}}
	res := Result{Answers: map[string]Answer{
		"kind":            low,
		"interject":       {Type: "noul", Noul: 0.55, Confidence: 0.55},
		"intent_weather":  {Type: "noul", Noul: 0.92, Confidence: 0.92},
		"intent_search":   {Type: "noul", Noul: 0.02, Confidence: 0.98},
		"intent_remind":   {Type: "noul", Noul: 0.02, Confidence: 0.98},
		"intent_schedule": {Type: "noul", Noul: 0.02, Confidence: 0.98},
		"recall":          {Type: "noul", Noul: 0.5, Confidence: 0.5},
		"scene":           {Type: "choice", Choice: "greetings", Confidence: 0.4},
		"mood":            {Type: "choice", Choice: "neutral", Confidence: 0.2},
	}}
	view := Interpret(res, Input{Content: "天気は？", PrevBot: ""}, 0.8)
	if view.RouterOK || view.InterjectOK || view.Router.Scene != "" {
		t.Fatalf("%+v", view)
	}
	hint := NewReady("live", Input{Content: "天気は？"}, res, nil, 0.8)
	if _, ok := hint.Router(); ok {
		t.Fatal("low confidence used")
	}
	if _, ok := hint.Interject(); ok {
		t.Fatal("low interject used")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"quota exceeded for test-key"}}`))
	}))
	defer srv.Close()
	client := &Client{APIKey: "test-key", Endpoint: srv.URL, Timeout: time.Second}
	_, err := client.Classify(context.Background(), Input{Content: "こんにちは"})
	var api *APIError
	if !errors.As(err, &api) || !api.Quota || api.Status != 429 || strings.Contains(err.Error(), "test-key") {
		t.Fatalf("%v", err)
	}
	failed := NewReady("live", Input{Content: "こんにちは"}, Result{}, err, 0.8)
	if _, ok := failed.Router(); ok {
		t.Fatal("error used")
	}
}

func TestRecallUsesHigherBar(t *testing.T) {
	base := func(p float64) Result {
		return Result{Answers: map[string]Answer{
			"kind":            {Type: "choice", Choice: "chat", Confidence: 0.92},
			"interject":       {Type: "noul", Noul: 0.05, Confidence: 0.95},
			"intent_weather":  {Type: "noul", Noul: 0.02, Confidence: 0.98},
			"intent_search":   {Type: "noul", Noul: 0.02, Confidence: 0.98},
			"intent_remind":   {Type: "noul", Noul: 0.02, Confidence: 0.98},
			"intent_schedule": {Type: "noul", Noul: 0.02, Confidence: 0.98},
			"recall":          {Type: "noul", Noul: p, Confidence: max(p, 1-p)},
			"scene":           {Type: "choice", Choice: "none", Confidence: 0.9},
			"mood":            {Type: "choice", Choice: "neutral", Confidence: 0.9},
		}}
	}
	mid := Interpret(base(0.85), Input{Content: "この前の話"}, 0.8)
	if !mid.RouterOK || mid.Router.Recall != nil {
		t.Fatalf("mid %+v", mid)
	}
	yes := Interpret(base(0.93), Input{Content: "この前の話"}, 0.8)
	if !yes.RouterOK || yes.Router.Recall == nil || !*yes.Router.Recall {
		t.Fatalf("yes %+v", yes)
	}
	no := Interpret(base(0.05), Input{Content: "うん"}, 0.8)
	if !no.RouterOK || no.Router.Recall == nil || *no.Router.Recall {
		t.Fatalf("no %+v", no)
	}
}

func TestStateKeepsLunaria(t *testing.T) {
	got := State(Input{
		Recent:  "花子: 古い\nルナリア: どこの天気？\n太郎: 1\n花子: 2\n太郎: 3\n花子: 4\n太郎: 5",
		Content: "じゃあ愛知で",
	})
	if !strings.Contains(got, "ルナリア: どこの天気？") || strings.Contains(got, "花子: 古い") {
		t.Fatal(got)
	}
}

func TestWeatherFollowMapped(t *testing.T) {
	res := Result{Answers: map[string]Answer{
		"kind":            {Type: "choice", Choice: "chat", Confidence: 0.9},
		"interject":       {Type: "noul", Noul: 0.93, Confidence: 0.93},
		"intent_weather":  {Type: "noul", Noul: 0.96, Confidence: 0.96},
		"intent_search":   {Type: "noul", Noul: 0.02, Confidence: 0.98},
		"intent_remind":   {Type: "noul", Noul: 0.02, Confidence: 0.98},
		"intent_schedule": {Type: "noul", Noul: 0.02, Confidence: 0.98},
		"recall":          {Type: "noul", Noul: 0.04, Confidence: 0.96},
		"scene":           {Type: "choice", Choice: "none", Confidence: 0.88},
		"mood":            {Type: "choice", Choice: "neutral", Confidence: 0.9},
	}}
	view := Interpret(res, Input{Content: "じゃあ愛知で", PrevBot: "どこの天気を見る？"}, 0.8)
	if !view.RouterOK || view.Router.Kind != "fast" || view.Router.Tool != "weather" || !strings.Contains(string(view.Router.Args), "愛知") {
		t.Fatalf("%+v args %s", view, view.Router.Args)
	}
}

func TestShadowDoesNotBlock(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		<-release
		_, _ = w.Write([]byte(`{"answers":{"interject":{"type":"noul","noul":0.1,"confidence":0.9},"kind":{"type":"choice","choice":"chat","confidence":0.9}},"usage":{"total_input_tokens":40,"total_output_tokens":0}}`))
	}))
	defer srv.Close()
	svc := &Service{
		Client: &Client{APIKey: "test-key", Endpoint: srv.URL, Timeout: 2 * time.Second},
		Mode:   "shadow",
		Min:    0.8,
	}
	begin := time.Now()
	hint := svc.Start(context.Background(), Input{Content: "続き"})
	if hint == nil || time.Since(begin) > 150*time.Millisecond {
		t.Fatalf("start blocked %s", time.Since(begin))
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request was not sent")
	}
	logged := make(chan string, 1)
	hint.emitFn = func(msg string, args ...any) {
		blob := msg + " " + fmt.Sprint(args...)
		if strings.Contains(blob, "続き") {
			t.Errorf("log included message text: %s", blob)
		}
		logged <- msg
	}
	respond := true
	hint.NoteInterject(respond)
	hint.NoteRouter("chat", "", nil, nil)
	reportAt := time.Now()
	hint.Report()
	if time.Since(reportAt) > 50*time.Millisecond {
		t.Fatalf("report blocked %s", time.Since(reportAt))
	}
	select {
	case <-logged:
		t.Fatal("logged before the response")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case msg := <-logged:
		if msg != "decision shadow" {
			t.Fatalf("log %s", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shadow log missing")
	}
	if _, ok := hint.Router(); ok {
		t.Fatal("shadow affected routing")
	}
}

func TestDefaultModel(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"answers":{"interject":{"type":"noul","noul":0.1,"confidence":0.9},"kind":{"type":"choice","choice":"chat","confidence":0.9}},"usage":{"total_input_tokens":40,"total_output_tokens":0}}`))
	}))
	defer srv.Close()
	client := &Client{APIKey: "test-key", Endpoint: srv.URL, Timeout: time.Second}
	if _, err := client.Classify(context.Background(), Input{Content: "こんにちは"}); err != nil {
		t.Fatal(err)
	}
	if body["model"] != "gemini-decision-2" {
		t.Fatalf("default model %v", body["model"])
	}
}

func TestNoulFullUnitInterval(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
		  "answers":{
		    "interject":{"type":"noul","noul":1,"confidence":1},
		    "kind":{"type":"choice","choice":"chat","confidence":0.93,"probabilities":{"chat":0.93,"fast":0.03,"task":0.02,"think":0.02}},
		    "intent_weather":{"type":"noul","noul":0,"confidence":1},
		    "intent_search":{"type":"noul","noul":0.005,"confidence":0.995},
		    "intent_remind":{"type":"noul","noul":0.001,"confidence":0.999},
		    "intent_schedule":{"type":"noul","noul":0,"confidence":1},
		    "recall":{"type":"noul","noul":0.995,"confidence":0.995},
		    "scene":{"type":"choice","choice":"none","confidence":0.9,"probabilities":{"none":0.9}},
		    "mood":{"type":"choice","choice":"neutral","confidence":0.9,"probabilities":{"neutral":0.9}}
		  },
		  "usage":{"total_input_tokens":80,"total_output_tokens":0,"total_tokens":80}
		}`))
	}))
	defer srv.Close()
	client := &Client{APIKey: "test-key", Model: "gemini-decision-2", Endpoint: srv.URL, Timeout: time.Second}
	res, err := client.Classify(context.Background(), Input{Content: "この前の話"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Answers["intent_weather"].Noul != 0 || res.Answers["interject"].Noul != 1 {
		t.Fatalf("edges %+v", res.Answers)
	}
	if res.Answers["intent_search"].Noul != 0.005 || res.Answers["recall"].Noul != 0.995 {
		t.Fatalf("tails %+v", res.Answers)
	}
	view := Interpret(res, Input{Content: "この前の話"}, 0.8)
	if !view.RouterOK || view.Router.Kind != "chat" || !view.InterjectOK || !view.Respond {
		t.Fatalf("%+v", view)
	}
	if view.Router.Recall == nil || !*view.Router.Recall {
		t.Fatalf("recall %+v", view.Router.Recall)
	}
	no := Interpret(Result{Answers: map[string]Answer{
		"kind":            {Type: "choice", Choice: "chat", Confidence: 0.92},
		"interject":       {Type: "noul", Noul: 0, Confidence: 1},
		"intent_weather":  {Type: "noul", Noul: 0.005, Confidence: 0.995},
		"intent_search":   {Type: "noul", Noul: 0, Confidence: 1},
		"intent_remind":   {Type: "noul", Noul: 0.001, Confidence: 0.999},
		"intent_schedule": {Type: "noul", Noul: 0, Confidence: 1},
		"recall":          {Type: "noul", Noul: 0, Confidence: 1},
		"scene":           {Type: "choice", Choice: "none", Confidence: 0.9},
		"mood":            {Type: "choice", Choice: "neutral", Confidence: 0.9},
	}}, Input{Content: "うん"}, 0.8)
	if !no.RouterOK || !no.InterjectOK || no.Respond || no.Router.Recall == nil || *no.Router.Recall {
		t.Fatalf("zero %+v", no)
	}
	yes := Interpret(Result{Answers: map[string]Answer{
		"kind":            {Type: "choice", Choice: "chat", Confidence: 0.92},
		"interject":       {Type: "noul", Noul: 0.999, Confidence: 0.999},
		"intent_weather":  {Type: "noul", Noul: 1, Confidence: 1},
		"intent_search":   {Type: "noul", Noul: 0, Confidence: 1},
		"intent_remind":   {Type: "noul", Noul: 0, Confidence: 1},
		"intent_schedule": {Type: "noul", Noul: 0, Confidence: 1},
		"recall":          {Type: "noul", Noul: 1, Confidence: 1},
		"scene":           {Type: "choice", Choice: "none", Confidence: 0.9},
		"mood":            {Type: "choice", Choice: "neutral", Confidence: 0.9},
	}}, Input{Content: "天気は？"}, 0.8)
	if !yes.RouterOK || yes.Router.Kind != "fast" || yes.Router.Tool != "weather" || !yes.Respond {
		t.Fatalf("one %+v", yes)
	}
}
