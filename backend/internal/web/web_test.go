package web

import (
	"io"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)


func TestSPAFallback(t *testing.T) {
	h := HandlerFS(fstest.MapFS{
		"index.html":  {Data: []byte("<html>app</html>")},
		"assets/a.js": {Data: []byte("js")},
	})
	for path, want := range map[string]string{"/assets/a.js": "js", "/login": "<html>app</html>", "/": "<html>app</html>"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		require.Equal(t, 200, rec.Code, path)
		b, _ := io.ReadAll(rec.Body)
		require.Equal(t, want, string(b), path)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/nope", nil))
	require.Equal(t, 404, rec.Code)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/assets/missing.js", nil))
	require.Equal(t, 404, rec.Code)
}

func TestNoIndex503(t *testing.T) {
	rec := httptest.NewRecorder()
	HandlerFS(fstest.MapFS{}).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	require.Equal(t, 503, rec.Code)
}
