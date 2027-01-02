package expressions

import (
	"strings"
	"testing"
	"time"
)

// The expected values are the output of Luxon 3.7.2 for the en-US locale, which
// is what n8n produces for the same format string.
func TestFormatDateUsesLuxonTokens(t *testing.T) {
	evaluator := NewGojaExpressionEvaluator(DefaultEvaluatorConfig())

	tests := []struct {
		expression string
		expected   string
	}{
		// The format used in examples/README.md. It used to come back as
		// "03M 05, 2024", because only MM was replaced and the third M was left.
		{"{{ formatDate('2024-03-05T14:07:09Z', 'MMM dd, yyyy') }}", "Mar 05, 2024"},
		{"{{ formatDate('2024-03-05T14:07:09Z', 'MMMM') }}", "March"},
		{"{{ formatDate('2024-03-05T14:07:09Z', 'd/M/yyyy') }}", "5/3/2024"},
		{"{{ formatDate('2024-03-05T14:07:09Z', 'yy') }}", "24"},
		{"{{ formatDate('2024-03-05T14:07:09Z', 'h:mm a') }}", "2:07 PM"},
		{"{{ formatDate('2024-03-05T14:07:09Z', 'EEE') }}", "Tue"},
		{"{{ formatDate('2024-03-05T14:07:09Z', 'HH:mm:ss.SSS') }}", "14:07:09.000"},

		// Formats that already worked keep working.
		{"{{ formatDate('2024-03-05T14:07:09Z', 'yyyy-MM-dd') }}", "2024-03-05"},
		{"{{ formatDate('2024-03-05T14:07:09Z', 'yyyy-MM-dd HH:mm:ss') }}", "2024-03-05 14:07:09"},

		// Text in single quotes is copied, as in Luxon, so a literal T or a word
		// in the middle of a format needs quoting.
		{`{{ formatDate('2024-03-05T14:07:09Z', "yyyy-MM-dd'T'HH:mm:ss") }}`, "2024-03-05T14:07:09"},

		// A DateTime argument, and the dateFormat alias, take the same formats.
		{"{{ formatDate(DateTime.fromISO('2024-03-05'), 'MMM dd, yyyy') }}", "Mar 05, 2024"},
		{"{{ dateFormat('2024-03-05T14:07:09Z', 'MMM dd, yyyy') }}", "Mar 05, 2024"},
	}

	for _, test := range tests {
		t.Run(test.expression, func(t *testing.T) {
			result, err := evaluator.EvaluateExpression(test.expression, createTestContext(nil))
			if err != nil {
				t.Fatalf("Expression failed: %v", err)
			}
			if result != test.expected {
				t.Errorf("Expected %q, got %v", test.expected, result)
			}
		})
	}
}

// A token that depends on a locale is refused instead of being copied into the
// result, and the error names formatDate rather than toFormat.
func TestFormatDateRejectsUnsupportedTokens(t *testing.T) {
	evaluator := NewGojaExpressionEvaluator(DefaultEvaluatorConfig())

	for _, token := range []string{"D", "T", "tt", "z", "GG", "MMMMM"} {
		_, err := evaluator.EvaluateExpression("{{ formatDate('2024-03-05T14:07:09Z', 'yyyy "+token+"') }}", createTestContext(nil))
		if err == nil {
			t.Errorf("Expected an error for the token %s", token)
			continue
		}
		if !strings.Contains(err.Error(), `does not support the token "`+token+`"`) {
			t.Errorf("Expected an error that names %s, got %v", token, err)
		}
		if !strings.Contains(err.Error(), "formatDate") {
			t.Errorf("Expected the error to name formatDate, got %v", err)
		}
	}
}

// A JavaScript timestamp keeps its milliseconds, so SSS is not always 000. The
// expected value is built in the test's own time zone, since time.UnixMilli
// returns a time in the server's zone.
func TestFormatDateKeepsMillisecondsFromTimestamp(t *testing.T) {
	evaluator := NewGojaExpressionEvaluator(DefaultEvaluatorConfig())

	result, err := evaluator.EvaluateExpression("{{ formatDate(1709647629123, 'HH:mm:ss.SSS') }}", createTestContext(nil))
	if err != nil {
		t.Fatalf("Expression failed: %v", err)
	}
	expected := time.UnixMilli(1709647629123).Format("15:04:05.000")
	if result != expected {
		t.Errorf("Expected %q, got %v", expected, result)
	}
}
