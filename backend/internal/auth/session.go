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
	"net/netip"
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

// OwnerPrincipal is the fixed row all owner data belongs to.
const OwnerPrincipal = "owner"

type Session struct {
	ID   string
	Role Role
	// Principal is whose data this session reads and writes: the session itself for
	// guests, OwnerPrincipal for the owner.
	Principal string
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
	var principal *string
	sess.Principal = sess.ID
	if role == Owner {
		p := OwnerPrincipal
		principal, sess.Principal = &p, p
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (id, role, created_at, expires_at, principal) VALUES ($1, $2, $3, $4, $5)`,
		sess.ID, string(role), now, sess.ExpiresAt, principal)
	return sess, err
}

func (s *Sessions) Get(ctx context.Context, id string) (Session, error) {
	var sess Session
	var role string
	// The owner principal row is never a login session itself.
	err := s.db.QueryRowContext(ctx, `SELECT id, role, expires_at, COALESCE(principal, id) FROM sessions
		WHERE id = $1 AND expires_at > $2 AND id <> $3`, id, s.now(), OwnerPrincipal).
		Scan(&sess.ID, &role, &sess.ExpiresAt, &sess.Principal)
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
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= $1 AND id <> $2`, s.now(), OwnerPrincipal)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// Principal returns the role of a data owner, regardless of login expiry.
func (s *Sessions) Principal(ctx context.Context, principal string) (Role, error) {
	var role string
	err := s.db.QueryRowContext(ctx, `SELECT role FROM sessions WHERE id = $1`, principal).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoSession
	}
	return Role(role), err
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
	// Railway's proxy appends the real client address, so only the last entry is
	// trustworthy; earlier entries come from the client and can be forged.
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return limitKey(strings.TrimSpace(parts[len(parts)-1]))
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return limitKey(host)
}

// limitKey groups IPv6 addresses by /64, since one client usually controls a whole /64.
func limitKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return a.String()
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}
