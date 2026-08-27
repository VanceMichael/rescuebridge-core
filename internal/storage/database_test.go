package storage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenCreatesSchemaAndIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recovery.db")
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	var count int
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('users','sessions','incidents','sites','teams','missions','resource_reservations','field_reports','idempotency_keys','audit_events','worker_jobs')`).Scan(&count); err != nil {
		t.Fatalf("tables: %v", err)
	}
	if count != 11 {
		t.Fatalf("expected 11 business tables, got %d", count)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}
	db, err = Open(context.Background(), path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer db.Close()
	var versions int
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM schema_migrations`).Scan(&versions); err != nil {
		t.Fatalf("ledger: %v", err)
	}
	if versions != 2 {
		t.Fatalf("expected two migrations, got %d", versions)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := Ready(ctx, db); err != nil {
		t.Fatalf("ready: %v", err)
	}
}

func TestMigrationRejectsNewerSchema(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, name TEXT, applied_at TEXT); INSERT INTO schema_migrations VALUES(99,'future','now')`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(context.Background(), db); err == nil {
		t.Fatal("accepted future schema")
	}
}

func TestOpenHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(ctx, filepath.Join(t.TempDir(), "cancel.db")); err == nil {
		t.Fatal("open ignored canceled context")
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("context not canceled")
	}
}
