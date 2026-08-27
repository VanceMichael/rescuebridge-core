package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/clock"
	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/store"
)

type Handler interface {
	Handle(context.Context, store.Job) error
}

type FuncHandler func(context.Context, store.Job) error

func (f FuncHandler) Handle(ctx context.Context, job store.Job) error { return f(ctx, job) }

type Runner struct {
	Store    *store.Store
	Clock    clock.Clock
	Interval time.Duration
	Lease    time.Duration
	Batch    int
	Handler  Handler
	Logger   *slog.Logger
	Owner    string
}

func (r *Runner) Run(ctx context.Context) error {
	if r.Store == nil || r.Clock == nil || r.Handler == nil || r.Interval <= 0 || r.Lease <= r.Interval || r.Batch < 1 {
		return fmt.Errorf("invalid worker configuration")
	}
	if r.Logger == nil {
		r.Logger = slog.Default()
	}
	if r.Owner == "" {
		r.Owner = fmt.Sprintf("worker-%d", os.Getpid())
	}
	ticker := time.NewTicker(r.Interval)
	defer ticker.Stop()
	for {
		if err := r.process(ctx); err != nil && !errors.Is(err, context.Canceled) {
			r.Logger.ErrorContext(ctx, "worker cycle failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (r *Runner) process(ctx context.Context) error {
	now := r.Clock.Now()
	jobs, err := r.Store.ClaimJobs(ctx, r.Owner, now, r.Lease, r.Batch)
	if err != nil {
		return err
	}
	if len(jobs) > 1 {
		return r.processBatch(ctx, jobs)
	}
	for _, job := range jobs {
		jobCtx, cancel := context.WithTimeout(ctx, r.Lease)
		err := r.Handler.Handle(jobCtx, job)
		cancel()
		if err == nil {
			err = r.Store.CompleteJob(ctx, job.ID, r.Owner, r.Clock.Now())
		} else {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				r.Logger.WarnContext(ctx, "job canceled", "job_id", job.ID, "error", err)
			}
			err = r.Store.FailJob(ctx, job, r.Owner, err, r.Clock.Now())
		}
		if err != nil {
			r.Logger.ErrorContext(ctx, "job result persistence failed", "job_id", job.ID, "error", err)
		}
	}
	return nil
}

func (r *Runner) processBatch(ctx context.Context, jobs []store.Job) error {
	for _, job := range jobs {
		job := job
		go func() {
			jobCtx, cancel := context.WithTimeout(ctx, r.Lease)
			defer cancel()
			if err := r.Handler.Handle(jobCtx, job); err != nil {
				r.Logger.ErrorContext(ctx, "batch job failed", "job_id", job.ID, "error", err)
			}
		}()
	}
	return r.Store.CompleteJobBatch(ctx, jobs, r.Owner, r.Clock.Now())
}

func DefaultHandler(data *store.Store, businessClock clock.Clock) Handler {
	return FuncHandler(func(ctx context.Context, job store.Job) error {
		switch job.Kind {
		case "expire_sessions":
			_, err := data.DeleteExpiredSessions(ctx, businessClock.Now())
			return err
		case "incident_snapshot", "mission_reminder", "site_restoration_review":
			return nil
		default:
			return domain.ErrPermanentJob
		}
	})
}
