package testutil

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq" // PostgreSQL driver

	"github.com/smotra-monitoring/server/internal/database"
)

// TestDatabaseURLEnv names the env var holding the DSN of a PostgreSQL server with the
// TimescaleDB extension available, e.g. postgres://smotra:secret@localhost:5432/smotra_test?sslmode=disable
const TestDatabaseURLEnv = "TEST_DATABASE_URL"

// SetupTestPostgresDB returns a Database bound to a fresh, isolated schema on the server named by
// TestDatabaseURLEnv. The schema is dropped when the test ends. The test is skipped when the variable is unset.
func SetupTestPostgresDB(t testing.TB) database.Database {
	t.Helper()

	dsn := os.Getenv(TestDatabaseURLEnv)
	if dsn == "" {
		t.Skipf("%s is not set; skipping PostgreSQL integration test", TestDatabaseURLEnv)
	}
	ctx := context.Background()

	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}

	// Extension functions live in public, so public stays on the search_path below.
	if _, err := admin.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS timescaledb`); err != nil {
		admin.Close()
		t.Fatalf("enable timescaledb extension: %v", err)
	}

	schema := "t_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatalf("create test schema: %v", err)
	}

	u, err := url.Parse(dsn)
	if err != nil {
		admin.Close()
		t.Fatalf("parse %s: %v", TestDatabaseURLEnv, err)
	}
	q := u.Query()
	q.Set("search_path", schema+",public")
	u.RawQuery = q.Encode()

	db, err := sql.Open("postgres", u.String())
	if err != nil {
		admin.Close()
		t.Fatalf("open test connection: %v", err)
	}
	db.SetMaxOpenConns(10)

	t.Cleanup(func() {
		db.Close()
		dropCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := admin.ExecContext(dropCtx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Logf("drop test schema %s: %v", schema, err)
		}
		admin.Close()
	})

	mock := NewMockDatabase()
	mock.SetDB(db)
	return mock
}

// NewUnreachableDB returns a *sql.DB whose every operation fails, for exercising database error paths.
func NewUnreachableDB(t testing.TB) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", "host=127.0.0.1 port=1 user=x dbname=x sslmode=disable connect_timeout=1")
	if err != nil {
		t.Fatalf("open db handle: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// ApplyMigrations reads and applies all migration files from the migrations directory
// in order based on their numeric prefix (e.g., 0001_, 0002_, etc.)
func ApplyMigrations(t testing.TB, ctx context.Context, db *sql.DB, migrationsDir string) {
	t.Helper()

	entries, err := os.ReadDir(migrationsDir)
	if err != nil {
		t.Fatalf("Failed to read migrations directory: %v", err)
	}

	var migrationFiles []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".up.sql") {
			migrationFiles = append(migrationFiles, entry.Name())
		}
	}
	sort.Strings(migrationFiles)

	for _, filename := range migrationFiles {
		migrationSQL, err := os.ReadFile(filepath.Join(migrationsDir, filename))
		if err != nil {
			t.Fatalf("Failed to read migration file %s: %v", filename, err)
		}

		if _, err = db.ExecContext(ctx, string(migrationSQL)); err != nil {
			t.Fatalf("Failed to apply migration %s: %v", filename, err)
		}

		t.Logf("Applied migration: %s", filename)
	}
}
