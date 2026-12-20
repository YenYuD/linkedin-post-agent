package usage

import (
	"context"
	"database/sql"
	"errors"
	"time"
	_ "time/tzdata"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/auth"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
)

var (
	ErrSessionLimit = errors.New("session daily limit reached")
	ErrGlobalLimit  = errors.New("global daily limit reached")
)

var taipei = mustLoad("Asia/Taipei")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

type Usage struct {
	db                      *sql.DB
	clk                     clock.Clock
	guestLimit, globalLimit int
}

func New(db *sql.DB, clk clock.Clock, guestLimit, globalLimit int) *Usage {
	return &Usage{db: db, clk: clk, guestLimit: guestLimit, globalLimit: globalLimit}
}

func (u *Usage) day() string { return u.clk.Now().In(taipei).Format("2006-01-02") }

func sessionScope(id string) string { return "session:" + id }

// Consume counts one agent turn. Owners are never limited or counted.
func (u *Usage) Consume(ctx context.Context, s auth.Session) error {
	if s.Role == auth.Owner {
		return nil
	}
	day := u.day()
	tx, err := u.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	scopes := []string{"global", sessionScope(s.ID)}
	for _, scope := range scopes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_counters (scope, day, count) VALUES ($1, $2, 0) ON CONFLICT DO NOTHING`, scope, day); err != nil {
			return err
		}
	}
	var global, session int
	if err := tx.QueryRowContext(ctx, `SELECT count FROM usage_counters WHERE scope = $1 AND day = $2 FOR UPDATE`, "global", day).Scan(&global); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, `SELECT count FROM usage_counters WHERE scope = $1 AND day = $2 FOR UPDATE`, sessionScope(s.ID), day).Scan(&session); err != nil {
		return err
	}
	if global >= u.globalLimit {
		return ErrGlobalLimit
	}
	if session >= u.guestLimit {
		return ErrSessionLimit
	}
	if _, err := tx.ExecContext(ctx, `UPDATE usage_counters SET count = count + 1 WHERE day = $1 AND scope = ANY($2)`, day, scopes); err != nil {
		return err
	}
	return tx.Commit()
}

// Remaining is how many turns the session has left today; -1 means unlimited.
func (u *Usage) Remaining(ctx context.Context, s auth.Session) (int, error) {
	if s.Role == auth.Owner {
		return -1, nil
	}
	day := u.day()
	var global, session int
	err := u.db.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT count FROM usage_counters WHERE scope = 'global' AND day = $1), 0),
		COALESCE((SELECT count FROM usage_counters WHERE scope = $2 AND day = $1), 0)`, day, sessionScope(s.ID)).Scan(&global, &session)
	if err != nil {
		return 0, err
	}
	return max(0, min(u.guestLimit-session, u.globalLimit-global)), nil
}
