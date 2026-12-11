package schema

// ReplySchema is the structured output for a user-facing turn.
func ReplySchema() map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []string{"mode"},
		"properties": map[string]any{
			"mode":                map[string]any{"enum": []string{"reply", "silent", "react"}},
			"reply_to_index":      map[string]any{"type": []any{"integer", "null"}},
			"addressee_name":      map[string]any{"type": []any{"string", "null"}},
			"addressee_id":        map[string]any{"type": []any{"string", "null"}},
			"reply_to_message_id": map[string]any{"type": []any{"string", "null"}},
			"text":                map[string]any{"type": "string"},
			"reactions": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "string"},
			},
			"relationship": map[string]any{
				"type": []any{"object", "null"},
				"properties": map[string]any{
					"affinity":     map[string]any{"type": "integer"},
					"trust":        map[string]any{"type": "integer"},
					"exasperation": map[string]any{"type": "integer"},
					"aversion":     map[string]any{"type": "integer"},
					"reason":       map[string]any{"type": "string"},
				},
			},
		},
	}
}

// RouterSchema separates chat from a tool task.
func RouterSchema() map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []string{"kind"},
		"properties": map[string]any{
			"kind": map[string]any{"enum": []string{"chat", "task", "fast", "think"}},
			"ack":  map[string]any{"type": []any{"string", "null"}},
			"plan": map[string]any{"type": []any{"string", "null"}},
			"tool": map[string]any{"type": []any{"string", "null"}},
			"args": map[string]any{"type": []any{"object", "null"}},
			"scene": map[string]any{
				"type": []any{"string", "null"},
				"enum": []any{"none", "self-intro", "comfort", "teased", "praised", "mediate-fight", "greetings", nil},
			},
			"mood": map[string]any{
				"type": []any{"string", "null"},
				"enum": []any{"neutral", "praise", "insult", nil},
			},
			"recall":       map[string]any{"type": []any{"boolean", "null"}},
			"recall_query": map[string]any{"type": []any{"string", "null"}},
		},
	}
}

// SpeakSchema is the small decision for a name mention or a continuation.
func SpeakSchema() map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []string{"respond", "reason"},
		"properties": map[string]any{
			"respond": map[string]any{"type": "boolean"},
			"reason":  map[string]any{"type": "string"},
		},
	}
}

// WindowSchema asks only for the start index.
func WindowSchema() map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []string{"start_index"},
		"properties": map[string]any{
			"start_index": map[string]any{"type": "integer", "minimum": 0},
			"reason":      map[string]any{"type": "string"},
		},
	}
}
