package nodes

import (
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/email"
	"github.com/neul-labs/m9m/internal/nodes/google"
	"github.com/neul-labs/m9m/internal/nodes/messaging"
	"github.com/neul-labs/m9m/internal/nodes/productivity"
	"github.com/neul-labs/m9m/internal/nodes/trigger"
)

// registerServiceNodes registers the n8n service nodes (Gmail, Google Drive,
// Telegram, Airtable, IMAP, Form and Chat triggers).
func registerServiceNodes(register func(node base.NodeExecutor, ids ...string)) {
	register(google.NewGmailNode(), "n8n-nodes-base.gmail")
	register(google.NewGoogleDriveNode(), "n8n-nodes-base.googleDrive")
	register(messaging.NewTelegramNode(), "n8n-nodes-base.telegram")
	register(productivity.NewAirtableNode(), "n8n-nodes-base.airtable")
	register(email.NewEmailReadImapNode(), "n8n-nodes-base.emailReadImap")
	register(trigger.NewFormTriggerNode(), "n8n-nodes-base.formTrigger")
	register(trigger.NewChatTriggerNode(), "@n8n/n8n-nodes-langchain.chatTrigger", "n8n-nodes-base.chatTrigger")
}
