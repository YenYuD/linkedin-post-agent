package httpapi

import (
	"context"
	"net/http"
	"regexp"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
)

var tzSuffix = regexp.MustCompile(`(Z|[+-]\d{2}:\d{2})$`)

func parseTime(s string) (time.Time, error) {
	if !tzSuffix.MatchString(s) {
		return time.Time{}, badInput("時間要是 RFC 3339 並帶時區，例如 2026-12-17T09:00:00+08:00")
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, badInput("時間要是 RFC 3339 並帶時區，例如 2026-12-17T09:00:00+08:00")
	}
	return t, nil
}

func (s *server) writePost(w http.ResponseWriter, r *http.Request, p post.Post, err error) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"post": withShare(p)})
}

func (s *server) listPosts(w http.ResponseWriter, r *http.Request) {
	status := post.Status(r.URL.Query().Get("status"))
	switch status {
	case "", post.Draft, post.Scheduled, post.Notifying, post.Notified, post.Posted, post.Failed:
	default:
		s.fail(w, r, badInput("status 不正確"))
		return
	}
	posts, err := s.Posts.List(r.Context(), session(r).Principal, status)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]postJSON, len(posts))
	for i, p := range posts {
		out[i] = withShare(p)
	}
	writeJSON(w, 200, map[string]any{"posts": out})
}

func (s *server) patchPost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Content   *string `json:"content"`
		PublishAt *string `json:"publish_at"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Content == nil && in.PublishAt == nil {
		s.fail(w, r, badInput("沒有要修改的欄位"))
		return
	}
	sid, id := session(r).Principal, r.PathValue("id")
	var at time.Time
	if in.PublishAt != nil {
		var err error
		if at, err = parseTime(*in.PublishAt); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	p, err := s.Posts.Get(r.Context(), sid, id)
	if err == nil && in.Content != nil {
		p, err = s.Posts.UpdateContent(r.Context(), sid, id, *in.Content, nil)
	}
	if err == nil && in.PublishAt != nil {
		if p.Status != post.Scheduled {
			err = badInput("只有已排程的貼文能改時間，草稿請用排程")
		} else {
			p, err = s.Posts.Schedule(r.Context(), sid, id, at)
		}
	}
	s.writePost(w, r, p, err)
}

func (s *server) schedulePost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PublishAt string `json:"publish_at"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	at, err := parseTime(in.PublishAt)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.Posts.Schedule(r.Context(), session(r).Principal, r.PathValue("id"), at)
	s.writePost(w, r, p, err)
}

func (s *server) postAction(f func(ctx context.Context, sessionID, id string) (post.Post, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := f(r.Context(), session(r).Principal, r.PathValue("id"))
		s.writePost(w, r, p, err)
	}
}

func (s *server) deletePost(w http.ResponseWriter, r *http.Request) {
	if err := s.Posts.Delete(r.Context(), session(r).Principal, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
