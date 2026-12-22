package decision

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/MiragePiyo/lunaria/internal/schema"
	"github.com/MiragePiyo/lunaria/internal/tools"
)

// View is the Decisions batch turned into the router and interject structs.
// RouterOK and InterjectOK are false when the acted-on answer is missing,
// low-confidence, or the call failed. Scene and mood do not force a fallback:
// a low-confidence scene stays empty so the chat path can skip the LLM router.
type View struct {
	Router      schema.Router
	RouterOK    bool
	Respond     bool
	InterjectOK bool
	Low         []string
}

// limits applies the default confidence and the tighter recall bar.
// Recall is true only at or above 0.9 (or the default, if that is higher).
// A probability between the two tails is left unset so the existing rule decides.
func limits(min float64) (def, recall float64) {
	if min <= 0 || min >= 1 {
		min = 0.7
	}
	recall = 0.9
	if min > recall {
		recall = min
	}
	return min, recall
}

// Interpret maps answers. min is LUNARIA_DECISION_MIN_CONFIDENCE.
// A noul probability strictly between 1-min and min is low-confidence.
// Recall uses a higher bar.
func Interpret(res Result, in Input, min float64) View {
	min, recallMin := limits(min)
	answers := res.Answers
	var low []string
	kind, kindOK := choiceAt(answers, "kind", min)
	if !kindOK {
		low = append(low, "kind")
	}
	switch kind {
	case "chat", "task", "fast", "think":
	default:
		kindOK = false
		if !contains(low, "kind") {
			low = append(low, "kind")
		}
	}
	weather, weatherOK := noulAt(answers, "intent_weather", min)
	search, searchOK := noulAt(answers, "intent_search", min)
	remind, remindOK := noulAt(answers, "intent_remind", min)
	sched, schedOK := noulAt(answers, "intent_schedule", min)
	for _, item := range []struct {
		key string
		ok  bool
	}{
		{"intent_weather", weatherOK},
		{"intent_search", searchOK},
		{"intent_remind", remindOK},
		{"intent_schedule", schedOK},
	} {
		if !item.ok {
			low = append(low, item.key)
		}
	}
	recallYes, recallOK := noulAt(answers, "recall", recallMin)
	if !recallOK {
		low = append(low, "recall")
	}
	respond, respondOK := noulAt(answers, "interject", min)
	if !respondOK {
		low = append(low, "interject")
	}

	scene, sceneOK := choiceAt(answers, "scene", min)
	if !sceneOK {
		scene = ""
	}
	mood, moodOK := choiceAt(answers, "mood", min)
	if !moodOK {
		mood = ""
	}
	router := schema.Router{
		Kind:  kind,
		Scene: schemaScene(scene),
		Mood:  schemaMood(mood),
	}
	if scene == "praised" && router.Mood == "" && moodOK {
		router.Mood = "praise"
	}
	if recallOK {
		router.Recall = &recallYes
	}

	intentTool, intents := sureIntent(weather, weatherOK, search, searchOK, remind, remindOK, sched, schedOK)
	routerOK := kindOK
	if kind == "fast" && intents != 1 {
		// Fast needs one tool. Leave it to the LLM router.
		routerOK = false
	}
	if intents == 1 && kind != "think" && kindOK {
		if args, ok := toolArgs(intentTool, in); ok {
			router.Kind = "fast"
			router.Tool = intentTool
			router.Args = args
		} else if kind == "fast" {
			routerOK = false
		} else if kind == "task" {
			router.Tool = intentTool
		}
	}
	if router.Kind == "" {
		routerOK = false
	}
	return View{
		Router:      router,
		RouterOK:    routerOK,
		Respond:     respond,
		InterjectOK: respondOK,
		Low:         low,
	}
}

func sureIntent(weather, weatherOK, search, searchOK, remind, remindOK, sched, schedOK bool) (string, int) {
	var tool string
	n := 0
	if weatherOK && weather {
		tool, n = "weather", n+1
	}
	if searchOK && search {
		tool, n = "guild_search", n+1
	}
	if remindOK && remind {
		tool, n = "remind", n+1
	}
	if schedOK && sched {
		tool, n = "schedule", n+1
	}
	if n != 1 {
		return "", n
	}
	return tool, 1
}

func toolArgs(tool string, in Input) (json.RawMessage, bool) {
	now := time.Now()
	if got, args, ok := tools.RouteContext(in.Content, in.PrevBot, now, time.Local); ok && got == tool {
		return args, true
	}
	switch tool {
	case "weather":
		return json.RawMessage(`{"place":""}`), true
	case "summary":
		return json.RawMessage(`{}`), true
	default:
		return nil, false
	}
}

func noulAt(answers map[string]Answer, key string, min float64) (yes, ok bool) {
	a, found := answers[key]
	if !found || (a.Type != "" && a.Type != "noul") {
		return false, false
	}
	p := a.Noul
	if p >= min {
		return true, true
	}
	if p <= 1-min {
		return false, true
	}
	return false, false
}

func choiceAt(answers map[string]Answer, key string, min float64) (string, bool) {
	a, found := answers[key]
	if !found || strings.TrimSpace(a.Choice) == "" {
		return "", false
	}
	conf := a.Confidence
	if conf <= 0 {
		conf = a.Probabilities[a.Choice]
	}
	if conf < min {
		return strings.TrimSpace(a.Choice), false
	}
	return strings.TrimSpace(a.Choice), true
}

func schemaScene(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "self-intro", "comfort", "teased", "praised", "mediate-fight", "greetings":
		return strings.ToLower(strings.TrimSpace(name))
	default:
		return ""
	}
}

func schemaMood(mood string) string {
	switch strings.ToLower(strings.TrimSpace(mood)) {
	case "praise", "insult":
		return strings.ToLower(strings.TrimSpace(mood))
	default:
		return ""
	}
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}
