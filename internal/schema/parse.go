// Package schema parses the JSON objects the model is asked to return.
package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Reply is the user-facing decision. IDs are filled either by the model or
// by the bot after it resolves reply_to_index against the fetched log.
type Reply struct {
	Mode             string
	ReplyToIndex     *int
	AddresseeName    string
	AddresseeID      string
	ReplyToMessageID string
	Text             string
	Reactions        []string
	Relationship     *RelDelta
}

// RelDelta is an optional per-turn proposal for the speaker's scores.
type RelDelta struct {
	Affinity     int
	Trust        int
	Exasperation int
	Aversion     int
	Reason       string
}

// Router decides chat, a tool task, or a fixed fast path.
// Scene and Mood are optional. Empty means the default behaviour.
type Router struct {
	Kind        string
	Ack         string
	Plan        string
	Tool        string
	Args        json.RawMessage
	Scene       string
	Mood        string
	Recall      *bool
	RecallQuery string
}

// ParseSpoken reads a spoken reply.
// The speech comes first. A trailing <<<meta>>> line holds mode and address.
// A single JSON object with a text field is still accepted.
func ParseSpoken(raw string) (Reply, error) {
	s := strings.TrimSpace(raw)
	const mark = "<<<meta>>>"
	if i := strings.LastIndex(s, mark); i >= 0 {
		speech := strings.TrimSpace(s[:i])
		reply, err := parseReply(s[i+len(mark):], false)
		if err != nil {
			return Reply{}, err
		}
		reply.Text = speech
		if reply.Mode == "" {
			reply.Mode = "reply"
		}
		return reply, nil
	}
	return ParseReply(s)
}

// ParseReply accepts the design's index form and the id form
// {mode, addressee_id, reply_to_message_id, text}.
func ParseReply(raw string) (Reply, error) {
	return parseReply(raw, true)
}

func parseReply(raw string, needText bool) (Reply, error) {
	obj, err := extractObject(raw)
	if err != nil {
		return Reply{}, err
	}
	var wire struct {
		Mode             string   `json:"mode"`
		ReplyToIndex     *flexInt `json:"reply_to_index"`
		AddresseeName    string   `json:"addressee_name"`
		AddresseeID      string   `json:"addressee_id"`
		ReplyToMessageID string   `json:"reply_to_message_id"`
		Text             string   `json:"text"`
		Reactions        []string `json:"reactions"`
		Relationship     *struct {
			Affinity     *flexInt `json:"affinity"`
			Trust        *flexInt `json:"trust"`
			Exasperation *flexInt `json:"exasperation"`
			Aversion     *flexInt `json:"aversion"`
			Reason       string   `json:"reason"`
		} `json:"relationship"`
	}
	if err := json.Unmarshal(obj, &wire); err != nil {
		return Reply{}, fmt.Errorf("reply json: %w", err)
	}
	mode := strings.ToLower(strings.TrimSpace(wire.Mode))
	switch mode {
	case "reply", "silent", "react":
	default:
		return Reply{}, fmt.Errorf("reply mode %q", wire.Mode)
	}
	out := Reply{
		Mode:             mode,
		AddresseeName:    strings.TrimSpace(wire.AddresseeName),
		AddresseeID:      strings.TrimSpace(wire.AddresseeID),
		ReplyToMessageID: strings.TrimSpace(wire.ReplyToMessageID),
		Text:             strings.TrimSpace(wire.Text),
		Reactions:        wire.Reactions,
	}
	if wire.Relationship != nil {
		out.Relationship = &RelDelta{
			Affinity:     flexVal(wire.Relationship.Affinity),
			Trust:        flexVal(wire.Relationship.Trust),
			Exasperation: flexVal(wire.Relationship.Exasperation),
			Aversion:     flexVal(wire.Relationship.Aversion),
			Reason:       strings.TrimSpace(wire.Relationship.Reason),
		}
	}
	if wire.ReplyToIndex != nil && wire.ReplyToIndex.Set {
		n := wire.ReplyToIndex.Val
		out.ReplyToIndex = &n
	}
	switch mode {
	case "reply":
		if needText && out.Text == "" {
			return Reply{}, fmt.Errorf("reply text is empty")
		}
		if needText && out.ReplyToIndex == nil && out.ReplyToMessageID == "" {
			return Reply{}, fmt.Errorf("reply needs reply_to_index or reply_to_message_id")
		}
	case "react":
		if len(out.Reactions) == 0 {
			return Reply{}, fmt.Errorf("react needs reactions")
		}
	}
	return out, nil
}

// Speak is a yes or no for joining a message, with a short reason.
type Speak struct {
	Respond bool
	Reason  string
}

// ParseSpeak reads {"respond":bool,"reason":string}.
func ParseSpeak(raw string) (Speak, error) {
	obj, err := extractObject(raw)
	if err != nil {
		return Speak{}, err
	}
	var wire struct {
		Respond bool   `json:"respond"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal(obj, &wire); err != nil {
		return Speak{}, fmt.Errorf("speak json: %w", err)
	}
	return Speak{Respond: wire.Respond, Reason: strings.TrimSpace(wire.Reason)}, nil
}

// ParseRouter reads {kind, ack, plan}.
func ParseRouter(raw string) (Router, error) {
	obj, err := extractObject(raw)
	if err != nil {
		return Router{}, err
	}
	var wire struct {
		Kind        string          `json:"kind"`
		Ack         string          `json:"ack"`
		Plan        string          `json:"plan"`
		Tool        string          `json:"tool"`
		Args        json.RawMessage `json:"args"`
		Scene       string          `json:"scene"`
		Mood        string          `json:"mood"`
		Recall      *bool           `json:"recall"`
		RecallQuery string          `json:"recall_query"`
	}
	if err := json.Unmarshal(obj, &wire); err != nil {
		return Router{}, fmt.Errorf("router json: %w", err)
	}
	kind := strings.ToLower(strings.TrimSpace(wire.Kind))
	switch kind {
	case "chat", "task", "fast", "think":
	default:
		return Router{}, fmt.Errorf("router kind %q", wire.Kind)
	}
	scene := normalizeRouterScene(wire.Scene)
	mood := normalizeRouterMood(wire.Mood)
	if mood == "" && scene == "praised" {
		mood = "praise"
	}
	return Router{
		Kind:        kind,
		Ack:         strings.TrimSpace(wire.Ack),
		Plan:        strings.TrimSpace(wire.Plan),
		Tool:        strings.TrimSpace(wire.Tool),
		Args:        bytes.TrimSpace(wire.Args),
		Scene:       scene,
		Mood:        mood,
		Recall:      wire.Recall,
		RecallQuery: strings.TrimSpace(wire.RecallQuery),
	}, nil
}

// normalizeRouterScene keeps a known scene file name. none and unknown are empty.
func normalizeRouterScene(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "self-intro", "comfort", "teased", "praised", "mediate-fight", "greetings":
		return strings.ToLower(strings.TrimSpace(name))
	default:
		return ""
	}
}

// normalizeRouterMood keeps praise or insult. neutral and unknown are empty.
func normalizeRouterMood(mood string) string {
	switch strings.ToLower(strings.TrimSpace(mood)) {
	case "praise", "insult":
		return strings.ToLower(strings.TrimSpace(mood))
	default:
		return ""
	}
}

// ParseStartIndex reads {start_index, reason}.
func ParseStartIndex(raw string) (int, error) {
	obj, err := extractObject(raw)
	if err != nil {
		return 0, err
	}
	var wire struct {
		Start flexInt `json:"start_index"`
	}
	if err := json.Unmarshal(obj, &wire); err != nil {
		return 0, fmt.Errorf("window json: %w", err)
	}
	if !wire.Start.Set {
		return 0, fmt.Errorf("start_index missing")
	}
	return wire.Start.Val, nil
}

type flexInt struct {
	Set bool
	Val int
}

func flexVal(f *flexInt) int {
	if f == nil || !f.Set {
		return 0
	}
	return f.Val
}

func (f *flexInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		f.Set = true
		f.Val = n
		return nil
	}
	n, err := strconv.Atoi(string(b))
	if err != nil {
		return err
	}
	f.Set = true
	f.Val = n
	return nil
}

// JSONObject returns the first JSON object in raw, ignoring fences and prose.
func JSONObject(raw string) ([]byte, error) {
	return extractObject(raw)
}

func extractObject(raw string) ([]byte, error) {
	s := stripFence(raw)
	start := strings.Index(s, "{")
	if start < 0 {
		return nil, fmt.Errorf("no json object")
	}
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				obj := []byte(s[start : i+1])
				if !json.Valid(obj) {
					return nil, fmt.Errorf("invalid json object")
				}
				return obj, nil
			}
		}
	}
	return nil, fmt.Errorf("unterminated json")
}

func stripFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	rest := s[3:]
	if i := strings.IndexByte(rest, '\n'); i >= 0 {
		rest = rest[i+1:]
	}
	rest = strings.TrimSpace(rest)
	rest = strings.TrimSuffix(rest, "```")
	return strings.TrimSpace(rest)
}
