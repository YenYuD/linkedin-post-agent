package id_test

import (
	"testing"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/id"
	"github.com/stretchr/testify/require"
)

func TestNewIsUniqueHex32(t *testing.T) {
	a, b := id.New(), id.New()
	require.Len(t, a, 32)
	require.Regexp(t, `^[0-9a-f]{32}$`, a)
	require.NotEqual(t, a, b)
}
