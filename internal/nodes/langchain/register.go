package langchain

import (
	"context"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
)

// Sub-node types, grouped by the connection they provide.
var (
	chatModelTypes = []string{
		"lmChatOpenAi", "lmOpenAi", "lmChatAnthropic", "lmChatOllama", "lmChatGroq",
		"lmChatDeepSeek", "lmChatOpenRouter", "lmChatXAiGrok", "lmChatMistralCloud",
	}
	memoryTypes = []string{"memoryBufferWindow"}
	toolTypes   = []string{"toolCalculator", "toolCode", "toolHttpRequest", "toolWorkflow", "toolThink"}
	parserTypes = []string{"outputParserStructured"}

	// Imported so workflows load and report clearly; using them at run
	// time fails with an explanatory error.
	unsupportedSubNodeTypes = []string{
		"lmChatGoogleGemini", "lmChatGoogleVertex", "lmChatAzureOpenAi", "lmChatAwsBedrock", "lmCohere",
		"memoryPostgresChat", "memoryRedisChat", "memoryMongoDbChat", "memoryXata", "memoryZep", "memoryMotorhead", "memoryManager", "memoryChatRetriever",
		"toolWikipedia", "toolSerpApi", "toolWolframAlpha", "toolVectorStore", "toolSearXng", "mcpClientTool", "toolAiAgent", "agentTool",
		"outputParserAutofixing", "outputParserItemList",
		"embeddingsOpenAi", "embeddingsOllama", "embeddingsGoogleGemini", "embeddingsCohere", "embeddingsMistralCloud", "embeddingsAzureOpenAi", "embeddingsHuggingFaceInference", "embeddingsAwsBedrock",
		"documentDefaultDataLoader", "documentBinaryInputLoader", "documentJsonInputLoader", "documentGithubLoader",
		"textSplitterRecursiveCharacterTextSplitter", "textSplitterCharacterTextSplitter", "textSplitterTokenSplitter",
		"retrieverVectorStore", "retrieverWorkflow", "retrieverMultiQuery", "retrieverContextualCompression",
		"rerankerCohere",
	}
)

// Register registers the LangChain nodes on eng and lets toolWorkflow run
// sub-workflows on it. The workflow runner is process-wide: the engine
// registered last runs toolWorkflow sub-workflows.
func Register(eng engine.WorkflowEngine) {
	eng.RegisterNodeExecutor(TypePrefix+"agent", NewAgentNode())
	eng.RegisterNodeExecutor(TypePrefix+"chainLlm", NewChainLLMNode())
	for _, t := range chatModelTypes {
		eng.RegisterNodeExecutor(TypePrefix+t, newSubNode(t, "ai_languageModel", ""))
	}
	for _, t := range memoryTypes {
		eng.RegisterNodeExecutor(TypePrefix+t, newSubNode(t, "ai_memory", ""))
	}
	for _, t := range toolTypes {
		eng.RegisterNodeExecutor(TypePrefix+t, newSubNode(t, "ai_tool", ""))
	}
	for _, t := range parserTypes {
		eng.RegisterNodeExecutor(TypePrefix+t, newSubNode(t, "ai_outputParser", ""))
	}
	for _, t := range unsupportedSubNodeTypes {
		eng.RegisterNodeExecutor(TypePrefix+t, newSubNode(t, "ai", "not supported by m9m yet"))
	}

	SetWorkflowRunner(func(ctx context.Context, wf *model.Workflow, input []model.DataItem) ([]model.DataItem, error) {
		res, err := engine.ExecuteWorkflowWithContext(ctx, eng, wf, input)
		if err := engine.ResolveExecutionError(res, err); err != nil {
			return nil, err
		}
		return res.Data, nil
	})
}
