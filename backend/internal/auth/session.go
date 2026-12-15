package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/id"
)

type Role string

const (
	Owner Role = "owner"
	Guest Role = "guest"
)

const CookieName = "sid"

var ErrNoSession = errors.New("no valid session")

var lifetimes = map[Role]time.Duration{
	Owner: 30 * 24 * time.Hour,
	Guest: 24 * time.Hour,
}

type Session struct {
	ID        string
	Role      Role
	ExpiresAt time.Time
}

type Sessions struct {
	db     *sql.DB
	clk    clock.Clock
	secret []byte
}

func NewSessions(db *sql.DB, clk clock.Clock, secret string) *Sessions {
	return &Sessions{db: db, clk: clk, secret: []byte(secret)}
}

func (s *Sessions) now() time.Time { return s.clk.Now().UTC().Truncate(time.Microsecond) }

func (s *Sessions) Create(ctx context.Context, role Role) (Session, error) {
	now := s.now()
	sess := Session{ID: id.New(), Role: role, ExpiresAt: now.Add(lifetimes[role])}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (id, role, created_at, expires_at) VALUES ($1, $2, $3, $4)`,
		sess.ID, string(role), now, sess.ExpiresAt)
	return sess, err
}

func (s *Sessions) Get(ctx context.Context, id string) (Session, error) {
	var sess Session
	var role string
	err := s.db.QueryRowContext(ctx, `SELECT id, role, expires_at FROM sessions WHERE id = $1 AND expires_at > $2`, id, s.now()).
		Scan(&sess.ID, &role, &sess.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	sess.Role = Role(role)
	sess.ExpiresAt = sess.ExpiresAt.UTC()
	return sess, err
}

func (s *Sessions) Delete(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = $1`, id)
	return err
}

// DeleteExpired removes expired sessions; their posts and conversations cascade.
func (s *Sessions) DeleteExpired(ctx context.Context) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= $1`, s.now())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

func (s *Sessions) sign(id string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(id))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Sessions) CookieValue(id string) string { return id + "." + s.sign(id) }

func (s *Sessions) ParseCookie(v string) (string, bool) {
	id, sig, ok := strings.Cut(v, ".")
	if !ok || id == "" {
		return "", false
	}
	if !hmac.Equal([]byte(sig), []byte(s.sign(id))) {
		return "", false
	}
	return id, true
}

type ctxKey struct{}

func WithSession(ctx context.Context, s Session) context.Context {
	return context.WithValue(ctx, ctxKey{}, s)
}

func FromContext(ctx context.Context) (Session, bool) {
	s, ok := ctx.Value(ctxKey{}).(Session)
	return s, ok
}

// FromRequest resolves the session cookie without rejecting the request.
func (s *Sessions) FromRequest(r *http.Request) (Session, error) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return Session{}, ErrNoSession
	}
	id, ok := s.ParseCookie(c.Value)
	if !ok {
		return Session{}, ErrNoSession
	}
	return s.Get(r.Context(), id)
}

func (s *Sessions) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, err := s.FromRequest(r)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "unauthorized", "message": "請先登入"}})
			return
		}
		next.ServeHTTP(w, r.WithContext(WithSession(r.Context(), sess)))
	})
}

func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		return strings.TrimSpace(first)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
