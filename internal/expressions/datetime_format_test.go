package expressions

import (
	"strings"
	"testing"
	"time"
)

// The expected values are the output of Luxon 3.7.2 for the en-US locale.
func TestFormatLuxon(t *testing.T) {
	afternoon := "2024-03-05T14:07:09.045+05:30"
	midnight := "2024-12-30T00:00:00Z"
	sunday := "2021-01-03T12:30:00.500-03:30"

	tests := []struct {
		date, format, expected string
	}{
		{afternoon, "dd/MM/yyyy", "05/03/2024"},
		{afternoon, "yy y M MMM MMMM L LL LLL LLLL d", "24 2024 3 Mar March 3 03 Mar March 5"},
		{afternoon, "E EEE EEEE c ccc cccc", "2 Tue Tuesday 2 Tue Tuesday"},
		{afternoon, "H HH h hh m mm s ss a", "14 14 2 02 7 07 9 09 PM"},
		{afternoon, "S SSS u uu uuu", "45 045 045 04 0"},
		{afternoon, "Z ZZ ZZZ", "+5:30 +05:30 +0530"},
		{afternoon, "o ooo q qq W WW kk kkkk", "65 065 1 01 10 10 24 2024"},
		{afternoon, "X x", "1709627829 1709627829045"},
		{afternoon, "yyyyMMddHHmmssSSS", "20240305140709045"},
		{midnight, "H HH h hh a", "0 00 12 12 AM"},
		{midnight, "Z ZZ ZZZ", "+0 +00:00 +0000"},
		{midnight, "o q W WW kk kkkk", "365 4 1 01 25 2025"},
		{sunday, "E h a S Z", "7 12 PM 500 -3:30"},
		{sunday, "ooo WW kkkk", "003 53 2020"},

		{afternoon, "MMMM d, yyyy 'at' h:mm a", "March 5, 2024 at 2:07 PM"},
		{afternoon, "yyyy-MM-dd'T'HH:mm:ssZZ", "2024-03-05T14:07:09+05:30"},
		{afternoon, "''yy", "'24"},
		{afternoon, "h 'o''clock'", "2 oclock"},
		{afternoon, "'open yyyy", "open yyyy"},
		{afternoon, "YYYY yyyyy", "YYYY yyyyy"},
		{afternoon, "yyyy年M月d日", "2024年3月5日"},
		{afternoon, "", ""},
	}

	for _, test := range tests {
		t.Run(test.format, func(t *testing.T) {
			date, err := time.Parse(time.RFC3339, test.date)
			if err != nil {
				t.Fatal(err)
			}
			result, err := formatLuxon(date, test.format)
			if err != nil {
				t.Fatal(err)
			}
			if result != test.expected {
				t.Errorf("Expected %q, got %q", test.expected, result)
			}
		})
	}
}

func TestToFormatRejectsUnsupportedTokens(t *testing.T) {
	evaluator := NewGojaExpressionEvaluator(DefaultEvaluatorConfig())

	for _, token := range []string{"D", "tt", "T", "ffff", "z", "ZZZZ", "GG", "MMMMM"} {
		_, err := evaluator.EvaluateExpression("{{ $now.toFormat('yyyy "+token+"') }}", createTestContext(nil))
		if err == nil || !strings.Contains(err.Error(), `does not support the token "`+token+`"`) {
			t.Errorf("Expected an error that names %s, got %v", token, err)
		}
	}
}
