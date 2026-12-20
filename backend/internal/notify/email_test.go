package notify

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/scheduler"
	"github.com/stretchr/testify/require"
)

var T0 = time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)

func samplePost() post.Post {
	at := T0
	return post.Post{ID: "p1", Content: "Go context 筆記 & 心得\n#golang", PublishAt: &at}
}

type captured struct {
	method, path, auth, idem string
	body                     map[string]any
}

func newServer(t *testing.T, status int, got *captured) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			got.method, got.path = r.Method, r.URL.Path
			got.auth = r.Header.Get("Authorization")
			got.idem = r.Header.Get("Idempotency-Key")
			b, _ := io.ReadAll(r.Body)
			json.Unmarshal(b, &got.body)
		}
		w.WriteHeader(status)
		w.Write([]byte(`{"id":"e1"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newEmail(base string) *Email {
	return &Email{APIKey: "key", From: "onboarding@resend.dev", To: "me@x.com", AppBaseURL: "https://app.example", BaseURL: base}
}

func TestEmailSendsRequest(t *testing.T) {
	var got captured
	srv := newServer(t, 200, &got)
	p := samplePost()
	require.NoError(t, newEmail(srv.URL).Notify(context.Background(), p))

	require.Equal(t, "POST", got.method)
	require.Equal(t, "/emails", got.path)
	require.Equal(t, "Bearer key", got.auth)
	require.Equal(t, "post-p1-1797382800", got.idem)
	require.Equal(t, []any{"me@x.com"}, got.body["to"])
	require.Equal(t, "onboarding@resend.dev", got.body["from"])
	require.Equal(t, Subject(p.Content), got.body["subject"])
	text := got.body["text"].(string)
	require.Contains(t, text, p.Content)
	require.Contains(t, text, ShareURL(p.Content))
	require.Contains(t, text, "https://app.example")
	h := got.body["html"].(string)
	require.Contains(t, h, html.EscapeString(ShareURL(p.Content)))
	require.Contains(t, h, "Go context 筆記 &amp; 心得")
}

func TestEmailErrorClassification(t *testing.T) {
	for status, retry := range map[int]bool{429: true, 500: true, 503: true, 409: true, 422: false, 403: false, 401: false} {
		srv := newServer(t, status, nil)
		err := newEmail(srv.URL).Notify(context.Background(), samplePost())
		require.Error(t, err, "status %d", status)
		require.Equal(t, retry, scheduler.IsRetryable(err), "status %d", status)
	}

	srv := newServer(t, 200, nil)
	srv.Close()
	err := newEmail(srv.URL).Notify(context.Background(), samplePost())
	require.Error(t, err)
	require.True(t, scheduler.IsRetryable(err))
}

func TestEmailLinksCardWithoutRendering(t *testing.T) {
	var got captured
	srv := newServer(t, 200, &got)
	e := newEmail(srv.URL)
	link := "https://app.example/api/public/cards/p1?exp=1&sig=ab"
	e.CardURL = func(p post.Post) string { return link }
	require.NoError(t, e.Notify(context.Background(), samplePost()))
	require.Contains(t, got.body["text"], "下載配圖："+link)
	h := got.body["html"].(string)
	require.Contains(t, h, "下載配圖")
	require.Contains(t, h, `href="https://app.example/api/public/cards/p1?exp=1&amp;sig=ab"`)
}

func TestEmailWithoutCard(t *testing.T) {
	var got captured
	srv := newServer(t, 200, &got)
	e := newEmail(srv.URL)
	e.CardURL = func(p post.Post) string { return "" }
	require.NoError(t, e.Notify(context.Background(), samplePost()))
	require.NotContains(t, got.body["text"], "下載配圖")
	require.NotContains(t, got.body["html"], "下載配圖")
	// nil CardURL behaves the same.
	require.NoError(t, newEmail(srv.URL).Notify(context.Background(), samplePost()))
	require.NotContains(t, got.body["html"], "下載配圖")
}
