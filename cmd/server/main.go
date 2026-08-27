package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/clock"
	"github.com/VanceMichael/rescuebridge-core/internal/config"
	"github.com/VanceMichael/rescuebridge-core/internal/httpapi"
	"github.com/VanceMichael/rescuebridge-core/internal/service"
	"github.com/VanceMichael/rescuebridge-core/internal/storage"
	"github.com/VanceMichael/rescuebridge-core/internal/store"
	"github.com/VanceMichael/rescuebridge-core/internal/worker"
)

func main() {
	if err := run(); err != nil {
		slog.Error("rescuebridge stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: parseLevel(cfg.LogLevel)}))
	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := storage.Open(rootCtx, cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer db.Close()
	data := store.New(db)
	now := clock.Real{}.Now()
	if cfg.Bootstrap {
		if err := service.Bootstrap(rootCtx, data, now, service.BootstrapAccounts{
			CoordinatorEmail: "coordinator@rescuebridge.local", CoordinatorPass: "Coordinate!2026",
			FieldLeadEmail: "fieldlead@rescuebridge.local", FieldLeadPass: "FieldLead!2026",
			AuditorEmail: "auditor@rescuebridge.local", AuditorPass: "AuditorView!2026",
		}); err != nil {
			return err
		}
	}
	businessClock := clock.Real{}
	api := httpapi.NewServer(service.NewAuthService(data, businessClock, cfg.SessionTTL), service.NewIncidentService(data, businessClock), service.NewMissionService(data, businessClock), data, logger)
	server := &http.Server{Addr: cfg.Addr, Handler: api.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	workerCtx, cancelWorker := context.WithCancel(rootCtx)
	defer cancelWorker()
	runner := &worker.Runner{Store: data, Clock: businessClock, Interval: cfg.WorkerInterval, Lease: cfg.WorkerLease, Batch: 8, Handler: worker.DefaultHandler(data, businessClock), Logger: logger}
	workerDone := make(chan error, 1)
	go func() { workerDone <- runner.Run(workerCtx) }()
	serverErr := make(chan error, 1)
	go func() {
		logger.Info("rescuebridge listening", "addr", cfg.Addr)
		err := server.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()
	select {
	case err := <-serverErr:
		cancelWorker()
		<-workerDone
		return err
	case <-rootCtx.Done():
		cancelWorker()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownGrace)
		defer cancel()
		shutdownErr := server.Shutdown(shutdownCtx)
		workerErr := <-workerDone
		if shutdownErr != nil {
			return shutdownErr
		}
		if workerErr != nil && !errors.Is(workerErr, context.Canceled) {
			return workerErr
		}
		return nil
	}
}

func parseLevel(value string) slog.Level {
	switch value {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
