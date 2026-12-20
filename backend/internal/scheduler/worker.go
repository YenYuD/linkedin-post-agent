package scheduler

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
)

const (
	MaxAttempts   = 4
	staleAfter    = 2 * time.Minute
	notifyTimeout = 30 * time.Second
)

type Notifier interface {
	Notify(ctx context.Context, p post.Post) error
}

type NotifierFor func(ctx context.Context, p post.Post) Notifier

// InAppNotifier does nothing: the status change to notified is what the frontend shows.
type InAppNotifier struct{}

func (InAppNotifier) Notify(context.Context, post.Post) error { return nil }

type retryableError struct{ err error }

func (e retryableError) Error() string { return e.err.Error() }
func (e retryableError) Unwrap() error { return e.err }

func Retryable(err error) error { return retryableError{err: err} }

func IsRetryable(err error) bool {
	var r retryableError
	return errors.As(err, &r)
}

// Backoff is the wait after the given number of failed attempts: 30s, 2m, 8m.
func Backoff(failures int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < failures; i++ {
		d *= 4
	}
	return d
}

type Worker struct {
	repo *post.Repo
	pick NotifierFor
	clk  clock.Clock
	log  *slog.Logger
}

func NewWorker(repo *post.Repo, pick NotifierFor, clk clock.Clock, log *slog.Logger) *Worker {
	return &Worker{repo: repo, pick: pick, clk: clk, log: log}
}

func (w *Worker) Tick(ctx context.Context) (int, error) {
	n := 0
	for {
		p, err := w.repo.ClaimDue(ctx)
		if err != nil {
			return n, err
		}
		if p == nil {
			return n, nil
		}
		if err := w.process(ctx, *p); err != nil {
			return n, err
		}
		n++
	}
}

func (w *Worker) process(ctx context.Context, p post.Post) error {
	nctx, cancel := context.WithTimeout(ctx, notifyTimeout)
	err := w.pick(ctx, p).Notify(nctx, p)
	cancel()
	// Record the outcome even if shutdown started meanwhile, so the post isn't left notifying.
	ctx = context.WithoutCancel(ctx)
	if err == nil {
		w.log.Info("reminder sent", "post_id", p.ID)
		return w.repo.MarkNotified(ctx, p.ID)
	}
	failures := p.Attempts + 1
	if IsRetryable(err) && failures < MaxAttempts {
		next := w.clk.Now().Add(Backoff(failures))
		w.log.Warn("reminder failed, will retry", "post_id", p.ID, "attempt", failures, "err", err)
		return w.repo.MarkRetry(ctx, p.ID, failures, next, err.Error())
	}
	w.log.Error("reminder failed", "post_id", p.ID, "attempt", failures, "err", err)
	return w.repo.MarkFailed(ctx, p.ID, failures, err.Error())
}

// Step recovers interrupted reminders and sends everything due. Recovery runs on every
// step, not only at startup, so a claim orphaned by a quick restart is still caught.
func (w *Worker) Step(ctx context.Context) error {
	n, err := w.repo.RecoverStale(ctx, staleAfter)
	if err != nil {
		return err
	}
	if n > 0 {
		w.log.Warn("marked interrupted reminders as failed", "count", n)
	}
	_, err = w.Tick(ctx)
	return err
}

func (w *Worker) Run(ctx context.Context, interval time.Duration) {
	// Recover once even if shutdown already began, so nothing is left notifying.
	if _, err := w.repo.RecoverStale(context.WithoutCancel(ctx), staleAfter); err != nil {
		w.log.Error("recover stale posts", "err", err)
	}
	if ctx.Err() != nil {
		return
	}
	if err := w.Step(ctx); err != nil && ctx.Err() == nil {
		w.log.Error("scheduler step", "err", err)
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := w.Step(ctx); err != nil && ctx.Err() == nil {
				w.log.Error("scheduler step", "err", err)
			}
		}
	}
}
