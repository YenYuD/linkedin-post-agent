package store

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"testing"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/id"
)

const defaultTestURL = "postgres://localhost:5432/linkedin_post_agent_test?sslmode=disable"

// OpenTest gives each test its own schema so packages can run in parallel.
func OpenTest(t testing.TB) *sql.DB {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		base = defaultTestURL
	}
	ctx := context.Background()

	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	schemaName := "t_" + id.New()
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		admin.Close()
		t.Fatalf("create schema: %v", err)
	}

	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse test db url: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()

	db, err := Open(ctx, u.String())
	if err != nil {
		t.Fatalf("open test schema: %v", err)
	}
	t.Cleanup(func() {
		db.Close()
		admin.ExecContext(ctx, "DROP SCHEMA "+schemaName+" CASCADE")
		admin.Close()
	})
	return db
}
