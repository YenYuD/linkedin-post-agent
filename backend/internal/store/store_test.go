package store_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/store"
	"github.com/stretchr/testify/require"
)

func mustExec(t *testing.T, db *sql.DB, q string) {
	t.Helper()
	_, err := db.Exec(q)
	require.NoError(t, err)
}

func TestOpenAppliesSchemaIdempotently(t *testing.T) {
	db := store.OpenTest(t)
	require.NoError(t, store.ApplySchema(context.Background(), db))
	for _, tbl := range []string{"sessions", "posts", "conversations", "pending_actions", "usage_counters"} {
		var n int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = $1`, tbl).Scan(&n))
		require.Equal(t, 1, n, tbl)
	}
}

func TestForeignKeyCascade(t *testing.T) {
	db := store.OpenTest(t)
	mustExec(t, db, `INSERT INTO sessions(id, role, created_at, expires_at) VALUES ('s1','guest',now(),now())`)
	mustExec(t, db, `INSERT INTO posts(id, session_id, content, language, status, created_at, updated_at) VALUES ('p1','s1','x','zh','draft',now(),now())`)
	mustExec(t, db, `DELETE FROM sessions WHERE id='s1'`)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM posts`).Scan(&n))
	require.Equal(t, 0, n)
}

func TestOpenTestIsolated(t *testing.T) {
	a := store.OpenTest(t)
	b := store.OpenTest(t)
	mustExec(t, a, `INSERT INTO sessions(id, role, created_at, expires_at) VALUES ('s1','guest',now(),now())`)
	var n int
	require.NoError(t, b.QueryRow(`SELECT count(*) FROM sessions WHERE id <> 'owner'`).Scan(&n))
	require.Equal(t, 0, n)
}

func TestStatusCheckConstraint(t *testing.T) {
	db := store.OpenTest(t)
	mustExec(t, db, `INSERT INTO sessions(id, role, created_at, expires_at) VALUES ('s1','guest',now(),now())`)
	_, err := db.Exec(`INSERT INTO posts(id, session_id, content, language, status, created_at, updated_at) VALUES ('p1','s1','x','zh','bogus',now(),now())`)
	require.Error(t, err)
}
