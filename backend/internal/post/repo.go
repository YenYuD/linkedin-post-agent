package post

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/card"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/id"
)

const MaxContentRunes = 3000

// PastTolerance is how far in the past a publish time may be and still be accepted.
const PastTolerance = time.Minute

const staleMessage = "提醒過程中斷，請確認信箱後再手動重試"

var (
	ErrNotFound    = errors.New("post not found")
	ErrPastTime    = errors.New("publish time is in the past")
	ErrTooLong     = errors.New("content too long")
	ErrEmpty       = errors.New("content is empty")
	ErrBadLanguage = errors.New("language must be zh or en")
	ErrConflict    = errors.New("post was changed concurrently")
	ErrBadCard     = errors.New("bad card")
)

type Post struct {
	ID            string     `json:"id"`
	SessionID     string     `json:"-"`
	Content       string     `json:"content"`
	Language      string     `json:"language"`
	Status        Status     `json:"status"`
	PublishAt     *time.Time `json:"publish_at"`
	Attempts      int        `json:"attempts"`
	NextAttemptAt *time.Time `json:"-"`
	ClaimedAt     *time.Time `json:"-"`
	LastError     string     `json:"last_error"`
	NotifiedAt    *time.Time `json:"notified_at"`
	PostedAt      *time.Time `json:"posted_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	Card          *card.Card `json:"card"`
}

const columns = `id, session_id, content, language, status, publish_at, attempts, next_attempt_at,
	claimed_at, last_error, notified_at, posted_at, created_at, updated_at, card`

type Repo struct {
	db  *sql.DB
	clk clock.Clock
}

func NewRepo(db *sql.DB, clk clock.Clock) *Repo {
	return &Repo{db: db, clk: clk}
}

func (r *Repo) now() time.Time {
	return r.clk.Now().UTC().Truncate(time.Microsecond)
}

type scanner interface{ Scan(dest ...any) error }

func scanPost(s scanner) (Post, error) {
	var p Post
	var status string
	var cardJSON []byte
	err := s.Scan(&p.ID, &p.SessionID, &p.Content, &p.Language, &status, &p.PublishAt, &p.Attempts,
		&p.NextAttemptAt, &p.ClaimedAt, &p.LastError, &p.NotifiedAt, &p.PostedAt, &p.CreatedAt, &p.UpdatedAt, &cardJSON)
	if err != nil {
		return Post{}, err
	}
	if cardJSON != nil {
		p.Card = &card.Card{}
		if err := json.Unmarshal(cardJSON, p.Card); err != nil {
			return Post{}, err
		}
	}
	p.Status = Status(status)
	for _, t := range []*time.Time{p.PublishAt, p.NextAttemptAt, p.ClaimedAt, p.NotifiedAt, p.PostedAt, &p.CreatedAt, &p.UpdatedAt} {
		if t != nil {
			*t = t.UTC()
		}
	}
	return p, nil
}

func validateContent(content string) error {
	if strings.TrimSpace(content) == "" {
		return ErrEmpty
	}
	if utf8.RuneCountInString(content) > MaxContentRunes {
		return ErrTooLong
	}
	return nil
}

// cardValue validates c and encodes it for the card column; nil stays NULL.
func cardValue(c *card.Card) (any, error) {
	if c == nil {
		return nil, nil
	}
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadCard, err)
	}
	b, err := json.Marshal(c)
	return string(b), err
}

func (r *Repo) Create(ctx context.Context, sessionID, content, language string, c *card.Card) (Post, error) {
	if err := validateContent(content); err != nil {
		return Post{}, err
	}
	cv, err := cardValue(c)
	if err != nil {
		return Post{}, err
	}
	if language != "zh" && language != "en" {
		return Post{}, ErrBadLanguage
	}
	now := r.now()
	row := r.db.QueryRowContext(ctx, `INSERT INTO posts (id, session_id, content, language, status, created_at, updated_at, card)
		VALUES ($1, $2, $3, $4, $5, $6, $6, $7::jsonb) RETURNING `+columns,
		id.New(), sessionID, content, language, string(Draft), now, cv)
	return scanPost(row)
}

func (r *Repo) Get(ctx context.Context, sessionID, id string) (Post, error) {
	p, err := scanPost(r.db.QueryRowContext(ctx, `SELECT `+columns+` FROM posts WHERE id = $1 AND session_id = $2`, id, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	return p, err
}

// GetByID ignores the session; only for links that carry their own signature.
func (r *Repo) GetByID(ctx context.Context, id string) (Post, error) {
	p, err := scanPost(r.db.QueryRowContext(ctx, `SELECT `+columns+` FROM posts WHERE id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	return p, err
}

func (r *Repo) List(ctx context.Context, sessionID string, status Status) ([]Post, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+columns+` FROM posts
		WHERE session_id = $1 AND ($2 = '' OR status = $2)
		ORDER BY updated_at DESC, id`, sessionID, string(status))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	posts := []Post{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		posts = append(posts, p)
	}
	return posts, rows.Err()
}

// transition loads the post, checks the state machine, and runs an UPDATE guarded by
// the status it saw. set is the SET clause; its args start at $4.
func (r *Repo) transition(ctx context.Context, sessionID, id string, ev Event, set string, args ...any) (Post, error) {
	cur, err := r.Get(ctx, sessionID, id)
	if err != nil {
		return Post{}, err
	}
	to, err := Next(cur.Status, ev)
	if err != nil {
		return Post{}, err
	}
	all := append([]any{id, sessionID, string(cur.Status), string(to)}, args...)
	row := r.db.QueryRowContext(ctx, `UPDATE posts SET status = $4, `+set+`
		WHERE id = $1 AND session_id = $2 AND status = $3 RETURNING `+columns, all...)
	p, err := scanPost(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Post{}, ErrConflict
	}
	return p, err
}

// UpdateContent replaces the content, and the card when c is not nil.
func (r *Repo) UpdateContent(ctx context.Context, sessionID, id, content string, c *card.Card) (Post, error) {
	if err := validateContent(content); err != nil {
		return Post{}, err
	}
	cv, err := cardValue(c)
	if err != nil {
		return Post{}, err
	}
	return r.transition(ctx, sessionID, id, EvEdit,
		`content = $5, updated_at = $6, card = COALESCE($7::jsonb, card)`, content, r.now(), cv)
}

func (r *Repo) Schedule(ctx context.Context, sessionID, id string, at time.Time) (Post, error) {
	now := r.now()
	at = at.UTC().Truncate(time.Microsecond)
	if at.Before(now.Add(-PastTolerance)) {
		return Post{}, ErrPastTime
	}
	return r.transition(ctx, sessionID, id, EvSchedule,
		`publish_at = $5, attempts = 0, next_attempt_at = NULL, claimed_at = NULL, last_error = '', updated_at = $6`, at, now)
}

func (r *Repo) Unschedule(ctx context.Context, sessionID, id string) (Post, error) {
	return r.transition(ctx, sessionID, id, EvUnschedule, `publish_at = NULL, next_attempt_at = NULL, updated_at = $5`, r.now())
}

func (r *Repo) Retry(ctx context.Context, sessionID, id string) (Post, error) {
	now := r.now()
	return r.transition(ctx, sessionID, id, EvManualRetry,
		`publish_at = $5, attempts = 0, next_attempt_at = NULL, claimed_at = NULL, last_error = '', updated_at = $5`, now)
}

func (r *Repo) MarkPosted(ctx context.Context, sessionID, id string) (Post, error) {
	now := r.now()
	return r.transition(ctx, sessionID, id, EvMarkPosted, `posted_at = $5, updated_at = $5`, now)
}

func (r *Repo) Delete(ctx context.Context, sessionID, id string) error {
	cur, err := r.Get(ctx, sessionID, id)
	if err != nil {
		return err
	}
	if _, err := Next(cur.Status, EvDelete); err != nil {
		return err
	}
	res, err := r.db.ExecContext(ctx, `DELETE FROM posts WHERE id = $1 AND session_id = $2 AND status = $3`, id, sessionID, string(cur.Status))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	return nil
}

// ClaimDue atomically moves one due post to notifying. SKIP LOCKED keeps concurrent
// workers from ever claiming the same row.
func (r *Repo) ClaimDue(ctx context.Context) (*Post, error) {
	now := r.now()
	row := r.db.QueryRowContext(ctx, `UPDATE posts SET status = 'notifying', claimed_at = $1, updated_at = $1
		WHERE id = (SELECT id FROM posts
		            WHERE status = 'scheduled' AND publish_at <= $1
		              AND (next_attempt_at IS NULL OR next_attempt_at <= $1)
		            ORDER BY publish_at
		            LIMIT 1
		            FOR UPDATE SKIP LOCKED)
		RETURNING `+columns, now)
	p, err := scanPost(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *Repo) workerUpdate(ctx context.Context, id, set string, args ...any) error {
	all := append([]any{id}, args...)
	res, err := r.db.ExecContext(ctx, `UPDATE posts SET `+set+` WHERE id = $1 AND status = 'notifying'`, all...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s is not notifying", ErrConflict, id)
	}
	return nil
}

func (r *Repo) MarkNotified(ctx context.Context, id string) error {
	now := r.now()
	return r.workerUpdate(ctx, id, `status = 'notified', notified_at = $2, claimed_at = NULL, last_error = '', updated_at = $2`, now)
}

func (r *Repo) MarkRetry(ctx context.Context, id string, attempts int, nextAt time.Time, errMsg string) error {
	return r.workerUpdate(ctx, id, `status = 'scheduled', attempts = $2, next_attempt_at = $3, last_error = $4, claimed_at = NULL, updated_at = $5`,
		attempts, nextAt.UTC().Truncate(time.Microsecond), errMsg, r.now())
}

func (r *Repo) MarkFailed(ctx context.Context, id string, attempts int, errMsg string) error {
	return r.workerUpdate(ctx, id, `status = 'failed', attempts = $2, last_error = $3, claimed_at = NULL, updated_at = $4`,
		attempts, errMsg, r.now())
}

func (r *Repo) RecoverStale(ctx context.Context, olderThan time.Duration) (int, error) {
	now := r.now()
	res, err := r.db.ExecContext(ctx, `UPDATE posts SET status = 'failed', last_error = $1, claimed_at = NULL, updated_at = $2
		WHERE status = 'notifying' AND claimed_at < $3`, staleMessage, now, now.Add(-olderThan))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
