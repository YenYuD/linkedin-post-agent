package httpapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/agent"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/card"
	"github.com/stretchr/testify/require"
)

type fakeCards struct {
	png []byte
	err error
	got []card.Card
}

func (f *fakeCards) Render(ctx context.Context, c card.Card) ([]byte, error) {
	f.got = append(f.got, c)
	return f.png, f.err
}

const cardArgs = `"card":{"title":"標題","points":["一","二"],"code":"","tag":"Backend · Go"}`

// draftWithCard has the guest c create one post through the agent and returns its id.
func draftWithCard(t *testing.T, ts *testServer, c *client, withCard bool) string {
	t.Helper()
	conv := c.ok("POST", "/api/conversations", nil)["id"].(string)
	args := `{"content":"內文","language":"zh"`
	if withCard {
		args += "," + cardArgs
	}
	args += "}"
	ts.llm.replies = []func() *agent.Reply{
		func() *agent.Reply { return toolCall("c1", "create_draft", args) },
		func() *agent.Reply { return text("好") },
	}
	c.ok("POST", "/api/conversations/"+conv+"/messages", map[string]string{"text": "寫"})
	return ts.firstID()
}

func (c *client) raw(path string) (*http.Response, []byte) {
	c.t.Helper()
	resp, err := c.hc.Get(c.url + path)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestCardPNG(t *testing.T) {
	ts := newServer(t)
	c := ts.client(t)
	c.guest()
	id := draftWithCard(t, ts, c, true)

	resp, body := c.raw("/api/posts/" + id + "/card")
	require.Equal(t, 200, resp.StatusCode, string(body))
	require.Equal(t, "image/png", resp.Header.Get("Content-Type"))
	require.Equal(t, "private, max-age=60", resp.Header.Get("Cache-Control"))
	require.Empty(t, resp.Header.Get("Content-Disposition"))
	require.Equal(t, ts.cards.png, body)
	require.Equal(t, "標題", ts.cards.got[0].Title)

	resp, _ = c.raw("/api/posts/" + id + "/card?download=1")
	require.Equal(t, `attachment; filename="linkedin-card.png"`, resp.Header.Get("Content-Disposition"))
}

func TestCrossSessionCardIs404(t *testing.T) {
	ts := newServer(t)
	a := ts.client(t)
	a.guest()
	id := draftWithCard(t, ts, a, true)
	b := ts.client(t)
	b.guest()
	resp, _ := b.raw("/api/posts/" + id + "/card")
	require.Equal(t, 404, resp.StatusCode)
	resp, _ = ts.client(t).raw("/api/posts/" + id + "/card")
	require.Equal(t, 401, resp.StatusCode)
}

func TestCardMissingIs404(t *testing.T) {
	ts := newServer(t)
	c := ts.client(t)
	c.guest()
	id := draftWithCard(t, ts, c, false)
	code, out, _ := c.do("GET", "/api/posts/"+id+"/card", nil)
	require.Equal(t, 404, code)
	require.Equal(t, "not_found", errCode(out))
}

func TestCardUnavailableIs503(t *testing.T) {
	ts := newServer(t)
	c := ts.client(t)
	c.guest()
	id := draftWithCard(t, ts, c, true)
	ts.cards.err = card.ErrUnavailable
	code, out, _ := c.do("GET", "/api/posts/"+id+"/card", nil)
	require.Equal(t, 503, code)
	require.Equal(t, "card_unavailable", errCode(out))
}

func TestSignedCardURL(t *testing.T) {
	ts := newServer(t)
	c := ts.client(t)
	c.guest()
	id := draftWithCard(t, ts, c, true)
	other := ts.client(t)

	link := card.SignURL([]byte("cardsecret"), ts.url, id, ts.clk.Now().Add(time.Hour))
	resp, err := other.hc.Get(link)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
	require.Equal(t, "image/png", resp.Header.Get("Content-Type"))
	require.Equal(t, `attachment; filename="linkedin-card.png"`, resp.Header.Get("Content-Disposition"))

	u, _ := url.Parse(link)
	q := u.Query()
	bad := func(path string, q url.Values) {
		t.Helper()
		resp, _ := other.raw(path + "?" + q.Encode())
		require.Equal(t, 404, resp.StatusCode, path+"?"+q.Encode())
	}
	tampered := url.Values{"exp": {q.Get("exp")}, "sig": {strings.Repeat("0", len(q.Get("sig")))}}
	bad(u.Path, tampered)
	bad("/api/public/cards/someoneelse", q)
	ts.clk.Advance(2 * time.Hour)
	bad(u.Path, q)
}

func TestCardRendersOncePerCard(t *testing.T) {
	ts := newServer(t)
	c := ts.client(t)
	c.guest()
	id := draftWithCard(t, ts, c, true)

	ts.cards.err = card.ErrUnavailable
	resp, _ := c.raw("/api/posts/" + id + "/card")
	require.Equal(t, 503, resp.StatusCode)
	ts.cards.err = nil
	for i := range 3 {
		ts.clk.Advance(time.Minute)
		c.ok("PATCH", "/api/posts/"+id, map[string]string{"content": fmt.Sprintf("改 %d", i)})
		resp, _ = c.raw("/api/posts/" + id + "/card")
		require.Equal(t, 200, resp.StatusCode)
	}
	require.Len(t, ts.cards.got, 2, "one failure, then one render however often the text changes")

	newCard := card.Card{Title: "新標題", Points: []string{"一", "二"}, Tag: "Go"}
	_, err := ts.posts.UpdateContent(t.Context(), ts.owner(id), id, "內文", &newCard)
	require.NoError(t, err)
	resp, _ = c.raw("/api/posts/" + id + "/card")
	require.Equal(t, 200, resp.StatusCode)
	require.Len(t, ts.cards.got, 3)
}
