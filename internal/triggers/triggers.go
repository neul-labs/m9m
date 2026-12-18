// Package triggers turns workflow activation into running triggers, as n8n
// does: activating a workflow serves its Webhook, Form Trigger and Chat
// Trigger nodes over HTTP and schedules its Schedule Trigger and Cron nodes;
// deactivating, updating or deleting it removes them. Everything is keyed by
// tenant: a trigger always loads and runs its workflow in the tenant that
// activated it.
package triggers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/neul-labs/m9m/internal/credentials"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/timer"
	"github.com/neul-labs/m9m/internal/runs"
	"github.com/neul-labs/m9m/internal/scheduler"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/tenancy"
	"github.com/neul-labs/m9m/internal/webhooks"
)

// Manager activates and deactivates workflow triggers.
type Manager struct {
	store storage.WorkflowStorage // unscoped
	sched *scheduler.WorkflowScheduler
	hooks *webhooks.WebhookManager
	creds *credentials.CredentialManager

	mu sync.Mutex
}

// New returns a Manager. sched, hooks and creds may each be nil, which
// disables that kind of trigger (or webhook credential auth).
func New(store storage.WorkflowStorage, sched *scheduler.WorkflowScheduler, hooks *webhooks.WebhookManager, creds *credentials.CredentialManager) *Manager {
	return &Manager{store: storage.Unscoped(store), sched: sched, hooks: hooks, creds: creds}
}

// Webhooks returns the webhook manager (nil when webhooks are disabled).
func (m *Manager) Webhooks() *webhooks.WebhookManager { return m.hooks }

func tenantOr(t string) string {
	if t == "" {
		return tenancy.DefaultID
	}
	return t
}

// Sync makes the running triggers match the stored workflow: it removes the
// workflow's current triggers and, if the workflow is active, registers its
// trigger nodes again. On error (a webhook path another workflow or tenant
// uses, an unschedulable rule) every trigger of the workflow is removed and
// the error returned, so the caller can refuse the activation.
func (m *Manager) Sync(ctx context.Context, tenant, workflowID string) error {
	tenant = tenantOr(tenant)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removeLocked(tenant, workflowID)
	wf, err := storage.ForTenant(m.store, tenant).GetWorkflow(workflowID)
	if err != nil || !wf.Active {
		return nil
	}
	if wf.WorkspaceID == "" {
		wf.WorkspaceID = tenant
	}
	if err := m.addLocked(ctx, tenant, wf); err != nil {
		m.removeLocked(tenant, workflowID)
		return err
	}
	return nil
}

// Remove stops every trigger of a workflow.
func (m *Manager) Remove(tenant, workflowID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removeLocked(tenantOr(tenant), workflowID)
}

func (m *Manager) removeLocked(tenant, workflowID string) {
	if m.hooks != nil {
		_ = m.hooks.UnregisterWorkflowWebhooksForTenant(tenant, workflowID)
	}
	if m.sched != nil {
		m.sched.RemoveWorkflowSchedules(tenant, workflowID)
	}
}

func (m *Manager) addLocked(ctx context.Context, tenant string, wf *model.Workflow) error {
	ctx = tenancy.WithID(ctx, tenant)
	hookWF := *wf
	hookWF.Nodes = nil
	for _, n := range wf.Nodes {
		if n.Disabled != nil && *n.Disabled {
			continue
		}
		switch {
		case runs.IsWebhookTrigger(n.Type):
			if m.hooks == nil {
				continue
			}
			// Webhook auth reads its credential from the parameters.
			if m.creds != nil && len(n.Credentials) > 0 {
				if p, err := m.creds.InjectNodeCredentials(ctx, &n, n.Parameters); err == nil {
					n.Parameters = p
				}
			}
			hookWF.Nodes = append(hookWF.Nodes, n)
		case runs.IsScheduleTrigger(n.Type):
			if m.sched == nil {
				continue
			}
			specs, err := cronSpecs(&n)
			if err != nil {
				return fmt.Errorf("node %q: %w", n.Name, err)
			}
			tz := "UTC"
			if wf.Settings != nil && wf.Settings.Timezone != "" {
				tz = wf.Settings.Timezone
			}
			for i, spec := range specs {
				cfg := &scheduler.ScheduleConfig{
					ID:           scheduleID(tenant, wf.ID, n.Name, i),
					WorkflowID:   wf.ID,
					WorkflowName: wf.Name,
					CronExpr:     spec,
					Timezone:     tz,
					Enabled:      true,
					TenantID:     tenant,
					TriggerNode:  n.Name,
				}
				if err := m.sched.AddSchedule(cfg); err != nil {
					return fmt.Errorf("node %q: %w", n.Name, err)
				}
			}
		}
	}
	if len(hookWF.Nodes) > 0 {
		if err := m.hooks.RegisterWorkflowWebhooks(&hookWF, false); err != nil {
			return err
		}
	}
	return nil
}

// cronSpecs returns the cron specs of a schedule trigger node.
func cronSpecs(n *model.Node) ([]string, error) {
	switch n.Type {
	case "n8n-nodes-base.scheduleTrigger":
		return timer.ScheduleTriggerCronExpressions(n.Parameters)
	case "n8n-nodes-base.cron":
		if expr, _ := n.Parameters["cronExpression"].(string); strings.TrimSpace(expr) != "" {
			return []string{strings.TrimSpace(expr)}, nil
		}
		return nil, fmt.Errorf("the Cron node needs a cronExpression parameter (n8n's legacy triggerTimes are not supported; use a Schedule Trigger)")
	}
	return nil, fmt.Errorf("%s is not schedulable yet", n.Type)
}

func scheduleID(tenant, workflowID, node string, i int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%d", tenant, workflowID, node, i)))
	return "trigger_" + hex.EncodeToString(sum[:8])
}

// LoadActive registers the triggers of every active workflow in every
// tenant, for server start-up. Failures are logged per workflow.
func (m *Manager) LoadActive(ctx context.Context) error {
	active := true
	wfs, _, err := m.store.ListWorkflows(storage.WorkflowFilters{Active: &active, Limit: 100000})
	if err != nil {
		return err
	}
	for _, wf := range wfs {
		if err := m.Sync(ctx, wf.WorkspaceID, wf.ID); err != nil {
			log.Printf("triggers: workflow %s (tenant %s): %v", wf.ID, tenantOr(wf.WorkspaceID), err)
		}
	}
	return nil
}
