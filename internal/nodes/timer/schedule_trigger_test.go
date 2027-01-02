package timer

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func rules(t *testing.T, intervals ...interface{}) []ScheduleRule {
	t.Helper()
	got, err := ScheduleRules(map[string]interface{}{
		"rule": map[string]interface{}{"interval": intervals},
	})
	require.NoError(t, err)
	return got
}

func TestScheduleRules_N8nIntervals(t *testing.T) {
	cases := []struct {
		name     string
		item     map[string]interface{}
		cron     string
		interval int
	}{
		{"empty item is daily at midnight", map[string]interface{}{}, "0 0 0 * * *", 1},
		{"seconds default", map[string]interface{}{"field": "seconds"}, "*/30 * * * * *", 1},
		{"minutes default", map[string]interface{}{"field": "minutes"}, "0 */5 * * * *", 1},
		{"minutes", map[string]interface{}{"field": "minutes", "minutesInterval": float64(15)}, "0 */15 * * * *", 1},
		{"hours", map[string]interface{}{"field": "hours", "hoursInterval": float64(2), "triggerAtMinute": float64(30)}, "0 30 */2 * * *", 1},
		{"days", map[string]interface{}{"field": "days", "daysInterval": float64(3), "triggerAtHour": float64(9)}, "0 0 9 * * *", 3},
		{"weeks default day", map[string]interface{}{"field": "weeks"}, "0 0 0 * * 0", 1},
		{"weeks", map[string]interface{}{"field": "weeks", "triggerAtDay": []interface{}{float64(1), float64(3)}, "triggerAtHour": float64(9), "triggerAtMinute": float64(15)}, "0 15 9 * * 1,3", 1},
		{"weeks with no days", map[string]interface{}{"field": "weeks", "triggerAtDay": []interface{}{}}, "0 0 0 * * *", 1},
		{"months", map[string]interface{}{"field": "months", "monthsInterval": float64(2), "triggerAtDayOfMonth": float64(15), "triggerAtHour": float64(6)}, "0 0 6 15 */2 *", 1},
		{"cron, five fields", map[string]interface{}{"field": "cronExpression", "expression": "0 9 * * 1-5"}, "0 9 * * 1-5", 1},
		{"cron, six fields", map[string]interface{}{"field": "cronExpression", "expression": "30 0 9 * * *"}, "30 0 9 * * *", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rules(t, tc.item)
			require.Len(t, got, 1)
			assert.Equal(t, tc.cron, got[0].Cron)
			assert.Equal(t, tc.interval, got[0].Interval)
		})
	}
}

func TestScheduleRules_DefaultsWhenRuleOmitted(t *testing.T) {
	got, err := ScheduleRules(map[string]interface{}{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "days", got[0].Field)
	assert.Equal(t, "0 0 0 * * *", got[0].Cron)
}

func TestScheduleRules_Invalid(t *testing.T) {
	bad := []map[string]interface{}{
		{"field": "fortnights"},
		{"field": "cronExpression"},
		{"field": "cronExpression", "expression": "not a cron"},
		{"field": "minutes", "minutesInterval": float64(0)},
		{"field": "minutes", "minutesInterval": 1.5},
		{"field": "days", "triggerAtHour": float64(24)},
		{"field": "weeks", "triggerAtDay": []interface{}{float64(7)}},
		{"field": "months", "triggerAtDayOfMonth": float64(32)},
	}
	node := NewScheduleTriggerNode()
	for _, item := range bad {
		params := map[string]interface{}{"rule": map[string]interface{}{"interval": []interface{}{item}}}
		assert.Error(t, node.ValidateParameters(params), "%v", item)
	}
	assert.Error(t, node.ValidateParameters(nil))
	assert.Error(t, node.ValidateParameters(map[string]interface{}{"rule": "daily"}))
	assert.Error(t, node.ValidateParameters(map[string]interface{}{"rule": map[string]interface{}{"interval": []interface{}{}}}))
}

func TestScheduleTrigger_ExecuteOutputsN8nFields(t *testing.T) {
	node := NewScheduleTriggerNode()
	node.now = func() time.Time { return time.Date(2026, 12, 21, 9, 5, 7, 0, time.UTC) }

	out, err := node.Execute(nil, map[string]interface{}{})
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, map[string]interface{}{
		"timestamp":     "2026-12-21T09:05:07.000+00:00",
		"Readable date": "December 21st 2026, 9:05:07 am",
		"Readable time": "9:05:07 am",
		"Day of week":   "Monday",
		"Year":          "2026",
		"Month":         "December",
		"Day of month":  "21",
		"Hour":          "09",
		"Minute":        "05",
		"Second":        "07",
		"Timezone":      "UTC (UTC+00:00)",
	}, out[0].JSON)
}

func TestOrdinal(t *testing.T) {
	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 22: "22nd", 23: "23rd", 31: "31st"} {
		assert.Equal(t, want, ordinal(n))
	}
}
