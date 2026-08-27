package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/idempotency"
	"github.com/VanceMichael/rescuebridge-core/testutil"
)

func seedCoordinator(t *testing.T, data *Store, email string, now time.Time) int64 {
	t.Helper()
	result, err := data.DB().ExecContext(context.Background(), `INSERT INTO users(email,display_name,role,password_hash,active,created_at,updated_at)
		VALUES(?, 'Coordinator', 'coordinator', 'hash', 1, ?, ?)`, email, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		t.Fatalf("seed coordinator: %v", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("coordinator id: %v", err)
	}
	return id
}

func TestIncidentPaginationUsesIdenticalFilterForTotalAndItems(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	actor := seedCoordinator(t, data, "page@test", now)
	regions := []string{"西藏", "广西", "西藏", "四川", "西藏"}
	statuses := []domain.IncidentStatus{domain.IncidentDeclared, domain.IncidentActive, domain.IncidentActive, domain.IncidentStabilizing, domain.IncidentActive}
	for index := range regions {
		_, err := data.CreateIncident(ctx, domain.Incident{
			Code:        fmt.Sprintf("INC-PAGE-%02d", index),
			Title:       fmt.Sprintf("通信保障事件 %02d", index),
			Region:      regions[index],
			Description: "验证组合查询过滤、总数与页面项目保持一致",
			Severity:    domain.SeverityMajor,
			Status:      statuses[index],
			Version:     1,
			DeclaredBy:  actor,
			DeclaredAt:  now.Add(time.Duration(index) * time.Minute),
			UpdatedAt:   now.Add(time.Duration(index) * time.Minute),
		})
		if err != nil {
			t.Fatalf("create incident %d: %v", index, err)
		}
	}
	filter := IncidentFilter{
		Region: "西藏",
		Status: domain.IncidentActive,
		Search: "通信保障",
		Page:   domain.Page{Limit: 1, Offset: 0, Sort: "updated_at", Desc: true},
	}
	first, err := data.ListIncidents(ctx, filter)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if first.Total != 2 || len(first.Items) != 1 || first.Items[0].Code != "INC-PAGE-04" {
		t.Fatalf("first page mismatch: %+v", first)
	}
	filter.Page.Offset = 1
	second, err := data.ListIncidents(ctx, filter)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if second.Total != first.Total || len(second.Items) != 1 || second.Items[0].Code != "INC-PAGE-02" {
		t.Fatalf("second page mismatch: %+v", second)
	}
}

func TestTransactionRollsBackIncidentWhenAuditFails(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	actor := seedCoordinator(t, data, "rollback@test", now)
	err := data.WithTx(ctx, func(tx *Tx) error {
		incident, err := tx.CreateIncident(ctx, domain.Incident{
			Code:        "INC-ROLLBACK",
			Title:       "事务回滚验证",
			Region:      "西藏",
			Description: "审计失败时事件写入必须一起回滚",
			Severity:    domain.SeverityCritical,
			Status:      domain.IncidentDeclared,
			Version:     1,
			DeclaredBy:  actor,
			DeclaredAt:  now,
			UpdatedAt:   now,
		})
		if err != nil {
			return err
		}
		bad := AuditEvent{
			ActorID:    &actor,
			ObjectType: "incident",
			ObjectID:   fmt.Sprint(incident.ID),
			Action:     "incident.declare",
			Result:     "success",
			RequestID:  "",
			Metadata:   json.RawMessage(`{"valid":true}`),
			CreatedAt:  now,
		}
		return tx.Audit(ctx, bad)
	})
	if err == nil {
		t.Fatal("invalid audit did not fail transaction")
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM incidents WHERE code='INC-ROLLBACK'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("incident leaked after rollback: %d", count)
	}
}

func TestIdempotencyScopeSeparatesActorMethodAndPath(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	actorOne := seedCoordinator(t, data, "idem-one@test", now)
	actorTwo := seedCoordinator(t, data, "idem-two@test", now)
	input := map[string]any{"incident": 44, "region": "西藏"}
	hash, err := idempotency.RequestHash(input)
	if err != nil {
		t.Fatal(err)
	}
	scopes := []idempotency.Scope{
		{ActorID: actorOne, Method: "POST", Path: "/v1/incidents", Key: "same-visible-key"},
		{ActorID: actorTwo, Method: "POST", Path: "/v1/incidents", Key: "same-visible-key"},
		{ActorID: actorOne, Method: "PUT", Path: "/v1/incidents", Key: "same-visible-key"},
		{ActorID: actorOne, Method: "POST", Path: "/v1/missions", Key: "same-visible-key"},
	}
	for index, scope := range scopes {
		err := data.WithTx(ctx, func(tx *Tx) error {
			return tx.SaveIdempotency(ctx, scope, hash, 201, map[string]any{"index": index}, now, now.Add(time.Hour))
		})
		if err != nil {
			t.Fatalf("scope %d collided: %v", index, err)
		}
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM idempotency_keys`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != len(scopes) {
		t.Fatalf("expected %d scopes, got %d", len(scopes), count)
	}
	changedHash, _ := idempotency.RequestHash(map[string]any{"incident": 45})
	if err := VerifyIdempotency(IdempotencyRecord{RequestHash: hash}, changedHash); !errors.Is(err, domain.ErrIdempotency) {
		t.Fatalf("different payload did not conflict: %v", err)
	}
}

func TestExpiredIdempotencyRecordsAreNotReplayed(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	actor := seedCoordinator(t, data, "idem-expire@test", now)
	scope := idempotency.Scope{ActorID: actor, Method: "POST", Path: "/v1/incidents", Key: "expire-visible-key"}
	err := data.WithTx(ctx, func(tx *Tx) error {
		return tx.SaveIdempotency(ctx, scope, "request-hash", 201, map[string]bool{"created": true}, now, now.Add(time.Minute))
	})
	if err != nil {
		t.Fatal(err)
	}
	err = data.WithTx(ctx, func(tx *Tx) error {
		_, found, err := tx.FindIdempotency(ctx, scope, now.Add(2*time.Minute))
		if err != nil {
			return err
		}
		if found {
			return fmt.Errorf("expired record was replayed")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := data.DeleteExpiredIdempotency(ctx, now.Add(2*time.Minute))
	if err != nil || deleted != 1 {
		t.Fatalf("delete expired record: %d %v", deleted, err)
	}
}

func TestJobLeasePreventsConcurrentOwnerCompletion(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	var jobID int64
	if err := data.WithTx(ctx, func(tx *Tx) error {
		var err error
		jobID, err = tx.EnqueueJob(ctx, "lease_test", "lease-test-key", map[string]any{"value": 1}, now, 3)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	first, err := data.ClaimJobs(ctx, "owner-one", now, time.Minute, 10)
	if err != nil || len(first) != 1 || first[0].ID != jobID {
		t.Fatalf("first claim: %+v %v", first, err)
	}
	second, err := data.ClaimJobs(ctx, "owner-two", now.Add(30*time.Second), time.Minute, 10)
	if err != nil || len(second) != 0 {
		t.Fatalf("active lease stolen: %+v %v", second, err)
	}
	if err := data.CompleteJob(ctx, jobID, "owner-two", now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("wrong owner completed job: %v", err)
	}
	if err := data.CompleteJob(ctx, jobID, "owner-one", now); err != nil {
		t.Fatalf("correct owner completion: %v", err)
	}
}

func TestExpiredJobLeaseCanBeRecoveredAfterRestart(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	if err := data.WithTx(ctx, func(tx *Tx) error {
		_, err := tx.EnqueueJob(ctx, "recovery_test", "recovery-test-key", map[string]any{"phase": "initial"}, now, 4)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	first, err := data.ClaimJobs(ctx, "crashed-worker", now, 10*time.Second, 1)
	if err != nil || len(first) != 1 || first[0].Attempts != 1 {
		t.Fatalf("initial claim: %+v %v", first, err)
	}
	recovered, err := data.ClaimJobs(ctx, "replacement-worker", now.Add(11*time.Second), 10*time.Second, 1)
	if err != nil || len(recovered) != 1 || recovered[0].ID != first[0].ID || recovered[0].Attempts != 2 {
		t.Fatalf("recovered claim: %+v %v", recovered, err)
	}
	if err := data.CompleteJob(ctx, recovered[0].ID, "replacement-worker", now.Add(12*time.Second)); err != nil {
		t.Fatalf("complete recovered job: %v", err)
	}
}

func TestFieldReportTriggerRejectsPlannedMission(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	actor := seedCoordinator(t, data, "report-trigger@test", now)
	incident, _ := data.CreateIncident(ctx, domain.Incident{Code: "INC-REPORT", Title: "现场报告测试", Region: "西藏", Description: "验证任务状态与报告约束", Severity: domain.SeverityMajor, Status: domain.IncidentActive, Version: 1, DeclaredBy: actor, DeclaredAt: now, UpdatedAt: now})
	team, _ := data.CreateTeam(ctx, domain.Team{Code: "TEAM-REPORT", Name: "报告队伍", Region: "西藏", Capabilities: []string{"microwave"}, Active: true, Version: 1, CreatedAt: now})
	site, _ := data.CreateSite(ctx, domain.Site{IncidentID: incident.ID, Code: "SITE-REPORT", Name: "报告站点", Address: "测试位置", Latitude: 28, Longitude: 85, Priority: 2, Status: domain.SiteOperational, CapacityKbps: 512, Version: 1, CreatedAt: now, UpdatedAt: now})
	mission, _ := domain.NewMission(incident.ID, team.ID, site.ID, actor, "planned mission cannot report yet", 2, now, now.Add(time.Hour), now)
	err := data.WithTx(ctx, func(tx *Tx) error {
		var err error
		mission, err = tx.CreateMission(ctx, mission)
		if err != nil {
			return err
		}
		report := domain.FieldReport{MissionID: mission.ID, AuthorID: actor, Kind: "progress", Summary: "任务尚未接受却尝试写报告", SignalKbps: 0, ObservedAt: now, CreatedAt: now}
		_, err = tx.CreateReport(ctx, report)
		return err
	})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("planned mission report accepted: %v", err)
	}
	var missionCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM missions WHERE incident_id=?`, incident.ID).Scan(&missionCount); err != nil {
		t.Fatal(err)
	}
	if missionCount != 0 {
		t.Fatalf("mission leaked after trigger rollback: %d", missionCount)
	}
}

func TestSiteAndTeamJSONRoundTripDoesNotShareMutableState(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	defer closeDB()
	data := New(db)
	ctx := context.Background()
	now := testutil.Time()
	team, err := data.CreateTeam(ctx, domain.Team{Code: "TEAM-CLONE", Name: "隔离测试队", Region: "西藏", Capabilities: []string{"satellite", "fiber"}, Active: true, Version: 1, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	first, err := data.Team(ctx, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	first.Capabilities[0] = "mutated"
	second, err := data.Team(ctx, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if second.Capabilities[0] != "satellite" {
		t.Fatalf("repository state polluted by caller mutation: %+v", second.Capabilities)
	}
}
