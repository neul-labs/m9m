package engine

import (
	"context"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/monitoring"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Workflow failures can be returned either directly or in ExecutionResult.
// Raw errors can include request bodies, so only record the status.
func finishWorkflow(span trace.Span, result *ExecutionResult, err error) {
	if err != nil || (result != nil && result.Error != nil) {
		span.SetStatus(codes.Error, "workflow failed")
	}
	span.End()
}

func traceNode(ctx context.Context, node *model.Node, execute func(context.Context) ([]model.DataItem, error)) ([]model.DataItem, error) {
	ctx, span := monitoring.CurrentTracing().StartNodeSpan(ctx, node.Type, node.Name)
	defer span.End()
	output, err := execute(ctx)
	if span.IsRecording() {
		span.SetAttributes(attribute.Int("node.item_count", len(output)))
		if err != nil {
			span.SetStatus(codes.Error, "node failed")
		}
		recordAIUsage(span, node, output)
	}
	return output, err
}

// Only copy the model and numeric usage, never the prompt or generated text.
func recordAIUsage(span trace.Span, node *model.Node, items []model.DataItem) {
	var provider, inKey, outKey string
	switch node.Type {
	case "n8n-nodes-base.openAi", "@n8n/n8n-nodes-langchain.openAi":
		provider, inKey, outKey = "openai", "prompt_tokens", "completion_tokens"
	case "n8n-nodes-base.anthropic", "@n8n/n8n-nodes-langchain.anthropic":
		provider, inKey, outKey = "anthropic", "input_tokens", "output_tokens"
	default:
		return
	}
	span.SetAttributes(attribute.String("gen_ai.operation.name", "chat"), attribute.String("gen_ai.provider.name", provider))
	name, _ := node.Parameters["model"].(string)
	if len(items) > 0 {
		if actual, ok := items[0].JSON["model"].(string); ok {
			name = actual
		}
	}
	if name != "" {
		span.SetAttributes(attribute.String("gen_ai.request.model", name))
	}
	for key, field := range map[string]string{inKey: "gen_ai.usage.input_tokens", outKey: "gen_ai.usage.output_tokens"} {
		var total int64
		found := false
		for _, item := range items {
			usage, _ := item.JSON["usage"].(map[string]interface{})
			if n, ok := usage[key].(float64); ok {
				total += int64(n)
				found = true
			}
		}
		if found {
			span.SetAttributes(attribute.Int64(field, total))
		}
	}
}
