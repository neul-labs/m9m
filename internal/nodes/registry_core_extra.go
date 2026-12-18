package nodes

import (
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/core"
)

// registerCoreExtraNodes registers the n8n core utility nodes (Sticky Note,
// Schedule Trigger, Limit, Sort, Date & Time, Crypto, file conversion...).
func registerCoreExtraNodes(register func(node base.NodeExecutor, ids ...string)) {
	register(core.NewStickyNoteNode(), "n8n-nodes-base.stickyNote")
	register(core.NewRespondToWebhookNode(), "n8n-nodes-base.respondToWebhook")
	register(core.NewExecuteWorkflowTriggerNode(), "n8n-nodes-base.executeWorkflowTrigger")
}
