// Package runs executes workflows on behalf of a tenant outside an HTTP
// request: schedules, queued (async) jobs and webhook triggers. Every run
// carries the tenant in its context (so node credentials resolve in that
// tenant, see credentials.InjectNodeCredentials) and is recorded as an
// execution in that tenant's storage.
package runs

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/ids"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/tenancy"
)

// Options describe one run.
type Options struct {
	// Tenant owns the workflow; empty means tenancy.DefaultID.
	Tenant string
	// Mode is recorded on the execution: trigger, webhook, async, retry...
	Mode string
	// Metadata is recorded on the execution.
	Metadata map[string]interface{}
	// ExecutionID, when set, is used instead of a fresh ID.
	ExecutionID string
}

// TenantContext returns ctx carrying tenant (the default tenant when empty).
func TenantContext(ctx context.Context, tenant string) context.Context {
	if tenant == "" {
		tenant = tenancy.DefaultID
	}
	return tenancy.WithID(ctx, tenant)
}

// Execute runs wf for opts.Tenant and records the execution in that tenant's
// view of store (store may be nil to skip recording). It returns the
// execution record, the engine result and the run's error.
func Execute(ctx context.Context, store storage.WorkflowStorage, eng engine.WorkflowEngine, wf *model.Workflow, input []model.DataItem, opts Options) (*model.WorkflowExecution, *engine.ExecutionResult, error) {
	ctx = TenantContext(ctx, opts.Tenant)
	var ts storage.WorkflowStorage
	if store != nil {
		ts = storage.ForTenant(store, opts.Tenant)
	}
	id := opts.ExecutionID
	if id == "" {
		id = ids.New("exec")
	}
	exec := &model.WorkflowExecution{
		ID:         id,
		WorkflowID: wf.ID,
		StartedAt:  time.Now(),
		Mode:       opts.Mode,
		Status:     "running",
		Metadata:   opts.Metadata,
	}
	if ts != nil {
		_ = ts.SaveExecution(exec)
	}
	result, err := engine.ExecuteWorkflowWithContext(ctx, eng, wf, input)
	runErr := engine.ResolveExecutionError(result, err)
	finished := time.Now()
	exec.FinishedAt = &finished
	switch {
	case runErr == nil:
		exec.Status = "completed"
		if result != nil {
			exec.Data = result.Data
		}
	case errors.Is(runErr, context.Canceled):
		exec.Status, exec.Error = "cancelled", runErr
	default:
		exec.Status, exec.Error = "failed", runErr
	}
	if ts != nil {
		_ = ts.SaveExecution(exec)
	}
	Notify(opts.Tenant, exec)
	return exec, result, runErr
}

// Trigger node types that start a workflow on their own.
var (
	webhookTriggers = map[string]bool{
		"n8n-nodes-base.webhook":               true,
		"n8n-nodes-base.formTrigger":           true,
		"n8n-nodes-base.chatTrigger":           true,
		"@n8n/n8n-nodes-langchain.chatTrigger": true,
	}
	scheduleTriggers = map[string]bool{
		"n8n-nodes-base.scheduleTrigger": true,
		"n8n-nodes-base.cron":            true,
		"n8n-nodes-base.interval":        true,
	}
)

// IsWebhookTrigger reports whether nodeType is served over HTTP when its
// workflow is active (webhook, form and chat triggers).
func IsWebhookTrigger(nodeType string) bool { return webhookTriggers[nodeType] }

// IsScheduleTrigger reports whether nodeType runs its workflow on a
// schedule when the workflow is active.
func IsScheduleTrigger(nodeType string) bool { return scheduleTriggers[nodeType] }

// FromTrigger returns a copy of wf that runs only what n8n runs when
// triggerNode fires: triggerNode and every node reachable from it over main
// connections, plus the sub-nodes (ai_* connections) attached to those
// nodes. Other triggers and unrelated branches are left out, so a workflow
// with a webhook and a schedule does not run both.
func FromTrigger(wf *model.Workflow, triggerNode string) *model.Workflow {
	keep := map[string]bool{triggerNode: true}
	queue := []string{triggerNode}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		for _, outs := range wf.Connections[n].Main {
			for _, c := range outs {
				if !keep[c.Node] {
					keep[c.Node] = true
					queue = append(queue, c.Node)
				}
			}
		}
	}
	// Sub-nodes point at their root with non-main connections; keep any
	// node whose non-main connections land on a kept node (repeat for
	// tools that have their own sub-nodes).
	for changed := true; changed; {
		changed = false
		for src, conns := range wf.Connections {
			if keep[src] {
				continue
			}
			for _, groups := range conns.Other {
				for _, outs := range groups {
					for _, c := range outs {
						if keep[c.Node] && !keep[src] {
							keep[src] = true
							changed = true
						}
					}
				}
			}
		}
	}
	out := *wf
	out.Nodes = nil
	for _, n := range wf.Nodes {
		if keep[n.Name] {
			out.Nodes = append(out.Nodes, n)
		}
	}
	out.Connections = map[string]model.Connections{}
	for src, c := range wf.Connections {
		if keep[src] {
			out.Connections[src] = c
		}
	}
	return &out
}

// Observer is told about every finished run (tenant, execution).
type Observer func(tenant string, exec *model.WorkflowExecution)

var (
	obsMu     sync.RWMutex
	observers = map[int]Observer{}
	obsNext   int
)

// AddObserver registers fn for finished runs and returns a function that
// removes it. Observers run synchronously and must not block.
func AddObserver(fn Observer) (remove func()) {
	obsMu.Lock()
	defer obsMu.Unlock()
	id := obsNext
	obsNext++
	observers[id] = fn
	return func() {
		obsMu.Lock()
		delete(observers, id)
		obsMu.Unlock()
	}
}

// Notify tells every observer about a finished run. Execute calls it; API
// handlers that run workflows themselves call it too.
func Notify(tenant string, exec *model.WorkflowExecution) {
	if tenant == "" {
		tenant = tenancy.DefaultID
	}
	obsMu.RLock()
	defer obsMu.RUnlock()
	for _, fn := range observers {
		fn(tenant, exec)
	}
}

// WorkflowLoader returns a loader for sub-workflows by id (LangChain
// toolWorkflow with source "database", and similar callers) that reads from
// the calling execution's tenant, so a tool can never load another
// tenant's workflow.
func WorkflowLoader(store storage.WorkflowStorage) func(ctx context.Context, id string) (*model.Workflow, error) {
	return func(ctx context.Context, id string) (*model.Workflow, error) {
		tenant, _ := tenancy.FromContext(ctx)
		if tenant == "" {
			tenant = tenancy.DefaultID
		}
		return storage.ForTenant(store, tenant).GetWorkflow(id)
	}
}
