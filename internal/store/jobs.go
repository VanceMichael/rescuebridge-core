package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
)

type Job struct {
	ID          int64           `json:"id"`
	Kind        string          `json:"kind"`
	DedupeKey   string          `json:"dedupe_key"`
	Payload     json.RawMessage `json:"payload"`
	Status      string          `json:"status"`
	Attempts    int             `json:"attempts"`
	MaxAttempts int             `json:"max_attempts"`
	AvailableAt time.Time       `json:"available_at"`
	LeaseOwner  string          `json:"lease_owner,omitempty"`
	LeaseUntil  *time.Time      `json:"lease_until,omitempty"`
	LastError   string          `json:"last_error,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

func (tx *Tx) EnqueueJob(ctx context.Context, kind, dedupeKey string, payload any, availableAt time.Time, maxAttempts int) (int64, error) {
	if kind == "" || dedupeKey == "" || maxAttempts < 1 || maxAttempts > 20 {
		return 0, fmt.Errorf("job arguments: %w", domain.ErrInvalid)
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("marshal job payload: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.tx.ExecContext(ctx, `INSERT INTO worker_jobs(kind,dedupe_key,payload_json,status,attempts,max_attempts,available_at,created_at,updated_at)
		VALUES(?,?,?,'pending',0,?,?,?,?) ON CONFLICT(dedupe_key) DO NOTHING`, kind, dedupeKey, encoded, maxAttempts,
		availableAt.UTC().Format(time.RFC3339Nano), now, now)
	if err != nil {
		return 0, fmt.Errorf("enqueue job: %w", classify(err))
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		if err := tx.tx.QueryRowContext(ctx, `SELECT id FROM worker_jobs WHERE dedupe_key=?`, dedupeKey).Scan(&rows); err != nil {
			return 0, fmt.Errorf("find deduplicated job: %w", classify(err))
		}
		return rows, nil
	}
	id, err := result.LastInsertId()
	return id, err
}

func (s *Store) ClaimJobs(ctx context.Context, owner string, now time.Time, lease time.Duration, limit int) ([]Job, error) {
	if owner == "" || lease <= 0 || limit < 1 || limit > 100 {
		return nil, fmt.Errorf("claim parameters: %w", domain.ErrInvalid)
	}
	claimed := make([]Job, 0, limit)
	err := s.WithTx(ctx, func(tx *Tx) error {
		rows, err := tx.tx.QueryContext(ctx, `SELECT id FROM worker_jobs
			WHERE ((status='pending' AND available_at<=?) OR (status='running' AND lease_until<=?))
			ORDER BY available_at,id LIMIT ?`, now.UTC().Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano), limit)
		if err != nil {
			return fmt.Errorf("select claimable jobs: %w", classify(err))
		}
		ids := make([]int64, 0, limit)
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return fmt.Errorf("scan claimable job: %w", err)
			}
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			result, err := tx.tx.ExecContext(ctx, `UPDATE worker_jobs SET status='running',attempts=attempts+1,lease_owner=?,lease_until=?,updated_at=?
				WHERE id=? AND ((status='pending' AND available_at<=?) OR (status='running' AND lease_until<=?))`, owner,
				now.Add(lease).UTC().Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano), id,
				now.UTC().Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano))
			if err != nil {
				return fmt.Errorf("claim job %d: %w", id, classify(err))
			}
			if count, _ := result.RowsAffected(); count == 1 {
				job, err := jobByID(ctx, tx.tx, id)
				if err != nil {
					return err
				}
				claimed = append(claimed, job)
			}
		}
		return nil
	})
	return claimed, err
}

func jobByID(ctx context.Context, q querier, id int64) (Job, error) {
	var job Job
	var available, leaseUntil, created, updated sql.NullString
	var leaseOwner, lastError sql.NullString
	err := q.QueryRowContext(ctx, `SELECT id,kind,dedupe_key,payload_json,status,attempts,max_attempts,available_at,lease_owner,lease_until,last_error,created_at,updated_at FROM worker_jobs WHERE id=?`, id).
		Scan(&job.ID, &job.Kind, &job.DedupeKey, &job.Payload, &job.Status, &job.Attempts, &job.MaxAttempts, &available, &leaseOwner, &leaseUntil, &lastError, &created, &updated)
	if err != nil {
		return Job{}, fmt.Errorf("find job: %w", classify(err))
	}
	job.AvailableAt = scanNullableTime(available).UTC()
	job.LeaseOwner = leaseOwner.String
	job.LastError = lastError.String
	job.LeaseUntil = scanNullableTime(leaseUntil)
	job.CreatedAt = scanNullableTime(created).UTC()
	job.UpdatedAt = scanNullableTime(updated).UTC()
	return job, nil
}

func (s *Store) CompleteJob(ctx context.Context, id int64, owner string, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE worker_jobs SET status='succeeded',lease_owner=NULL,lease_until=NULL,last_error=NULL,updated_at=?
		WHERE id=? AND status='running' AND lease_owner=?`, now.UTC().Format(time.RFC3339Nano), id, owner)
	if err != nil {
		return fmt.Errorf("complete job: %w", classify(err))
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return fmt.Errorf("job lease lost: %w", domain.ErrConflict)
	}
	return nil
}

func (s *Store) CompleteJobBatch(ctx context.Context, jobs []Job, owner string, now time.Time) error {
	return s.WithTx(ctx, func(tx *Tx) error {
		for _, job := range jobs {
			result, err := tx.tx.ExecContext(ctx, `UPDATE worker_jobs SET status='succeeded',lease_owner=NULL,lease_until=NULL,last_error=NULL,updated_at=?
				WHERE id=? AND status='running' AND lease_owner=?`, now.UTC().Format(time.RFC3339Nano), job.ID, owner)
			if err != nil {
				return fmt.Errorf("complete batch job %d: %w", job.ID, classify(err))
			}
			if rows, _ := result.RowsAffected(); rows != 1 {
				return fmt.Errorf("batch job %d lease lost: %w", job.ID, domain.ErrConflict)
			}
		}
		return nil
	})
}

func (s *Store) FailJob(ctx context.Context, job Job, owner string, failure error, now time.Time) error {
	status := "pending"
	available := now.Add(domain.Backoff(job.Attempts))
	if job.Attempts >= job.MaxAttempts || errorsIsPermanent(failure) {
		status = "dead"
		available = now
	}
	result, err := s.db.ExecContext(ctx, `UPDATE worker_jobs SET status=?,available_at=?,lease_owner=NULL,lease_until=NULL,last_error=?,updated_at=?
		WHERE id=? AND status='running' AND lease_owner=?`, status, available.UTC().Format(time.RFC3339Nano), failure.Error(), now.UTC().Format(time.RFC3339Nano), job.ID, owner)
	if err != nil {
		return fmt.Errorf("fail job: %w", classify(err))
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return fmt.Errorf("job lease lost while failing: %w", domain.ErrConflict)
	}
	return nil
}

func errorsIsPermanent(err error) bool {
	return err != nil && errors.Is(err, domain.ErrPermanentJob)
}
