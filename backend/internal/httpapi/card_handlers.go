package httpapi

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"sync"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/card"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
)

func (s *server) postCard(w http.ResponseWriter, r *http.Request) {
	p, err := s.Posts.Get(r.Context(), session(r).Principal, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeCard(w, r, p, r.URL.Query().Get("download") == "1")
}

// publicCard serves the link in reminder emails; the signature stands in for a login.
// Every failure is the same 404 so the link reveals nothing.
func (s *server) publicCard(w http.ResponseWriter, r *http.Request) {
	id, q := r.PathValue("id"), r.URL.Query()
	if !card.VerifySig(s.CardSecret, id, q.Get("exp"), q.Get("sig"), s.Clock.Now()) {
		s.fail(w, r, post.ErrNotFound)
		return
	}
	p, err := s.Posts.GetByID(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeCard(w, r, p, true)
}

func (s *server) writeCard(w http.ResponseWriter, r *http.Request, p post.Post, download bool) {
	if p.Card == nil || s.Cards == nil {
		s.fail(w, r, post.ErrNotFound)
		return
	}
	raw, err := json.Marshal(p.Card)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	key := sha256.Sum256(raw)
	png, ok := s.cardCache.get(key)
	if !ok {
		if png, err = s.Cards.Render(r.Context(), *p.Card); err != nil {
			s.fail(w, r, err)
			return
		}
		s.cardCache.put(key, png)
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=60")
	if download {
		w.Header().Set("Content-Disposition", `attachment; filename="linkedin-card.png"`)
	}
	w.Write(png)
}

// cardCache keeps recent renders keyed by a hash of the card, so list refreshes and
// edits to the post text never start another screenshot.
type cardCache struct {
	mu  sync.Mutex
	max int
	m   map[[sha256.Size]byte][]byte
}

func newCardCache(max int) *cardCache { return &cardCache{max: max, m: map[[sha256.Size]byte][]byte{}} }

func (c *cardCache) get(k [sha256.Size]byte) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.m[k]
	return b, ok
}

func (c *cardCache) put(k [sha256.Size]byte, b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= c.max {
		clear(c.m)
	}
	c.m[k] = b
}
