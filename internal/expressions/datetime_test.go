package expressions

import (
	"testing"
	"time"

	"github.com/neul-labs/m9m/internal/model"
)

func TestDateTimeExpressions(t *testing.T) {
	evaluator := NewGojaExpressionEvaluator(DefaultEvaluatorConfig())

	tests := []struct {
		expression string
		expected   interface{}
	}{
		{"{{ DateTime.fromISO('2024-03-05T14:07:09Z') }}", "2024-03-05T14:07:09.000Z"},
		{"{{ DateTime.fromISO('2024-03-05T14:07:09.123+05:00').toISO() }}", "2024-03-05T14:07:09.123+05:00"},
		{"{{ DateTime.fromISO('2024-03-05T14:07:09.123Z').toMillis() }}", 1709647629123},
		{"{{ DateTime.fromISO('2024-03-05').toFormat('yyyy-MM-dd') }}", "2024-03-05"},
		{"{{ DateTime.fromISO('2024-03-05T14:07').toFormat('yyyy-MM-dd HH:mm:ss') }}", "2024-03-05 14:07:00"},
		{"{{ DateTime.fromISO('2024-03-05T14:07:09Z').toFormat('dd/MM/yyyy') }}", "05/03/2024"},
		{"{{ DateTime.fromISO('2024-03-05') < DateTime.now() }}", true},
		{"{{ JSON.stringify({at: DateTime.fromISO('2024-03-05T14:07:09Z')}) }}", `{"at":"2024-03-05T14:07:09.000Z"}`},
		{"{{ formatDate(DateTime.fromISO('2024-03-05'), 'yyyy') }}", "2024"},
		{"{{ toDate(DateTime.fromISO('2024-03-05T14:07:09.123Z')) }}", 1709647629123},
		{"{{ $now.toMillis() >= $today.toMillis() }}", true},
		{"at {{ DateTime.fromISO('2024-03-05T14:07:09Z') }}", "at 2024-03-05T14:07:09.000Z"},
	}

	for _, test := range tests {
		t.Run(test.expression, func(t *testing.T) {
			result, err := evaluator.EvaluateExpression(test.expression, createTestContext(nil))
			if err != nil {
				t.Fatalf("Expression failed: %v", err)
			}
			if !deepEqual(result, test.expected) {
				t.Errorf("Expected %v, got %v", test.expected, result)
			}
		})
	}
}

func TestNowUsesWorkflowTimezone(t *testing.T) {
	evaluator := NewGojaExpressionEvaluator(DefaultEvaluatorConfig())
	location, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	context := createTestContext(nil)
	context.Workflow = &model.Workflow{Settings: &model.WorkflowSettings{Timezone: "Asia/Kolkata"}}

	before := time.Now().Truncate(time.Millisecond)
	now := evaluateTime(t, evaluator, "{{ $now }}", context)
	if now.Before(before) || now.After(time.Now()) {
		t.Errorf("$now is not the current time: %v", now)
	}
	if _, offset := now.Zone(); offset != 19800 {
		t.Errorf("$now has offset %d, expected 19800", offset)
	}

	today := evaluateTime(t, evaluator, "{{ $today }}", context)
	if expected := startOfDay(time.Now().In(location)); !today.Equal(expected) {
		t.Errorf("Expected $today to be %v, got %v", expected, today)
	}
}

func evaluateTime(t *testing.T, evaluator *GojaExpressionEvaluator, expression string, context *ExpressionContext) time.Time {
	t.Helper()

	result, err := evaluator.EvaluateExpression(expression, context)
	if err != nil {
		t.Fatalf("%s failed: %v", expression, err)
	}
	value, ok := result.(string)
	if !ok {
		t.Fatalf("Expected %s to be a string, got %T", expression, result)
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}
