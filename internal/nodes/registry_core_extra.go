package nodes

import (
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/core"
	"github.com/neul-labs/m9m/internal/nodes/timer"
	"github.com/neul-labs/m9m/internal/nodes/transform"
)

// registerCoreExtraNodes registers the n8n core utility nodes (Sticky Note,
// Schedule Trigger, Limit, Sort, Date & Time, Crypto, file conversion...).
func registerCoreExtraNodes(register func(node base.NodeExecutor, ids ...string)) {
	register(core.NewStickyNoteNode(), "n8n-nodes-base.stickyNote")
	register(core.NewRespondToWebhookNode(), "n8n-nodes-base.respondToWebhook")
	register(core.NewExecuteWorkflowTriggerNode(), "n8n-nodes-base.executeWorkflowTrigger")
	registerFileNodes(register)
	register(timer.NewScheduleTriggerNode(), "n8n-nodes-base.scheduleTrigger")

	// Item-list nodes
	register(transform.NewLimitNode(), "n8n-nodes-base.limit")
	register(transform.NewSortNode(), "n8n-nodes-base.sort")
	register(transform.NewRemoveDuplicatesNode(), "n8n-nodes-base.removeDuplicates")
	register(transform.NewSplitOutNode(), "n8n-nodes-base.splitOut")
	register(transform.NewAggregateNode(), "n8n-nodes-base.aggregate")
	register(transform.NewSummarizeNode(), "n8n-nodes-base.summarize")
	register(transform.NewRenameKeysNode(), "n8n-nodes-base.renameKeys")
}
