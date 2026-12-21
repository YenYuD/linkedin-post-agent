package card

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/png"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func valid() Card {
	return Card{Title: "標題", Points: []string{"一", "二"}, Code: "", Tag: "Backend · Go"}
}

func TestValidate(t *testing.T) {
	r := strings.Repeat
	ok := []func(*Card){
		func(c *Card) { c.Title = r("字", 30) },
		func(c *Card) { c.Title = r("字", 15) + "\n" + r("字", 15) },
		func(c *Card) { c.Points = []string{"一", "二", "三"} },
		func(c *Card) { c.Code = strings.TrimSuffix(r(r("x", 70)+"\n", 8), "\n") },
		func(c *Card) { c.Points = []string{r("字", 25), "二"} },
	}
	for i, f := range ok {
		c := valid()
		f(&c)
		require.NoError(t, c.Validate(), "ok case %d", i)
	}
	bad := []func(*Card){
		func(c *Card) { c.Title = "" },
		func(c *Card) { c.Title = r("字", 31) },
		func(c *Card) { c.Title = "a\nb\nc" },
		func(c *Card) { c.Points = []string{"一"} },
		func(c *Card) { c.Points = []string{"一", "二", "三", "四"} },
		func(c *Card) { c.Points = []string{r("字", 26), "二"} },
		func(c *Card) { c.Points = []string{"", "二"} },
		func(c *Card) { c.Code = strings.TrimSuffix(r("x\n", 9), "\n") },
		func(c *Card) { c.Code = r("x", 71) },
		func(c *Card) { c.Tag = "" },
		func(c *Card) { c.Tag = r("字", 25) },
	}
	for i, f := range bad {
		c := valid()
		f(&c)
		err := c.Validate()
		require.ErrorIs(t, err, ErrInvalid, "bad case %d", i)
	}
}

func TestHTMLEscapesFields(t *testing.T) {
	c := valid()
	c.Title = `<script>alert(1)</script> & "x"`
	c.Points = []string{"表情 😀", "<b>粗</b>"}
	out, err := HTML(c)
	require.NoError(t, err)
	s := string(out)
	require.Contains(t, s, "&lt;script&gt;")
	require.Contains(t, s, "&amp;")
	require.NotContains(t, s, "<script>alert")
	require.Contains(t, s, "😀")
}

func TestHTMLTitleLineBreak(t *testing.T) {
	c := valid()
	c.Title = "第一行\n第二行"
	out, err := HTML(c)
	require.NoError(t, err)
	require.Contains(t, string(out), "第一行<br>第二行")
}

func TestHTMLHidesCodeWhenEmpty(t *testing.T) {
	out, err := HTML(valid())
	require.NoError(t, err)
	require.NotContains(t, string(out), `class="code"`)
	c := valid()
	c.Code = "a := 1 < 2"
	out, err = HTML(c)
	require.NoError(t, err)
	require.Contains(t, string(out), `class="code"`)
	require.Contains(t, string(out), "a := 1 &lt; 2")
}

func chromePath() string {
	for _, n := range []string{"google-chrome", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	mac := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	if _, err := os.Stat(mac); err == nil {
		return mac
	}
	return ""
}

func TestRenderPNG(t *testing.T) {
	p := chromePath()
	if p == "" {
		t.Skip("no Chrome")
	}
	r := NewRenderer(p)
	defer r.Close()
	c := valid()
	c.Code = "func main() {\n\tfmt.Println(\"hi\")\n}"
	png, err := r.Render(context.Background(), c)
	require.NoError(t, err)
	cfg, format, err := image.DecodeConfig(bytes.NewReader(png))
	require.NoError(t, err)
	require.Equal(t, "png", format)
	require.Equal(t, 1200, cfg.Width)
	require.Equal(t, 1200, cfg.Height)
	if dir := os.Getenv("CARD_PREVIEW_DIR"); dir != "" {
		require.NoError(t, os.WriteFile(dir+"/card.png", png, 0o644))
	}
}

func TestRenderUnavailable(t *testing.T) {
	r := NewRenderer("/nonexistent/chrome")
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := r.Render(ctx, valid())
	require.True(t, errors.Is(err, ErrUnavailable), "got %v", err)
}

func TestSignedURLRoundTrip(t *testing.T) {
	secret := []byte("s3cret")
	now := time.Unix(1_800_000_000, 0)
	u := SignURL(secret, "https://app.example", "post1", now.Add(time.Hour))
	pu, err := url.Parse(u)
	require.NoError(t, err)
	require.Equal(t, "/api/public/cards/post1", pu.Path)
	q := pu.Query()
	exp, sig := q.Get("exp"), q.Get("sig")
	require.True(t, VerifySig(secret, "post1", exp, sig, now))
	flipped := []byte(sig)
	if flipped[0] == 'a' {
		flipped[0] = 'b'
	} else {
		flipped[0] = 'a'
	}
	require.False(t, VerifySig(secret, "post1", exp, string(flipped), now))
	require.False(t, VerifySig(secret, "post2", exp, sig, now))
	require.False(t, VerifySig(secret, "post1", "1900000000", sig, now))
	require.False(t, VerifySig(secret, "post1", exp, sig, now.Add(2*time.Hour)))
	require.False(t, VerifySig(secret, "post1", "notanumber", sig, now))
}

func TestHTMLFontStackCoversDebianNames(t *testing.T) {
	out, err := HTML(valid())
	require.NoError(t, err)
	s := string(out)
	require.Contains(t, s, `"Noto Sans TC", "Noto Sans CJK TC"`)
	require.Contains(t, s, `"Noto Color Emoji"`)
}

func TestHighlightEscapesAndMarksTokens(t *testing.T) {
	h := string(Highlight("// <b>\nif x != \"</code><script>\" { return 1 }", "go"))
	require.NotContains(t, h, "<script>")
	require.NotContains(t, h, "</code>")
	require.Contains(t, h, `<span class="tk">if</span>`)
	require.Contains(t, h, `<span class="tc">// &lt;b&gt;</span>`)
	require.Contains(t, h, `class="ts"`)
	require.Contains(t, h, `<span class="tn">1</span>`)
}

func TestHighlightFallsBackForUnknownCode(t *testing.T) {
	require.Equal(t, "a &lt; b &amp;&amp; c", string(Highlight("a < b && c", "no-such-lang")))
}

func TestHTMLHighlightsCode(t *testing.T) {
	c := valid()
	c.Code, c.Lang = "return nil", "go"
	b, err := HTML(c)
	require.NoError(t, err)
	require.Contains(t, string(b), `<code><span class="tk">return</span>`)
}

func TestHighlightFixesLexerSlips(t *testing.T) {
	h := string(Highlight("http.get('/a', () => x({ s: 200 }))", "typescript"))
	require.Contains(t, h, `.get(`)
	require.Contains(t, h, `<span class="tn">200</span>`)
	require.Contains(t, string(Highlight("const n: number = 1", "typescript")), `<span class="tt">number</span>`)
}
