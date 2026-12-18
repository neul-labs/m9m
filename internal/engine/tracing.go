package engine

import (
	"context"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/pkg/observability"
)

// startWorkflowSpan starts the `workflow.run {name}` span for an execution.
//
// The engine does not own execution ids: callers that persist executions
// should put theirs on ctx with observability.WithExecutionID. When none is
// set, a fresh UUID is generated and placed on the returned ctx so that node
// and LLM spans share it as gen_ai.conversation.id.
//
// The span is a no-op unless a tracer provider is installed
// (observability.SetupTracing).
func startWorkflowSpan(ctx context.Context, workflow *model.Workflow) (context.Context, trace.Span) {
	execID := observability.ExecutionIDFromContext(ctx)
	if execID == "" {
		execID = uuid.NewString()
		ctx = observability.WithExecutionID(ctx, execID)
	}
	return observability.StartWorkflowRun(ctx, workflow.ID, workflow.Name, execID)
}

// endWorkflowSpan ends the run span, recording either the returned error or
// the result-level error.
func endWorkflowSpan(span trace.Span, result *ExecutionResult, err error) {
	if err == nil && result != nil {
		err = result.Error
	}
	observability.EndSpan(span, err)
}
