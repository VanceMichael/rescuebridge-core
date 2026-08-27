package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/testutil"
)

func TestIncidentAndCatalogPersistence(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	data := New(db)
	defer closeDB()
	ctx := context.Background()
	now := testutil.Time()
	if _, err := data.DB().ExecContext(ctx, `INSERT INTO users(email,display_name,role,password_hash,active,created_at,updated_at) VALUES('seed@example.test','Seed','coordinator','hash',1,?,?)`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	incident, err := data.CreateIncident(ctx, domain.Incident{Code: "INC-1001", Title: "泥石流通信保障", Region: "西藏吉隆", Description: "恢复应急通信", Severity: domain.SeverityCritical, Status: domain.IncidentDeclared, Version: 1, DeclaredBy: 1, DeclaredAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if incident.ID == 0 {
		t.Fatal("incident id missing")
	}
	team, err := data.CreateTeam(ctx, domain.Team{Code: "TEAM-1", Name: "现场一队", Region: "西藏", Capabilities: []string{"satellite"}, Active: true, Version: 1, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	site, err := data.CreateSite(ctx, domain.Site{IncidentID: incident.ID, Code: "SITE-1", Name: "吉隆中继站", Address: "河谷北侧", Latitude: 28.85, Longitude: 85.30, Priority: 1, CapacityKbps: 1024, Status: domain.SiteOperational, Version: 1, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := data.Team(ctx, team.ID); err != nil || got.Code != team.Code {
		t.Fatalf("team: %+v %v", got, err)
	}
	if got, err := data.Site(ctx, site.ID); err != nil || got.IncidentID != incident.ID {
		t.Fatalf("site: %+v %v", got, err)
	}
	page, err := data.ListIncidents(ctx, IncidentFilter{Region: "西藏吉隆", Page: domain.Page{Limit: 10}})
	if err != nil || page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("incident page: %+v %v", page, err)
	}
}

func TestTransactionalMissionReservationAndRollback(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	data := New(db)
	defer closeDB()
	ctx := context.Background()
	now := testutil.Time()
	if _, err := data.DB().ExecContext(ctx, `INSERT INTO users(email,display_name,role,password_hash,active,created_at,updated_at) VALUES('seed3@example.test','Seed','coordinator','hash',1,?,?)`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	incident, _ := data.CreateIncident(ctx, domain.Incident{Code: "INC-2002", Title: "山洪现场", Region: "西藏", Description: "通信恢复", Severity: domain.SeverityMajor, Status: domain.IncidentActive, Version: 1, DeclaredBy: 1, DeclaredAt: now, UpdatedAt: now})
	team, _ := data.CreateTeam(ctx, domain.Team{Code: "TEAM-2", Name: "现场二队", Region: "西藏", Capabilities: []string{"fiber_repair"}, Active: true, Version: 1, CreatedAt: now})
	site, _ := data.CreateSite(ctx, domain.Site{IncidentID: incident.ID, Code: "SITE-2", Name: "临时站", Address: "道路旁", Latitude: 28, Longitude: 85, Priority: 2, CapacityKbps: 512, Status: domain.SiteOperational, Version: 1, CreatedAt: now, UpdatedAt: now})
	mission, err := domain.NewMission(incident.ID, team.ID, site.ID, 1, "搭建临时微波链路恢复", 2, now, now.Add(2*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if err := data.WithTx(ctx, func(tx *Tx) error {
		var err error
		mission, err = tx.CreateMission(ctx, mission)
		if err != nil {
			return err
		}
		return tx.Reserve(ctx, mission, now)
	}); err != nil {
		t.Fatalf("transaction: %v", err)
	}
	if _, err := data.Mission(ctx, mission.ID); err != nil {
		t.Fatalf("mission missing: %v", err)
	}
	if err := data.WithTx(ctx, func(tx *Tx) error { return errors.New("simulate failure") }); err == nil {
		t.Fatal("failure transaction returned nil")
	}
	if _, err := data.Mission(ctx, mission.ID); err != nil {
		t.Fatalf("rollback removed committed mission: %v", err)
	}
}
