package timer

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// ScheduleCronParser parses the cron specs returned by
// ScheduleTriggerCronExpressions: robfig/cron v3 syntax with an optional
// leading seconds field (6 fields = "sec min hour dom month dow", 5 fields
// = "min hour dom month dow"), plus descriptors such as @daily.
var ScheduleCronParser = cron.NewParser(cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// ScheduleTriggerCronExpressions translates the rule of an n8n Schedule
// Trigger (n8n-nodes-base.scheduleTrigger, typeVersions 1 to 1.2) into
// cron specs, one per rule.interval[] entry.
//
// Dialect: every spec has six fields, "sec min hour dom month dow"
// (robfig/cron v3 with cron.SecondOptional; parse with ScheduleCronParser).
// Day-of-week is 0-6 with 0 = Sunday. A user-written cronExpression rule is
// passed through unchanged, so it may have five or six fields, as n8n
// accepts both. Specs are evaluated in the workflow's timezone, which the
// scheduler supplies.
//
// Translation (n8n field -> spec):
//
//	seconds        {secondsInterval s}                      -> "*/s * * * * *"
//	minutes        {minutesInterval m}                      -> "0 */m * * * *"
//	hours          {hoursInterval h, triggerAtMinute M}     -> "0 M */h * * *"
//	days           {daysInterval d, triggerAtHour H, M}     -> "0 M H */d * *"
//	weeks          {weeksInterval 1, triggerAtDay [..], H, M} -> "0 M H * * d1,d2"
//	months         {monthsInterval n, triggerAtDayOfMonth D, H, M} -> "0 M H D */n *"
//	cronExpression {expression}                             -> expression
//
// An interval of 1 is written as "*". n8n's weeksInterval > 1 (every N
// weeks) cannot be expressed in cron and is rejected with an error rather
// than silently scheduled weekly. n8n picks a random second (and, for
// minutes, a random offset) to spread load; m9m uses second 0. An empty
// rule means n8n's default: every day at midnight.
func ScheduleTriggerCronExpressions(params map[string]interface{}) ([]string, error) {
	var intervals []interface{}
	if rule, ok := params["rule"].(map[string]interface{}); ok {
		intervals, _ = rule["interval"].([]interface{})
	}
	if len(intervals) == 0 {
		intervals = []interface{}{map[string]interface{}{}}
	}
	specs := make([]string, 0, len(intervals))
	for i, raw := range intervals {
		iv, _ := raw.(map[string]interface{})
		if iv == nil {
			iv = map[string]interface{}{}
		}
		spec, err := intervalToCron(iv)
		if err != nil {
			return nil, fmt.Errorf("schedule rule %d: %w", i+1, err)
		}
		if _, err := ScheduleCronParser.Parse(spec); err != nil {
			return nil, fmt.Errorf("schedule rule %d: invalid cron expression %q: %v", i+1, spec, err)
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func intervalToCron(iv map[string]interface{}) (string, error) {
	field := "days"
	if f, ok := iv["field"].(string); ok && f != "" {
		field = f
	}
	every := func(key string, max int) (string, error) {
		n, err := schedInt(iv[key], 1)
		if err != nil {
			return "", fmt.Errorf("%s: %v", key, err)
		}
		if n < 1 || (max > 0 && n > max) {
			return "", fmt.Errorf("%s must be between 1 and %d, got %d", key, max, n)
		}
		if n == 1 {
			return "*", nil
		}
		return "*/" + strconv.Itoa(n), nil
	}
	at := func(key string, def, min, max int) (int, error) {
		n, err := schedInt(iv[key], def)
		if err != nil {
			return 0, fmt.Errorf("%s: %v", key, err)
		}
		if n < min || n > max {
			return 0, fmt.Errorf("%s must be between %d and %d, got %d", key, min, max, n)
		}
		return n, nil
	}
	minuteHour := func() (int, int, error) {
		m, err := at("triggerAtMinute", 0, 0, 59)
		if err != nil {
			return 0, 0, err
		}
		h, err := at("triggerAtHour", 0, 0, 23)
		return m, h, err
	}

	switch field {
	case "seconds":
		s, err := every("secondsInterval", 59)
		if err != nil {
			return "", err
		}
		return s + " * * * * *", nil
	case "minutes":
		m, err := every("minutesInterval", 59)
		if err != nil {
			return "", err
		}
		return "0 " + m + " * * * *", nil
	case "hours":
		h, err := every("hoursInterval", 23)
		if err != nil {
			return "", err
		}
		m, err := at("triggerAtMinute", 0, 0, 59)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("0 %d %s * * *", m, h), nil
	case "days":
		d, err := every("daysInterval", 31)
		if err != nil {
			return "", err
		}
		m, h, err := minuteHour()
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("0 %d %d %s * *", m, h, d), nil
	case "weeks":
		w, err := schedInt(iv["weeksInterval"], 1)
		if err != nil {
			return "", fmt.Errorf("weeksInterval: %v", err)
		}
		if w != 1 {
			return "", fmt.Errorf("weeksInterval %d is not supported: only weekly (1) schedules can be expressed as cron; use a cronExpression rule instead", w)
		}
		m, h, err := minuteHour()
		if err != nil {
			return "", err
		}
		days := []string{}
		switch v := iv["triggerAtDay"].(type) {
		case nil:
			days = []string{"0"}
		case []interface{}:
			for _, d := range v {
				n, err := schedInt(d, 0)
				if err != nil || n < 0 || n > 7 {
					return "", fmt.Errorf("triggerAtDay: invalid day %v", d)
				}
				days = append(days, strconv.Itoa(n%7))
			}
		default:
			n, err := schedInt(v, 0)
			if err != nil || n < 0 || n > 7 {
				return "", fmt.Errorf("triggerAtDay: invalid day %v", v)
			}
			days = []string{strconv.Itoa(n % 7)}
		}
		if len(days) == 0 {
			days = []string{"0"}
		}
		return fmt.Sprintf("0 %d %d * * %s", m, h, strings.Join(days, ",")), nil
	case "months":
		mo, err := every("monthsInterval", 12)
		if err != nil {
			return "", err
		}
		dom, err := at("triggerAtDayOfMonth", 1, 1, 31)
		if err != nil {
			return "", err
		}
		m, h, err := minuteHour()
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("0 %d %d %d %s *", m, h, dom, mo), nil
	case "cronExpression":
		expr, _ := iv["expression"].(string)
		expr = strings.TrimSpace(strings.TrimPrefix(expr, "="))
		if expr == "" {
			return "", fmt.Errorf("cron expression is empty")
		}
		return expr, nil
	}
	return "", fmt.Errorf("unknown schedule interval field %q", field)
}

func schedInt(v interface{}, def int) (int, error) {
	switch x := v.(type) {
	case nil:
		return def, nil
	case float64:
		if x != math.Trunc(x) {
			return 0, fmt.Errorf("%v is not a whole number", x)
		}
		return int(x), nil
	case int:
		return x, nil
	case int64:
		return int(x), nil
	case string:
		if strings.TrimSpace(x) == "" {
			return def, nil
		}
		return strconv.Atoi(strings.TrimSpace(x))
	}
	return 0, fmt.Errorf("unexpected value %v", v)
}

// ScheduleTriggerNode implements n8n's Schedule Trigger
// (n8n-nodes-base.scheduleTrigger). The scheduler decides when to run it
// (see ScheduleTriggerCronExpressions); when executed it emits one item
// with n8n's timestamp fields.
type ScheduleTriggerNode struct {
	*base.BaseNode
	// Now returns the trigger time; tests override it.
	Now func() time.Time
}

// NewScheduleTriggerNode creates a Schedule Trigger node.
func NewScheduleTriggerNode() *ScheduleTriggerNode {
	return &ScheduleTriggerNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "Schedule Trigger",
			Description: "Triggers the workflow on a schedule",
			Category:    "Triggers",
		}),
		Now: time.Now,
	}
}

// ValidateParameters checks that the rule translates to cron.
func (n *ScheduleTriggerNode) ValidateParameters(params map[string]interface{}) error {
	_, err := ScheduleTriggerCronExpressions(params)
	return err
}

// Execute emits one item describing the trigger time, shaped like n8n's:
// timestamp, "Readable date", "Readable time", "Day of week", Year, Month,
// "Day of month", Hour, Minute, Second, Timezone. The timezone is the
// process's local zone (TZ), or the GENERIC_TIMEZONE env var if set.
func (n *ScheduleTriggerNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	now := n.Now()
	loc := now.Location()
	if tz := strings.TrimSpace(getenv("GENERIC_TIMEZONE")); tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	return []model.DataItem{{JSON: ScheduleTriggerOutput(now.In(loc))}}, nil
}

// ScheduleTriggerOutput builds n8n's Schedule Trigger output for t.
func ScheduleTriggerOutput(t time.Time) map[string]interface{} {
	name := t.Location().String()
	if name == "Local" {
		name, _ = t.Zone()
	}
	hour12 := t.Hour() % 12
	if hour12 == 0 {
		hour12 = 12
	}
	ampm := "am"
	if t.Hour() >= 12 {
		ampm = "pm"
	}
	readableTime := fmt.Sprintf("%d:%02d:%02d %s", hour12, t.Minute(), t.Second(), ampm)
	return map[string]interface{}{
		"timestamp":     t.Format("2006-01-02T15:04:05.000-07:00"),
		"Readable date": fmt.Sprintf("%s %s %d, %s", t.Month().String(), ordinal(t.Day()), t.Year(), readableTime),
		"Readable time": readableTime,
		"Day of week":   t.Weekday().String(),
		"Year":          strconv.Itoa(t.Year()),
		"Month":         t.Month().String(),
		"Day of month":  fmt.Sprintf("%02d", t.Day()),
		"Hour":          fmt.Sprintf("%02d", t.Hour()),
		"Minute":        fmt.Sprintf("%02d", t.Minute()),
		"Second":        fmt.Sprintf("%02d", t.Second()),
		"Timezone":      fmt.Sprintf("%s (UTC%s)", name, t.Format("-07:00")),
	}
}

func ordinal(d int) string {
	suffix := "th"
	if d%100 < 11 || d%100 > 13 {
		switch d % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(d) + suffix
}
