package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/store"
	"github.com/stretchr/testify/require"
)

var T0 = time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)

func newSessions(t *testing.T) (*Sessions, *clock.Fake) {
	t.Helper()
	clk := clock.NewFake(T0)
	return NewSessions(store.OpenTest(t), clk, "secret"), clk
}

func TestCookieRoundTripAndTamper(t *testing.T) {
	s, _ := newSessions(t)
	v := s.CookieValue("abc")
	id, ok := s.ParseCookie(v)
	require.True(t, ok)
	require.Equal(t, "abc", id)
	_, ok = s.ParseCookie("abd" + v[3:])
	require.False(t, ok)
	_, ok = s.ParseCookie("garbage")
	require.False(t, ok)
	_, ok = s.ParseCookie("")
	require.False(t, ok)
	other := NewSessions(nil, clock.Real{}, "different")
	_, ok = other.ParseCookie(v)
	require.False(t, ok)
}

func TestCreateAndExpiry(t *testing.T) {
	s, clk := newSessions(t)
	ctx := context.Background()
	g, err := s.Create(ctx, Guest)
	require.NoError(t, err)
	require.Equal(t, T0.Add(24*time.Hour), g.ExpiresAt)
	o, err := s.Create(ctx, Owner)
	require.NoError(t, err)
	require.Equal(t, T0.Add(30*24*time.Hour), o.ExpiresAt)

	got, err := s.Get(ctx, g.ID)
	require.NoError(t, err)
	require.Equal(t, Guest, got.Role)

	clk.Advance(24*time.Hour + time.Second)
	_, err = s.Get(ctx, g.ID)
	require.ErrorIs(t, err, ErrNoSession)
	_, err = s.Get(ctx, o.ID)
	require.NoError(t, err)

	n, err := s.DeleteExpired(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)

	require.NoError(t, s.Delete(ctx, o.ID))
	_, err = s.Get(ctx, o.ID)
	require.ErrorIs(t, err, ErrNoSession)
}

func TestMiddleware(t *testing.T) {
	s, _ := newSessions(t)
	var seen Session
	h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = FromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/posts", nil))
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "unauthorized", body.Error.Code)

	g, err := s.Create(context.Background(), Guest)
	require.NoError(t, err)
	req := httptest.NewRequest("GET", "/api/posts", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: s.CookieValue(g.ID)})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNoContent, rec.Code)
	require.Equal(t, g.ID, seen.ID)

	req = httptest.NewRequest("GET", "/api/posts", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: s.CookieValue("nonexistent")})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.1:1234"
	require.Equal(t, "10.0.0.1", ClientIP(r))
	// The client controls everything left of the entry our proxy appended.
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 5.6.7.8")
	require.Equal(t, "5.6.7.8", ClientIP(r))
	r.Header.Set("X-Forwarded-For", "9.9.9.9")
	require.Equal(t, "9.9.9.9", ClientIP(r))
	r.Header.Set("X-Forwarded-For", "2001:db8:1:2:aaaa::1")
	first := ClientIP(r)
	r.Header.Set("X-Forwarded-For", "2001:db8:1:2:bbbb::2")
	require.Equal(t, first, ClientIP(r), "same /64 counts as one client")
	r.Header.Set("X-Forwarded-For", "2001:db8:1:3::1")
	require.NotEqual(t, first, ClientIP(r))
}

func TestOwnerSessionsShareStablePrincipal(t *testing.T) {
	s, clk := newSessions(t)
	ctx := context.Background()
	o1, err := s.Create(ctx, Owner)
	require.NoError(t, err)
	o2, err := s.Create(ctx, Owner)
	require.NoError(t, err)
	require.NotEqual(t, o1.ID, o2.ID)
	require.Equal(t, OwnerPrincipal, o1.Principal)
	require.Equal(t, OwnerPrincipal, o2.Principal)
	g, err := s.Create(ctx, Guest)
	require.NoError(t, err)
	require.Equal(t, g.ID, g.Principal)

	require.NoError(t, s.Delete(ctx, o1.ID))
	clk.Advance(365 * 24 * time.Hour)
	_, err = s.DeleteExpired(ctx)
	require.NoError(t, err)
	p, err := s.Principal(ctx, OwnerPrincipal)
	require.NoError(t, err)
	require.Equal(t, Owner, p)
	_, err = s.Principal(ctx, g.ID)
	require.ErrorIs(t, err, ErrNoSession)
}
