package api

import (
	"context"
	"github.com/neul-labs/m9m/internal/nodes/langchain"
	"github.com/neul-labs/m9m/internal/runs"
	"log"

	"github.com/neul-labs/m9m/internal/credentials"
	"github.com/neul-labs/m9m/internal/queue"
	"github.com/neul-labs/m9m/internal/reliability"
	"github.com/neul-labs/m9m/internal/triggers"
	"github.com/neul-labs/m9m/internal/webhooks"
)

// BackgroundOptions are the pieces EnableBackground connects.
type BackgroundOptions struct {
	// Pool runs async jobs; nil skips execution records and the DLQ hook.
	Pool *queue.WorkerPool
	// Credentials resolve webhook auth credentials; may be nil.
	Credentials *credentials.CredentialManager
	Logger      *log.Logger
}

// EnableBackground wires the tenant-scoped background features of a server
// whose APIServer already has its engine, scheduler, storage and job queue:
//   - the scheduler loads workflows from storage, per tenant;
//   - activating a workflow serves its webhook/form/chat triggers and
//     schedules its Schedule Trigger/Cron nodes (internal/triggers), and the
//     triggers of already-active workflows start now;
//   - async jobs record executions in their tenant, and jobs that fail
//     their last retry land in the dead-letter queue;
//   - finished background runs are pushed to the tenant's push clients.
//
// Call it before building the HTTP handler (webhook routes are registered
// with the API routes). The returned function stops what it started.
func (s *APIServer) EnableBackground(ctx context.Context, opts BackgroundOptions) func() {
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	if s.scheduler != nil {
		s.scheduler.SetStorage(s.storage)
	}
	langchain.SetWorkflowLoader(runs.WorkflowLoader(s.storage))
	hooks := webhooks.NewWebhookManager(webhooks.NewMemoryWebhookStorage(s.storage), s.storage, s.engine)
	s.triggers = triggers.New(s.storage, s.scheduler, hooks, opts.Credentials)
	if s.dlq == nil {
		s.dlq = reliability.NewDeadLetterQueue(nil)
	}
	if opts.Pool != nil {
		opts.Pool.SetStorage(s.storage)
		dlq := s.dlq
		opts.Pool.OnDeadLetter(func(job *queue.Job, err error) {
			_ = dlq.Add(DeadLetterFromJob(job, err))
		})
	}
	stopObs := s.ObserveRuns()
	if err := s.triggers.LoadActive(ctx); err != nil {
		logger.Printf("Warning: could not start the triggers of active workflows: %v", err)
	}
	return func() {
		stopObs()
		s.dlq.Stop()
	}
}
