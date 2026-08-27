package config

import (
	"os"
	"testing"
)

func TestLoadDefaultsAndEnvironment(t *testing.T) {
	for _, key := range []string{"RESCUEBRIDGE_ADDR", "RESCUEBRIDGE_DB_PATH", "RESCUEBRIDGE_SESSION_TTL", "RESCUEBRIDGE_WORKER_INTERVAL", "RESCUEBRIDGE_WORKER_LEASE", "RESCUEBRIDGE_LOG_LEVEL", "RESCUEBRIDGE_BOOTSTRAP"} {
		t.Setenv(key, "")
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if cfg.Addr != ":8080" || cfg.DatabasePath == "" || !cfg.Bootstrap {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	t.Setenv("RESCUEBRIDGE_ADDR", "127.0.0.1:9090")
	t.Setenv("RESCUEBRIDGE_BOOTSTRAP", "false")
	cfg, err = Load()
	if err != nil || cfg.Addr != "127.0.0.1:9090" || cfg.Bootstrap {
		t.Fatalf("environment: %+v %v", cfg, err)
	}
	_ = os.Getenv("RESCUEBRIDGE_ADDR")
}

func TestLoadRejectsInvalidDurationsAndLevel(t *testing.T) {
	t.Setenv("RESCUEBRIDGE_SESSION_TTL", "bad")
	if _, err := Load(); err == nil {
		t.Fatal("accepted invalid ttl")
	}
	t.Setenv("RESCUEBRIDGE_SESSION_TTL", "8h")
	t.Setenv("RESCUEBRIDGE_LOG_LEVEL", "trace")
	if _, err := Load(); err == nil {
		t.Fatal("accepted invalid level")
	}
}
