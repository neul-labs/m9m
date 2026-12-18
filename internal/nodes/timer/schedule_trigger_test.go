package timer

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func rule(intervals ...map[string]interface{}) map[string]interface{} {
	list := make([]interface{}, len(intervals))
	for i, iv := range intervals {
		list[i] = iv
	}
	return map[string]interface{}{"rule": map[string]interface{}{"interval": list}}
}

func TestScheduleTriggerCronExpressions(t *testing.T) {
	cases := []struct {
		iv   map[string]interface{}
		want string
	}{
		{map[string]interface{}{}, "0 0 0 * * *"},
		{map[string]interface{}{"field": "seconds", "secondsInterval": float64(30)}, "*/30 * * * * *"},
		{map[string]interface{}{"field": "minutes", "minutesInterval": float64(5)}, "0 */5 * * * *"},
		{map[string]interface{}{"field": "minutes"}, "0 * * * * *"},
		{map[string]interface{}{"field": "hours", "hoursInterval": float64(2), "triggerAtMinute": float64(15)}, "0 15 */2 * * *"},
		{map[string]interface{}{"field": "days", "triggerAtHour": float64(9), "triggerAtMinute": float64(30)}, "0 30 9 * * *"},
		{map[string]interface{}{"field": "weeks", "triggerAtDay": []interface{}{float64(1), float64(5)}, "triggerAtHour": float64(8)}, "0 0 8 * * 1,5"},
		{map[string]interface{}{"field": "months", "monthsInterval": float64(3), "triggerAtDayOfMonth": float64(15), "triggerAtHour": float64(6)}, "0 0 6 15 */3 *"},
		{map[string]interface{}{"field": "cronExpression", "expression": "0 9 * * 1-5"}, "0 9 * * 1-5"},
	}
	for _, c := range cases {
		got, err := ScheduleTriggerCronExpressions(rule(c.iv))
		require.NoError(t, err, c.iv)
		assert.Equal(t, []string{c.want}, got, c.iv)
	}
	got, err := ScheduleTriggerCronExpressions(map[string]interface{}{})
	require.NoError(t, err)
	assert.Equal(t, []string{"0 0 0 * * *"}, got)

	_, err = ScheduleTriggerCronExpressions(rule(map[string]interface{}{"field": "weeks", "weeksInterval": float64(2)}))
	assert.Error(t, err)
	_, err = ScheduleTriggerCronExpressions(rule(map[string]interface{}{"field": "cronExpression", "expression": "nope"}))
	assert.Error(t, err)
	_, err = ScheduleTriggerCronExpressions(rule(map[string]interface{}{"field": "hours", "triggerAtMinute": float64(75)}))
	assert.Error(t, err)
}

func TestScheduleTriggerOutput(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)
	out := ScheduleTriggerOutput(time.Date(2024, 5, 17, 11, 0, 0, 0, loc))
	assert.Equal(t, "2024-05-17T11:00:00.000+02:00", out["timestamp"])
	assert.Equal(t, "May 17th 2024, 11:00:00 am", out["Readable date"])
	assert.Equal(t, "Friday", out["Day of week"])
	assert.Equal(t, "Europe/Berlin (UTC+02:00)", out["Timezone"])
	assert.Equal(t, "00", out["Minute"])
}
