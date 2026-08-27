package service

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
)

func TestMissionCompletionCanRetryAfterPersistenceFailure(t *testing.T) {
	f := newFixture(t)
	defer f.close()

	svc := NewMissionService(f.data, f.now)
	mission, _, err := svc.Create(WithRequestID(context.Background(), "private-completion-create"), f.coord, CreateMissionInput{
		IncidentID: f.incident.ID,
		TeamID:     f.team.ID,
		SiteID:     f.site.ID,
		Objective:  "恢复吉隆受损中继站并提交现场吞吐报告",
		Priority:   1,
		StartsAt:   f.now.Now(),
		EndsAt:     f.now.Now().Add(3 * time.Hour),
	}, "private-completion-key")
	if err != nil {
		t.Fatalf("create mission: %v", err)
	}
	mission, err = svc.Advance(WithRequestID(context.Background(), "private-completion-accept"), f.lead, mission.ID, AdvanceMissionInput{Status: domain.MissionAccepted, Version: mission.Version})
	if err != nil {
		t.Fatalf("accept mission: %v", err)
	}
	mission, err = svc.Advance(WithRequestID(context.Background(), "private-completion-onsite"), f.lead, mission.ID, AdvanceMissionInput{
		Status:  domain.MissionOnsite,
		Version: mission.Version,
		Report:  &ReportInput{Kind: "arrival", Summary: "抢险队抵达并开始恢复链路", ObservedAt: f.now.Now()},
	})
	if err != nil {
		t.Fatalf("move mission onsite: %v", err)
	}
	onsiteVersion := mission.Version

	if _, err := f.data.DB().Exec(`CREATE TRIGGER reject_completion_audit BEFORE INSERT ON audit_events
		WHEN NEW.action='mission.advance' BEGIN SELECT RAISE(ABORT, 'mission audit unavailable'); END`); err != nil {
		t.Fatalf("install audit failure: %v", err)
	}
	completion := AdvanceMissionInput{
		Status:  domain.MissionCompleted,
		Version: onsiteVersion,
		Report:  &ReportInput{Kind: "restoration", Summary: "中继链路恢复且吞吐达到保障要求", SignalKbps: 1700, ObservedAt: f.now.Now()},
	}
	if _, err := svc.Advance(WithRequestID(context.Background(), "private-completion-failed"), f.lead, mission.ID, completion); err == nil {
		t.Fatal("completion unexpectedly succeeded while audit persistence was unavailable")
	}

	stored, err := f.data.Mission(context.Background(), mission.ID)
	if err != nil {
		t.Fatalf("reload mission: %v", err)
	}
	if stored.Status != domain.MissionOnsite || stored.Version != onsiteVersion {
		t.Errorf("failed completion changed mission: status=%s version=%d, want onsite/%d", stored.Status, stored.Version, onsiteVersion)
	}
	reports, err := svc.Reports(context.Background(), f.auditor, mission.ID)
	if err != nil {
		t.Fatalf("list reports: %v", err)
	}
	if len(reports) != 1 || reports[0].Kind != "arrival" {
		t.Errorf("failed completion retained reports: %+v", reports)
	}
	var released sql.NullString
	if err := f.data.DB().QueryRow(`SELECT released_at FROM resource_reservations WHERE mission_id=?`, mission.ID).Scan(&released); err != nil {
		t.Fatalf("read reservation: %v", err)
	}
	if released.Valid {
		t.Errorf("failed completion released reservation at %s", released.String)
	}
	var restorationJobs int
	if err := f.data.DB().QueryRow(`SELECT COUNT(*) FROM worker_jobs WHERE dedupe_key=?`, "site-review:"+formatID(f.site.ID)+":v"+formatID(onsiteVersion+1)).Scan(&restorationJobs); err != nil {
		t.Fatalf("count restoration jobs: %v", err)
	}
	if restorationJobs != 0 {
		t.Errorf("failed completion queued %d restoration jobs", restorationJobs)
	}

	if _, err := f.data.DB().Exec(`DROP TRIGGER reject_completion_audit`); err != nil {
		t.Fatalf("restore audit persistence: %v", err)
	}
	completed, err := svc.Advance(WithRequestID(context.Background(), "private-completion-retry"), f.lead, mission.ID, completion)
	if err != nil {
		t.Fatalf("retry completion: %v", err)
	}
	if completed.Status != domain.MissionCompleted || completed.Version != onsiteVersion+1 {
		t.Fatalf("retry result: status=%s version=%d", completed.Status, completed.Version)
	}
	if err := f.data.DB().QueryRow(`SELECT released_at FROM resource_reservations WHERE mission_id=?`, mission.ID).Scan(&released); err != nil || !released.Valid {
		t.Fatalf("successful retry did not release reservation: %q %v", released.String, err)
	}
	if err := f.data.DB().QueryRow(`SELECT COUNT(*) FROM worker_jobs WHERE dedupe_key=?`, "site-review:"+formatID(f.site.ID)+":v"+formatID(onsiteVersion+1)).Scan(&restorationJobs); err != nil || restorationJobs != 1 {
		t.Fatalf("successful retry restoration jobs=%d err=%v", restorationJobs, err)
	}
}

func formatID(value int64) string {
	return fmt.Sprintf("%d", value)
}
