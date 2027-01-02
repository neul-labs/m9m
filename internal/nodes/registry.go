// Package nodes lists the node types that m9m can run.
package nodes

import (
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/ai"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/cli"
	"github.com/neul-labs/m9m/internal/nodes/cloud/aws"
	"github.com/neul-labs/m9m/internal/nodes/cloud/azure"
	"github.com/neul-labs/m9m/internal/nodes/cloud/gcp"
	"github.com/neul-labs/m9m/internal/nodes/code"
	"github.com/neul-labs/m9m/internal/nodes/core"
	"github.com/neul-labs/m9m/internal/nodes/database"
	"github.com/neul-labs/m9m/internal/nodes/email"
	"github.com/neul-labs/m9m/internal/nodes/file"
	httpnode "github.com/neul-labs/m9m/internal/nodes/http"
	"github.com/neul-labs/m9m/internal/nodes/messaging"
	"github.com/neul-labs/m9m/internal/nodes/productivity"
	"github.com/neul-labs/m9m/internal/nodes/projection"
	"github.com/neul-labs/m9m/internal/nodes/timer"
	"github.com/neul-labs/m9m/internal/nodes/transform"
	"github.com/neul-labs/m9m/internal/nodes/trigger"
	"github.com/neul-labs/m9m/internal/nodes/vcs"
)

// RegisterAll registers every built-in node type on eng.
//
// A node with several IDs lists n8n's first. The others are names that m9m
// used before, kept so that saved workflows still run.
func RegisterAll(eng engine.WorkflowEngine) {
	register := func(node base.NodeExecutor, ids ...string) {
		for _, id := range ids {
			eng.RegisterNodeExecutor(id, node)
		}
	}

	// Transform nodes
	register(transform.NewSetNode(), "n8n-nodes-base.set")
	register(projection.New(), projection.Type)
	register(transform.NewFilterNode(), "n8n-nodes-base.filter")
	register(transform.NewCodeNode(), "n8n-nodes-base.code")
	register(transform.NewMergeNode(), "n8n-nodes-base.merge")
	register(transform.NewSplitInBatchesNode(), "n8n-nodes-base.splitInBatches")
	register(transform.NewItemListsNode(), "n8n-nodes-base.itemLists")
	register(transform.NewSwitchNode(), "n8n-nodes-base.switch")
	register(transform.NewFunctionNode(), "n8n-nodes-base.function")
	register(transform.NewJSONNode(), "n8n-nodes-base.json")

	// HTTP nodes
	register(httpnode.NewHTTPRequestNode(), "n8n-nodes-base.httpRequest")

	// Trigger nodes
	register(trigger.NewWebhookNode(), "n8n-nodes-base.webhook")

	// Timer/Schedule nodes
	register(timer.NewScheduleTriggerNode(), "n8n-nodes-base.scheduleTrigger")
	register(timer.NewCronNode(), "n8n-nodes-base.cron")

	// Code execution nodes
	register(cli.NewExecuteNode(), "n8n-nodes-base.executeCommand", "n8n-nodes-base.cliExecute")
	register(code.NewPythonCodeNode(), "n8n-nodes-base.pythonCode")

	// File nodes
	register(file.NewReadBinaryFileNode(), "n8n-nodes-base.readBinaryFile")
	register(file.NewWriteBinaryFileNode(), "n8n-nodes-base.writeBinaryFile")

	// Database nodes
	register(database.NewPostgresNode(), "n8n-nodes-base.postgres")
	register(database.NewMySQLNode(), "n8n-nodes-base.mySql", "n8n-nodes-base.mysql")
	register(database.NewSQLiteNode(), "n8n-nodes-base.sqlite")

	// Messaging nodes
	register(messaging.NewSlackNode(), "n8n-nodes-base.slack")
	register(messaging.NewDiscordNode(), "n8n-nodes-base.discord")

	// AI nodes
	register(ai.NewOpenAINode(), "@n8n/n8n-nodes-langchain.openAi", "n8n-nodes-base.openAi")
	register(ai.NewAnthropicNode(), "@n8n/n8n-nodes-langchain.anthropic", "n8n-nodes-base.anthropic")

	// Core nodes
	register(core.NewStartNode(), "n8n-nodes-base.start")

	// Cloud nodes
	register(aws.NewLambdaOperationsNode(), "n8n-nodes-base.awsLambda")
	register(aws.NewS3OperationsNode(), "n8n-nodes-base.s3")
	register(azure.NewBlobStorageNode(), "n8n-nodes-base.azureBlobStorage")
	register(gcp.NewCloudStorageNode(), "n8n-nodes-base.gcpCloudStorage")

	// VCS nodes
	register(vcs.NewGitHubNode(), "n8n-nodes-base.github")
	register(vcs.NewGitLabNode(), "n8n-nodes-base.gitlab")

	// Productivity nodes
	register(productivity.NewGoogleSheetsNode(), "n8n-nodes-base.googleSheets")

	// Email nodes
	register(email.NewSendEmailNode(), "n8n-nodes-base.emailSend", "n8n-nodes-base.sendEmail")

	// Additional database nodes
	register(database.NewElasticsearchNode(), "n8n-nodes-base.elasticsearch")
	register(database.NewRedisNode(), "n8n-nodes-base.redis")
	register(database.NewMongoDBNode(), "n8n-nodes-base.mongoDb")

	// Additional core nodes
	register(core.NewNoOpNode(), "n8n-nodes-base.noOp")
	register(core.NewWaitNode(), "n8n-nodes-base.wait")
	register(core.NewStopAndErrorNode(), "n8n-nodes-base.stopAndError")
	eng.RegisterNodeExecutor("n8n-nodes-base.executeWorkflow", core.NewExecuteWorkflowNode(
		&core.EngineAdapter{
			ExecuteFn: func(wf *model.Workflow, input []model.DataItem) ([]model.DataItem, error) {
				result, err := eng.ExecuteWorkflow(wf, input)
				if err != nil {
					return nil, err
				}
				if result.Error != nil {
					return nil, result.Error
				}
				return result.Data, nil
			},
		},
	))

	// Additional transform nodes
	register(transform.NewIfNode(), "n8n-nodes-base.if")
	register(transform.NewLoopNode(), "n8n-nodes-base.loop")

	// Additional trigger nodes
	register(trigger.NewErrorTriggerNode(), "n8n-nodes-base.errorTrigger")

	// Additional messaging nodes
	register(messaging.NewTwilioNode(), "n8n-nodes-base.twilio")
	register(messaging.NewTeamsNode(), "n8n-nodes-base.microsoftTeams")

	// Additional email nodes
	register(email.NewSendGridNode(), "n8n-nodes-base.sendGrid")

	// Productivity nodes (additional)
	register(productivity.NewNotionNode(), "n8n-nodes-base.notion")
	register(productivity.NewStripeNode(), "n8n-nodes-base.stripe")
}
