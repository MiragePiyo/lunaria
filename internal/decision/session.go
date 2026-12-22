package decision

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Service is the process-wide classifier. Mode is off, shadow, or live.
type Service struct {
	Client *Client
	Mode   string
	Min    float64
}

// Hint is one in-flight or finished classification for a single message.
// Shadow never waits on it. Live has already finished when Start returns.
type Hint struct {
	mode string
	min  float64
	in   Input

	done chan struct{}

	mu       sync.Mutex
	verdict  Result
	err      error
	view     View
	ready    bool
	reported bool

	interjectSource string
	routerSource    string
	llmRespond      *bool
	llmKind         string
	llmTool         string
	llmRecall       *bool
	llmRouterErr    string

	emitFn func(msg string, args ...any)
}

// Start fires one Decisions request.
// Shadow returns before the response. Live waits up to the client timeout.
// A nil service, off mode, or missing client returns nil and changes nothing.
func (s *Service) Start(ctx context.Context, in Input) *Hint {
	if s == nil || s.Client == nil {
		return nil
	}
	mode := strings.TrimSpace(s.Mode)
	if mode == "" || mode == "off" {
		return nil
	}
	if mode != "shadow" && mode != "live" {
		return nil
	}
	min := s.Min
	if min <= 0 {
		min = 0.7
	}
	h := &Hint{
		mode: mode,
		min:  min,
		in:   in,
		done: make(chan struct{}),
	}
	callCtx := ctx
	if mode == "shadow" || callCtx == nil {
		// Shadow must outlive the message handler. The client still times out.
		callCtx = context.Background()
	}
	run := func() {
		defer close(h.done)
		res, err := s.Client.Classify(callCtx, in)
		view := View{}
		if err == nil {
			view = Interpret(res, in, min)
		}
		h.mu.Lock()
		h.verdict = res
		h.err = err
		h.view = view
		h.ready = true
		h.mu.Unlock()
	}
	if mode == "live" {
		run()
		return h
	}
	go run()
	return h
}

// NewReady is a finished hint for tests. It does not call the network.
func NewReady(mode string, in Input, res Result, err error, min float64) *Hint {
	if min <= 0 {
		min = 0.7
	}
	h := &Hint{
		mode:  mode,
		min:   min,
		in:    in,
		done:  make(chan struct{}),
		ready: true,
	}
	close(h.done)
	h.verdict = res
	h.err = err
	if err == nil {
		h.view = Interpret(res, in, min)
	}
	return h
}

// Router returns the mapped router when live mode is confident enough to act.
func (h *Hint) Router() (View, bool) {
	if h == nil || h.mode != "live" {
		return View{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.ready || h.err != nil || !h.view.RouterOK {
		return h.view, false
	}
	return h.view, true
}

// Interject returns whether to respond when the noul answer is confident.
func (h *Hint) Interject() (respond bool, ok bool) {
	if h == nil || h.mode != "live" {
		return false, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.ready || h.err != nil || !h.view.InterjectOK {
		return false, false
	}
	return h.view.Respond, true
}

// SetInterjectSource records decision, llm, or skipped for the live log.
func (h *Hint) SetInterjectSource(source string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.interjectSource = source
	h.mu.Unlock()
}

// SetRouterSource records decision, llm, or skipped for the live log.
func (h *Hint) SetRouterSource(source string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.routerSource = source
	h.mu.Unlock()
}

// NoteInterject stores the LLM decider result for the shadow comparison.
func (h *Hint) NoteInterject(respond bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.llmRespond = &respond
	h.mu.Unlock()
}

// NoteRouter stores the LLM router result for the shadow comparison.
func (h *Hint) NoteRouter(kind, tool string, recall *bool, err error) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.llmKind = kind
	h.llmTool = tool
	if recall != nil {
		v := *recall
		h.llmRecall = &v
	}
	if err != nil {
		h.llmRouterErr = err.Error()
	}
	h.mu.Unlock()
}

// Report logs one structured line. Shadow waits for the HTTP call on another
// goroutine, so the caller does not block. Live logs immediately.
func (h *Hint) Report() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.reported {
		h.mu.Unlock()
		return
	}
	h.reported = true
	mode := h.mode
	h.mu.Unlock()
	if mode == "live" {
		h.emit(h.liveArgs())
		return
	}
	if mode == "shadow" {
		go h.logShadow()
	}
}

func (h *Hint) logShadow() {
	select {
	case <-h.done:
	case <-time.After(4 * time.Second):
	}
	h.emit(h.shadowArgs())
}

func (h *Hint) emit(args []any) {
	msg := "decision " + h.mode
	if h.emitFn != nil {
		h.emitFn(msg, args...)
		return
	}
	slog.Info(msg, args...)
}

func (h *Hint) liveArgs() []any {
	h.mu.Lock()
	defer h.mu.Unlock()
	args := h.commonArgs()
	return args
}

func (h *Hint) shadowArgs() []any {
	h.mu.Lock()
	defer h.mu.Unlock()
	agreeInterject := false
	if h.llmRespond != nil && h.view.InterjectOK {
		agreeInterject = *h.llmRespond == h.view.Respond
	}
	agreeKind := false
	if h.llmKind != "" && h.view.RouterOK {
		agreeKind = h.llmKind == h.view.Router.Kind
		if h.view.Router.Tool != "" && h.llmTool != "" {
			agreeKind = agreeKind && h.llmTool == h.view.Router.Tool
		}
	}
	agreeRecall := false
	if h.llmRecall != nil && h.view.Router.Recall != nil && h.view.RouterOK {
		agreeRecall = *h.llmRecall == *h.view.Router.Recall
	}
	args := h.commonArgs()
	args = append(args,
		"agree_interject", agreeInterject,
		"agree_kind", agreeKind,
		"agree_recall", agreeRecall,
		"llm_kind", h.llmKind,
		"llm_tool", h.llmTool,
	)
	if h.llmRespond != nil {
		args = append(args, "llm_respond", *h.llmRespond)
	}
	if h.llmRecall != nil {
		args = append(args, "llm_recall", *h.llmRecall)
	}
	if h.llmRouterErr != "" {
		args = append(args, "llm_err_class", "error")
	}
	return args
}

func (h *Hint) commonArgs() []any {
	interjectSource := blank(h.interjectSource, "skipped")
	routerSource := blank(h.routerSource, "skipped")
	args := []any{
		"mode", h.mode,
		"interject_source", interjectSource,
		"router_source", routerSource,
		"interject_why", sourceWhy(interjectSource, h.view.InterjectOK, h.err, h.view.Low),
		"router_why", sourceWhy(routerSource, h.view.RouterOK, h.err, h.view.Low),
		"model_kind", h.view.Router.Kind,
		"tool", h.view.Router.Tool,
		"respond", h.view.Respond,
		"latency_ms", h.verdict.Latency.Milliseconds(),
		"input_tokens", h.verdict.Usage.TotalInputTokens,
		"token_estimate", h.verdict.TokenEstimate,
	}
	return append(args, answerArgs(h.verdict)...)
}

func sourceWhy(source string, ok bool, err error, low []string) string {
	if source != "llm" {
		return ""
	}
	if err != nil {
		return errClass(err)
	}
	if ok {
		return ""
	}
	if len(low) == 0 {
		return "low"
	}
	return "low:" + strings.Join(low, ",")
}

func errClass(err error) string {
	if err == nil {
		return ""
	}
	var api *APIError
	if errors.As(err, &api) {
		if api.Quota || api.Status == http.StatusTooManyRequests {
			return "quota"
		}
		return "http"
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "timeout") || strings.Contains(err.Error(), "deadline") {
		return "timeout"
	}
	return "error"
}

func answerArgs(res Result) []any {
	var args []any
	for _, key := range []string{"interject", "kind", "intent_weather", "intent_search", "intent_remind", "intent_schedule", "recall", "scene", "mood"} {
		a, ok := res.Answers[key]
		if !ok {
			continue
		}
		if a.Type == "choice" || a.Choice != "" {
			args = append(args, key, a.Choice, key+"_p", a.Confidence)
			continue
		}
		args = append(args, key, a.Noul, key+"_p", a.Confidence)
	}
	return args
}

func blank(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
