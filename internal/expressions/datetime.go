package expressions

import (
	"time"

	"github.com/dop251/goja"
)

// isoMillis is the format of Luxon's toISO().
const isoMillis = "2006-01-02T15:04:05.000Z07:00"

// newDateTime returns a JavaScript Date with the Luxon methods that m9m
// supports. Because it is a Date, comparison and arithmetic work as in Luxon.
func newDateTime(vm *goja.Runtime, t time.Time) goja.Value {
	dt, err := vm.New(vm.Get("Date"), vm.ToValue(t.UnixMilli()))
	if err != nil {
		panic(err)
	}

	toISO := func(goja.FunctionCall) goja.Value {
		return vm.ToValue(t.Format(isoMillis))
	}
	_ = dt.Set("toISO", toISO)
	_ = dt.Set("toString", toISO)
	_ = dt.Set("toJSON", toISO)
	_ = dt.Set("toMillis", func(goja.FunctionCall) goja.Value {
		return vm.ToValue(t.UnixMilli())
	})
	_ = dt.Set("toFormat", func(call goja.FunctionCall) goja.Value {
		// Simple format mapping (could be extended)
		switch call.Argument(0).String() {
		case "yyyy-MM-dd":
			return vm.ToValue(t.Format("2006-01-02"))
		case "yyyy-MM-dd HH:mm:ss":
			return vm.ToValue(t.Format("2006-01-02 15:04:05"))
		default:
			return vm.ToValue(t.Format(time.RFC3339))
		}
	})

	return dt
}

// parseISO parses an ISO 8601 date with an optional time and offset. Without an
// offset, the date is in the server's time zone.
func parseISO(value string) (time.Time, error) {
	layouts := []string{"2006-01-02", "2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02T15:04Z07:00"}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Parse(time.RFC3339, value)
}

// startOfDay returns midnight of the day of t, in the time zone of t.
func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// exportResult converts the result of an expression to a Go value. A DateTime
// becomes its ISO string, as in n8n.
func exportResult(value goja.Value) interface{} {
	if obj, ok := value.(*goja.Object); ok {
		if toISO, ok := goja.AssertFunction(obj.Get("toISO")); ok {
			if iso, err := toISO(obj); err == nil {
				return iso.Export()
			}
		}
	}
	return value.Export()
}
