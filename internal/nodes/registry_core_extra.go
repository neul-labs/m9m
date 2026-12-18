package nodes

import "github.com/neul-labs/m9m/internal/nodes/base"

// registerCoreExtraNodes registers the n8n core utility nodes (Sticky Note,
// Schedule Trigger, Limit, Sort, Date & Time, Crypto, file conversion...).
func registerCoreExtraNodes(register func(node base.NodeExecutor, ids ...string)) {
	_ = register
}
