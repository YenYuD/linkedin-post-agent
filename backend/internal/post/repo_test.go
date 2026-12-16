package post

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/card"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/store"
	"github.com/stretchr/testify/require"
)

var T0 = time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)

type fixture struct {
	db  *sql.DB
	clk *clock.Fake
	r   *Repo
	ctx context.Context
}

func setup(t *testing.T) fixture {
	t.Helper()
	db := store.OpenTest(t)
	seedSession(t, db, "s1", "guest")
	seedSession(t, db, "s2", "guest")
	clk := clock.NewFake(T0)
	return fixture{db: db, clk: clk, r: NewRepo(db, clk), ctx: context.Background()}
}

func seedSession(t *testing.T, db *sql.DB, id, role string) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO sessions(id, role, created_at, expires_at) VALUES ($1, $2, now(), now() + interval '1 day')`, id, role)
	require.NoError(t, err)
}

func (f fixture) create(t *testing.T, session string) Post {
	t.Helper()
	p, err := f.r.Create(f.ctx, session, "hello", "zh", nil)
	require.NoError(t, err)
	return p
}

func (f fixture) schedule(t *testing.T, session string, at time.Time) Post {
	t.Helper()
	p := f.create(t, session)
	p, err := f.r.Schedule(f.ctx, session, p.ID, at)
	require.NoError(t, err)
	return p
}

func (f fixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	_, err := f.db.Exec(q, args...)
	require.NoError(t, err)
}

func TestCreateValidates(t *testing.T) {
	f := setup(t)
	_, err := f.r.Create(f.ctx, "s1", strings.Repeat("字", 3001), "zh", nil)
	require.ErrorIs(t, err, ErrTooLong)
	_, err = f.r.Create(f.ctx, "s1", "x", "jp", nil)
	require.ErrorIs(t, err, ErrBadLanguage)
	_, err = f.r.Create(f.ctx, "s1", "   ", "zh", nil)
	require.ErrorIs(t, err, ErrEmpty)
	p, err := f.r.Create(f.ctx, "s1", strings.Repeat("字", 3000), "zh", nil)
	require.NoError(t, err)
	require.Equal(t, Draft, p.Status)
	require.Equal(t, T0, p.CreatedAt)

	got, err := f.r.Get(f.ctx, "s1", p.ID)
	require.NoError(t, err)
	require.Equal(t, p, got)
}

func TestScheduleRejectsPast(t *testing.T) {
	f := setup(t)
	p := f.create(t, "s1")
	_, err := f.r.Schedule(f.ctx, "s1", p.ID, T0.Add(-61*time.Second))
	require.ErrorIs(t, err, ErrPastTime)
	got, err := f.r.Schedule(f.ctx, "s1", p.ID, T0.Add(-59*time.Second))
	require.NoError(t, err)
	require.Equal(t, Scheduled, got.Status)
	require.Equal(t, T0.Add(-59*time.Second), *got.PublishAt)
}

func TestOtherSessionIsNotFound(t *testing.T) {
	f := setup(t)
	p := f.create(t, "s1")
	_, err := f.r.Get(f.ctx, "s2", p.ID)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = f.r.Schedule(f.ctx, "s2", p.ID, T0.Add(time.Hour))
	require.ErrorIs(t, err, ErrNotFound)
	_, err = f.r.UpdateContent(f.ctx, "s2", p.ID, "x", nil)
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorIs(t, f.r.Delete(f.ctx, "s2", p.ID), ErrNotFound)
	list, err := f.r.List(f.ctx, "s2", "")
	require.NoError(t, err)
	require.Empty(t, list)
}

func TestUpdateContent(t *testing.T) {
	f := setup(t)
	p := f.schedule(t, "s1", T0.Add(time.Hour))
	f.clk.Advance(time.Minute)
	got, err := f.r.UpdateContent(f.ctx, "s1", p.ID, "new", nil)
	require.NoError(t, err)
	require.Equal(t, "new", got.Content)
	require.Equal(t, Scheduled, got.Status)
	require.Equal(t, T0.Add(time.Minute), got.UpdatedAt)
	_, err = f.r.UpdateContent(f.ctx, "s1", p.ID, strings.Repeat("a", 3001), nil)
	require.ErrorIs(t, err, ErrTooLong)
}

func TestRescheduleResetsRetryState(t *testing.T) {
	f := setup(t)
	p := f.schedule(t, "s1", T0.Add(time.Hour))
	f.exec(t, `UPDATE posts SET attempts = 2, last_error = 'x', next_attempt_at = $1 WHERE id = $2`, T0.Add(2*time.Hour), p.ID)
	got, err := f.r.Schedule(f.ctx, "s1", p.ID, T0.Add(3*time.Hour))
	require.NoError(t, err)
	require.Equal(t, 0, got.Attempts)
	require.Equal(t, "", got.LastError)
	require.Nil(t, got.NextAttemptAt)
	require.Equal(t, T0.Add(3*time.Hour), *got.PublishAt)
}

func TestListFilterAndOrder(t *testing.T) {
	f := setup(t)
	a := f.create(t, "s1")
	f.clk.Advance(time.Second)
	b := f.schedule(t, "s1", T0.Add(time.Hour))
	all, err := f.r.List(f.ctx, "s1", "")
	require.NoError(t, err)
	require.Len(t, all, 2)
	require.Equal(t, b.ID, all[0].ID)
	require.Equal(t, a.ID, all[1].ID)
	drafts, err := f.r.List(f.ctx, "s1", Draft)
	require.NoError(t, err)
	require.Len(t, drafts, 1)
	require.Equal(t, a.ID, drafts[0].ID)
}

func TestClaimDueOnlyOnceAndRespectsNextAttempt(t *testing.T) {
	f := setup(t)
	p := f.schedule(t, "s1", T0.Add(time.Minute))
	got, err := f.r.ClaimDue(f.ctx)
	require.NoError(t, err)
	require.Nil(t, got)

	f.clk.Advance(time.Minute)
	got, err = f.r.ClaimDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, p.ID, got.ID)
	require.Equal(t, Notifying, got.Status)
	require.Equal(t, T0.Add(time.Minute), *got.ClaimedAt)

	again, err := f.r.ClaimDue(f.ctx)
	require.NoError(t, err)
	require.Nil(t, again)

	require.NoError(t, f.r.MarkRetry(f.ctx, p.ID, 1, T0.Add(5*time.Minute), "boom"))
	got, err = f.r.ClaimDue(f.ctx)
	require.NoError(t, err)
	require.Nil(t, got)

	f.clk.Set(T0.Add(5 * time.Minute))
	got, err = f.r.ClaimDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, got.Attempts)
	require.Equal(t, "boom", got.LastError)
}

func TestClaimDueConcurrent(t *testing.T) {
	f := setup(t)
	f.schedule(t, "s1", T0)
	var wg sync.WaitGroup
	var mu sync.Mutex
	claimed, errs := 0, 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := f.r.ClaimDue(f.ctx)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs++
			}
			if p != nil {
				claimed++
			}
		}()
	}
	wg.Wait()
	require.Equal(t, 0, errs)
	require.Equal(t, 1, claimed)
}

func TestWorkerMarks(t *testing.T) {
	f := setup(t)
	p := f.schedule(t, "s1", T0)
	_, err := f.r.ClaimDue(f.ctx)
	require.NoError(t, err)
	require.NoError(t, f.r.MarkNotified(f.ctx, p.ID))
	got, _ := f.r.Get(f.ctx, "s1", p.ID)
	require.Equal(t, Notified, got.Status)
	require.Equal(t, T0, *got.NotifiedAt)
	require.ErrorIs(t, f.r.MarkNotified(f.ctx, p.ID), ErrConflict)

	q := f.schedule(t, "s1", T0)
	_, err = f.r.ClaimDue(f.ctx)
	require.NoError(t, err)
	require.NoError(t, f.r.MarkFailed(f.ctx, q.ID, 4, "dead"))
	got, _ = f.r.Get(f.ctx, "s1", q.ID)
	require.Equal(t, Failed, got.Status)
	require.Equal(t, 4, got.Attempts)
	require.Equal(t, "dead", got.LastError)
}

func TestRecoverStale(t *testing.T) {
	f := setup(t)
	old := f.schedule(t, "s1", T0)
	fresh := f.schedule(t, "s1", T0)
	f.exec(t, `UPDATE posts SET status = 'notifying', claimed_at = $1 WHERE id = $2`, T0.Add(-3*time.Minute), old.ID)
	f.exec(t, `UPDATE posts SET status = 'notifying', claimed_at = $1 WHERE id = $2`, T0.Add(-1*time.Minute), fresh.ID)
	n, err := f.r.RecoverStale(f.ctx, 2*time.Minute)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	got, _ := f.r.Get(f.ctx, "s1", old.ID)
	require.Equal(t, Failed, got.Status)
	require.Equal(t, "提醒過程中斷，請確認信箱後再手動重試", got.LastError)
	got, _ = f.r.Get(f.ctx, "s1", fresh.ID)
	require.Equal(t, Notifying, got.Status)
}

func TestUnscheduleRetryMarkPostedDelete(t *testing.T) {
	f := setup(t)
	p := f.schedule(t, "s1", T0.Add(time.Hour))
	got, err := f.r.Unschedule(f.ctx, "s1", p.ID)
	require.NoError(t, err)
	require.Equal(t, Draft, got.Status)
	require.Nil(t, got.PublishAt)

	q := f.schedule(t, "s1", T0.Add(time.Hour))
	f.exec(t, `UPDATE posts SET status = 'failed', attempts = 4, last_error = 'x' WHERE id = $1`, q.ID)
	f.clk.Advance(10 * time.Minute)
	got, err = f.r.Retry(f.ctx, "s1", q.ID)
	require.NoError(t, err)
	require.Equal(t, Scheduled, got.Status)
	require.Equal(t, f.clk.Now(), *got.PublishAt)
	require.Equal(t, 0, got.Attempts)
	require.Equal(t, "", got.LastError)

	n := f.schedule(t, "s1", T0.Add(time.Hour))
	f.exec(t, `UPDATE posts SET status = 'notified' WHERE id = $1`, n.ID)
	got, err = f.r.MarkPosted(f.ctx, "s1", n.ID)
	require.NoError(t, err)
	require.Equal(t, Posted, got.Status)
	require.NotNil(t, got.PostedAt)

	s := f.schedule(t, "s1", T0.Add(time.Hour))
	require.ErrorIs(t, f.r.Delete(f.ctx, "s1", s.ID), ErrInvalidTransition)

	d := f.create(t, "s1")
	require.NoError(t, f.r.Delete(f.ctx, "s1", d.ID))
	_, err = f.r.Get(f.ctx, "s1", d.ID)
	require.ErrorIs(t, err, ErrNotFound)
}

func testCard() *card.Card {
	return &card.Card{Title: "標題", Points: []string{"一", "二"}, Code: "x := 1", Tag: "Backend · Go"}
}

func TestCreateStoresCard(t *testing.T) {
	f := setup(t)
	p, err := f.r.Create(f.ctx, "s1", "hello", "zh", testCard())
	require.NoError(t, err)
	require.Equal(t, testCard(), p.Card)
	got, err := f.r.Get(f.ctx, "s1", p.ID)
	require.NoError(t, err)
	require.Equal(t, testCard(), got.Card)
}

func TestCreateRejectsInvalidCard(t *testing.T) {
	f := setup(t)
	c := testCard()
	c.Points = []string{"只有一條"}
	_, err := f.r.Create(f.ctx, "s1", "hello", "zh", c)
	require.ErrorIs(t, err, ErrBadCard)
	require.ErrorIs(t, err, card.ErrInvalid)
}

func TestUpdateContentNilKeepsCard(t *testing.T) {
	f := setup(t)
	p, err := f.r.Create(f.ctx, "s1", "hello", "zh", testCard())
	require.NoError(t, err)
	p, err = f.r.UpdateContent(f.ctx, "s1", p.ID, "v2", nil)
	require.NoError(t, err)
	require.Equal(t, "v2", p.Content)
	require.Equal(t, testCard(), p.Card)
}

func TestUpdateContentReplacesCard(t *testing.T) {
	f := setup(t)
	p, err := f.r.Create(f.ctx, "s1", "hello", "zh", testCard())
	require.NoError(t, err)
	c := testCard()
	c.Title = "新標題"
	p, err = f.r.UpdateContent(f.ctx, "s1", p.ID, "v2", c)
	require.NoError(t, err)
	require.Equal(t, "新標題", p.Card.Title)
	c.Tag = ""
	_, err = f.r.UpdateContent(f.ctx, "s1", p.ID, "v3", c)
	require.ErrorIs(t, err, ErrBadCard)
}

func TestPostWithoutCard(t *testing.T) {
	f := setup(t)
	p := f.create(t, "s1")
	require.Nil(t, p.Card)
	b, err := json.Marshal(p)
	require.NoError(t, err)
	require.Contains(t, string(b), `"card":null`)
}

func TestGetByID(t *testing.T) {
	f := setup(t)
	p := f.create(t, "s2")
	got, err := f.r.GetByID(f.ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, p.ID, got.ID)
	_, err = f.r.GetByID(f.ctx, "nope")
	require.ErrorIs(t, err, ErrNotFound)
}
