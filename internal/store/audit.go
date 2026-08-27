package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

type AuditEvent struct {
	ID         int64           `json:"id"`
	ActorID    *int64          `json:"actor_id,omitempty"`
	ObjectType string          `json:"object_type"`
	ObjectID   string          `json:"object_id"`
	Action     string          `json:"action"`
	Result     string          `json:"result"`
	RequestID  string          `json:"request_id"`
	Metadata   json.RawMessage `json:"metadata"`
	CreatedAt  time.Time       `json:"created_at"`
}

type MissionRestorationJob struct {
	DedupeKey   string
	Payload     map[string]any
	AvailableAt time.Time
	MaxAttempts int
}

func (tx *Tx) Audit(ctx context.Context, event AuditEvent) error {
	if event.ObjectType == "" || event.ObjectID == "" || event.Action == "" || event.RequestID == "" || !json.Valid(event.Metadata) {
		return fmt.Errorf("invalid audit event")
	}
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO audit_events(actor_id,object_type,object_id,action,result,request_id,metadata_json,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, event.ActorID, event.ObjectType, event.ObjectID, event.Action, event.Result, event.RequestID, event.Metadata,
		event.CreatedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("write audit event: %w", classify(err))
	}
	return nil
}

func (s *Store) PersistMissionAdvanceEffects(ctx context.Context, event AuditEvent, restoration *MissionRestorationJob) error {
	return s.WithTx(ctx, func(tx *Tx) error {
		if err := tx.Audit(ctx, event); err != nil {
			return err
		}
		if restoration == nil {
			return nil
		}
		_, err := tx.EnqueueJob(ctx, "site_restoration_review", restoration.DedupeKey, restoration.Payload, restoration.AvailableAt, restoration.MaxAttempts)
		return err
	})
}

func NewAudit(actorID int64, objectType string, objectID int64, action, result, requestID string, metadata any, now time.Time) (AuditEvent, error) {
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return AuditEvent{}, fmt.Errorf("marshal audit metadata: %w", err)
	}
	actor := actorID
	return AuditEvent{ActorID: &actor, ObjectType: objectType, ObjectID: strconv.FormatInt(objectID, 10), Action: action,
		Result: result, RequestID: requestID, Metadata: encoded, CreatedAt: now.UTC()}, nil
}

func (s *Store) ListAudit(ctx context.Context, objectType, objectID string, limit int) ([]AuditEvent, error) {
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("audit limit: %w", fmt.Errorf("must be 1-100"))
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,actor_id,object_type,object_id,action,result,request_id,metadata_json,created_at
		FROM audit_events WHERE object_type=? AND object_id=? ORDER BY created_at DESC,id DESC LIMIT ?`, objectType, objectID, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit: %w", classify(err))
	}
	defer rows.Close()
	events := make([]AuditEvent, 0, limit)
	for rows.Next() {
		var event AuditEvent
		var created string
		if err := rows.Scan(&event.ID, &event.ActorID, &event.ObjectType, &event.ObjectID, &event.Action, &event.Result,
			&event.RequestID, &event.Metadata, &created); err != nil {
			return nil, fmt.Errorf("scan audit event: %w", err)
		}
		event.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		events = append(events, event)
	}
	return events, rows.Err()
}
