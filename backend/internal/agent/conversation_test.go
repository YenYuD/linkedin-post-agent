package agent

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/store"
	"github.com/stretchr/testify/require"
)

var T0 = time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)

func seedSessions(t *testing.T, db *sql.DB, ids ...string) {
	t.Helper()
	for _, id := range ids {
		_, err := db.Exec(`INSERT INTO sessions(id, role, created_at, expires_at) VALUES ($1,'guest',now(),now() + interval '1 day')`, id)
		require.NoError(t, err)
	}
}

func newConvs(t *testing.T) (*Conversations, *sql.DB) {
	t.Helper()
	db := store.OpenTest(t)
	seedSessions(t, db, "s1", "s2")
	return NewConversations(db, clock.NewFake(T0)), db
}

func TestBeginGuardsStatus(t *testing.T) {
	cs, _ := newConvs(t)
	ctx := context.Background()
	c, err := cs.Create(ctx, "s1")
	require.NoError(t, err)
	require.Equal(t, StatusIdle, c.Status)
	require.Empty(t, c.Messages)

	got, err := cs.Begin(ctx, "s1", c.ID, StatusIdle)
	require.NoError(t, err)
	require.Equal(t, StatusRunning, got.Status)
	_, err = cs.Begin(ctx, "s1", c.ID, StatusIdle)
	require.ErrorIs(t, err, ErrBusy)
	require.NoError(t, cs.Abort(ctx, c.ID, StatusAwaitingApproval))
	_, err = cs.Begin(ctx, "s1", c.ID, StatusIdle)
	require.ErrorIs(t, err, ErrAwaitingApproval)
	_, err = cs.Begin(ctx, "s1", c.ID, StatusAwaitingApproval)
	require.NoError(t, err)

	_, err = cs.Get(ctx, "s2", c.ID)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = cs.Begin(ctx, "s2", c.ID, StatusIdle)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestMessagesRoundTrip(t *testing.T) {
	cs, _ := newConvs(t)
	ctx := context.Background()
	c, err := cs.Create(ctx, "s1")
	require.NoError(t, err)
	c.Messages = []json.RawMessage{
		json.RawMessage(`{"role":"user","content":"寫 Go 🚀 \"引號\""}`),
		json.RawMessage(`{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"create_draft","arguments":"{\"content\":\"x\"}"}}]}`),
	}
	c.PendingResults = []json.RawMessage{json.RawMessage(`{"role":"tool","tool_call_id":"call_0","content":"ok"}`)}
	c.Status = StatusAwaitingApproval
	require.NoError(t, cs.Save(ctx, c))

	got, err := cs.Get(ctx, "s1", c.ID)
	require.NoError(t, err)
	require.Equal(t, StatusAwaitingApproval, got.Status)
	require.Len(t, got.Messages, 2)
	for i := range c.Messages {
		var want, have bytes.Buffer
		require.NoError(t, json.Compact(&want, c.Messages[i]))
		require.NoError(t, json.Compact(&have, got.Messages[i]))
		require.Equal(t, want.String(), have.String())
	}
	require.Len(t, got.PendingResults, 1)
}

func TestLatestForSession(t *testing.T) {
	cs, _ := newConvs(t)
	ctx := context.Background()
	_, err := cs.Latest(ctx, "s1")
	require.ErrorIs(t, err, ErrNotFound)
	a, err := cs.Create(ctx, "s1")
	require.NoError(t, err)
	cs.clk.(*clock.Fake).Advance(time.Second)
	b, err := cs.Create(ctx, "s1")
	require.NoError(t, err)
	got, err := cs.Latest(ctx, "s1")
	require.NoError(t, err)
	require.Equal(t, b.ID, got.ID)
	require.NotEqual(t, a.ID, got.ID)
}

func TestDecideActionOnce(t *testing.T) {
	cs, _ := newConvs(t)
	ctx := context.Background()
	c, err := cs.Create(ctx, "s1")
	require.NoError(t, err)
	acts, err := cs.AddActions(ctx, c.ID, []ToolUse{
		{ID: "call_1", Name: "schedule_post", Input: json.RawMessage(`{"post_id":"p"}`)},
		{ID: "call_2", Name: "unschedule_post", Input: json.RawMessage(`{"post_id":"q"}`)},
	})
	require.NoError(t, err)
	require.Len(t, acts, 2)
	require.Equal(t, 0, acts[0].Seq)
	require.Equal(t, 1, acts[1].Seq)
	require.Equal(t, ActionPending, acts[0].Status)

	require.NoError(t, cs.DecideAction(ctx, acts[0].ID, true, ""))
	require.ErrorIs(t, cs.DecideAction(ctx, acts[0].ID, false, "x"), ErrAlreadyDecided)
	require.NoError(t, cs.DecideAction(ctx, acts[1].ID, false, "不要"))

	got, err := cs.GetAction(ctx, "s1", acts[1].ID)
	require.NoError(t, err)
	require.Equal(t, ActionRejected, got.Status)
	require.Equal(t, "不要", got.RejectReason)
	require.JSONEq(t, `{"post_id":"q"}`, string(got.Input))
	_, err = cs.GetAction(ctx, "s2", acts[1].ID)
	require.ErrorIs(t, err, ErrNotFound)

	all, err := cs.ActionsFor(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, []string{ActionApproved, ActionRejected}, []string{all[0].Status, all[1].Status})
}

func TestSystemIncludesTaipeiTime(t *testing.T) {
	s := System(time.Date(2026, 12, 16, 15, 30, 0, 0, time.UTC))
	require.Contains(t, s, "現在時間：2026-12-16 23:30（星期三，台灣時間）")
}

func TestResetRunning(t *testing.T) {
	cs, _ := newConvs(t)
	ctx := context.Background()
	c, err := cs.Create(ctx, "s1")
	require.NoError(t, err)
	_, err = cs.Begin(ctx, "s1", c.ID, StatusIdle)
	require.NoError(t, err)
	n, err := cs.ResetRunning(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	got, err := cs.Get(ctx, "s1", c.ID)
	require.NoError(t, err)
	require.Equal(t, StatusIdle, got.Status)
}
