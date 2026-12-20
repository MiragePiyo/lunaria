package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

func streamResponse(resp *http.Response) bool {
	if resp == nil {
		return false
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	return strings.Contains(ct, "text/event-stream")
}

func (c *Client) idle() time.Duration {
	if c != nil && c.Idle > 0 {
		return c.Idle
	}
	return 30 * time.Second
}

func (c *Client) collectStream(ctx context.Context, body io.ReadCloser) (Response, error) {
	sc := bufio.NewScanner(&idleReader{ctx: ctx, rc: body, idle: c.idle()})
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	var content, reasoning strings.Builder
	calls := map[int]*ToolCall{}
	var finish, model string
	var usage Usage
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Model   string          `json:"model"`
			Usage   json.RawMessage `json:"usage"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content          json.RawMessage `json:"content"`
					ReasoningContent json.RawMessage `json:"reasoning_content"`
					Reasoning        json.RawMessage `json:"reasoning"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Model != "" {
			model = chunk.Model
		}
		if len(chunk.Usage) > 0 && string(chunk.Usage) != "null" {
			usage = parseUsage(chunk.Usage)
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if choice.FinishReason != "" {
			finish = choice.FinishReason
		}
		visible, embedded := splitContent(choice.Delta.Content)
		content.WriteString(visible)
		if bit := reasoningField(choice.Delta.ReasoningContent); bit != "" {
			reasoning.WriteString(bit)
		} else if bit := reasoningField(choice.Delta.Reasoning); bit != "" {
			reasoning.WriteString(bit)
		} else if embedded != "" {
			reasoning.WriteString(embedded)
		}
		for _, call := range choice.Delta.ToolCalls {
			got := calls[call.Index]
			if got == nil {
				got = &ToolCall{}
				calls[call.Index] = got
			}
			if call.ID != "" {
				got.ID = call.ID
			}
			if call.Function.Name != "" {
				got.Name += call.Function.Name
			}
			got.Arguments += call.Function.Arguments
		}
	}
	if err := sc.Err(); err != nil {
		return Response{}, err
	}
	joined := content.String()
	// 思考タグが無い本文は、差分をそのままつなぐ。stripThink は全体の前後も落とす。
	spoken := joined
	if strings.Contains(joined, "<think>") || strings.Contains(joined, "</think>") {
		spoken = stripThink(joined)
	}
	text := visibleContent(spoken, reasoning.String(), finish)
	out := Response{
		Content:      text,
		Reasoning:    strings.TrimSpace(reasoning.String()),
		Model:        model,
		FinishReason: finish,
		Usage:        usage,
	}
	if len(calls) > 0 {
		idx := make([]int, 0, len(calls))
		for i := range calls {
			idx = append(idx, i)
		}
		sort.Ints(idx)
		for _, i := range idx {
			out.ToolCalls = append(out.ToolCalls, *calls[i])
		}
	}
	return out, nil
}

// idleReader は、トークンが idle のあいだ来なければ読み取りを打ち切る。
type idleReader struct {
	ctx  context.Context
	rc   io.ReadCloser
	idle time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	type result struct {
		n   int
		err error
	}
	ch := make(chan result, 1)
	go func() {
		n, err := r.rc.Read(p)
		ch <- result{n, err}
	}()
	timer := time.NewTimer(r.idle)
	defer timer.Stop()
	select {
	case <-r.ctx.Done():
		_ = r.rc.Close()
		return 0, r.ctx.Err()
	case <-timer.C:
		_ = r.rc.Close()
		return 0, context.DeadlineExceeded
	case got := <-ch:
		return got.n, got.err
	}
}
