package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	StopEndTurn   = "end_turn"
	StopToolUse   = "tool_use"
	StopMaxTokens = "max_tokens"
	StopRefusal   = "refusal"
)

type ToolDef struct {
	Name        string
	Description string
	Schema      map[string]any
}

type ToolUse struct {
	ID    string
	Name  string
	Input json.RawMessage
}

type ToolResult struct {
	ToolUseID string
	Content   string
	IsError   bool
}

type Reply struct {
	StopReason string
	// Raw is the assistant message exactly as it goes back into history.
	Raw      json.RawMessage
	Text     string
	ToolUses []ToolUse
}

// LLM hides the provider's message format from the agent loop: history entries are
// opaque provider messages built only through UserMessage, ToolResults and Reply.Raw.
type LLM interface {
	Next(ctx context.Context, system string, history []json.RawMessage, tools []ToolDef) (*Reply, error)
	UserMessage(text string) json.RawMessage
	ToolResults(results []ToolResult) []json.RawMessage
}

// OpenAI talks to the Chat Completions API with function calling.
type OpenAI struct {
	APIKey  string
	Model   string
	BaseURL string
	HTTP    *http.Client
}

func NewOpenAI(apiKey, model string) *OpenAI {
	return &OpenAI{APIKey: apiKey, Model: model, BaseURL: "https://api.openai.com", HTTP: &http.Client{Timeout: 90 * time.Second}}
}

type oaFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type oaToolCall struct {
	ID       string     `json:"id"`
	Type     string     `json:"type"`
	Function oaFunction `json:"function"`
}

type oaMessage struct {
	Role       string       `json:"role"`
	Content    *string      `json:"content"`
	ToolCalls  []oaToolCall `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func (c *OpenAI) UserMessage(text string) json.RawMessage {
	return mustJSON(map[string]string{"role": "user", "content": text})
}

func (c *OpenAI) ToolResults(results []ToolResult) []json.RawMessage {
	out := make([]json.RawMessage, len(results))
	for i, r := range results {
		content := r.Content
		if r.IsError {
			content = "錯誤：" + content
		}
		out[i] = mustJSON(map[string]string{"role": "tool", "tool_call_id": r.ToolUseID, "content": content})
	}
	return out
}

func (c *OpenAI) Next(ctx context.Context, system string, history []json.RawMessage, tools []ToolDef) (*Reply, error) {
	messages := make([]json.RawMessage, 0, len(history)+1)
	messages = append(messages, mustJSON(map[string]string{"role": "system", "content": system}))
	messages = append(messages, repairToolResults(history)...)

	body := map[string]any{
		"model":    c.Model,
		"messages": messages,
		// gpt-5.4-mini rejects function tools with any other reasoning effort on this endpoint.
		"reasoning_effort":      "none",
		"max_completion_tokens": 4000,
	}
	if len(tools) > 0 {
		defs := make([]map[string]any, len(tools))
		for i, t := range tools {
			defs[i] = map[string]any{"type": "function", "function": map[string]any{
				"name": t.Name, "description": t.Description, "strict": true, "parameters": t.Schema,
			}}
		}
		body["tools"] = defs
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/chat/completions", bytes.NewReader(mustJSON(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		json.Unmarshal(raw, &e)
		return nil, fmt.Errorf("openai %d: %s", resp.StatusCode, e.Error.Message)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content   *string      `json:"content"`
				Refusal   *string      `json:"refusal"`
				ToolCalls []oaToolCall `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("openai response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return nil, fmt.Errorf("openai response has no choices")
	}
	ch := parsed.Choices[0]
	m := ch.Message

	reply := &Reply{}
	if m.Content != nil {
		reply.Text = *m.Content
	}
	switch {
	case m.Refusal != nil && *m.Refusal != "":
		reply.StopReason = StopRefusal
		reply.Text = *m.Refusal
	case ch.FinishReason == "content_filter":
		reply.StopReason = StopRefusal
	case ch.FinishReason == "length":
		reply.StopReason = StopMaxTokens
	case len(m.ToolCalls) > 0:
		reply.StopReason = StopToolUse
	default:
		reply.StopReason = StopEndTurn
	}
	for _, tc := range m.ToolCalls {
		reply.ToolUses = append(reply.ToolUses, ToolUse{ID: tc.ID, Name: tc.Function.Name, Input: json.RawMessage(tc.Function.Arguments)})
	}

	// Store only what the API accepts back as an assistant message.
	stored := oaMessage{Role: "assistant", ToolCalls: m.ToolCalls}
	if reply.Text != "" || len(m.ToolCalls) == 0 {
		text := strings.Clone(reply.Text)
		stored.Content = &text
	}
	reply.Raw = mustJSON(stored)
	return reply, nil
}

const interruptedResult = "錯誤：這個動作被中斷，沒有確定執行完成，請先用 list_posts 確認狀態"

// repairToolResults makes sure every assistant tool call is answered by a tool message
// before the next non-tool message. A turn cut short (timeout, restart, failed save) can
// leave calls unanswered, which the API rejects; answering them as interrupted keeps the
// conversation usable.
func repairToolResults(history []json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(history))
	var open []string
	answered := map[string]bool{}
	flush := func() {
		for _, id := range open {
			if !answered[id] {
				out = append(out, mustJSON(map[string]string{"role": "tool", "tool_call_id": id, "content": interruptedResult}))
			}
		}
		open = nil
	}
	for _, raw := range history {
		var m struct {
			Role       string       `json:"role"`
			ToolCalls  []oaToolCall `json:"tool_calls"`
			ToolCallID string       `json:"tool_call_id"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		if m.Role == "tool" {
			answered[m.ToolCallID] = true
			out = append(out, raw)
			continue
		}
		flush()
		out = append(out, raw)
		for _, tc := range m.ToolCalls {
			open = append(open, tc.ID)
		}
	}
	flush()
	return out
}
