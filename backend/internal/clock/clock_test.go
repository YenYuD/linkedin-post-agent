package clock_test

import (
	"sync"
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/stretchr/testify/require"
)

func TestFakeAdvance(t *testing.T) {
	f := clock.NewFake(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
	f.Advance(90 * time.Second)
	require.Equal(t, time.Date(2026, 12, 16, 0, 1, 30, 0, time.UTC), f.Now())
}

func TestFakeSet(t *testing.T) {
	f := clock.NewFake(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
	target := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	f.Set(target)
	require.Equal(t, target, f.Now())
}

func TestFakeConcurrentSafe(t *testing.T) {
	f := clock.NewFake(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); f.Advance(time.Second) }()
		go func() { defer wg.Done(); _ = f.Now() }()
	}
	wg.Wait()
	require.Equal(t, time.Date(2026, 12, 16, 0, 0, 50, 0, time.UTC), f.Now())
}

func TestRealIsUTC(t *testing.T) {
	require.Equal(t, time.UTC, clock.Real{}.Now().Location())
}
