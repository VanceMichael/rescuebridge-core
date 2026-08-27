package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
)

type Store struct {
	db             *sql.DB
	sessionCacheMu sync.RWMutex
	sessionHits    map[string]int
	hotSessions    map[string]sessionCacheEntry
}

type sessionCacheEntry struct {
	session domain.Session
	user    domain.User
}

type Tx struct {
	tx *sql.Tx
}

type querier interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func New(db *sql.DB) *Store {
	return &Store{
		db:          db,
		sessionHits: make(map[string]int),
		hotSessions: make(map[string]sessionCacheEntry),
	}
}

func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) WithTx(ctx context.Context, fn func(*Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback()
	if err := fn(&Tx{tx: tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", classify(err))
	}
	return nil
}

func classify(err error) error {
	if err == nil {
		return nil
	}
	message := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("%w: %v", domain.ErrNotFound, err)
	case strings.Contains(message, "unique constraint"), strings.Contains(message, "constraint failed"):
		return fmt.Errorf("%w: %v", domain.ErrConflict, err)
	case strings.Contains(message, "database is locked"), strings.Contains(message, "database table is locked"), strings.Contains(message, "deadlocked"), strings.Contains(message, "busy"):
		return fmt.Errorf("%w: %v", domain.ErrUnavailable, err)
	default:
		return err
	}
}

func nullableTime(value sql.NullString) any {
	if value.Valid {
		return value.String
	}
	return nil
}
