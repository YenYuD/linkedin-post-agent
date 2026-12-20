package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/agent"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/auth"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/card"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/notify"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/usage"
)

const maxBody = 64 << 10

type Deps struct {
	Sessions      *auth.Sessions
	LoginLimiter  *auth.Limiter
	GuestLimiter  *auth.Limiter
	Usage         *usage.Usage
	Posts         *post.Repo
	Agent         *agent.Agent
	Convs         *agent.Conversations
	OwnerPassword string
	CookieSecure  bool
	Log           *slog.Logger
	Cards         CardRenderer
	CardSecret    []byte
	Clock         clock.Clock
}

type CardRenderer interface {
	Render(ctx context.Context, c card.Card) ([]byte, error)
}

type server struct {
	Deps
	cardCache *cardCache
}

func New(d Deps) http.Handler {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Clock == nil {
		d.Clock = clock.Real{}
	}
	s := &server{Deps: d, cardCache: newCardCache(64)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("POST /api/auth/guest", s.guest)
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("GET /api/public/cards/{id}", s.publicCard)

	authed := http.NewServeMux()
	authed.HandleFunc("GET /api/me", s.me)
	authed.HandleFunc("POST /api/conversations", s.createConversation)
	authed.HandleFunc("GET /api/conversations/latest", s.latestConversation)
	authed.HandleFunc("GET /api/conversations/{id}", s.getConversation)
	authed.HandleFunc("POST /api/conversations/{id}/messages", s.sendMessage)
	authed.HandleFunc("POST /api/actions/{id}/approve", s.decide(true))
	authed.HandleFunc("POST /api/actions/{id}/reject", s.decide(false))
	authed.HandleFunc("GET /api/posts", s.listPosts)
	authed.HandleFunc("PATCH /api/posts/{id}", s.patchPost)
	authed.HandleFunc("POST /api/posts/{id}/schedule", s.schedulePost)
	authed.HandleFunc("POST /api/posts/{id}/unschedule", s.postAction(s.Posts.Unschedule))
	authed.HandleFunc("POST /api/posts/{id}/retry", s.postAction(s.Posts.Retry))
	authed.HandleFunc("POST /api/posts/{id}/mark-posted", s.postAction(s.Posts.MarkPosted))
	authed.HandleFunc("DELETE /api/posts/{id}", s.deletePost)
	authed.HandleFunc("GET /api/posts/{id}/card", s.postCard)
	mux.Handle("/api/", d.Sessions.Middleware(authed))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func session(r *http.Request) auth.Session {
	s, _ := auth.FromContext(r.Context())
	return s
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

var errBadInput = errors.New("invalid input")

type inputError struct{ msg string }

func (e inputError) Error() string   { return e.msg }
func (e inputError) Is(t error) bool { return t == errBadInput }

func badInput(msg string) error { return inputError{msg} }

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return badInput("請求內容不是合法的 JSON")
	}
	return nil
}

// fail maps domain errors to the API's error shape. Unknown errors are logged and
// reported without detail.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ie inputError
	switch {
	case errors.As(err, &ie):
		writeErr(w, 422, "invalid_input", ie.msg)
	case errors.Is(err, post.ErrNotFound), errors.Is(err, agent.ErrNotFound):
		writeErr(w, 404, "not_found", "找不到")
	case errors.Is(err, post.ErrInvalidTransition), errors.Is(err, post.ErrConflict):
		writeErr(w, 409, "invalid_state", "這篇貼文目前的狀態不能做這個動作")
	case errors.Is(err, agent.ErrBusy):
		writeErr(w, 409, "busy", "上一則訊息還在處理中")
	case errors.Is(err, agent.ErrAwaitingApproval):
		writeErr(w, 409, "awaiting_approval", "請先回覆確認卡")
	case errors.Is(err, agent.ErrAlreadyDecided):
		writeErr(w, 409, "already_decided", "這個動作已經處理過了")
	case errors.Is(err, post.ErrPastTime):
		writeErr(w, 422, "invalid_input", "這個時間已經過去了")
	case errors.Is(err, post.ErrTooLong):
		writeErr(w, 422, "invalid_input", "內容太長，最多 3000 字")
	case errors.Is(err, post.ErrEmpty):
		writeErr(w, 422, "invalid_input", "內容不能是空的")
	case errors.Is(err, usage.ErrSessionLimit):
		writeErr(w, 429, "session_limit", "今天的試用次數用完了，明天再來")
	case errors.Is(err, usage.ErrGlobalLimit):
		writeErr(w, 429, "global_limit", "今天全站的使用量已滿，明天再來")
	case errors.Is(err, card.ErrUnavailable):
		s.Log.Error("card render", "path", r.URL.Path, "err", err)
		writeErr(w, 503, "card_unavailable", "配圖暫時產生不出來，請稍後再試")
	case errors.Is(err, agent.ErrLLM):
		s.Log.Error("llm error", "path", r.URL.Path, "err", err)
		writeErr(w, 502, "llm_error", "AI 暫時沒有回應，請再試一次")
	default:
		s.Log.Error("internal error", "path", r.URL.Path, "err", err)
		writeErr(w, 500, "internal", "系統錯誤，請稍後再試")
	}
}

// postJSON adds the LinkedIn composer link to a post.
type postJSON struct {
	post.Post
	ShareURL string `json:"share_url"`
}

func withShare(p post.Post) postJSON { return postJSON{Post: p, ShareURL: notify.ShareURL(p.Content)} }
