package nodes

import (
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/file"
)

// registerFileNodes registers n8n's file nodes (Read/Write Files from Disk,
// Convert to File, Extract from File).
func registerFileNodes(register func(node base.NodeExecutor, ids ...string)) {
	register(file.NewReadWriteFileNode(), "n8n-nodes-base.readWriteFile")
	register(file.NewConvertToFileNode(), "n8n-nodes-base.convertToFile")
	register(file.NewExtractFromFileNode(), "n8n-nodes-base.extractFromFile")
}
