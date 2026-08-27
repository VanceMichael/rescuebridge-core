package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/clock"
	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/store"
	"github.com/VanceMichael/rescuebridge-core/testutil"
)

func enqueue(t *testing.T, data *store.Store, now time.Time, key string, attempts int) int64 {
	t.Helper()
	var id int64
	if err := data.WithTx(context.Background(), func(tx *store.Tx) error {
		var err error
		id, err = tx.EnqueueJob(context.Background(), "test_job", key, map[string]any{"value": 1}, now, attempts)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestWorkerCompletesJob(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := store.New(db)
	manual := clock.NewManual(testutil.Time())
	id := enqueue(t, data, manual.Now(), "worker-success", 3)
	var calls atomic.Int32
	runner := Runner{Store: data, Clock: manual, Interval: time.Millisecond, Lease: time.Second, Batch: 4, Owner: "test-owner", Handler: FuncHandler(func(context.Context, store.Job) error { calls.Add(1); return nil })}
	if err := runner.process(context.Background()); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM worker_jobs WHERE id=?`, id).Scan(&status); err != nil || status != "succeeded" || calls.Load() != 1 {
		t.Fatalf("job result: %s calls=%d err=%v", status, calls.Load(), err)
	}
}

func TestWorkerRetriesThenMarksDead(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := store.New(db)
	manual := clock.NewManual(testutil.Time())
	id := enqueue(t, data, manual.Now(), "worker-retry", 2)
	runner := Runner{Store: data, Clock: manual, Interval: time.Millisecond, Lease: time.Second, Batch: 1, Owner: "retry-owner", Handler: FuncHandler(func(context.Context, store.Job) error { return errors.New("temporary") })}
	if err := runner.process(context.Background()); err != nil {
		t.Fatal(err)
	}
	manual.Advance(2 * time.Second)
	if err := runner.process(context.Background()); err != nil {
		t.Fatal(err)
	}
	var status string
	var attempts int
	if err := db.QueryRow(`SELECT status,attempts FROM worker_jobs WHERE id=?`, id).Scan(&status, &attempts); err != nil || status != "dead" || attempts != 2 {
		t.Fatalf("retry result: %s/%d %v", status, attempts, err)
	}
}

func TestWorkerPermanentFailureDoesNotRetry(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := store.New(db)
	manual := clock.NewManual(testutil.Time())
	id := enqueue(t, data, manual.Now(), "worker-permanent", 8)
	runner := Runner{Store: data, Clock: manual, Interval: time.Millisecond, Lease: time.Second, Batch: 1, Owner: "permanent-owner", Handler: FuncHandler(func(context.Context, store.Job) error { return domain.ErrPermanentJob })}
	if err := runner.process(context.Background()); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM worker_jobs WHERE id=?`, id).Scan(&status); err != nil || status != "dead" {
		t.Fatalf("permanent result: %s %v", status, err)
	}
}

func TestWorkerBatchWaitsForEachHandlerResult(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := store.New(db)
	manual := clock.NewManual(testutil.Time())
	successID := enqueue(t, data, manual.Now(), "worker-batch-success", 3)
	retryID := enqueue(t, data, manual.Now(), "worker-batch-retry", 3)

	release := make(chan struct{})
	started := make(chan int64, 2)
	handled := make(chan int64, 2)
	runner := Runner{
		Store: data, Clock: manual, Interval: time.Millisecond, Lease: time.Second,
		Batch: 2, Owner: "batch-owner", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Handler: FuncHandler(func(_ context.Context, job store.Job) error {
			started <- job.ID
			<-release
			handled <- job.ID
			if job.ID == retryID {
				return errors.New("temporary restoration outage")
			}
			return nil
		}),
	}

	done := make(chan error, 1)
	go func() { done <- runner.process(context.Background()) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("worker did not start a claimed batch job")
	}

	returnedEarly := false
	select {
	case err := <-done:
		returnedEarly = true
		if err != nil {
			t.Errorf("batch returned an unexpected persistence error: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
	}

	for _, id := range []int64{successID, retryID} {
		var status string
		if err := db.QueryRow(`SELECT status FROM worker_jobs WHERE id=?`, id).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status != "running" {
			t.Errorf("job %d acknowledged before its handler finished: %s", id, status)
		}
	}

	close(release)
	for range 2 {
		select {
		case <-handled:
		case <-time.After(time.Second):
			t.Fatal("handler did not finish after release")
		}
	}
	if !returnedEarly {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("process batch: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("worker did not persist handler results")
		}
	}

	var successStatus string
	if err := db.QueryRow(`SELECT status FROM worker_jobs WHERE id=?`, successID).Scan(&successStatus); err != nil {
		t.Fatal(err)
	}
	if successStatus != "succeeded" {
		t.Errorf("successful job status = %s", successStatus)
	}
	var retryStatus, lastError, availableAt string
	if err := db.QueryRow(`SELECT status,COALESCE(last_error,''),available_at FROM worker_jobs WHERE id=?`, retryID).Scan(&retryStatus, &lastError, &availableAt); err != nil {
		t.Fatal(err)
	}
	if retryStatus != "pending" || lastError != "temporary restoration outage" {
		t.Errorf("failed job result = status %s error %q", retryStatus, lastError)
	}
	retryAt, err := time.Parse(time.RFC3339Nano, availableAt)
	if err != nil || !retryAt.After(manual.Now()) {
		t.Errorf("failed job retry time = %q, parse error = %v", availableAt, err)
	}
	if returnedEarly {
		t.Error("worker returned before the batch handlers were released")
	}
}

func TestRunnerStopsOnContext(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := store.New(db)
	manual := clock.NewManual(testutil.Time())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runner := Runner{Store: data, Clock: manual, Interval: time.Millisecond, Lease: time.Second, Batch: 1, Handler: FuncHandler(func(context.Context, store.Job) error { return nil })}
	if err := runner.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("runner cancellation: %v", err)
	}
}
