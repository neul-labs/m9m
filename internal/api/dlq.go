package api

import (
	"net/http"
	"time"

	"github.com/gorilla/mux"

	"github.com/neul-labs/m9m/internal/ids"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/queue"
	"github.com/neul-labs/m9m/internal/reliability"
)

// The dead-letter queue holds async jobs that failed their last retry
// (see DeadLetterFromJob). Every endpoint is scoped to the caller's tenant.

// DeadLetterFromJob builds the DLQ item for a job that exhausted its
// retries. The workflow and input are kept so the item can be retried.
func DeadLetterFromJob(job *queue.Job, err error) *reliability.DeadLetterItem {
	item := &reliability.DeadLetterItem{
		ID:          ids.New("dlq"),
		WorkflowID:  job.WorkflowID,
		TenantID:    job.Tenant(),
		ExecutionID: job.ID,
		ErrorType:   "execution",
		InputData:   job.InputData,
		RetryCount:  job.RetryCount,
		MaxRetries:  job.MaxRetries,
		Metadata:    map[string]interface{}{"jobId": job.ID},
	}
	if err != nil {
		item.Error = err.Error()
	} else {
		item.Error = job.Error
	}
	return item
}

func (s *APIServer) ownDLQItem(r *http.Request) (*reliability.DeadLetterItem, bool) {
	if s.dlq == nil {
		return nil, false
	}
	item, ok := s.dlq.Get(mux.Vars(r)["id"])
	if !ok || tenantOrDefault(item.TenantID) != requestTenant(r) {
		return nil, false
	}
	return item, true
}

func (s *APIServer) dlqItems(r *http.Request) []*reliability.DeadLetterItem {
	if s.dlq == nil {
		return []*reliability.DeadLetterItem{}
	}
	return s.dlq.List(&reliability.DLQFilter{
		TenantID:   requestTenant(r),
		WorkflowID: r.URL.Query().Get("workflowId"),
		Status:     reliability.DLQStatus(r.URL.Query().Get("status")),
	})
}

func (s *APIServer) ListDLQ(w http.ResponseWriter, r *http.Request) {
	items := s.dlqItems(r)
	s.sendJSON(w, http.StatusOK, map[string]interface{}{
		"data":  items,
		"total": len(items),
	})
}

func (s *APIServer) GetDLQItem(w http.ResponseWriter, r *http.Request) {
	item, ok := s.ownDLQItem(r)
	if !ok {
		s.sendError(w, http.StatusNotFound, "DLQ item not found", nil)
		return
	}
	s.sendJSON(w, http.StatusOK, item)
}

// RetryDLQItem re-queues the item's workflow (as currently stored in the
// caller's tenant) with the original input.
func (s *APIServer) RetryDLQItem(w http.ResponseWriter, r *http.Request) {
	item, ok := s.ownDLQItem(r)
	if !ok {
		s.sendError(w, http.StatusNotFound, "DLQ item not found", nil)
		return
	}
	if s.jobQueue == nil {
		s.sendError(w, http.StatusServiceUnavailable, "Job queue not available", nil)
		return
	}
	wf, err := s.store(r).GetWorkflow(item.WorkflowID)
	if err != nil {
		s.sendError(w, http.StatusNotFound, "Workflow not found", err)
		return
	}
	job := &queue.Job{
		ID:         ids.New("job"),
		TenantID:   requestTenant(r),
		WorkflowID: wf.ID,
		Workflow:   wf,
		MaxRetries: 3,
		CreatedAt:  time.Now(),
	}
	if data, ok := item.InputData.([]model.DataItem); ok {
		job.InputData = data
	}
	if err := s.jobQueue.Enqueue(job); err != nil {
		s.sendError(w, http.StatusInternalServerError, "Failed to enqueue job", err)
		return
	}
	_ = s.dlq.Retry(item.ID)
	s.sendJSON(w, http.StatusOK, map[string]interface{}{
		"id":      item.ID,
		"jobId":   job.ID,
		"status":  "retrying",
		"message": "Item queued for retry",
	})
}

func (s *APIServer) DiscardDLQItem(w http.ResponseWriter, r *http.Request) {
	item, ok := s.ownDLQItem(r)
	if !ok {
		s.sendError(w, http.StatusNotFound, "DLQ item not found", nil)
		return
	}
	_ = s.dlq.Discard(item.ID)
	s.sendJSON(w, http.StatusOK, map[string]interface{}{
		"id":      item.ID,
		"status":  "discarded",
		"message": "Item discarded",
	})
}

func (s *APIServer) GetDLQStats(w http.ResponseWriter, r *http.Request) {
	counts := map[reliability.DLQStatus]int{}
	items := s.dlqItems(r)
	for _, it := range items {
		counts[it.Status]++
	}
	s.sendJSON(w, http.StatusOK, map[string]interface{}{
		"totalItems": len(items),
		"pending":    counts[reliability.DLQStatusPending],
		"retrying":   counts[reliability.DLQStatusRetrying],
		"resolved":   counts[reliability.DLQStatusResolved],
		"discarded":  counts[reliability.DLQStatusDiscarded],
	})
}
