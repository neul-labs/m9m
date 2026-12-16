package nodes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/engine"
)

func TestRegisterAllKeepsEarlierIDs(t *testing.T) {
	eng := engine.NewWorkflowEngine()
	RegisterAll(eng)

	earlierIDs := map[string]string{
		"n8n-nodes-base.mysql":      "n8n-nodes-base.mySql",
		"n8n-nodes-base.sendEmail":  "n8n-nodes-base.emailSend",
		"n8n-nodes-base.cliExecute": "n8n-nodes-base.executeCommand",
		"n8n-nodes-base.openAi":     "@n8n/n8n-nodes-langchain.openAi",
		"n8n-nodes-base.anthropic":  "@n8n/n8n-nodes-langchain.anthropic",
	}
	for earlier, current := range earlierIDs {
		node, err := eng.GetNodeExecutor(current)
		require.NoError(t, err)
		alias, err := eng.GetNodeExecutor(earlier)
		require.NoError(t, err)
		assert.Same(t, node, alias, earlier)
	}
}
