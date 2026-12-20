package llm

import (
	"bytes"
	"encoding/json"
	"strings"
)

// splitContent reads a chat content field. Providers may send a string or an
// array of typed chunks such as thinking and text. Thinking is returned
// separately and is never mixed into the visible reply. Unknown shapes yield
// empty strings so raw JSON is not treated as model text.
func splitContent(raw json.RawMessage) (text, reasoning string) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return "", ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, ""
	}
	if raw[0] == '[' {
		var parts []json.RawMessage
		if err := json.Unmarshal(raw, &parts); err != nil {
			return "", ""
		}
		var tb, rb strings.Builder
		for _, part := range parts {
			t, r := splitContentPart(part)
			tb.WriteString(t)
			rb.WriteString(r)
		}
		return tb.String(), rb.String()
	}
	if raw[0] == '{' {
		return splitContentPart(raw)
	}
	return "", ""
}

func splitContentPart(raw json.RawMessage) (text, reasoning string) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return "", ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, ""
	}
	var obj struct {
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		Thinking json.RawMessage `json:"thinking"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", ""
	}
	switch strings.ToLower(strings.TrimSpace(obj.Type)) {
	case "thinking", "reasoning":
		return "", thinkingText(obj.Thinking)
	case "text", "":
		if obj.Text != "" {
			return obj.Text, ""
		}
		if len(bytes.TrimSpace(obj.Thinking)) > 0 {
			return "", thinkingText(obj.Thinking)
		}
		return "", ""
	default:
		if obj.Text != "" {
			return obj.Text, ""
		}
		return "", ""
	}
}

func thinkingText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	if raw[0] == '[' {
		var parts []json.RawMessage
		if err := json.Unmarshal(raw, &parts); err != nil {
			return ""
		}
		var b strings.Builder
		for _, part := range parts {
			t, r := splitContentPart(part)
			b.WriteString(t)
			b.WriteString(r)
		}
		return b.String()
	}
	t, r := splitContentPart(raw)
	return t + r
}

func reasoningField(raw json.RawMessage) string {
	text, reasoning := splitContent(raw)
	if strings.TrimSpace(reasoning) != "" {
		return strings.TrimSpace(reasoning)
	}
	return strings.TrimSpace(text)
}
