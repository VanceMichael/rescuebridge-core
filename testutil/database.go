package testutil

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/storage"
)

func NewDB(t *testing.T) (*sql.DB, func()) {
	t.Helper()
	db, err := storage.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	return db, func() { _ = db.Close() }
}

func Time() time.Time { return time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC) }
