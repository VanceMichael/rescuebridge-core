package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/clock"
	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/store"
	"github.com/VanceMichael/rescuebridge-core/testutil"
)

type fixture struct {
	data     *store.Store
	now      *clock.Manual
	coord    domain.Principal
	lead     domain.Principal
	auditor  domain.Principal
	team     domain.Team
	incident domain.Incident
	site     domain.Site
	close    func()
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	db, closeDB := testutil.NewDB(t)
	data := store.New(db)
	now := clock.NewManual(testutil.Time())
	accounts := BootstrapAccounts{CoordinatorEmail: "coord@test.local", CoordinatorPass: "Coordinate!2026", FieldLeadEmail: "lead@test.local", FieldLeadPass: "FieldLeader!2026", AuditorEmail: "audit@test.local", AuditorPass: "AuditViewer!2026"}
	if err := Bootstrap(context.Background(), data, now.Now(), accounts); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	coordUser, _ := data.FindUserByEmail(context.Background(), accounts.CoordinatorEmail)
	leadUser, _ := data.FindUserByEmail(context.Background(), accounts.FieldLeadEmail)
	auditUser, _ := data.FindUserByEmail(context.Background(), accounts.AuditorEmail)
	team, err := data.Team(context.Background(), *leadUser.TeamID)
	if err != nil {
		t.Fatal(err)
	}
	coord := domain.Principal{UserID: coordUser.ID, Role: coordUser.Role}
	incident, _, err := NewIncidentService(data, now).Create(WithRequestID(context.Background(), "fixture-incident"), coord, CreateIncidentInput{Code: fmt.Sprintf("INC-%d", now.Now().UnixNano()), Title: "吉隆灾害通信恢复", Region: "西藏吉隆", Description: "协调卫星、微波和光纤恢复", Severity: domain.SeverityCritical}, "fixture-incident-key")
	if err != nil {
		t.Fatalf("incident: %v", err)
	}
	incident, err = NewIncidentService(data, now).Transition(WithRequestID(context.Background(), "fixture-active"), coord, incident.ID, TransitionIncidentInput{Status: domain.IncidentActive, Version: incident.Version})
	if err != nil {
		t.Fatalf("activate: %v", err)
	}
	site, err := data.CreateSite(context.Background(), domain.Site{IncidentID: incident.ID, Code: fmt.Sprintf("SITE-%d", now.Now().UnixNano()), Name: "吉隆临时中继站", Address: "河谷北侧", Latitude: 28.85, Longitude: 85.3, Priority: 1, Status: domain.SiteOperational, CapacityKbps: 2048, Version: 1, CreatedAt: now.Now(), UpdatedAt: now.Now()})
	if err != nil {
		t.Fatalf("site: %v", err)
	}
	return fixture{data: data, now: now, coord: coord, lead: domain.Principal{UserID: leadUser.ID, Role: leadUser.Role, TeamID: leadUser.TeamID}, auditor: domain.Principal{UserID: auditUser.ID, Role: auditUser.Role}, team: team, incident: incident, site: site, close: closeDB}
}

func TestAuthenticationLoginLogoutAndExpiry(t *testing.T) {
	f := newFixture(t)
	defer f.close()
	svc := NewAuthService(f.data, f.now, time.Hour)
	result, err := svc.Login(context.Background(), "coord@test.local", "Coordinate!2026")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	principal, err := svc.Authenticate(context.Background(), result.Token)
	if err != nil || principal.Role != domain.RoleCoordinator {
		t.Fatalf("authenticate: %+v %v", principal, err)
	}
	if err := svc.Logout(context.Background(), principal); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if _, err := svc.Authenticate(context.Background(), result.Token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("revoked token accepted: %v", err)
	}
	result, err = svc.Login(context.Background(), "coord@test.local", "Coordinate!2026")
	if err != nil {
		t.Fatal(err)
	}
	f.now.Advance(time.Hour)
	if _, err := svc.Authenticate(context.Background(), result.Token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expired token accepted: %v", err)
	}
}

func TestIncidentIdempotencyAndRoleBoundary(t *testing.T) {
	f := newFixture(t)
	defer f.close()
	svc := NewIncidentService(f.data, f.now)
	input := CreateIncidentInput{Code: "INC-IDEM", Title: "暴雨通信保障", Region: "广西", Description: "保障跨河链路", Severity: domain.SeverityMajor}
	first, replay, err := svc.Create(WithRequestID(context.Background(), "idem-one"), f.coord, input, "incident-idempotency-001")
	if err != nil || replay {
		t.Fatalf("first create: %+v %v %v", first, replay, err)
	}
	second, replay, err := svc.Create(WithRequestID(context.Background(), "idem-two"), f.coord, input, "incident-idempotency-001")
	if err != nil || !replay || second.ID != first.ID {
		t.Fatalf("replay: %+v %v %v", second, replay, err)
	}
	input.Title = "changed title"
	if _, _, err := svc.Create(context.Background(), f.coord, input, "incident-idempotency-001"); !errors.Is(err, domain.ErrIdempotency) {
		t.Fatalf("changed payload accepted: %v", err)
	}
	if _, _, err := svc.Create(context.Background(), f.lead, input, "incident-idempotency-002"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("field lead created incident: %v", err)
	}
}

func TestMissionTransactionIdempotencyAndOverlap(t *testing.T) {
	f := newFixture(t)
	defer f.close()
	svc := NewMissionService(f.data, f.now)
	input := CreateMissionInput{IncidentID: f.incident.ID, TeamID: f.team.ID, SiteID: f.site.ID, Objective: "搭建卫星回传链路保障救援", Priority: 1, StartsAt: f.now.Now().Add(time.Hour), EndsAt: f.now.Now().Add(4 * time.Hour)}
	mission, replay, err := svc.Create(WithRequestID(context.Background(), "mission-create"), f.coord, input, "mission-idempotency-001")
	if err != nil || replay {
		t.Fatalf("create mission: %+v %v %v", mission, replay, err)
	}
	again, replay, err := svc.Create(WithRequestID(context.Background(), "mission-replay"), f.coord, input, "mission-idempotency-001")
	if err != nil || !replay || again.ID != mission.ID {
		t.Fatalf("replay mission: %+v %v %v", again, replay, err)
	}
	input.SiteID = f.site.ID
	if _, _, err := svc.Create(context.Background(), f.coord, input, "mission-idempotency-002"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("overlap accepted: %v", err)
	}
	var reservations int
	if err := f.data.DB().QueryRow(`SELECT COUNT(*) FROM resource_reservations WHERE mission_id=?`, mission.ID).Scan(&reservations); err != nil || reservations != 1 {
		t.Fatalf("reservation invariant: %d %v", reservations, err)
	}
}

func TestMissionAdvanceRequiresOwnershipReportAndReleases(t *testing.T) {
	f := newFixture(t)
	defer f.close()
	svc := NewMissionService(f.data, f.now)
	input := CreateMissionInput{IncidentID: f.incident.ID, TeamID: f.team.ID, SiteID: f.site.ID, Objective: "现场恢复微波中继链路通信", Priority: 1, StartsAt: f.now.Now(), EndsAt: f.now.Now().Add(4 * time.Hour)}
	mission, _, err := svc.Create(WithRequestID(context.Background(), "advance-create"), f.coord, input, "mission-advance-key")
	if err != nil {
		t.Fatal(err)
	}
	mission, err = svc.Advance(WithRequestID(context.Background(), "accept"), f.lead, mission.ID, AdvanceMissionInput{Status: domain.MissionAccepted, Version: mission.Version})
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if _, err := svc.Advance(context.Background(), f.lead, mission.ID, AdvanceMissionInput{Status: domain.MissionOnsite, Version: mission.Version}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("onsite without report accepted: %v", err)
	}
	report := &ReportInput{Kind: "arrival", Summary: "现场安全并开始搭建链路", SignalKbps: 0, ObservedAt: f.now.Now()}
	mission, err = svc.Advance(WithRequestID(context.Background(), "onsite"), f.lead, mission.ID, AdvanceMissionInput{Status: domain.MissionOnsite, Version: mission.Version, Report: report})
	if err != nil {
		t.Fatalf("onsite: %v", err)
	}
	report = &ReportInput{Kind: "restoration", Summary: "链路恢复且吞吐达到要求", SignalKbps: 1600, ObservedAt: f.now.Now()}
	mission, err = svc.Advance(WithRequestID(context.Background(), "complete"), f.lead, mission.ID, AdvanceMissionInput{Status: domain.MissionCompleted, Version: mission.Version, Report: report})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	var released string
	if err := f.data.DB().QueryRow(`SELECT released_at FROM resource_reservations WHERE mission_id=?`, mission.ID).Scan(&released); err != nil || released == "" {
		t.Fatalf("reservation not released: %q %v", released, err)
	}
	reports, err := svc.Reports(context.Background(), f.auditor, mission.ID)
	if err != nil || len(reports) != 2 {
		t.Fatalf("reports: %+v %v", reports, err)
	}
}

func TestIncidentCannotResolveWithOpenMission(t *testing.T) {
	f := newFixture(t)
	defer f.close()
	missionSvc := NewMissionService(f.data, f.now)
	_, _, err := missionSvc.Create(WithRequestID(context.Background(), "open-mission"), f.coord, CreateMissionInput{IncidentID: f.incident.ID, TeamID: f.team.ID, SiteID: f.site.ID, Objective: "恢复受损光纤并验证现场吞吐", Priority: 2, StartsAt: f.now.Now(), EndsAt: f.now.Now().Add(2 * time.Hour)}, "open-mission-key")
	if err != nil {
		t.Fatal(err)
	}
	incidentSvc := NewIncidentService(f.data, f.now)
	stabilizing, err := incidentSvc.Transition(context.Background(), f.coord, f.incident.ID, TransitionIncidentInput{Status: domain.IncidentStabilizing, Version: f.incident.Version})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := incidentSvc.Transition(context.Background(), f.coord, stabilizing.ID, TransitionIncidentInput{Status: domain.IncidentResolved, Version: stabilizing.Version}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("resolved with open mission: %v", err)
	}
}

func TestReportCacheNeverBypassesMissionOwnership(t *testing.T) {
	f := newFixture(t)
	defer f.close()
	svc := NewMissionService(f.data, f.now)
	mission, _, err := svc.Create(WithRequestID(context.Background(), "cache-scope-create"), f.coord, CreateMissionInput{
		IncidentID: f.incident.ID,
		TeamID:     f.team.ID,
		SiteID:     f.site.ID,
		Objective:  "核验灾区应急通信回传质量",
		Priority:   1,
		StartsAt:   f.now.Now(),
		EndsAt:     f.now.Now().Add(2 * time.Hour),
	}, "cache-scope-key")
	if err != nil {
		t.Fatalf("create mission: %v", err)
	}
	mission, err = svc.Advance(WithRequestID(context.Background(), "cache-scope-accept"), f.lead, mission.ID, AdvanceMissionInput{Status: domain.MissionAccepted, Version: mission.Version})
	if err != nil {
		t.Fatalf("accept mission: %v", err)
	}
	mission, err = svc.Advance(WithRequestID(context.Background(), "cache-scope-onsite"), f.lead, mission.ID, AdvanceMissionInput{
		Status:  domain.MissionOnsite,
		Version: mission.Version,
		Report:  &ReportInput{Kind: "arrival", Summary: "中继站已接通", ObservedAt: f.now.Now()},
	})
	if err != nil {
		t.Fatalf("record field report: %v", err)
	}

	foreignTeam := f.team.ID + 1000
	foreignLead := domain.Principal{UserID: f.lead.UserID, Role: domain.RoleFieldLead, TeamID: &foreignTeam}
	if _, err := svc.Reports(context.Background(), foreignLead, mission.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("foreign field lead was accepted on a cold lookup: %v", err)
	}
	auditorReports, err := svc.Reports(context.Background(), f.auditor, mission.ID)
	if err != nil || len(auditorReports) != 1 {
		t.Fatalf("auditor report lookup: %+v %v", auditorReports, err)
	}
	if leaked, err := svc.Reports(context.Background(), foreignLead, mission.ID); err == nil || !errors.Is(err, domain.ErrForbidden) || leaked != nil {
		t.Fatalf("cached reports bypassed mission ownership: reports=%+v error=%v", leaked, err)
	}
	coordinatorReports, err := svc.Reports(context.Background(), f.coord, mission.ID)
	if err != nil || len(coordinatorReports) != 1 {
		t.Fatalf("coordinator report lookup: %+v %v", coordinatorReports, err)
	}
}
