package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/auth"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/store"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/usage"
	"github.com/stretchr/testify/require"
)

type step struct {
	reply *Reply
	err   error
}

type fakeLLM struct {
	OpenAI
	mu        sync.Mutex
	steps     []step
	always    *Reply
	histories [][]json.RawMessage
	systems   []string
}

func (f *fakeLLM) Next(ctx context.Context, system string, history []json.RawMessage, tools []ToolDef) (*Reply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.histories = append(f.histories, append([]json.RawMessage(nil), history...))
	f.systems = append(f.systems, system)
	if f.always != nil {
		return f.always, nil
	}
	if len(f.steps) == 0 {
		return nil, errors.New("fakeLLM: no more steps")
	}
	s := f.steps[0]
	f.steps = f.steps[1:]
	return s.reply, s.err
}

func (f *fakeLLM) calls() int { return len(f.histories) }

func (f *fakeLLM) last() []map[string]any {
	h := f.histories[len(f.histories)-1]
	out := make([]map[string]any, len(h))
	for i, m := range h {
		json.Unmarshal(m, &out[i])
	}
	return out
}

func textReply(text string) *Reply {
	return &Reply{StopReason: StopEndTurn, Text: text, Raw: mustJSON(map[string]any{"role": "assistant", "content": text})}
}

func toolReply(uses ...ToolUse) *Reply {
	calls := make([]oaToolCall, len(uses))
	for i, u := range uses {
		calls[i] = oaToolCall{ID: u.ID, Type: "function", Function: oaFunction{Name: u.Name, Arguments: string(u.Input)}}
	}
	return &Reply{StopReason: StopToolUse, ToolUses: uses, Raw: mustJSON(oaMessage{Role: "assistant", ToolCalls: calls})}
}

type env struct {
	a     *Agent
	llm   *fakeLLM
	repo  *post.Repo
	convs *Conversations
	guest auth.Session
	conv  string
	ctx   context.Context
}

func newEnv(t *testing.T, guestLimit int, steps ...step) env {
	t.Helper()
	db := store.OpenTest(t)
	seedSessions(t, db, "s1", "s2")
	clk := clock.NewFake(T0)
	repo := post.NewRepo(db, clk)
	convs := NewConversations(db, clk)
	llm := &fakeLLM{steps: steps}
	a := New(llm, convs, NewToolExecutor(repo), repo, usage.New(db, clk, guestLimit, 1000), clk)
	ctx := context.Background()
	c, err := convs.Create(ctx, "s1")
	require.NoError(t, err)
	return env{a: a, llm: llm, repo: repo, convs: convs, guest: auth.Session{ID: "s1", Role: auth.Guest, Principal: "s1"}, conv: c.ID, ctx: ctx}
}

func (e env) onlyPost(t *testing.T) post.Post {
	t.Helper()
	posts, err := e.repo.List(e.ctx, "s1", "")
	require.NoError(t, err)
	require.Len(t, posts, 1)
	return posts[0]
}

func (e env) seedDraft(t *testing.T) post.Post {
	t.Helper()
	p, err := e.repo.Create(e.ctx, "s1", "原稿", "zh", nil)
	require.NoError(t, err)
	return p
}

func kinds(v View) []string {
	out := make([]string, len(v.Items))
	for i, it := range v.Items {
		out[i] = it.Kind
	}
	return out
}

func TestSendRunsToolsUntilEndTurn(t *testing.T) {
	e := newEnv(t, 20,
		step{reply: toolReply(ToolUse{ID: "c1", Name: "create_draft", Input: js(`{"content":"Go context 貼文","language":"zh"}`)})},
		step{reply: textReply("草稿好了")},
	)
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "幫我寫 Go context")
	require.NoError(t, err)
	p := e.onlyPost(t)
	require.Equal(t, post.Draft, p.Status)
	require.Equal(t, StatusIdle, v.Status)
	require.Equal(t, []string{"user", "tool", "assistant"}, kinds(v))
	require.Equal(t, "幫我寫 Go context", v.Items[0].Text)
	require.Equal(t, "已建立草稿", v.Items[1].Text)
	require.Equal(t, p.ID, v.Items[1].PostID)
	require.Equal(t, "草稿好了", v.Items[2].Text)

	h := e.llm.last()
	require.Equal(t, "tool", h[len(h)-1]["role"])
	require.Equal(t, "c1", h[len(h)-1]["tool_call_id"])
	require.Contains(t, e.llm.systems[0], "現在時間：2026-12-16 09:00")
}

func TestScheduleWaitsForApproval(t *testing.T) {
	e := newEnv(t, 20)
	p := e.seedDraft(t)
	e.llm.steps = []step{
		{reply: toolReply(
			ToolUse{ID: "c1", Name: "update_draft", Input: js(`{"post_id":"` + p.ID + `","content":"v2"}`)},
			ToolUse{ID: "c2", Name: "schedule_post", Input: js(`{"post_id":"` + p.ID + `","publish_at":"2026-12-17T09:00:00+08:00"}`)},
		)},
		{reply: textReply("排好了")},
	}
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "改好就排明天九點")
	require.NoError(t, err)
	got := e.onlyPost(t)
	require.Equal(t, "v2", got.Content)
	require.Equal(t, post.Draft, got.Status)
	require.Equal(t, StatusAwaitingApproval, v.Status)
	last := v.Items[len(v.Items)-1]
	require.Equal(t, "approval", last.Kind)
	require.Equal(t, "schedule_post", last.Action.Tool)
	require.Equal(t, ActionPending, last.Action.Status)
	require.Equal(t, "v2", last.Action.PostContent)
	require.Equal(t, time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC), last.Action.PublishAt.UTC())

	_, err = e.a.Send(e.ctx, e.guest, e.conv, "再說一句")
	require.ErrorIs(t, err, ErrAwaitingApproval)

	v, err = e.a.Decide(e.ctx, e.guest, last.Action.ID, true, "")
	require.NoError(t, err)
	require.Equal(t, StatusIdle, v.Status)
	require.Equal(t, post.Scheduled, e.onlyPost(t).Status)

	h := e.llm.last()
	require.Equal(t, "c1", h[len(h)-2]["tool_call_id"])
	require.Equal(t, "c2", h[len(h)-1]["tool_call_id"])
	require.NotContains(t, h[len(h)-2]["content"], "錯誤")
	require.NotContains(t, h[len(h)-1]["content"], "錯誤")
	require.Contains(t, h[len(h)-1]["content"], `"status":"scheduled"`)

	var approval Item
	for _, it := range v.Items {
		if it.Kind == "approval" {
			approval = it
		}
	}
	require.Equal(t, ActionApproved, approval.Action.Status)
	require.Equal(t, "排好了", v.Items[len(v.Items)-1].Text)
}

func scheduleStep(p post.Post) step {
	return step{reply: toolReply(ToolUse{ID: "c1", Name: "schedule_post", Input: js(`{"post_id":"` + p.ID + `","publish_at":"2026-12-17T09:00:00+08:00"}`)})}
}

func pendingAction(t *testing.T, v View) string {
	t.Helper()
	last := v.Items[len(v.Items)-1]
	require.Equal(t, "approval", last.Kind)
	return last.Action.ID
}

func TestRejectSendsErrorResult(t *testing.T) {
	e := newEnv(t, 20)
	p := e.seedDraft(t)
	e.llm.steps = []step{scheduleStep(p), {reply: textReply("好，那要幾點？")}}
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "排明天")
	require.NoError(t, err)
	_, err = e.a.Decide(e.ctx, e.guest, pendingAction(t, v), false, "時間不對")
	require.NoError(t, err)
	h := e.llm.last()
	content := h[len(h)-1]["content"].(string)
	require.True(t, strings.HasPrefix(content, "錯誤："), content)
	require.Contains(t, content, "時間不對")
	require.Equal(t, post.Draft, e.onlyPost(t).Status)
}

func TestDecideTwiceReturnsAlreadyDecided(t *testing.T) {
	e := newEnv(t, 20)
	p := e.seedDraft(t)
	e.llm.steps = []step{scheduleStep(p), {reply: textReply("排好了")}}
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "排明天")
	require.NoError(t, err)
	id := pendingAction(t, v)
	_, err = e.a.Decide(e.ctx, e.guest, id, true, "")
	require.NoError(t, err)
	_, err = e.a.Decide(e.ctx, e.guest, id, true, "")
	require.ErrorIs(t, err, ErrAlreadyDecided)
	require.Equal(t, 2, e.llm.calls())
	require.Equal(t, post.Scheduled, e.onlyPost(t).Status)

	_, err = e.a.Decide(e.ctx, auth.Session{ID: "s2", Role: auth.Guest, Principal: "s2"}, id, true, "")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestApproveAfterPostChangedReturnsToolError(t *testing.T) {
	e := newEnv(t, 20)
	p := e.seedDraft(t)
	e.llm.steps = []step{scheduleStep(p), {reply: textReply("那篇不見了")}}
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "排明天")
	require.NoError(t, err)
	require.NoError(t, e.repo.Delete(e.ctx, "s1", p.ID))
	_, err = e.a.Decide(e.ctx, e.guest, pendingAction(t, v), true, "")
	require.NoError(t, err)
	h := e.llm.last()
	content := h[len(h)-1]["content"].(string)
	require.True(t, strings.HasPrefix(content, "錯誤："), content)
	require.Contains(t, content, "找不到")
}

func TestTurnLimit(t *testing.T) {
	e := newEnv(t, 20)
	e.llm.always = toolReply(ToolUse{ID: "c1", Name: "list_posts", Input: js(`{"status":"all"}`)})
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "一直查")
	require.NoError(t, err)
	require.Equal(t, MaxCallsPerTurn, e.llm.calls())
	require.NotEmpty(t, v.Notice)
	require.Equal(t, StatusIdle, v.Status)
}

func TestLLMErrorRollsBack(t *testing.T) {
	e := newEnv(t, 20, step{err: errors.New("boom")})
	_, err := e.a.Send(e.ctx, e.guest, e.conv, "hi")
	require.ErrorIs(t, err, ErrLLM)
	c, err := e.convs.Get(e.ctx, "s1", e.conv)
	require.NoError(t, err)
	require.Empty(t, c.Messages)
	require.Equal(t, StatusIdle, c.Status)
}

func TestDecideLLMErrorKeepsToolResults(t *testing.T) {
	e := newEnv(t, 20)
	p := e.seedDraft(t)
	e.llm.steps = []step{scheduleStep(p), {err: errors.New("boom")}, {reply: textReply("好")}}
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "排明天")
	require.NoError(t, err)
	_, err = e.a.Decide(e.ctx, e.guest, pendingAction(t, v), true, "")
	require.ErrorIs(t, err, ErrLLM)
	require.Equal(t, post.Scheduled, e.onlyPost(t).Status)
	c, err := e.convs.Get(e.ctx, "s1", e.conv)
	require.NoError(t, err)
	require.Equal(t, StatusIdle, c.Status)
	var lastMsg map[string]any
	require.NoError(t, json.Unmarshal(c.Messages[len(c.Messages)-1], &lastMsg))
	require.Equal(t, "tool", lastMsg["role"])

	_, err = e.a.Send(e.ctx, e.guest, e.conv, "剛剛怎麼了")
	require.NoError(t, err)
	h := e.llm.last()
	require.Equal(t, "tool", h[len(h)-2]["role"])
	require.Equal(t, "user", h[len(h)-1]["role"])
}

func TestRefusal(t *testing.T) {
	e := newEnv(t, 20, step{reply: &Reply{StopReason: StopRefusal, Text: "不行", Raw: mustJSON(map[string]any{"role": "assistant", "content": "不行"})}})
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "壞事")
	require.NoError(t, err)
	require.NotEmpty(t, v.Notice)
	require.Equal(t, StatusIdle, v.Status)
}

func TestTruncatedToolCallIsDropped(t *testing.T) {
	r := toolReply(ToolUse{ID: "c1", Name: "create_draft", Input: js(`{"content":"半`)})
	r.StopReason = StopMaxTokens
	e := newEnv(t, 20, step{reply: r}, step{reply: textReply("好")})
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "寫很長")
	require.NoError(t, err)
	require.NotEmpty(t, v.Notice)
	_, err = e.a.Send(e.ctx, e.guest, e.conv, "短一點")
	require.NoError(t, err)
	for _, m := range e.llm.last() {
		require.Nil(t, m["tool_calls"])
	}
}

func TestGuestLimitStopsBeforeLLM(t *testing.T) {
	e := newEnv(t, 1, step{reply: textReply("1")}, step{reply: textReply("2")})
	_, err := e.a.Send(e.ctx, e.guest, e.conv, "a")
	require.NoError(t, err)
	_, err = e.a.Send(e.ctx, e.guest, e.conv, "b")
	require.ErrorIs(t, err, usage.ErrSessionLimit)
	require.Equal(t, 1, e.llm.calls())
}

func TestSendToOtherSessionConversation(t *testing.T) {
	e := newEnv(t, 20)
	_, err := e.a.Send(e.ctx, auth.Session{ID: "s2", Role: auth.Guest, Principal: "s2"}, e.conv, "hi")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = e.a.View(e.ctx, auth.Session{ID: "s2", Role: auth.Guest, Principal: "s2"}, e.conv)
	require.ErrorIs(t, err, ErrNotFound)
}

func twoScheduleEnv(t *testing.T) (env, []string) {
	t.Helper()
	e := newEnv(t, 20)
	p := e.seedDraft(t)
	q := e.seedDraft(t)
	e.llm.steps = []step{
		{reply: toolReply(
			ToolUse{ID: "c1", Name: "schedule_post", Input: js(`{"post_id":"` + p.ID + `","publish_at":"2026-12-17T09:00:00+08:00"}`)},
			ToolUse{ID: "c2", Name: "schedule_post", Input: js(`{"post_id":"` + q.ID + `","publish_at":"2026-12-17T10:00:00+08:00"}`)},
		)},
		{reply: textReply("都排好了")},
	}
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "兩篇都排")
	require.NoError(t, err)
	var ids []string
	for _, it := range v.Items {
		if it.Kind == "approval" {
			ids = append(ids, it.Action.ID)
		}
	}
	require.Len(t, ids, 2)
	return e, ids
}

func TestConcurrentLastDecisionsResumeOnce(t *testing.T) {
	for i := 0; i < 15; i++ {
		e, ids := twoScheduleEnv(t)
		var wg sync.WaitGroup
		for _, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := e.a.Decide(e.ctx, e.guest, id, true, "")
				require.NoError(t, err)
			}()
		}
		wg.Wait()
		c, err := e.convs.Get(e.ctx, "s1", e.conv)
		require.NoError(t, err)
		require.Equal(t, StatusIdle, c.Status, "iteration %d", i)
		require.Equal(t, 2, e.llm.calls())
	}
}

func TestOrphanPendingActionDoesNotBlockResume(t *testing.T) {
	e, ids := twoScheduleEnv(t)
	// An action from a turn whose save failed: pending, but not part of this turn.
	_, err := e.convs.AddActions(e.ctx, e.conv, []ToolUse{{ID: "old", Name: "schedule_post", Input: js(`{}`)}})
	require.NoError(t, err)
	_, err = e.a.Decide(e.ctx, e.guest, ids[0], true, "")
	require.NoError(t, err)
	v, err := e.a.Decide(e.ctx, e.guest, ids[1], true, "")
	require.NoError(t, err)
	require.Equal(t, StatusIdle, v.Status)
}

// A guest who keeps rejecting must not get model calls for free.
func TestRepeatedRejectsHitTheLimit(t *testing.T) {
	e := newEnv(t, 3)
	p := e.seedDraft(t)
	for range 10 {
		e.llm.steps = append(e.llm.steps, scheduleStep(p))
	}
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "被拒絕就再提一次")
	require.NoError(t, err)
	for v.Status == StatusAwaitingApproval && e.llm.calls() < 10 {
		v, err = e.a.Decide(e.ctx, e.guest, pendingAction(t, v), false, "再提一次")
		require.NoError(t, err)
	}
	require.Equal(t, 3, e.llm.calls())
	require.Equal(t, StatusIdle, v.Status)
	require.Equal(t, noticeQuota, v.Notice)
}

func TestDecisionStillAppliesWhenOutOfQuota(t *testing.T) {
	e := newEnv(t, 1)
	p := e.seedDraft(t)
	e.llm.steps = []step{scheduleStep(p), {reply: textReply("不該被呼叫")}}
	v, err := e.a.Send(e.ctx, e.guest, e.conv, "排明天")
	require.NoError(t, err)
	v, err = e.a.Decide(e.ctx, e.guest, pendingAction(t, v), true, "")
	require.NoError(t, err)
	require.Equal(t, post.Scheduled, e.onlyPost(t).Status)
	require.Equal(t, StatusIdle, v.Status)
	require.Equal(t, noticeQuota, v.Notice)
	require.Equal(t, 1, e.llm.calls())
}
