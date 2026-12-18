package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/mux"

	"github.com/neul-labs/m9m/internal/ids"
	"github.com/neul-labs/m9m/internal/scheduler"
)

// Schedules are tenant-scoped: a tenant only sees and changes its own, and
// a schedule only runs a workflow of the tenant that created it.

// ownSchedule returns the schedule if the request's tenant owns it.
func (s *APIServer) ownSchedule(r *http.Request) (*scheduler.ScheduleConfig, bool) {
	if s.scheduler == nil {
		return nil, false
	}
	sc, err := s.scheduler.GetSchedule(mux.Vars(r)["id"])
	if err != nil || sc.Tenant() != requestTenant(r) {
		return nil, false
	}
	return sc, true
}

func (s *APIServer) ListSchedules(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		s.sendJSON(w, http.StatusOK, map[string]interface{}{"data": []interface{}{}, "total": 0})
		return
	}
	schedules := s.scheduler.ListSchedulesForTenant(requestTenant(r))
	s.sendJSON(w, http.StatusOK, map[string]interface{}{
		"data":  schedules,
		"total": len(schedules),
	})
}

func (s *APIServer) CreateSchedule(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		s.sendError(w, http.StatusServiceUnavailable, "Scheduler not available", nil)
		return
	}
	var config scheduler.ScheduleConfig
	if err := json.NewDecoder(r.Body).Decode(&config); err != nil {
		s.sendError(w, http.StatusBadRequest, "Invalid JSON", err)
		return
	}

	if config.WorkflowID == "" {
		s.sendError(w, http.StatusBadRequest, "workflowId is required", nil)
		return
	}
	if config.CronExpr == "" {
		s.sendError(w, http.StatusBadRequest, "cronExpression is required", nil)
		return
	}
	wf, err := s.store(r).GetWorkflow(config.WorkflowID)
	if err != nil {
		s.sendError(w, http.StatusNotFound, "Workflow not found", err)
		return
	}

	// The schedule ID is always server-generated, so a tenant cannot
	// collide with (or overwrite) another tenant's schedule.
	config.ID = ids.New("schedule")
	config.TenantID = requestTenant(r)
	config.TriggerNode = ""
	config.WorkflowName = wf.Name
	if config.Timezone == "" {
		config.Timezone = "UTC"
	}
	config.CreatedAt = time.Now()
	config.UpdatedAt = time.Now()

	if err := s.scheduler.AddSchedule(&config); err != nil {
		s.sendError(w, http.StatusBadRequest, "Failed to create schedule", err)
		return
	}

	s.sendJSON(w, http.StatusCreated, config)
}

func (s *APIServer) GetSchedule(w http.ResponseWriter, r *http.Request) {
	schedule, ok := s.ownSchedule(r)
	if !ok {
		s.sendError(w, http.StatusNotFound, "Schedule not found", nil)
		return
	}
	s.sendJSON(w, http.StatusOK, schedule)
}

func (s *APIServer) UpdateSchedule(w http.ResponseWriter, r *http.Request) {
	current, ok := s.ownSchedule(r)
	if !ok {
		s.sendError(w, http.StatusNotFound, "Schedule not found", nil)
		return
	}

	var updates scheduler.ScheduleConfig
	if err := json.NewDecoder(r.Body).Decode(&updates); err != nil {
		s.sendError(w, http.StatusBadRequest, "Invalid JSON", err)
		return
	}

	updates.UpdatedAt = time.Now()

	if err := s.scheduler.UpdateSchedule(current.ID, &updates); err != nil {
		s.sendError(w, http.StatusBadRequest, "Failed to update schedule", err)
		return
	}

	schedule, _ := s.scheduler.GetSchedule(current.ID)
	s.sendJSON(w, http.StatusOK, schedule)
}

func (s *APIServer) DeleteSchedule(w http.ResponseWriter, r *http.Request) {
	current, ok := s.ownSchedule(r)
	if !ok {
		s.sendError(w, http.StatusNotFound, "Schedule not found", nil)
		return
	}
	if err := s.scheduler.RemoveSchedule(current.ID); err != nil {
		s.sendError(w, http.StatusNotFound, "Schedule not found", err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *APIServer) setScheduleEnabled(w http.ResponseWriter, r *http.Request, enabled bool) {
	current, ok := s.ownSchedule(r)
	if !ok {
		s.sendError(w, http.StatusNotFound, "Schedule not found", nil)
		return
	}
	updates := &scheduler.ScheduleConfig{Enabled: enabled, UpdatedAt: time.Now()}
	if err := s.scheduler.UpdateSchedule(current.ID, updates); err != nil {
		s.sendError(w, http.StatusNotFound, "Schedule not found", err)
		return
	}

	schedule, _ := s.scheduler.GetSchedule(current.ID)
	s.sendJSON(w, http.StatusOK, schedule)
}

func (s *APIServer) EnableSchedule(w http.ResponseWriter, r *http.Request) {
	s.setScheduleEnabled(w, r, true)
}

func (s *APIServer) DisableSchedule(w http.ResponseWriter, r *http.Request) {
	s.setScheduleEnabled(w, r, false)
}

func (s *APIServer) GetScheduleHistory(w http.ResponseWriter, r *http.Request) {
	current, ok := s.ownSchedule(r)
	if !ok {
		s.sendError(w, http.StatusNotFound, "Schedule history not found", nil)
		return
	}
	limit := parseIntParam(r.URL.Query().Get("limit"), 50, 100)

	history, err := s.scheduler.GetExecutionHistory(current.ID, limit)
	if err != nil {
		s.sendError(w, http.StatusNotFound, "Schedule history not found", err)
		return
	}

	s.sendJSON(w, http.StatusOK, history)
}
