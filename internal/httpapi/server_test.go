package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/clock"
	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/service"
	"github.com/VanceMichael/rescuebridge-core/internal/store"
	"github.com/VanceMichael/rescuebridge-core/testutil"
)

type apiFixture struct {
	server *httptest.Server
	data   *store.Store
	now    *clock.Manual
	close  func()
}

func newAPIFixture(t *testing.T) apiFixture {
	t.Helper()
	db, closeDB := testutil.NewDB(t)
	data := store.New(db)
	now := clock.NewManual(testutil.Time())
	if err := service.Bootstrap(context.Background(), data, now.Now(), service.BootstrapAccounts{
		CoordinatorEmail: "coord@api.test", CoordinatorPass: "Coordinate!2026",
		FieldLeadEmail: "lead@api.test", FieldLeadPass: "FieldLeader!2026",
		AuditorEmail: "audit@api.test", AuditorPass: "AuditViewer!2026",
	}); err != nil {
		t.Fatalf("bootstrap api: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := NewServer(service.NewAuthService(data, now, time.Hour), service.NewIncidentService(data, now), service.NewMissionService(data, now), data, logger).Handler()
	server := httptest.NewServer(handler)
	return apiFixture{server: server, data: data, now: now, close: func() { server.Close(); closeDB() }}
}

func (f apiFixture) request(t *testing.T, method, path, token, key string, body any) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, f.server.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", "api-test-request")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

func (f apiFixture) login(t *testing.T, email, password string) string {
	t.Helper()
	resp, body := f.request(t, http.MethodPost, "/v1/auth/login", "", "", map[string]string{"email": email, "password": password})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status=%d body=%s", resp.StatusCode, body)
	}
	var value struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &value); err != nil || value.Token == "" {
		t.Fatalf("login response %q: %v", body, err)
	}
	return value.Token
}

func TestHealthAndReadinessContracts(t *testing.T) {
	f := newAPIFixture(t)
	defer f.close()
	for _, path := range []string{"/healthz", "/readyz"} {
		resp, body := f.request(t, http.MethodGet, path, "", "", nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "status") {
			t.Errorf("%s status=%d body=%s", path, resp.StatusCode, body)
		}
		if resp.Header.Get("X-Request-ID") != "api-test-request" {
			t.Errorf("%s request id missing", path)
		}
	}
}

func TestLoginFailureAndRevokedSession(t *testing.T) {
	f := newAPIFixture(t)
	defer f.close()
	resp, body := f.request(t, http.MethodPost, "/v1/auth/login", "", "", map[string]string{"email": "coord@api.test", "password": "wrong"})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), "unauthorized") {
		t.Fatalf("wrong password: %d %s", resp.StatusCode, body)
	}
	token := f.login(t, "coord@api.test", "Coordinate!2026")
	resp, body = f.request(t, http.MethodPost, "/v1/auth/logout", token, "", map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout: %d %s", resp.StatusCode, body)
	}
	resp, body = f.request(t, http.MethodGet, "/v1/incidents", token, "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token listed incidents: %d %s", resp.StatusCode, body)
	}
}

func TestCreateListGetAndTransitionIncident(t *testing.T) {
	f := newAPIFixture(t)
	defer f.close()
	token := f.login(t, "coord@api.test", "Coordinate!2026")
	input := map[string]any{"code": "INC-HTTP-1", "title": "吉隆现场通信保障", "region": "西藏吉隆", "description": "建立应急回传链路并协调现场队伍", "severity": "critical"}
	resp, body := f.request(t, http.MethodPost, "/v1/incidents", token, "http-incident-key-001", input)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var incident domain.Incident
	if err := json.Unmarshal(body, &incident); err != nil || incident.ID == 0 {
		t.Fatalf("incident response: %s %v", body, err)
	}
	resp, replayBody := f.request(t, http.MethodPost, "/v1/incidents", token, "http-incident-key-001", input)
	if resp.StatusCode != http.StatusOK || string(replayBody) != string(body) {
		t.Fatalf("replay: %d original=%s replay=%s", resp.StatusCode, body, replayBody)
	}
	resp, body = f.request(t, http.MethodGet, "/v1/incidents?region=%E8%A5%BF%E8%97%8F%E5%90%89%E9%9A%86&limit=10", token, "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "INC-HTTP-1") {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	resp, body = f.request(t, http.MethodGet, fmt.Sprintf("/v1/incidents/%d", incident.ID), token, "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get: %d %s", resp.StatusCode, body)
	}
	resp, body = f.request(t, http.MethodPost, fmt.Sprintf("/v1/incidents/%d/transitions", incident.ID), token, "", map[string]any{"status": "active", "version": incident.Version})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "active") {
		t.Fatalf("transition: %d %s", resp.StatusCode, body)
	}
}

func TestHTTPRoleAuthorizationAndValidation(t *testing.T) {
	f := newAPIFixture(t)
	defer f.close()
	lead := f.login(t, "lead@api.test", "FieldLeader!2026")
	resp, body := f.request(t, http.MethodPost, "/v1/incidents", lead, "role-boundary-key", map[string]any{"code": "INC-DENY", "title": "不得创建的事件", "region": "西藏", "description": "字段完整但角色不允许", "severity": "major"})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "forbidden") {
		t.Fatalf("role status=%d body=%s", resp.StatusCode, body)
	}
	coord := f.login(t, "coord@api.test", "Coordinate!2026")
	resp, body = f.request(t, http.MethodPost, "/v1/incidents", coord, "short", map[string]any{"code": "x"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid body status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = f.request(t, http.MethodPost, "/v1/incidents", coord, "valid-key-unknown", map[string]any{"code": "INC-X", "title": "未知字段测试", "region": "西藏", "description": "应该拒绝未知 JSON 字段", "severity": "major", "unknown": true})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown field status=%d body=%s", resp.StatusCode, body)
	}
}

func TestMissionWorkflowThroughHTTP(t *testing.T) {
	f := newAPIFixture(t)
	defer f.close()
	coordToken := f.login(t, "coord@api.test", "Coordinate!2026")
	leadToken := f.login(t, "lead@api.test", "FieldLeader!2026")
	input := map[string]any{"code": "INC-MISSION-HTTP", "title": "现场任务流程", "region": "西藏吉隆", "description": "从调度到恢复验证的完整流程", "severity": "critical"}
	resp, body := f.request(t, http.MethodPost, "/v1/incidents", coordToken, "mission-http-incident", input)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("incident: %d %s", resp.StatusCode, body)
	}
	var incident domain.Incident
	_ = json.Unmarshal(body, &incident)
	resp, body = f.request(t, http.MethodPost, fmt.Sprintf("/v1/incidents/%d/transitions", incident.ID), coordToken, "", map[string]any{"status": "active", "version": incident.Version})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("activate: %d %s", resp.StatusCode, body)
	}
	var teamID int64
	if err := f.data.DB().QueryRow(`SELECT id FROM teams WHERE code='NATIONAL-COMMS-1'`).Scan(&teamID); err != nil {
		t.Fatal(err)
	}
	site, err := f.data.CreateSite(context.Background(), domain.Site{IncidentID: incident.ID, Code: "SITE-HTTP", Name: "临时通信站", Address: "河谷北侧", Latitude: 28.8, Longitude: 85.3, Priority: 1, Status: domain.SiteOperational, CapacityKbps: 2048, Version: 1, CreatedAt: f.now.Now(), UpdatedAt: f.now.Now()})
	if err != nil {
		t.Fatal(err)
	}
	missionInput := map[string]any{"incident_id": incident.ID, "team_id": teamID, "site_id": site.ID, "objective": "搭建卫星与微波双路回传", "priority": 1, "starts_at": f.now.Now(), "ends_at": f.now.Now().Add(4 * time.Hour)}
	resp, body = f.request(t, http.MethodPost, "/v1/missions", coordToken, "mission-http-create", missionInput)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mission: %d %s", resp.StatusCode, body)
	}
	var mission domain.Mission
	_ = json.Unmarshal(body, &mission)
	resp, body = f.request(t, http.MethodPost, fmt.Sprintf("/v1/missions/%d/advance", mission.ID), leadToken, "", map[string]any{"status": "accepted", "version": mission.Version})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("accept: %d %s", resp.StatusCode, body)
	}
	_ = json.Unmarshal(body, &mission)
	arrival := map[string]any{"kind": "arrival", "summary": "人员安全抵达并完成现场勘察", "signal_kbps": 0, "observed_at": f.now.Now()}
	resp, body = f.request(t, http.MethodPost, fmt.Sprintf("/v1/missions/%d/advance", mission.ID), leadToken, "", map[string]any{"status": "onsite", "version": mission.Version, "report": arrival})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("onsite: %d %s", resp.StatusCode, body)
	}
	_ = json.Unmarshal(body, &mission)
	recovery := map[string]any{"kind": "restoration", "summary": "双路链路恢复并通过现场吞吐确认", "signal_kbps": 1800, "observed_at": f.now.Now()}
	resp, body = f.request(t, http.MethodPost, fmt.Sprintf("/v1/missions/%d/advance", mission.ID), leadToken, "", map[string]any{"status": "completed", "version": mission.Version, "report": recovery})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("complete: %d %s", resp.StatusCode, body)
	}
	resp, body = f.request(t, http.MethodGet, fmt.Sprintf("/v1/missions/%d/reports", mission.ID), leadToken, "", nil)
	if resp.StatusCode != http.StatusOK || strings.Count(string(body), "observed_at") != 2 {
		t.Fatalf("reports: %d %s", resp.StatusCode, body)
	}
}
