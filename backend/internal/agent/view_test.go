package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestViewHidesSystemAndToolMessages(t *testing.T) {
	e := newEnv(t, 20)
	c, err := e.convs.Get(e.ctx, "s1", e.conv)
	require.NoError(t, err)
	c.Messages = []json.RawMessage{
		json.RawMessage(`{"role":"user","content":"hi"}`),
		json.RawMessage(`{"role":"assistant","content":"想一下","tool_calls":[{"id":"c1","type":"function","function":{"name":"list_posts","arguments":"{\"status\":\"all\"}"}}]}`),
		json.RawMessage(`{"role":"tool","tool_call_id":"c1","content":"{\"posts\":[]}"}`),
		json.RawMessage(`{"role":"assistant","content":"你還沒有貼文"}`),
	}
	require.NoError(t, e.convs.Save(context.Background(), c))
	v, err := e.a.View(e.ctx, e.guest, e.conv)
	require.NoError(t, err)
	require.Equal(t, []string{"user", "assistant", "tool", "assistant"}, kinds(v))
	require.Equal(t, "查看了貼文列表", v.Items[2].Text)
	require.Equal(t, "", v.Items[2].PostID)
}
