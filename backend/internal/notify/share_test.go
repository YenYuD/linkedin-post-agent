package notify

import (
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestShareURLEncodes(t *testing.T) {
	u := ShareURL("Go 排程 🚀\n#golang & more")
	parsed, err := url.Parse(u)
	require.NoError(t, err)
	require.Equal(t, "www.linkedin.com", parsed.Host)
	require.Equal(t, "/feed/", parsed.Path)
	require.Equal(t, "Go 排程 🚀\n#golang & more", parsed.Query().Get("text"))
	require.Equal(t, "true", parsed.Query().Get("shareActive"))
	require.NotContains(t, u, "+")
	require.Equal(t, "https://www.linkedin.com/feed/?shareActive=true&text=%E6%B8%AC%E8%A9%A6%20%23golang", ShareURL("測試 #golang"))
}

func TestSubjectTruncatesByRune(t *testing.T) {
	s := Subject("\n" + strings.Repeat("排", 50) + "\n第二行")
	require.True(t, utf8.ValidString(s))
	require.Equal(t, "該發 LinkedIn 了："+strings.Repeat("排", 40)+"…", s)
}

func TestSubjectShortAndBlankLines(t *testing.T) {
	require.Equal(t, "該發 LinkedIn 了：Go context", Subject("  \n  Go context  \n內文"))
	require.Equal(t, "該發 LinkedIn 了", Subject("   "))
}
