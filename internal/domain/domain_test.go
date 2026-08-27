package domain

import (
	"errors"
	"testing"
	"time"
)

func TestIncidentLifecycleAndInvalidTransitions(t *testing.T) {
	now := time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC)
	incident, err := NewIncident("INC-2026", "山谷通信中断", "西藏吉隆", "验证卫星链路并恢复现场通信", SeverityCritical, 1, now)
	if err != nil {
		t.Fatalf("create incident: %v", err)
	}
	if incident.Status != IncidentDeclared || incident.Version != 1 {
		t.Fatalf("unexpected initial incident: %+v", incident)
	}
	if err := incident.Transition(IncidentStabilizing, now); !errors.Is(err, ErrIllegalState) {
		t.Fatalf("expected illegal transition, got %v", err)
	}
	if err := incident.Transition(IncidentActive, now.Add(time.Minute)); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if err := incident.Transition(IncidentStabilizing, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("stabilize: %v", err)
	}
	if err := incident.Transition(IncidentResolved, now.Add(3*time.Minute)); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if incident.Status != IncidentResolved || incident.Version != 4 {
		t.Fatalf("unexpected final incident: %+v", incident)
	}
}

func TestIncidentValidation(t *testing.T) {
	now := time.Now().UTC()
	cases := []Incident{
		{Code: "", Title: "title", Region: "r", Severity: SeverityMajor, DeclaredBy: 1, DeclaredAt: now},
		{Code: "INC-1", Title: "x", Region: "r", Severity: SeverityMajor, DeclaredBy: 1, DeclaredAt: now},
		{Code: "INC-1", Title: "valid title", Region: "", Severity: SeverityMajor, DeclaredBy: 1, DeclaredAt: now},
		{Code: "INC-1", Title: "valid title", Region: "r", Severity: "unknown", DeclaredBy: 1, DeclaredAt: now},
	}
	for index, incident := range cases {
		if err := incident.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("case %d expected invalid, got %v", index, err)
		}
	}
}

func TestMissionWindowAndLifecycle(t *testing.T) {
	now := time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC)
	mission, err := NewMission(1, 2, 3, 4, "恢复山谷中继链路", 1, now, now.Add(3*time.Hour), now)
	if err != nil {
		t.Fatalf("new mission: %v", err)
	}
	if !WindowsOverlap(now, now.Add(time.Hour), now.Add(30*time.Minute), now.Add(2*time.Hour)) {
		t.Fatal("expected overlap")
	}
	if WindowsOverlap(now, now.Add(time.Hour), now.Add(time.Hour), now.Add(2*time.Hour)) {
		t.Fatal("half-open windows should not overlap")
	}
	for _, next := range []MissionStatus{MissionAccepted, MissionOnsite, MissionCompleted} {
		if err := mission.Transition(next, now.Add(time.Minute)); err != nil {
			t.Fatalf("transition %s: %v", next, err)
		}
	}
	if mission.CompletedAt == nil || mission.Version != 4 {
		t.Fatalf("completion metadata missing: %+v", mission)
	}
	if err := mission.Transition(MissionOnsite, now); !errors.Is(err, ErrIllegalState) {
		t.Fatalf("expected terminal rejection, got %v", err)
	}
}

func TestMissionValidationBoundaries(t *testing.T) {
	now := time.Now().UTC()
	bad := []Mission{
		{IncidentID: 0, TeamID: 1, SiteID: 1, CreatedBy: 1, Objective: "long enough", Priority: 1, StartsAt: now, EndsAt: now.Add(time.Hour)},
		{IncidentID: 1, TeamID: 1, SiteID: 1, CreatedBy: 1, Objective: "short", Priority: 1, StartsAt: now, EndsAt: now.Add(time.Hour)},
		{IncidentID: 1, TeamID: 1, SiteID: 1, CreatedBy: 1, Objective: "long enough", Priority: 0, StartsAt: now, EndsAt: now.Add(time.Hour)},
		{IncidentID: 1, TeamID: 1, SiteID: 1, CreatedBy: 1, Objective: "long enough", Priority: 1, StartsAt: now, EndsAt: now.Add(-time.Hour)},
	}
	for i, mission := range bad {
		if err := mission.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("mission case %d: %v", i, err)
		}
	}
}

func TestPageNormalize(t *testing.T) {
	allowed := map[string]struct{}{"updated_at": {}, "priority": {}}
	page, err := (Page{}).Normalize(allowed, "updated_at")
	if err != nil || page.Limit != 25 || page.Sort != "updated_at" {
		t.Fatalf("defaults: %+v %v", page, err)
	}
	if _, err := (Page{Limit: 101}).Normalize(allowed, "updated_at"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected limit rejection: %v", err)
	}
	if _, err := (Page{Sort: "secret"}).Normalize(allowed, "updated_at"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected sort rejection: %v", err)
	}
}

func TestReportValidation(t *testing.T) {
	now := time.Now().UTC()
	valid := FieldReport{MissionID: 1, AuthorID: 2, Kind: "progress", Summary: "卫星链路稳定", SignalKbps: 512, ObservedAt: now}
	if err := valid.Validate(now); err != nil {
		t.Fatalf("valid report: %v", err)
	}
	valid.Kind = "unknown"
	if err := valid.Validate(now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("kind should fail: %v", err)
	}
	valid.Kind = "progress"
	valid.ObservedAt = now.Add(6 * time.Minute)
	if err := valid.Validate(now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("future report should fail: %v", err)
	}
}
