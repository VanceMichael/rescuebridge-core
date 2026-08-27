package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/storage"
	"github.com/VanceMichael/rescuebridge-core/testutil"
)

func TestOptimisticIncidentUpdateAllowsOneWinner(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	if _, err := db.ExecContext(ctx, `INSERT INTO users(email,display_name,role,password_hash,active,created_at,updated_at) VALUES('concurrent@test','Coordinator','coordinator','hash',1,?,?)`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	incident, err := data.CreateIncident(ctx, domain.Incident{Code: "INC-CONCURRENT", Title: "并发状态测试", Region: "西藏", Description: "验证乐观锁只允许一个写者", Severity: domain.SeverityMajor, Status: domain.IncidentDeclared, Version: 1, DeclaredBy: 1, DeclaredAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for i := 0; i < 2; i++ {
		go func(worker int) {
			ready.Done()
			<-start
			err := data.WithTx(ctx, func(tx *Tx) error {
				current, err := tx.Incident(ctx, incident.ID)
				if err != nil {
					return err
				}
				expected := current.Version
				if err := current.Transition(domain.IncidentActive, now.Add(time.Duration(worker)*time.Second)); err != nil {
					return err
				}
				return tx.UpdateIncidentState(ctx, current, expected)
			})
			results <- err
		}(i)
	}
	ready.Wait()
	close(start)
	var success, conflict int
	for i := 0; i < 2; i++ {
		err := <-results
		if err == nil {
			success++
		} else if errors.Is(err, domain.ErrVersion) || errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrIllegalState) {
			conflict++
		} else {
			t.Errorf("unexpected concurrent error: %v", err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("winners=%d conflicts=%d", success, conflict)
	}
	stored, err := data.Incident(ctx, incident.ID)
	if err != nil || stored.Status != domain.IncidentActive || stored.Version != 2 {
		t.Fatalf("stored incident: %+v %v", stored, err)
	}
}

func TestConcurrentReservationOnlyOneTransactionWins(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	if _, err := db.ExecContext(ctx, `INSERT INTO users(email,display_name,role,password_hash,active,created_at,updated_at) VALUES('reserve@test','Coordinator','coordinator','hash',1,?,?)`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	incident, _ := data.CreateIncident(ctx, domain.Incident{Code: "INC-RESERVE", Title: "并发派遣测试", Region: "西藏", Description: "验证同一队伍不可重叠派遣", Severity: domain.SeverityCritical, Status: domain.IncidentActive, Version: 1, DeclaredBy: 1, DeclaredAt: now, UpdatedAt: now})
	team, _ := data.CreateTeam(ctx, domain.Team{Code: "TEAM-CONCURRENT", Name: "并发救援队", Region: "西藏", Capabilities: []string{"satellite"}, Active: true, Version: 1, CreatedAt: now})
	site, _ := data.CreateSite(ctx, domain.Site{IncidentID: incident.ID, Code: "SITE-CONCURRENT", Name: "并发站点", Address: "测试区", Latitude: 28, Longitude: 85, Priority: 1, Status: domain.SiteOperational, CapacityKbps: 512, Version: 1, CreatedAt: now, UpdatedAt: now})
	start := make(chan struct{})
	results := make(chan error, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for i := 0; i < 2; i++ {
		go func(index int) {
			ready.Done()
			<-start
			mission, _ := domain.NewMission(incident.ID, team.ID, site.ID, 1, fmt.Sprintf("concurrent mission objective number %d", index), 1, now, now.Add(time.Hour), now)
			results <- data.WithTx(ctx, func(tx *Tx) error {
				count, err := tx.OverlappingReservations(ctx, team.ID, mission.StartsAt, mission.EndsAt)
				if err != nil {
					return err
				}
				if count > 0 {
					return domain.ErrConflict
				}
				mission, err = tx.CreateMission(ctx, mission)
				if err != nil {
					return err
				}
				return tx.Reserve(ctx, mission, now)
			})
		}(i)
	}
	ready.Wait()
	close(start)
	var successful int
	for i := 0; i < 2; i++ {
		if err := <-results; err == nil {
			successful++
		} else if !errors.Is(err, domain.ErrConflict) && !errors.Is(err, domain.ErrUnavailable) {
			t.Errorf("unexpected reservation error: %v", err)
		}
	}
	if successful != 1 {
		t.Fatalf("expected one successful reservation, got %d", successful)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resource_reservations WHERE released_at IS NULL`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("active reservations=%d err=%v", count, err)
	}
}

func TestDatabaseRestartRestoresBusinessState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restart.db")
	ctx := context.Background()
	now := testutil.Time()
	db, err := storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	data := New(db)
	if _, err := db.ExecContext(ctx, `INSERT INTO users(email,display_name,role,password_hash,active,created_at,updated_at) VALUES('restart@test','Coordinator','coordinator','hash',1,?,?)`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	incident, err := data.CreateIncident(ctx, domain.Incident{Code: "INC-RESTART", Title: "重启恢复测试", Region: "西藏", Description: "确认持久化状态重启后存在", Severity: domain.SeverityMajor, Status: domain.IncidentActive, Version: 1, DeclaredBy: 1, DeclaredAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restored, err := New(db).Incident(ctx, incident.ID)
	if err != nil || restored.Code != incident.Code || restored.Status != domain.IncidentActive {
		t.Fatalf("restored: %+v %v", restored, err)
	}
	var versions int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&versions); err != nil || versions != 2 {
		t.Fatalf("migration ledger after restart: %d %v", versions, err)
	}
}

func TestCanceledContextStopsRepositoryOperation(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(db).ListIncidents(ctx, IncidentFilter{Page: domain.Page{Limit: 10}})
	if err == nil {
		t.Fatal("repository ignored cancellation")
	}
}

func TestAuditAndIdempotencyPersistenceAreIsolated(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	if _, err := db.ExecContext(ctx, `INSERT INTO users(email,display_name,role,password_hash,active,created_at,updated_at) VALUES('audit@test','Coordinator','coordinator','hash',1,?,?)`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	err := data.WithTx(ctx, func(tx *Tx) error {
		event, err := NewAudit(1, "incident", 42, "incident.declare", "success", "audit-request", map[string]any{"region": "西藏"}, now)
		if err != nil {
			return err
		}
		return tx.Audit(ctx, event)
	})
	if err != nil {
		t.Fatal(err)
	}
	events, err := data.ListAudit(ctx, "incident", "42", 10)
	if err != nil || len(events) != 1 || string(events[0].Metadata) != `{"region":"西藏"}` {
		t.Fatalf("events: %+v %v", events, err)
	}
	if _, err := data.ListAudit(ctx, "incident", "42", 0); err == nil {
		t.Fatal("accepted zero audit limit")
	}
}
