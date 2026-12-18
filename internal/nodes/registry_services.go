package nodes

import "github.com/neul-labs/m9m/internal/nodes/base"

// registerServiceNodes registers the n8n service nodes (Gmail, Google Drive,
// Telegram, Airtable, IMAP, Form and Chat triggers).
func registerServiceNodes(register func(node base.NodeExecutor, ids ...string)) {
	_ = register
}
