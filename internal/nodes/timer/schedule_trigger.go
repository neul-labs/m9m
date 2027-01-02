package timer

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// ScheduleTriggerNode implements n8n's Schedule Trigger node
// (n8n-nodes-base.scheduleTrigger, typeVersion 1 to 1.2), which replaced the
// Cron node in current n8n exports.
//
// Its parameters have n8n's shape:
//
//	"rule": {"interval": [
//	  {"field": "cronExpression", "expression": "0 9 * * 1-5"},
//	  {"field": "minutes", "minutesInterval": 15},
//	  {"field": "hours", "hoursInterval": 2, "triggerAtMinute": 30},
//	  {"field": "days", "daysInterval": 1, "triggerAtHour": 9, "triggerAtMinute": 0},
//	  {"field": "weeks", "weeksInterval": 1, "triggerAtDay": [1, 3], "triggerAtHour": 9},
//	  {"field": "months", "monthsInterval": 1, "triggerAtDayOfMonth": 1, "triggerAtHour": 9},
//	  {"field": "seconds", "secondsInterval": 30}
//	]}
//
// n8n omits parameters that have their default value from exports, so an
// empty rule item ({}) means "every day at midnight".
type ScheduleTriggerNode struct {
	*base.BaseNode
	now func() time.Time
}

// ScheduleRule is one interval of a Schedule Trigger, as a cron expression
// with a seconds field.
type ScheduleRule struct {
	// Field is the n8n interval kind: seconds, minutes, hours, days, weeks,
	// months or cronExpression.
	Field string
	// Cron is a six-field cron expression (seconds first), or the
	// expression as written for Field == "cronExpression".
	Cron string
	// Interval is daysInterval or weeksInterval. Cron cannot express
	// "every N days/weeks", so like n8n the expression fires every day (or
	// every selected weekday) and a scheduler must skip runs until Interval
	// days/weeks have passed. It is 1 for every other field.
	Interval int
}

// scheduleCronParser accepts n8n's cron expressions: five fields, or six
// with a leading seconds field.
var scheduleCronParser = cron.NewParser(
	cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
)

// NewScheduleTriggerNode creates a new Schedule Trigger node.
func NewScheduleTriggerNode() *ScheduleTriggerNode {
	description := base.NodeDescription{
		Name:        "Schedule Trigger",
		Description: "Triggers the workflow on a schedule (n8n Schedule Trigger)",
		Category:    "Triggers",
	}
	return &ScheduleTriggerNode{
		BaseNode: base.NewBaseNode(description),
		now:      time.Now,
	}
}

// Description returns the node description.
func (s *ScheduleTriggerNode) Description() base.NodeDescription {
	return s.BaseNode.Description()
}

// ValidateParameters checks that every rule interval can be turned into a
// valid cron expression.
func (s *ScheduleTriggerNode) ValidateParameters(params map[string]interface{}) error {
	if _, err := ScheduleRules(params); err != nil {
		return s.CreateError(err.Error(), nil)
	}
	return nil
}

// Execute emits one item describing the trigger time, with the same keys as
// n8n's Schedule Trigger output. Times are in UTC.
func (s *ScheduleTriggerNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if _, err := ScheduleRules(nodeParams); err != nil {
		return nil, s.CreateError(err.Error(), nil)
	}
	t := s.now().UTC()
	return []model.DataItem{{JSON: scheduleOutput(t)}}, nil
}

func scheduleOutput(t time.Time) map[string]interface{} {
	return map[string]interface{}{
		"timestamp":     t.Format("2006-01-02T15:04:05.000-07:00"),
		"Readable date": t.Format("January ") + ordinal(t.Day()) + t.Format(" 2006, 3:04:05 pm"),
		"Readable time": t.Format("3:04:05 pm"),
		"Day of week":   t.Format("Monday"),
		"Year":          t.Format("2006"),
		"Month":         t.Format("January"),
		"Day of month":  t.Format("02"),
		"Hour":          t.Format("15"),
		"Minute":        t.Format("04"),
		"Second":        t.Format("05"),
		"Timezone":      "UTC (UTC+00:00)",
	}
}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

// ScheduleRules converts Schedule Trigger parameters into cron rules,
// applying n8n's defaults for omitted values. Where n8n picks a random
// second (and, if unset, minute or hour) to spread load, m9m uses 0 so the
// schedule is predictable.
func ScheduleRules(params map[string]interface{}) ([]ScheduleRule, error) {
	if params == nil {
		return nil, fmt.Errorf("parameters cannot be nil")
	}

	// n8n's default when "rule" is omitted entirely: one daily interval.
	intervals := []interface{}{map[string]interface{}{}}
	if rawRule, ok := params["rule"]; ok {
		rule, ok := rawRule.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("rule must be an object with an interval list")
		}
		if rawIntervals, ok := rule["interval"]; ok {
			intervals, ok = rawIntervals.([]interface{})
			if !ok {
				return nil, fmt.Errorf("rule.interval must be a list")
			}
		}
	}
	if len(intervals) == 0 {
		return nil, fmt.Errorf("rule.interval must have at least one entry")
	}

	rules := make([]ScheduleRule, 0, len(intervals))
	for i, raw := range intervals {
		item, ok := raw.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("rule.interval[%d] must be an object", i)
		}
		r, err := scheduleRule(item)
		if err != nil {
			return nil, fmt.Errorf("rule.interval[%d]: %w", i, err)
		}
		if _, err := scheduleCronParser.Parse(r.Cron); err != nil {
			return nil, fmt.Errorf("rule.interval[%d]: invalid cron expression %q: %v", i, r.Cron, err)
		}
		rules = append(rules, r)
	}
	return rules, nil
}

func scheduleRule(item map[string]interface{}) (ScheduleRule, error) {
	field := "days"
	if v, ok := item["field"]; ok {
		s, ok := v.(string)
		if !ok {
			return ScheduleRule{}, fmt.Errorf("field must be a string")
		}
		field = s
	}

	num := func(key string, def, min, max int) (int, error) {
		v, ok := item[key]
		if !ok {
			return def, nil
		}
		n, ok := toInt(v)
		if !ok || n < min || n > max {
			return 0, fmt.Errorf("%s must be a whole number from %d to %d", key, min, max)
		}
		return n, nil
	}
	minuteAndHour := func() (int, int, error) {
		minute, err := num("triggerAtMinute", 0, 0, 59)
		if err != nil {
			return 0, 0, err
		}
		hour, err := num("triggerAtHour", 0, 0, 23)
		return minute, hour, err
	}

	switch field {
	case "cronExpression":
		expr, _ := item["expression"].(string)
		expr = strings.TrimSpace(expr)
		if expr == "" {
			return ScheduleRule{}, fmt.Errorf("expression is required for a cronExpression rule")
		}
		return ScheduleRule{Field: field, Cron: expr, Interval: 1}, nil

	case "seconds":
		n, err := num("secondsInterval", 30, 1, 59)
		if err != nil {
			return ScheduleRule{}, err
		}
		return ScheduleRule{Field: field, Cron: fmt.Sprintf("*/%d * * * * *", n), Interval: 1}, nil

	case "minutes":
		n, err := num("minutesInterval", 5, 1, 59)
		if err != nil {
			return ScheduleRule{}, err
		}
		return ScheduleRule{Field: field, Cron: fmt.Sprintf("0 */%d * * * *", n), Interval: 1}, nil

	case "hours":
		n, err := num("hoursInterval", 1, 1, 23)
		if err != nil {
			return ScheduleRule{}, err
		}
		minute, err := num("triggerAtMinute", 0, 0, 59)
		if err != nil {
			return ScheduleRule{}, err
		}
		return ScheduleRule{Field: field, Cron: fmt.Sprintf("0 %d */%d * * *", minute, n), Interval: 1}, nil

	case "days":
		n, err := num("daysInterval", 1, 1, 1000)
		if err != nil {
			return ScheduleRule{}, err
		}
		minute, hour, err := minuteAndHour()
		if err != nil {
			return ScheduleRule{}, err
		}
		return ScheduleRule{Field: field, Cron: fmt.Sprintf("0 %d %d * * *", minute, hour), Interval: n}, nil

	case "weeks":
		n, err := num("weeksInterval", 1, 1, 1000)
		if err != nil {
			return ScheduleRule{}, err
		}
		minute, hour, err := minuteAndHour()
		if err != nil {
			return ScheduleRule{}, err
		}
		days := "0"
		if v, ok := item["triggerAtDay"]; ok {
			list, ok := v.([]interface{})
			if !ok {
				return ScheduleRule{}, fmt.Errorf("triggerAtDay must be a list of weekdays (0 = Sunday)")
			}
			parts := make([]string, 0, len(list))
			for _, d := range list {
				day, ok := toInt(d)
				if !ok || day < 0 || day > 6 {
					return ScheduleRule{}, fmt.Errorf("triggerAtDay values must be weekdays from 0 (Sunday) to 6")
				}
				parts = append(parts, strconv.Itoa(day))
			}
			days = "*"
			if len(parts) > 0 {
				days = strings.Join(parts, ",")
			}
		}
		return ScheduleRule{Field: field, Cron: fmt.Sprintf("0 %d %d * * %s", minute, hour, days), Interval: n}, nil

	case "months":
		n, err := num("monthsInterval", 1, 1, 12)
		if err != nil {
			return ScheduleRule{}, err
		}
		minute, hour, err := minuteAndHour()
		if err != nil {
			return ScheduleRule{}, err
		}
		dom, err := num("triggerAtDayOfMonth", 1, 1, 31)
		if err != nil {
			return ScheduleRule{}, err
		}
		return ScheduleRule{Field: field, Cron: fmt.Sprintf("0 %d %d %d */%d *", minute, hour, dom, n), Interval: 1}, nil

	default:
		return ScheduleRule{}, fmt.Errorf("unsupported interval field %q", field)
	}
}

// toInt accepts the number forms JSON decoding and expressions produce.
func toInt(v interface{}) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n != float64(int(n)) {
			return 0, false
		}
		return int(n), true
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		return i, err == nil
	default:
		return 0, false
	}
}
