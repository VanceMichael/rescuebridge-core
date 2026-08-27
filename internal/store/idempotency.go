package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/idempotency"
)

type IdempotencyRecord struct {
	ScopeHash   string
	RequestHash string
	StatusCode  int
	Response    json.RawMessage
	ExpiresAt   time.Time
}

func (tx *Tx) FindIdempotency(ctx context.Context, scope idempotency.Scope, now time.Time) (IdempotencyRecord, bool, error) {
	var record IdempotencyRecord
	var response []byte
	var expires string
	err := tx.tx.QueryRowContext(ctx, `SELECT scope_hash,request_hash,status_code,response_json,expires_at
		FROM idempotency_keys WHERE scope_hash=? AND expires_at>?`, scope.Hash(), now.UTC().Format(time.RFC3339Nano)).
		Scan(&record.ScopeHash, &record.RequestHash, &record.StatusCode, &response, &expires)
	if err != nil {
		if err == sql.ErrNoRows {
			return IdempotencyRecord{}, false, nil
		}
		return IdempotencyRecord{}, false, fmt.Errorf("find idempotency record: %w", classify(err))
	}
	record.Response = append(json.RawMessage(nil), response...)
	record.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return IdempotencyRecord{}, false, fmt.Errorf("parse idempotency expiry: %w", err)
	}
	return record, true, nil
}

func (tx *Tx) SaveIdempotency(ctx context.Context, scope idempotency.Scope, requestHash string, statusCode int, response any, now, expiresAt time.Time) error {
	encoded, err := json.Marshal(response)
	if err != nil {
		return fmt.Errorf("marshal idempotent response: %w", err)
	}
	_, err = tx.tx.ExecContext(ctx, `INSERT INTO idempotency_keys
		(scope_hash,actor_id,method,path,key_value,request_hash,status_code,response_json,expires_at,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, scope.Hash(), scope.ActorID, scope.Method, scope.Path, scope.Key, requestHash, statusCode,
		encoded, expiresAt.UTC().Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("save idempotency record: %w", classify(err))
	}
	return nil
}

func VerifyIdempotency(record IdempotencyRecord, requestHash string) error {
	if record.RequestHash != requestHash {
		return fmt.Errorf("key reused with a different request: %w", domain.ErrIdempotency)
	}
	return nil
}

func (s *Store) DeleteExpiredIdempotency(ctx context.Context, now time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE expires_at<=?`, now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, fmt.Errorf("delete expired idempotency keys: %w", classify(err))
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count idempotency deletion: %w", err)
	}
	return count, nil
}
