package expressions

import (
	"testing"

	"github.com/neul-labs/m9m/internal/model"
)

// benchmarkSink keeps the compiler from optimizing the evaluation away.
var benchmarkSink interface{}

func BenchmarkEvaluateExpression(b *testing.B) {
	benchmarks := []struct {
		name       string
		expression string
	}{
		{"PropertyAccess", "{{ $json.name }}"},
		{"StringMethodChain", "{{ $json.name.trim().toUpperCase().split(' ')[0] }}"},
		{"Arithmetic", "{{ $json.age * 2 + 8 }}"},
		{"ArrayMapFilter", "{{ $json.scores.map(s => s * 2).filter(s => s > 100) }}"},
		{"NestedFunctions", "{{ upper(first(split(trim('  john doe  '), ' '))) }}"},
	}

	context := &ExpressionContext{
		ActiveNodeName: "benchmark-node",
		Mode:           ModeManual,
		AdditionalKeys: &AdditionalKeys{
			ExecutionId: "benchmark",
		},
		Workflow: &model.Workflow{
			ID:   "benchmark-workflow",
			Name: "Benchmark Workflow",
		},
		ConnectionInputData: []model.DataItem{
			{JSON: map[string]interface{}{
				"name":   "John Doe",
				"age":    25,
				"scores": []interface{}{10, 40, 60, 80, 100},
			}},
		},
	}

	for _, bm := range benchmarks {
		b.Run(bm.name, func(b *testing.B) {
			evaluator := NewGojaExpressionEvaluator(DefaultEvaluatorConfig())
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				result, err := evaluator.EvaluateExpression(bm.expression, context)
				if err != nil {
					b.Fatal(err)
				}
				benchmarkSink = result
			}
		})
	}
}
