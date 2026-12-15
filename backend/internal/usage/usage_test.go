package usage

import (
	"context"
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/auth"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/store"
	"github.com/stretchr/testify/require"
)

func TestUsageLimits(t *testing.T) {
	// 2026-12-16 15:00 UTC = 2026-12-16 23:00 Taipei
	clk := clock.NewFake(time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC))
	u := New(store.OpenTest(t), clk, 2, 3)
	ctx := context.Background()
	g1 := auth.Session{ID: "g1", Role: auth.Guest}
	g2 := auth.Session{ID: "g2", Role: auth.Guest}
	owner := auth.Session{ID: "o", Role: auth.Owner}

	rem, err := u.Remaining(ctx, g1)
	require.NoError(t, err)
	require.Equal(t, 2, rem)

	require.NoError(t, u.Consume(ctx, g1))
	require.NoError(t, u.Consume(ctx, g1))
	require.ErrorIs(t, u.Consume(ctx, g1), ErrSessionLimit)
	require.NoError(t, u.Consume(ctx, g2))
	require.ErrorIs(t, u.Consume(ctx, g2), ErrGlobalLimit)

	require.NoError(t, u.Consume(ctx, owner))
	rem, err = u.Remaining(ctx, owner)
	require.NoError(t, err)
	require.Equal(t, -1, rem)
	rem, err = u.Remaining(ctx, g1)
	require.NoError(t, err)
	require.Equal(t, 0, rem)

	// Taipei midnight
	clk.Set(time.Date(2026, 12, 16, 16, 0, 0, 0, time.UTC))
	require.NoError(t, u.Consume(ctx, g1))
}

func TestGlobalLimitCapsRemaining(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC))
	u := New(store.OpenTest(t), clk, 20, 1)
	ctx := context.Background()
	require.NoError(t, u.Consume(ctx, auth.Session{ID: "a", Role: auth.Guest}))
	rem, err := u.Remaining(ctx, auth.Session{ID: "b", Role: auth.Guest})
	require.NoError(t, err)
	require.Equal(t, 0, rem)
}
