package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/agent"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/auth"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/store"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/usage"
	"github.com/stretchr/testify/require"
)

var T0 = time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)

// scriptLLM plays back replies built by a function of the conversation so far.
type scriptLLM struct {
	agent.OpenAI
	mu      sync.Mutex
	replies []func() *agent.Reply
}

func (s *scriptLLM) Next(ctx context.Context, system string, history []json.RawMessage, tools []agent.ToolDef) (*agent.Reply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.replies) == 0 {
		return text("好"), nil
	}
	f := s.replies[0]
	s.replies = s.replies[1:]
	return f(), nil
}

func text(t string) *agent.Reply {
	raw, _ := json.Marshal(map[string]any{"role": "assistant", "content": t})
	return &agent.Reply{StopReason: agent.StopEndTurn, Text: t, Raw: raw}
}

func toolCall(id, name, args string) *agent.Reply {
	raw, _ := json.Marshal(map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{
		map[string]any{"id": id, "type": "function", "function": map[string]any{"name": name, "arguments": args}},
	}})
	return &agent.Reply{StopReason: agent.StopToolUse, Raw: raw, ToolUses: []agent.ToolUse{{ID: id, Name: name, Input: json.RawMessage(args)}}}
}

type testServer struct {
	cards   *fakeCards
	clk     *clock.Fake
	url     string
	llm     *scriptLLM
	posts   *post.Repo
	exec    func(q string, args ...any)
	firstID func() string
}

func newServer(t *testing.T) *testServer {
	t.Helper()
	db := store.OpenTest(t)
	clk := clock.NewFake(T0)
	posts := post.NewRepo(db, clk)
	llm := &scriptLLM{}
	use := usage.New(db, clk, 20, 300)
	a := agent.New(llm, agent.NewConversations(db, clk), agent.NewToolExecutor(posts), posts, use, clk)
	cards := &fakeCards{png: []byte("\x89PNG fake")}
	h := New(Deps{
		Cards:         cards,
		CardSecret:    []byte("cardsecret"),
		Clock:         clk,
		Sessions:      auth.NewSessions(db, clk, "secret"),
		LoginLimiter:  auth.NewLimiter(5, time.Minute, clk),
		GuestLimiter:  auth.NewLimiter(8, 24*time.Hour, clk),
		Usage:         use,
		Posts:         posts,
		Agent:         a,
		Convs:         agent.NewConversations(db, clk),
		OwnerPassword: "pw",
		CookieSecure:  false,
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &testServer{cards: cards, clk: clk, url: srv.URL, llm: llm, posts: posts, exec: func(q string, args ...any) {
		_, err := db.Exec(q, args...)
		require.NoError(t, err)
	}, firstID: func() string {
		var id string
		require.NoError(t, db.QueryRow(`SELECT id FROM posts ORDER BY created_at LIMIT 1`).Scan(&id))
		return id
	}}
}

type client struct {
	t   *testing.T
	url string
	hc  *http.Client
}

func (ts *testServer) client(t *testing.T) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, url: ts.url, hc: &http.Client{Jar: jar}}
}

func (c *client) do(method, path string, body any) (int, map[string]any, *http.Response) {
	c.t.Helper()
	var r io.Reader
	if s, ok := body.(string); ok {
		r = strings.NewReader(s)
	} else if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.url+path, r)
	require.NoError(c.t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	var out map[string]any
	raw, _ := io.ReadAll(resp.Body)
	json.Unmarshal(raw, &out)
	return resp.StatusCode, out, resp
}

func (c *client) ok(method, path string, body any) map[string]any {
	c.t.Helper()
	code, out, _ := c.do(method, path, body)
	require.Equal(c.t, 200, code, "%s %s → %v", method, path, out)
	return out
}

func errCode(out map[string]any) string {
	e, _ := out["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func (c *client) guest() {
	c.t.Helper()
	c.ok("POST", "/api/auth/guest", nil)
}

// owner returns the session a post belongs to.
func (ts *testServer) owner(id string) string {
	p, err := ts.posts.GetByID(context.Background(), id)
	if err != nil {
		panic(err)
	}
	return p.SessionID
}

func TestGuestCreationIsLimitedPerIP(t *testing.T) {
	ts := newServer(t)
	for range 8 {
		ts.client(t).guest()
	}
	code, out, _ := ts.client(t).do("POST", "/api/auth/guest", nil)
	require.Equal(t, 429, code)
	require.Equal(t, "too_many_guests", errCode(out))
	ts.clk.Advance(24 * time.Hour)
	ts.client(t).guest()
}

func TestSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	SecurityHeaders(http.NotFoundHandler()).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	require.Contains(t, rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'")
	require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
}

func TestGuestFlowEndToEnd(t *testing.T) {
	ts := newServer(t)
	c := ts.client(t)
	code, _, resp := c.do("POST", "/api/auth/guest", nil)
	require.Equal(t, 200, code)
	var sid *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == "sid" {
			sid = ck
		}
	}
	require.NotNil(t, sid)
	require.True(t, sid.HttpOnly)
	require.Equal(t, http.SameSiteLaxMode, sid.SameSite)
	require.Equal(t, "/", sid.Path)
	require.Equal(t, 24*60*60, sid.MaxAge)

	me := c.ok("GET", "/api/me", nil)
	require.Equal(t, "guest", me["role"])
	require.Equal(t, float64(20), me["remaining_today"])

	code, out, _ := c.do("GET", "/api/conversations/latest", nil)
	require.Equal(t, 404, code, out)
	conv := c.ok("POST", "/api/conversations", nil)
	convID := conv["id"].(string)
	require.Equal(t, "idle", conv["status"])

	var postID string
	ts.llm.replies = []func() *agent.Reply{
		func() *agent.Reply {
			return toolCall("c1", "create_draft", `{"content":"Go context 貼文","language":"zh"}`)
		},
		func() *agent.Reply {
			postID = ts.firstID()
			return toolCall("c2", "schedule_post", `{"post_id":"`+postID+`","publish_at":"2026-12-17T09:00:00+08:00"}`)
		},
		func() *agent.Reply { return text("排好了") },
	}
	v := c.ok("POST", "/api/conversations/"+convID+"/messages", map[string]string{"text": "幫我寫 Go context"})
	require.Equal(t, "awaiting_approval", v["status"])
	items := v["items"].([]any)
	last := items[len(items)-1].(map[string]any)
	require.Equal(t, "approval", last["kind"])
	actionID := last["action"].(map[string]any)["id"].(string)

	v = c.ok("POST", "/api/actions/"+actionID+"/approve", nil)
	require.Equal(t, "idle", v["status"])
	posts := c.ok("GET", "/api/posts", nil)["posts"].([]any)
	require.Len(t, posts, 1)
	p := posts[0].(map[string]any)
	require.Equal(t, "scheduled", p["status"])
	require.Equal(t, "https://www.linkedin.com/feed/?shareActive=true&text=Go%20context%20%E8%B2%BC%E6%96%87", p["share_url"])
	_, hasSession := p["session_id"]
	require.False(t, hasSession)

	got := c.ok("GET", "/api/conversations/latest", nil)
	require.Equal(t, convID, got["id"])
	me = c.ok("GET", "/api/me", nil)
	require.Equal(t, float64(18), me["remaining_today"])
}

func TestCrossSessionAccessIs404(t *testing.T) {
	ts := newServer(t)
	a := ts.client(t)
	a.guest()
	conv := a.ok("POST", "/api/conversations", nil)["id"].(string)
	ts.llm.replies = []func() *agent.Reply{
		func() *agent.Reply {
			return toolCall("c1", "create_draft", `{"content":"A 的貼文","language":"zh"}`)
		},
		func() *agent.Reply { return text("好了") },
	}
	a.ok("POST", "/api/conversations/"+conv+"/messages", map[string]string{"text": "寫"})
	postID := a.ok("GET", "/api/posts", nil)["posts"].([]any)[0].(map[string]any)["id"].(string)
	ts.llm.replies = []func() *agent.Reply{
		func() *agent.Reply {
			return toolCall("c2", "schedule_post", `{"post_id":"`+postID+`","publish_at":"2026-12-17T09:00:00+08:00"}`)
		},
	}
	v := a.ok("POST", "/api/conversations/"+conv+"/messages", map[string]string{"text": "排"})
	items := v["items"].([]any)
	actionID := items[len(items)-1].(map[string]any)["action"].(map[string]any)["id"].(string)

	b := ts.client(t)
	b.guest()
	reqs := []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/conversations/" + conv, nil},
		{"POST", "/api/conversations/" + conv + "/messages", map[string]string{"text": "x"}},
		{"POST", "/api/actions/" + actionID + "/approve", nil},
		{"POST", "/api/actions/" + actionID + "/reject", map[string]string{"reason": "x"}},
		{"PATCH", "/api/posts/" + postID, map[string]string{"content": "x"}},
		{"POST", "/api/posts/" + postID + "/schedule", map[string]string{"publish_at": "2026-12-17T09:00:00+08:00"}},
		{"POST", "/api/posts/" + postID + "/unschedule", nil},
		{"POST", "/api/posts/" + postID + "/retry", nil},
		{"POST", "/api/posts/" + postID + "/mark-posted", nil},
		{"DELETE", "/api/posts/" + postID, nil},
	}
	for _, r := range reqs {
		code, out, _ := b.do(r.method, r.path, r.body)
		require.Equal(t, 404, code, "%s %s → %v", r.method, r.path, out)
		require.Equal(t, "not_found", errCode(out), "%s %s", r.method, r.path)
	}
	require.Empty(t, b.ok("GET", "/api/posts", nil)["posts"])
	// A's action is still pending.
	v = a.ok("GET", "/api/conversations/"+conv, nil)
	require.Equal(t, "awaiting_approval", v["status"])
}

func TestLoginRateLimitAndWrongPassword(t *testing.T) {
	ts := newServer(t)
	c := ts.client(t)
	for i := 0; i < 5; i++ {
		code, out, _ := c.do("POST", "/api/auth/login", map[string]string{"password": "nope"})
		require.Equal(t, 401, code)
		require.Equal(t, "bad_password", errCode(out))
	}
	code, out, _ := c.do("POST", "/api/auth/login", map[string]string{"password": "pw"})
	require.Equal(t, 429, code)
	require.Equal(t, "too_many_attempts", errCode(out))

	other := ts.client(t)
	req, _ := http.NewRequest("POST", ts.url+"/api/auth/login", strings.NewReader(`{"password":"pw"}`))
	req.Header.Set("X-Forwarded-For", "9.9.9.9")
	resp, err := other.hc.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
	me := other.ok("GET", "/api/me", nil)
	require.Equal(t, "owner", me["role"])
	require.Equal(t, float64(-1), me["remaining_today"])

	other.ok("POST", "/api/auth/logout", nil)
	code, _, _ = other.do("GET", "/api/me", nil)
	require.Equal(t, 401, code)
}

func TestErrorShapes(t *testing.T) {
	ts := newServer(t)
	c := ts.client(t)
	code, out, _ := c.do("GET", "/api/posts", nil)
	require.Equal(t, 401, code)
	require.Equal(t, "unauthorized", errCode(out))
	require.NotEmpty(t, out["error"].(map[string]any)["message"])

	c.guest()
	conv := c.ok("POST", "/api/conversations", nil)["id"].(string)
	ts.llm.replies = []func() *agent.Reply{
		func() *agent.Reply { return toolCall("c1", "create_draft", `{"content":"x","language":"zh"}`) },
		func() *agent.Reply { return text("好") },
	}
	c.ok("POST", "/api/conversations/"+conv+"/messages", map[string]string{"text": "寫"})
	id := c.ok("GET", "/api/posts", nil)["posts"].([]any)[0].(map[string]any)["id"].(string)

	code, out, _ = c.do("POST", "/api/posts/"+id+"/schedule", map[string]string{"publish_at": "2026-12-15T09:00:00+08:00"})
	require.Equal(t, 422, code)
	require.Equal(t, "invalid_input", errCode(out))
	code, out, _ = c.do("POST", "/api/posts/"+id+"/schedule", map[string]string{"publish_at": "明天"})
	require.Equal(t, 422, code)
	require.Equal(t, "invalid_input", errCode(out))
	code, out, _ = c.do("POST", "/api/posts/"+id+"/schedule", `{bad json`)
	require.Equal(t, 422, code)
	require.Equal(t, "invalid_input", errCode(out))
	code, out, _ = c.do("POST", "/api/conversations/"+conv+"/messages", map[string]string{"text": "  "})
	require.Equal(t, 422, code)
	require.Equal(t, "invalid_input", errCode(out))

	c.ok("POST", "/api/posts/"+id+"/schedule", map[string]string{"publish_at": "2026-12-17T09:00:00+08:00"})
	code, out, _ = c.do("DELETE", "/api/posts/"+id, nil)
	require.Equal(t, 409, code)
	require.Equal(t, "invalid_state", errCode(out))

	code, out, _ = c.do("GET", "/api/posts?status=bogus", nil)
	require.Equal(t, 422, code)
	require.Equal(t, "invalid_input", errCode(out))
}

func TestPostEndpoints(t *testing.T) {
	ts := newServer(t)
	c := ts.client(t)
	c.guest()
	conv := c.ok("POST", "/api/conversations", nil)["id"].(string)
	ts.llm.replies = []func() *agent.Reply{
		func() *agent.Reply { return toolCall("c1", "create_draft", `{"content":"one","language":"zh"}`) },
		func() *agent.Reply { return text("好") },
	}
	c.ok("POST", "/api/conversations/"+conv+"/messages", map[string]string{"text": "寫"})
	id := c.ok("GET", "/api/posts", nil)["posts"].([]any)[0].(map[string]any)["id"].(string)

	p := c.ok("PATCH", "/api/posts/"+id, map[string]string{"content": "two"})["post"].(map[string]any)
	require.Equal(t, "two", p["content"])
	p = c.ok("POST", "/api/posts/"+id+"/schedule", map[string]string{"publish_at": "2026-12-17T09:00:00+08:00"})["post"].(map[string]any)
	require.Equal(t, "scheduled", p["status"])
	p = c.ok("PATCH", "/api/posts/"+id, map[string]string{"publish_at": "2026-12-18T09:00:00+08:00"})["post"].(map[string]any)
	require.Equal(t, "2026-12-18T01:00:00Z", p["publish_at"])
	p = c.ok("POST", "/api/posts/"+id+"/unschedule", nil)["post"].(map[string]any)
	require.Equal(t, "draft", p["status"])

	drafts := c.ok("GET", "/api/posts?status=draft", nil)["posts"].([]any)
	require.Len(t, drafts, 1)

	ts.exec(`UPDATE posts SET status = 'failed', attempts = 4 WHERE id = $1`, id)
	p = c.ok("POST", "/api/posts/"+id+"/retry", nil)["post"].(map[string]any)
	require.Equal(t, "scheduled", p["status"])
	ts.exec(`UPDATE posts SET status = 'notified' WHERE id = $1`, id)
	p = c.ok("POST", "/api/posts/"+id+"/mark-posted", nil)["post"].(map[string]any)
	require.Equal(t, "posted", p["status"])

	ts.exec(`UPDATE posts SET status = 'draft', publish_at = NULL WHERE id = $1`, id)
	c.ok("DELETE", "/api/posts/"+id, nil)
	require.Empty(t, c.ok("GET", "/api/posts", nil)["posts"])
}

func TestOwnerDataSurvivesLogoutAndNewLogin(t *testing.T) {
	ts := newServer(t)
	login := func() *client {
		c := ts.client(t)
		c.ok("POST", "/api/auth/login", map[string]string{"password": "pw"})
		return c
	}
	a := login()
	conv := a.ok("POST", "/api/conversations", nil)["id"].(string)
	ts.llm.replies = []func() *agent.Reply{
		func() *agent.Reply {
			return toolCall("c1", "create_draft", `{"content":"擁有者的貼文","language":"zh"}`)
		},
		func() *agent.Reply { return text("好") },
	}
	a.ok("POST", "/api/conversations/"+conv+"/messages", map[string]string{"text": "寫"})
	id := ts.firstID()
	a.ok("POST", "/api/posts/"+id+"/schedule", map[string]string{"publish_at": "2026-12-17T09:00:00+08:00"})
	a.ok("POST", "/api/auth/logout", nil)

	b := login()
	posts := b.ok("GET", "/api/posts", nil)["posts"].([]any)
	require.Len(t, posts, 1)
	require.Equal(t, "scheduled", posts[0].(map[string]any)["status"])
	require.Equal(t, conv, b.ok("GET", "/api/conversations/latest", nil)["id"])

	g := ts.client(t)
	g.guest()
	require.Empty(t, g.ok("GET", "/api/posts", nil)["posts"])
}
