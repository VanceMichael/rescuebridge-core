package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/middleware"
	"github.com/VanceMichael/rescuebridge-core/internal/service"
	"github.com/VanceMichael/rescuebridge-core/internal/storage"
	"github.com/VanceMichael/rescuebridge-core/internal/store"
)

type Server struct {
	Auth      *service.AuthService
	Incidents *service.IncidentService
	Missions  *service.MissionService
	Store     *store.Store
	Logger    *slog.Logger
	Mux       *http.ServeMux
}

func NewServer(authService *service.AuthService, incidents *service.IncidentService, missions *service.MissionService, data *store.Store, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{Auth: authService, Incidents: incidents, Missions: missions, Store: data, Logger: logger, Mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return middleware.RequestIDMiddleware(middleware.Recovery(s.Logger)(middleware.AccessLog(s.Logger)(s.Mux)))
}

func (s *Server) routes() {
	s.Mux.HandleFunc("GET /healthz", s.health)
	s.Mux.HandleFunc("GET /readyz", s.ready)
	s.Mux.HandleFunc("POST /v1/auth/login", s.login)
	s.Mux.HandleFunc("POST /v1/auth/logout", s.withPrincipal(s.logout))
	s.Mux.HandleFunc("POST /v1/incidents", s.withPrincipal(s.createIncident))
	s.Mux.HandleFunc("GET /v1/incidents", s.withPrincipal(s.listIncidents))
	s.Mux.HandleFunc("GET /v1/incidents/{id}", s.withPrincipal(s.getIncident))
	s.Mux.HandleFunc("POST /v1/incidents/{id}/transitions", s.withPrincipal(s.transitionIncident))
	s.Mux.HandleFunc("POST /v1/missions", s.withPrincipal(s.createMission))
	s.Mux.HandleFunc("GET /v1/missions/{id}", s.withPrincipal(s.getMission))
	s.Mux.HandleFunc("POST /v1/missions/{id}/advance", s.withPrincipal(s.advanceMission))
	s.Mux.HandleFunc("GET /v1/missions/{id}/reports", s.withPrincipal(s.listReports))
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if err := storage.Ready(r.Context(), s.Store.DB()); err != nil {
		writeError(w, r, fmt.Errorf("ready: %w", domain.ErrUnavailable))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}

type principalHandler func(http.ResponseWriter, *http.Request, domain.Principal)

func (s *Server) withPrincipal(handler principalHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		if !strings.HasPrefix(header, "Bearer ") {
			writeError(w, r, domain.ErrUnauthorized)
			return
		}
		principal, err := s.Auth.Authenticate(service.WithRequestID(r.Context(), middleware.RequestID(r.Context())), strings.TrimSpace(strings.TrimPrefix(header, "Bearer ")))
		if err != nil {
			writeError(w, r, err)
			return
		}
		handler(w, r, principal)
	}
}

func decode(w http.ResponseWriter, r *http.Request, value any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return fmt.Errorf("decode json: %w", domain.ErrInvalid)
	}
	if decoder.Decode(&struct{}{}) == nil {
		return fmt.Errorf("multiple json values: %w", domain.ErrInvalid)
	}
	return nil
}

func idFromPath(r *http.Request) (int64, error) {
	var id int64
	_, err := fmt.Sscanf(r.PathValue("id"), "%d", &id)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("path id: %w", domain.ErrInvalid)
	}
	return id, nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var input struct{ Email, Password string }
	if err := decode(w, r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	result, err := s.Auth.Login(service.WithRequestID(r.Context(), middleware.RequestID(r.Context())), input.Email, input.Password)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	if err := s.Auth.Logout(r.Context(), principal); err != nil && !errors.Is(err, domain.ErrNotFound) {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}

func (s *Server) createIncident(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	var input service.CreateIncidentInput
	if err := decode(w, r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	incident, replayed, err := s.Incidents.Create(r.Context(), principal, input, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, incident)
}

func (s *Server) listIncidents(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	page, err := s.Incidents.List(r.Context(), principal, store.IncidentFilter{Status: domain.IncidentStatus(r.URL.Query().Get("status")), Region: r.URL.Query().Get("region"), Search: r.URL.Query().Get("q"), Page: domain.Page{Limit: queryInt(r, "limit", 25), Offset: queryInt(r, "offset", 0), Sort: r.URL.Query().Get("sort"), Desc: r.URL.Query().Get("desc") == "true"}})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) getIncident(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	id, err := idFromPath(r)
	if err == nil {
		var incident domain.Incident
		incident, err = s.Incidents.Get(r.Context(), principal, id)
		if err == nil {
			writeJSON(w, http.StatusOK, incident)
			return
		}
	}
	writeError(w, r, err)
}

func (s *Server) transitionIncident(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	id, err := idFromPath(r)
	var input service.TransitionIncidentInput
	if err == nil {
		err = decode(w, r, &input)
	}
	if err == nil {
		var incident domain.Incident
		incident, err = s.Incidents.Transition(r.Context(), principal, id, input)
		if err == nil {
			writeJSON(w, http.StatusOK, incident)
			return
		}
	}
	writeError(w, r, err)
}

func (s *Server) createMission(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	var input service.CreateMissionInput
	if err := decode(w, r, &input); err != nil {
		writeError(w, r, err)
		return
	}
	mission, replayed, err := s.Missions.Create(r.Context(), principal, input, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, mission)
}

func (s *Server) getMission(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	id, err := idFromPath(r)
	if err == nil {
		var mission domain.Mission
		mission, err = s.Missions.Get(r.Context(), principal, id)
		if err == nil {
			writeJSON(w, http.StatusOK, mission)
			return
		}
	}
	writeError(w, r, err)
}

func (s *Server) advanceMission(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	id, err := idFromPath(r)
	var input service.AdvanceMissionInput
	if err == nil {
		err = decode(w, r, &input)
	}
	if err == nil {
		var mission domain.Mission
		mission, err = s.Missions.Advance(r.Context(), principal, id, input)
		if err == nil {
			writeJSON(w, http.StatusOK, mission)
			return
		}
	}
	writeError(w, r, err)
}

func (s *Server) listReports(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	id, err := idFromPath(r)
	if err == nil {
		var reports []domain.FieldReport
		reports, err = s.Missions.Reports(r.Context(), principal, id)
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"items": reports})
			return
		}
	}
	writeError(w, r, err)
}

func queryInt(r *http.Request, key string, fallback int) int {
	value := r.URL.Query().Get(key)
	if value == "" {
		return fallback
	}
	var parsed int
	if _, err := fmt.Sscanf(value, "%d", &parsed); err != nil {
		return fallback
	}
	return parsed
}

func (s *Server) Shutdown(ctx context.Context, server *http.Server) error {
	shutdownCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}
