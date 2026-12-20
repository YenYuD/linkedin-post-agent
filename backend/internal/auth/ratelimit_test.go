package auth

import (
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/stretchr/testify/require"
)

func TestLimiterFiveAMinute(t *testing.T) {
	clk := clock.NewFake(T0)
	l := NewLimiter(5, time.Minute, clk)
	for i := 0; i < 5; i++ {
		require.True(t, l.Allow("1.2.3.4"))
	}
	require.False(t, l.Allow("1.2.3.4"))
	require.True(t, l.Allow("5.6.7.8"))
	clk.Advance(time.Minute)
	require.True(t, l.Allow("1.2.3.4"))
}
