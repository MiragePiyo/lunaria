package llm

import "encoding/json"

// Message is one chat-completions message.
// Reasoning is replayed to the provider on tool turns and is never shown
// to Discord.
type Message struct {
	Role       string
	Content    string
	Reasoning  string
	ToolCalls  []ToolCall
	ToolCallID string
}

// ToolCall is a function call requested by the model.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// ToolDef is a tool the model is allowed to name.
type ToolDef struct {
	Name        string
	Description string
	Parameters  any
}

// Request is one completion.
type Request struct {
	Kind       string
	Session    string
	Messages   []Message
	MaxTokens  int
	JSONSchema map[string]any
	// JSONObject は response_format.type=json_object。
	// DeepSeek は json_schema を受け取らない。JSONSchema があるときはそちらを使う。
	JSONObject  bool
	SchemaName  string
	Tools       []ToolDef
	ToolChoice  string
	Temperature *float64
	// Model が空でなければクライアントの既定モデルを上書きする。
	Model string
	// EffortSet が真のとき Effort を使う。空なら reasoning_effort を付けない。
	Effort    string
	EffortSet bool
	// NoFallback が真のとき、429 / 5xx / タイムアウトの自動再試行をしない。
	NoFallback bool
	// Long は HTML やコードのように長い本文が出る返事。待ちを伸ばしてストリームする。
	Long bool
	// Stream が真のとき chat completions を SSE で受け、トークンの途切れで切る。
	Stream bool
}

// Usage is the portion of the provider usage object we store.
type Usage struct {
	Model            string
	PromptTokens     int
	CachedTokens     int
	CacheRead        int
	CompletionTokens int
	ReasoningTokens  int
	Allowance        *float64
	Raw              json.RawMessage
}

// Response is the assistant turn with reasoning already separated.
type Response struct {
	Content      string
	Reasoning    string
	ToolCalls    []ToolCall
	Usage        Usage
	Model        string
	FinishReason string
	// Effort は実際に送った reasoning_effort。空は未指定。
	Effort string
	// SentMaxTokens は予算を足したあとに送った max_tokens。
	SentMaxTokens int
}
