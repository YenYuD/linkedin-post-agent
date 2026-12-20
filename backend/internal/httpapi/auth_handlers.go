package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/auth"
)

func (s *server) setCookie(w http.ResponseWriter, sess auth.Session) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName,
		Value:    s.Sessions.CookieValue(sess.ID),
		Path:     "/",
		HttpOnly: true,
		Secure:   s.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sess.ExpiresAt.Sub(s.Clock.Now()).Seconds()),
	})
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request, role auth.Role) {
	sess, err := s.Sessions.Create(r.Context(), role)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setCookie(w, sess)
	writeJSON(w, 200, map[string]string{"role": string(role)})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	if !s.LoginLimiter.Allow(auth.ClientIP(r)) {
		writeErr(w, 429, "too_many_attempts", "嘗試太多次，請一分鐘後再試")
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	got := sha256.Sum256([]byte(in.Password))
	want := sha256.Sum256([]byte(s.OwnerPassword))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		writeErr(w, 401, "bad_password", "密碼不對")
		return
	}
	s.startSession(w, r, auth.Owner)
}

func (s *server) guest(w http.ResponseWriter, r *http.Request) {
	if !s.GuestLimiter.Allow(auth.ClientIP(r)) {
		writeErr(w, 429, "too_many_guests", "這個網路今天建立太多次試用了，請明天再來")
		return
	}
	s.startSession(w, r, auth.Guest)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if sess, err := s.Sessions.FromRequest(r); err == nil {
		if err := s.Sessions.Delete(r.Context(), sess.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: "", Path: "/", HttpOnly: true, Secure: s.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	sess := session(r)
	rem, err := s.Usage.Remaining(r.Context(), sess)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"role": sess.Role, "remaining_today": rem})
}
