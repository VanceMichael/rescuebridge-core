package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr           string
	DatabasePath   string
	SessionTTL     time.Duration
	WorkerInterval time.Duration
	WorkerLease    time.Duration
	ShutdownGrace  time.Duration
	LogLevel       string
	Bootstrap      bool
}

func Load() (Config, error) {
	cfg := Config{
		Addr:          env("RESCUEBRIDGE_ADDR", ":8080"),
		DatabasePath:  env("RESCUEBRIDGE_DB_PATH", "./rescuebridge.db"),
		LogLevel:      env("RESCUEBRIDGE_LOG_LEVEL", "info"),
		Bootstrap:     envBool("RESCUEBRIDGE_BOOTSTRAP", true),
		ShutdownGrace: 10 * time.Second,
	}
	var err error
	if cfg.SessionTTL, err = envDuration("RESCUEBRIDGE_SESSION_TTL", 8*time.Hour); err != nil {
		return Config{}, err
	}
	if cfg.WorkerInterval, err = envDuration("RESCUEBRIDGE_WORKER_INTERVAL", 2*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.WorkerLease, err = envDuration("RESCUEBRIDGE_WORKER_LEASE", 30*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.Addr == "" || cfg.DatabasePath == "" {
		return Config{}, errors.New("address and database path are required")
	}
	if cfg.SessionTTL <= 0 || cfg.WorkerInterval <= 0 || cfg.WorkerLease <= cfg.WorkerInterval {
		return Config{}, fmt.Errorf("invalid lifecycle durations: ttl=%s interval=%s lease=%s", cfg.SessionTTL, cfg.WorkerInterval, cfg.WorkerLease)
	}
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("unsupported log level %q", cfg.LogLevel)
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return d, nil
}

func envBool(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}
