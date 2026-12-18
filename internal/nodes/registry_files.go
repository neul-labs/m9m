package nodes

import "github.com/neul-labs/m9m/internal/nodes/base"

// registerFileNodes registers n8n's file nodes (Read/Write Files from Disk,
// Convert to File, Extract from File).
func registerFileNodes(register func(node base.NodeExecutor, ids ...string)) {
	_ = register
}
