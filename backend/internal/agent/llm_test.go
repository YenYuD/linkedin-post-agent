package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

var testTools = []ToolDef{{
	Name:        "create_draft",
	Description: "建立草稿",
	Schema: map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"content": map[string]any{"type": "string"}},
		"required":             []string{"content"},
		"additionalProperties": false,
	},
}}

func fakeOpenAI(t *testing.T, status int, resp string, gotBody *map[string]any, gotAuth *string) *OpenAI {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		if gotAuth != nil {
			*gotAuth = r.Header.Get("Authorization")
		}
		if gotBody != nil {
			b, _ := io.ReadAll(r.Body)
			require.NoError(t, json.Unmarshal(b, gotBody))
		}
		w.WriteHeader(status)
		w.Write([]byte(resp))
	}))
	t.Cleanup(srv.Close)
	c := NewOpenAI("key", "gpt-5.4-mini")
	c.BaseURL = srv.URL
	return c
}

const toolCallResp = `{"choices":[{"message":{"role":"assistant","content":"好","tool_calls":[{"id":"call_1","type":"function","function":{"name":"create_draft","arguments":"{\"content\":\"Go context\"}"}}],"refusal":null},"finish_reason":"tool_calls"}]}`

func TestOpenAIRequestShape(t *testing.T) {
	var body map[string]any
	var auth string
	c := fakeOpenAI(t, 200, toolCallResp, &body, &auth)
	history := []json.RawMessage{c.UserMessage("寫一篇 Go context")}
	reply, err := c.Next(context.Background(), "SYS", history, testTools)
	require.NoError(t, err)

	require.Equal(t, "Bearer key", auth)
	require.Equal(t, "gpt-5.4-mini", body["model"])
	require.Equal(t, "none", body["reasoning_effort"])
	msgs := body["messages"].([]any)
	require.Len(t, msgs, 2)
	require.Equal(t, map[string]any{"role": "system", "content": "SYS"}, msgs[0])
	require.Equal(t, map[string]any{"role": "user", "content": "寫一篇 Go context"}, msgs[1])
	tool := body["tools"].([]any)[0].(map[string]any)
	require.Equal(t, "function", tool["type"])
	fn := tool["function"].(map[string]any)
	require.Equal(t, "create_draft", fn["name"])
	require.Equal(t, true, fn["strict"])
	require.Equal(t, false, fn["parameters"].(map[string]any)["additionalProperties"])

	require.Equal(t, StopToolUse, reply.StopReason)
	require.Equal(t, "好", reply.Text)
	require.Equal(t, []ToolUse{{ID: "call_1", Name: "create_draft", Input: json.RawMessage(`{"content":"Go context"}`)}}, reply.ToolUses)
	var raw map[string]any
	require.NoError(t, json.Unmarshal(reply.Raw, &raw))
	require.Equal(t, "assistant", raw["role"])
	require.Len(t, raw["tool_calls"].([]any), 1)
	_, hasRefusal := raw["refusal"]
	require.False(t, hasRefusal)
}

func TestOpenAIStopReasons(t *testing.T) {
	cases := map[string]string{
		`{"choices":[{"message":{"role":"assistant","content":"完成"},"finish_reason":"stop"}]}`:                StopEndTurn,
		`{"choices":[{"message":{"role":"assistant","content":"x"},"finish_reason":"length"}]}`:               StopMaxTokens,
		`{"choices":[{"message":{"role":"assistant","content":null,"refusal":"不行"},"finish_reason":"stop"}]}`: StopRefusal,
		`{"choices":[{"message":{"role":"assistant","content":null},"finish_reason":"content_filter"}]}`:      StopRefusal,
	}
	for resp, want := range cases {
		c := fakeOpenAI(t, 200, resp, nil, nil)
		reply, err := c.Next(context.Background(), "S", nil, nil)
		require.NoError(t, err)
		require.Equal(t, want, reply.StopReason, resp)
	}
}

func TestOpenAIRefusalTextKept(t *testing.T) {
	c := fakeOpenAI(t, 200, `{"choices":[{"message":{"role":"assistant","content":null,"refusal":"不行"},"finish_reason":"stop"}]}`, nil, nil)
	reply, err := c.Next(context.Background(), "S", nil, nil)
	require.NoError(t, err)
	require.Equal(t, "不行", reply.Text)
	var raw map[string]any
	require.NoError(t, json.Unmarshal(reply.Raw, &raw))
	require.Equal(t, "不行", raw["content"])
}

func TestOpenAIHTTPError(t *testing.T) {
	c := fakeOpenAI(t, 429, `{"error":{"message":"rate limited"}}`, nil, nil)
	_, err := c.Next(context.Background(), "S", nil, nil)
	require.ErrorContains(t, err, "429")
	require.ErrorContains(t, err, "rate limited")
}

func TestToolResultsFormat(t *testing.T) {
	c := NewOpenAI("k", "m")
	msgs := c.ToolResults([]ToolResult{
		{ToolUseID: "call_1", Content: `{"ok":true}`},
		{ToolUseID: "call_2", Content: "找不到貼文", IsError: true},
	})
	require.Len(t, msgs, 2)
	require.JSONEq(t, `{"role":"tool","tool_call_id":"call_1","content":"{\"ok\":true}"}`, string(msgs[0]))
	require.JSONEq(t, `{"role":"tool","tool_call_id":"call_2","content":"錯誤：找不到貼文"}`, string(msgs[1]))
}

func TestOpenAIRepairsDanglingToolCalls(t *testing.T) {
	var body map[string]any
	c := fakeOpenAI(t, 200, `{"choices":[{"message":{"role":"assistant","content":"好"},"finish_reason":"stop"}]}`, &body, nil)
	history := []json.RawMessage{
		c.UserMessage("排程"),
		json.RawMessage(`{"role":"assistant","content":null,"tool_calls":[` +
			`{"id":"c1","type":"function","function":{"name":"list_posts","arguments":"{}"}},` +
			`{"id":"c2","type":"function","function":{"name":"schedule_post","arguments":"{}"}}]}`),
		json.RawMessage(`{"role":"tool","tool_call_id":"c1","content":"ok"}`),
		c.UserMessage("剛剛怎麼了"),
		json.RawMessage(`{"role":"assistant","content":null,"tool_calls":[{"id":"c3","type":"function","function":{"name":"list_posts","arguments":"{}"}}]}`),
	}
	_, err := c.Next(context.Background(), "S", history, nil)
	require.NoError(t, err)
	msgs := body["messages"].([]any)
	roles := []string{}
	for _, m := range msgs {
		mm := m.(map[string]any)
		r := mm["role"].(string)
		if r == "tool" {
			r += ":" + mm["tool_call_id"].(string)
		}
		roles = append(roles, r)
	}
	require.Equal(t, []string{"system", "user", "assistant", "tool:c1", "tool:c2", "user", "assistant", "tool:c3"}, roles)
	require.Contains(t, msgs[4].(map[string]any)["content"], "中斷")
}
