package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/store"
	"github.com/stretchr/testify/require"
)

var T0 = time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)

type fakeNotifier struct {
	mu    sync.Mutex
	errs  []error
	calls int
}

func (f *fakeNotifier) Notify(ctx context.Context, p post.Post) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if len(f.errs) == 0 {
		return nil
	}
	err := f.errs[0]
	f.errs = f.errs[1:]
	return err
}

type fixture struct {
	db   *sql.DB
	clk  *clock.Fake
	repo *post.Repo
	n    *fakeNotifier
	w    *Worker
	ctx  context.Context
}

func setup(t *testing.T, errs ...error) fixture {
	t.Helper()
	db := store.OpenTest(t)
	_, err := db.Exec(`INSERT INTO sessions(id, role, created_at, expires_at) VALUES ('s1','guest',now(),now() + interval '1 day')`)
	require.NoError(t, err)
	clk := clock.NewFake(T0)
	repo := post.NewRepo(db, clk)
	n := &fakeNotifier{errs: errs}
	pick := func(ctx context.Context, p post.Post) Notifier { return n }
	w := NewWorker(repo, pick, clk, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return fixture{db: db, clk: clk, repo: repo, n: n, w: w, ctx: context.Background()}
}

func (f fixture) schedule(t *testing.T, at time.Time) post.Post {
	t.Helper()
	p, err := f.repo.Create(f.ctx, "s1", "hello", "zh", nil)
	require.NoError(t, err)
	p, err = f.repo.Schedule(f.ctx, "s1", p.ID, at)
	require.NoError(t, err)
	return p
}

func (f fixture) get(t *testing.T, id string) post.Post {
	t.Helper()
	p, err := f.repo.Get(f.ctx, "s1", id)
	require.NoError(t, err)
	return p
}

func TestTickNotifies(t *testing.T) {
	f := setup(t)
	p := f.schedule(t, T0.Add(time.Minute))
	n, err := f.w.Tick(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 0, n)

	f.clk.Advance(time.Minute)
	n, err = f.w.Tick(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, post.Notified, f.get(t, p.ID).Status)
	require.Equal(t, 1, f.n.calls)
}

func TestRetryBackoffThenFail(t *testing.T) {
	e := errors.New("resend 503")
	f := setup(t, Retryable(e), Retryable(e), Retryable(e), Retryable(e))
	p := f.schedule(t, T0)

	_, err := f.w.Tick(f.ctx)
	require.NoError(t, err)
	got := f.get(t, p.ID)
	require.Equal(t, post.Scheduled, got.Status)
	require.Equal(t, 1, got.Attempts)
	require.Equal(t, T0.Add(30*time.Second), *got.NextAttemptAt)

	f.clk.Advance(30 * time.Second)
	_, err = f.w.Tick(f.ctx)
	require.NoError(t, err)
	got = f.get(t, p.ID)
	require.Equal(t, 2, got.Attempts)
	require.Equal(t, f.clk.Now().Add(2*time.Minute), *got.NextAttemptAt)

	f.clk.Advance(2 * time.Minute)
	_, err = f.w.Tick(f.ctx)
	require.NoError(t, err)
	got = f.get(t, p.ID)
	require.Equal(t, 3, got.Attempts)
	require.Equal(t, f.clk.Now().Add(8*time.Minute), *got.NextAttemptAt)

	f.clk.Advance(8 * time.Minute)
	_, err = f.w.Tick(f.ctx)
	require.NoError(t, err)
	got = f.get(t, p.ID)
	require.Equal(t, post.Failed, got.Status)
	require.Equal(t, 4, got.Attempts)
	require.Contains(t, got.LastError, "resend 503")
	require.Equal(t, 4, f.n.calls)
}

func TestRetryThenSucceed(t *testing.T) {
	f := setup(t, Retryable(errors.New("timeout")))
	p := f.schedule(t, T0)
	_, err := f.w.Tick(f.ctx)
	require.NoError(t, err)
	f.clk.Advance(30 * time.Second)
	_, err = f.w.Tick(f.ctx)
	require.NoError(t, err)
	got := f.get(t, p.ID)
	require.Equal(t, post.Notified, got.Status)
	require.Equal(t, "", got.LastError)
}

func TestNonRetryableFailsImmediately(t *testing.T) {
	f := setup(t, errors.New("bad request"))
	p := f.schedule(t, T0)
	_, err := f.w.Tick(f.ctx)
	require.NoError(t, err)
	got := f.get(t, p.ID)
	require.Equal(t, post.Failed, got.Status)
	require.Equal(t, 1, got.Attempts)
	require.Equal(t, "bad request", got.LastError)
}

func TestTickTwiceDoesNotDoubleNotify(t *testing.T) {
	f := setup(t)
	f.schedule(t, T0)
	_, err := f.w.Tick(f.ctx)
	require.NoError(t, err)
	_, err = f.w.Tick(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, f.n.calls)
}

func TestTickProcessesAllDue(t *testing.T) {
	f := setup(t)
	f.schedule(t, T0)
	f.schedule(t, T0)
	n, err := f.w.Tick(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 2, n)
}

func TestRunRecoversStaleOnStart(t *testing.T) {
	f := setup(t)
	p := f.schedule(t, T0)
	_, err := f.db.Exec(`UPDATE posts SET status = 'notifying', claimed_at = $1 WHERE id = $2`, T0.Add(-3*time.Minute), p.ID)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(f.ctx)
	cancel()
	f.w.Run(ctx, time.Hour)
	require.Equal(t, post.Failed, f.get(t, p.ID).Status)
	require.Equal(t, 0, f.n.calls)
}

func TestIsRetryable(t *testing.T) {
	require.True(t, IsRetryable(Retryable(errors.New("x"))))
	require.True(t, IsRetryable(errors.Join(errors.New("ctx"), Retryable(errors.New("x")))))
	require.False(t, IsRetryable(errors.New("x")))
	require.Equal(t, "x", Retryable(errors.New("x")).Error())
}

func TestBackoff(t *testing.T) {
	require.Equal(t, 30*time.Second, Backoff(1))
	require.Equal(t, 2*time.Minute, Backoff(2))
	require.Equal(t, 8*time.Minute, Backoff(3))
}

func TestStepRecoversStaleWhileRunning(t *testing.T) {
	f := setup(t)
	p := f.schedule(t, T0.Add(time.Hour))
	_, err := f.db.Exec(`UPDATE posts SET status = 'notifying', claimed_at = $1 WHERE id = $2`, T0.Add(-time.Minute), p.ID)
	require.NoError(t, err)
	require.NoError(t, f.w.Step(f.ctx))
	require.Equal(t, post.Notifying, f.get(t, p.ID).Status)
	f.clk.Advance(2 * time.Minute)
	require.NoError(t, f.w.Step(f.ctx))
	require.Equal(t, post.Failed, f.get(t, p.ID).Status)
	require.Equal(t, 0, f.n.calls)
}
