package expressions

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// This file implements the subset of Luxon's DateTime that n8n expressions
// use: $now, $today, DateTime.now()/fromISO()/fromMillis()/fromFormat(),
// and string.toDateTime(). Objects carry a hidden __n8nDateTime marker so
// that a whole expression returning a DateTime resolves to its ISO string,
// as it does in n8n.

const dateTimeMarker = "__n8nDateTime"

// ResolveTimezone picks the zone for $now/$today: the workflow's
// settings.timezone, else GENERIC_TIMEZONE (n8n's instance setting), else
// the process's local zone.
func ResolveTimezone(workflowTZ string) *time.Location {
	for _, name := range []string{workflowTZ, os.Getenv("GENERIC_TIMEZONE")} {
		if name == "" || name == "DEFAULT" {
			continue
		}
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.Local
}

// luxonISO formats t as Luxon's toISO(): milliseconds and a numeric offset,
// "Z" for UTC.
func luxonISO(t time.Time) string {
	if t.Location() == time.UTC {
		return t.Format("2006-01-02T15:04:05.000Z")
	}
	return t.Format("2006-01-02T15:04:05.000-07:00")
}

var luxonUnits = map[string]string{
	"year": "years", "years": "years", "y": "years",
	"quarter": "quarters", "quarters": "quarters",
	"month": "months", "months": "months", "M": "months",
	"week": "weeks", "weeks": "weeks", "w": "weeks",
	"day": "days", "days": "days", "d": "days",
	"hour": "hours", "hours": "hours", "h": "hours",
	"minute": "minutes", "minutes": "minutes", "m": "minutes",
	"second": "seconds", "seconds": "seconds", "s": "seconds",
	"millisecond": "milliseconds", "milliseconds": "milliseconds", "ms": "milliseconds",
}

func normalizeUnit(u string) string {
	if n, ok := luxonUnits[u]; ok {
		return n
	}
	return luxonUnits[strings.ToLower(u)]
}

func addUnit(t time.Time, unit string, n float64) time.Time {
	whole := int(n)
	switch normalizeUnit(unit) {
	case "years":
		return t.AddDate(whole, 0, 0)
	case "quarters":
		return t.AddDate(0, 3*whole, 0)
	case "months":
		return t.AddDate(0, whole, 0)
	case "weeks":
		return t.AddDate(0, 0, 7*whole)
	case "days":
		return t.AddDate(0, 0, whole)
	case "hours":
		return t.Add(time.Duration(n * float64(time.Hour)))
	case "minutes":
		return t.Add(time.Duration(n * float64(time.Minute)))
	case "seconds":
		return t.Add(time.Duration(n * float64(time.Second)))
	case "milliseconds":
		return t.Add(time.Duration(n * float64(time.Millisecond)))
	}
	return t
}

func startOf(t time.Time, unit string) time.Time {
	y, mo, d := t.Date()
	loc := t.Location()
	switch normalizeUnit(unit) {
	case "years":
		return time.Date(y, 1, 1, 0, 0, 0, 0, loc)
	case "quarters":
		q := (int(mo)-1)/3*3 + 1
		return time.Date(y, time.Month(q), 1, 0, 0, 0, 0, loc)
	case "months":
		return time.Date(y, mo, 1, 0, 0, 0, 0, loc)
	case "weeks":
		wd := (int(t.Weekday()) + 6) % 7 // Monday = 0, as in Luxon
		return time.Date(y, mo, d-wd, 0, 0, 0, 0, loc)
	case "days":
		return time.Date(y, mo, d, 0, 0, 0, 0, loc)
	case "hours":
		return time.Date(y, mo, d, t.Hour(), 0, 0, 0, loc)
	case "minutes":
		return time.Date(y, mo, d, t.Hour(), t.Minute(), 0, 0, loc)
	case "seconds":
		return time.Date(y, mo, d, t.Hour(), t.Minute(), t.Second(), 0, loc)
	}
	return t
}

func endOf(t time.Time, unit string) time.Time {
	s := startOf(t, unit)
	next := addUnit(s, unit, 1)
	if normalizeUnit(unit) == "quarters" {
		next = s.AddDate(0, 3, 0)
	}
	return next.Add(-time.Millisecond)
}

// FormatLuxon formats t with a Luxon format string (yyyy-MM-dd HH:mm:ss,
// 'literal' text, EEEE, MMMM, a, ZZ, ...).
func FormatLuxon(t time.Time, format string) string {
	var b strings.Builder
	r := []rune(format)
	for i := 0; i < len(r); {
		c := r[i]
		if c == '\'' {
			j := i + 1
			for j < len(r) && r[j] != '\'' {
				j++
			}
			if j == i+1 && j < len(r) { // '' is a literal quote
				b.WriteRune('\'')
			} else {
				b.WriteString(string(r[i+1 : min(j, len(r))]))
			}
			i = j + 1
			continue
		}
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			b.WriteRune(c)
			i++
			continue
		}
		j := i
		for j < len(r) && r[j] == c {
			j++
		}
		b.WriteString(luxonToken(t, c, j-i))
		i = j
	}
	return b.String()
}

func pad(n, width int) string {
	s := strconv.Itoa(n)
	for len(s) < width {
		s = "0" + s
	}
	return s
}

func luxonToken(t time.Time, c rune, n int) string {
	switch c {
	case 'y':
		if n == 2 {
			return pad(t.Year()%100, 2)
		}
		return pad(t.Year(), n)
	case 'M', 'L':
		switch {
		case n >= 4:
			return t.Month().String()
		case n == 3:
			return t.Month().String()[:3]
		}
		return pad(int(t.Month()), n)
	case 'd':
		return pad(t.Day(), n)
	case 'E', 'c':
		switch {
		case n >= 4:
			return t.Weekday().String()
		case n == 3:
			return t.Weekday().String()[:3]
		}
		return strconv.Itoa((int(t.Weekday())+6)%7 + 1)
	case 'H':
		return pad(t.Hour(), n)
	case 'h':
		h := t.Hour() % 12
		if h == 0 {
			h = 12
		}
		return pad(h, n)
	case 'm':
		return pad(t.Minute(), n)
	case 's':
		return pad(t.Second(), n)
	case 'S':
		ms := t.Nanosecond() / int(time.Millisecond)
		if n >= 3 {
			return pad(ms, 3)
		}
		return strconv.Itoa(ms)
	case 'u':
		return pad(t.Nanosecond()/int(time.Millisecond), 3)
	case 'a':
		if t.Hour() < 12 {
			return "AM"
		}
		return "PM"
	case 'Z':
		switch n {
		case 1:
			_, off := t.Zone()
			h := off / 3600
			m := (abs(off) % 3600) / 60
			if m == 0 {
				return fmt.Sprintf("%+d", h)
			}
			return fmt.Sprintf("%+d:%02d", h, m)
		case 2:
			return t.Format("-07:00")
		default:
			return t.Format("-0700")
		}
	case 'z':
		return t.Location().String()
	case 'o':
		return pad(t.YearDay(), n)
	case 'W':
		_, w := t.ISOWeek()
		return pad(w, n)
	case 'k':
		y, _ := t.ISOWeek()
		return pad(y, n)
	case 'q':
		return strconv.Itoa((int(t.Month())-1)/3 + 1)
	case 'X':
		return strconv.FormatInt(t.Unix(), 10)
	case 'x':
		return strconv.FormatInt(t.UnixMilli(), 10)
	case 'D':
		switch n {
		case 1:
			return fmt.Sprintf("%d/%d/%d", int(t.Month()), t.Day(), t.Year())
		case 2:
			return fmt.Sprintf("%s %d, %d", t.Month().String()[:3], t.Day(), t.Year())
		default:
			return fmt.Sprintf("%s %d, %d", t.Month().String(), t.Day(), t.Year())
		}
	case 'T':
		return t.Format("15:04")
	case 't':
		return t.Format("3:04 PM")
	}
	return strings.Repeat(string(c), n)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// ParseDateTimeString parses the date formats n8n data commonly carries:
// ISO 8601 (with or without zone or time), RFC 1123 and "yyyy-MM-dd HH:mm:ss".
func ParseDateTimeString(s string, loc *time.Location) (time.Time, bool) {
	s = strings.TrimSpace(s)
	layouts := []string{
		time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000Z0700", "2006-01-02T15:04:05Z0700",
		time.RFC1123Z, time.RFC1123, time.RFC850, time.ANSIC,
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	local := []string{"2006-01-02T15:04:05.000", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02", "2006/01/02"}
	for _, l := range local {
		if t, err := time.ParseInLocation(l, s, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// luxonToGoLayout converts the simple Luxon tokens used with fromFormat.
func luxonToGoLayout(f string) string {
	repl := []struct{ from, to string }{
		{"yyyy", "2006"}, {"yy", "06"}, {"MMMM", "January"}, {"MMM", "Jan"}, {"MM", "01"}, {"M", "1"},
		{"dd", "02"}, {"d", "2"}, {"HH", "15"}, {"hh", "03"}, {"h", "3"}, {"mm", "04"}, {"ss", "05"},
		{"SSS", "000"}, {"a", "PM"}, {"ZZ", "-07:00"}, {"EEEE", "Monday"}, {"EEE", "Mon"},
	}
	var b strings.Builder
	for i := 0; i < len(f); {
		matched := false
		for _, r := range repl {
			if strings.HasPrefix(f[i:], r.from) {
				b.WriteString(r.to)
				i += len(r.from)
				matched = true
				break
			}
		}
		if !matched {
			b.WriteByte(f[i])
			i++
		}
	}
	return b.String()
}

// dateTimeFactory creates Luxon-like DateTime objects in one runtime.
type dateTimeFactory struct {
	vm  *goja.Runtime
	loc *time.Location
}

func (f *dateTimeFactory) argTime(v goja.Value) (time.Time, bool) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return time.Time{}, false
	}
	if obj, ok := v.(*goja.Object); ok {
		if ms := obj.Get("__n8nMillis"); ms != nil && !goja.IsUndefined(ms) {
			zone := f.loc
			if z, ok := obj.Get("zoneName").Export().(string); ok {
				if l, err := time.LoadLocation(z); err == nil {
					zone = l
				}
			}
			return time.UnixMilli(ms.ToInteger()).In(zone), true
		}
		if t, ok := obj.Export().(time.Time); ok {
			return t.In(f.loc), true
		}
		if getTime := obj.Get("getTime"); getTime != nil {
			if fn, ok := goja.AssertFunction(getTime); ok {
				if r, err := fn(obj); err == nil {
					return time.UnixMilli(r.ToInteger()).In(f.loc), true
				}
			}
		}
	}
	switch e := v.Export().(type) {
	case string:
		return ParseDateTimeString(e, f.loc)
	case int64:
		return time.UnixMilli(e).In(f.loc), true
	case float64:
		return time.UnixMilli(int64(e)).In(f.loc), true
	case time.Time:
		return e.In(f.loc), true
	}
	return time.Time{}, false
}

func (f *dateTimeFactory) durationArgs(call goja.FunctionCall, apply func(unit string, n float64)) {
	if len(call.Arguments) == 0 {
		return
	}
	a := call.Arguments[0]
	if obj, ok := a.(*goja.Object); ok && a.ExportType() != nil {
		if m, ok := obj.Export().(map[string]interface{}); ok {
			for k, v := range m {
				apply(k, toFloat(v))
			}
			return
		}
	}
	n := a.ToFloat()
	unit := "milliseconds"
	if len(call.Arguments) > 1 {
		unit = call.Arguments[1].String()
	}
	apply(unit, n)
}

func toFloat(v interface{}) float64 {
	switch n := v.(type) {
	case int64:
		return float64(n)
	case int:
		return float64(n)
	case float64:
		return n
	case string:
		f, _ := strconv.ParseFloat(n, 64)
		return f
	}
	return 0
}

// New returns a DateTime object for t.
func (f *dateTimeFactory) New(t time.Time) *goja.Object {
	vm := f.vm
	o := vm.NewObject()
	fn := func(impl func(call goja.FunctionCall) goja.Value) goja.Value { return vm.ToValue(impl) }
	ret := func(t2 time.Time) goja.Value { return f.New(t2) }

	_ = o.DefineDataProperty(dateTimeMarker, vm.ToValue(true), goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_FALSE)
	_ = o.DefineDataProperty("__n8nMillis", vm.ToValue(t.UnixMilli()), goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_FALSE)
	props := map[string]interface{}{
		"year": t.Year(), "month": int(t.Month()), "day": t.Day(), "hour": t.Hour(),
		"minute": t.Minute(), "second": t.Second(), "millisecond": t.Nanosecond() / int(time.Millisecond),
		"weekday": (int(t.Weekday())+6)%7 + 1, "ordinal": t.YearDay(), "zoneName": t.Location().String(),
		"isValid": true, "quarter": (int(t.Month())-1)/3 + 1,
		"daysInMonth": time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, t.Location()).Day(),
		"monthLong":   t.Month().String(), "monthShort": t.Month().String()[:3],
		"weekdayLong": t.Weekday().String(), "weekdayShort": t.Weekday().String()[:3],
	}
	_, off := t.Zone()
	props["offset"] = off / 60
	_, wk := t.ISOWeek()
	props["weekNumber"] = wk
	for k, v := range props {
		_ = o.Set(k, v)
	}
	iso := func(goja.FunctionCall) goja.Value { return vm.ToValue(luxonISO(t)) }
	_ = o.Set("toISO", fn(iso))
	_ = o.Set("toString", fn(iso))
	_ = o.Set("toJSON", fn(iso))
	_ = o.Set("toISODate", fn(func(goja.FunctionCall) goja.Value { return vm.ToValue(t.Format("2006-01-02")) }))
	_ = o.Set("toISOTime", fn(func(goja.FunctionCall) goja.Value { return vm.ToValue(t.Format("15:04:05.000-07:00")) }))
	_ = o.Set("toSQL", fn(func(goja.FunctionCall) goja.Value { return vm.ToValue(t.Format("2006-01-02 15:04:05.000 -07:00")) }))
	_ = o.Set("toHTTP", fn(func(goja.FunctionCall) goja.Value { return vm.ToValue(t.UTC().Format(time.RFC1123)) }))
	_ = o.Set("toRFC2822", fn(func(goja.FunctionCall) goja.Value { return vm.ToValue(t.Format(time.RFC1123Z)) }))
	_ = o.Set("valueOf", fn(func(goja.FunctionCall) goja.Value { return vm.ToValue(t.UnixMilli()) }))
	_ = o.Set("toMillis", fn(func(goja.FunctionCall) goja.Value { return vm.ToValue(t.UnixMilli()) }))
	_ = o.Set("toSeconds", fn(func(goja.FunctionCall) goja.Value { return vm.ToValue(float64(t.UnixMilli()) / 1000) }))
	_ = o.Set("toUnixInteger", fn(func(goja.FunctionCall) goja.Value { return vm.ToValue(t.Unix()) }))
	_ = o.Set("toJSDate", fn(func(goja.FunctionCall) goja.Value {
		d, err := vm.New(vm.Get("Date"), vm.ToValue(t.UnixMilli()))
		if err != nil {
			return goja.Undefined()
		}
		return d
	}))
	format := fn(func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 {
			return vm.ToValue(luxonISO(t))
		}
		return vm.ToValue(FormatLuxon(t, call.Arguments[0].String()))
	})
	_ = o.Set("toFormat", format)
	_ = o.Set("format", format)
	_ = o.Set("toLocaleString", fn(func(goja.FunctionCall) goja.Value {
		return vm.ToValue(fmt.Sprintf("%d/%d/%d, %s", int(t.Month()), t.Day(), t.Year(), t.Format("3:04:05 PM")))
	}))
	_ = o.Set("plus", fn(func(call goja.FunctionCall) goja.Value {
		t2 := t
		f.durationArgs(call, func(u string, n float64) { t2 = addUnit(t2, u, n) })
		return ret(t2)
	}))
	_ = o.Set("minus", fn(func(call goja.FunctionCall) goja.Value {
		t2 := t
		f.durationArgs(call, func(u string, n float64) { t2 = addUnit(t2, u, -n) })
		return ret(t2)
	}))
	_ = o.Set("startOf", fn(func(call goja.FunctionCall) goja.Value {
		return ret(startOf(t, call.Argument(0).String()))
	}))
	_ = o.Set("endOf", fn(func(call goja.FunctionCall) goja.Value {
		return ret(endOf(t, call.Argument(0).String()))
	}))
	_ = o.Set("set", fn(func(call goja.FunctionCall) goja.Value {
		m, _ := call.Argument(0).Export().(map[string]interface{})
		y, mo, d := t.Date()
		h, mi, s, ns := t.Hour(), t.Minute(), t.Second(), t.Nanosecond()
		for k, v := range m {
			n := int(toFloat(v))
			switch k {
			case "year":
				y = n
			case "month":
				mo = time.Month(n)
			case "day":
				d = n
			case "hour":
				h = n
			case "minute":
				mi = n
			case "second":
				s = n
			case "millisecond":
				ns = n * int(time.Millisecond)
			}
		}
		return ret(time.Date(y, mo, d, h, mi, s, ns, t.Location()))
	}))
	_ = o.Set("setZone", fn(func(call goja.FunctionCall) goja.Value {
		name := call.Argument(0).String()
		if strings.EqualFold(name, "utc") {
			return ret(t.UTC())
		}
		if l, err := time.LoadLocation(name); err == nil {
			return ret(t.In(l))
		}
		return ret(t)
	}))
	_ = o.Set("toUTC", fn(func(goja.FunctionCall) goja.Value { return ret(t.UTC()) }))
	_ = o.Set("toLocal", fn(func(goja.FunctionCall) goja.Value { return ret(t.In(time.Local)) }))
	_ = o.Set("toDateTime", fn(func(goja.FunctionCall) goja.Value { return o }))
	diffIn := func(other time.Time, unit string) float64 {
		d := t.Sub(other)
		switch normalizeUnit(unit) {
		case "years":
			return float64(t.Year()-other.Year()) + float64(t.YearDay()-other.YearDay())/365
		case "months":
			return float64((t.Year()-other.Year())*12+int(t.Month())-int(other.Month())) + float64(t.Day()-other.Day())/31
		case "weeks":
			return d.Hours() / (24 * 7)
		case "days":
			return d.Hours() / 24
		case "hours":
			return d.Hours()
		case "minutes":
			return d.Minutes()
		case "seconds":
			return d.Seconds()
		}
		return float64(d.Milliseconds())
	}
	_ = o.Set("diff", fn(func(call goja.FunctionCall) goja.Value {
		other, ok := f.argTime(call.Argument(0))
		if !ok {
			return goja.Undefined()
		}
		units := []string{"milliseconds"}
		if a := call.Argument(1); !goja.IsUndefined(a) {
			if arr, ok := a.Export().([]interface{}); ok {
				units = units[:0]
				for _, u := range arr {
					units = append(units, fmt.Sprint(u))
				}
			} else {
				units = []string{a.String()}
			}
		}
		res := vm.NewObject()
		for _, u := range units {
			_ = res.Set(normalizeUnit(u), diffIn(other, u))
		}
		ms := float64(t.Sub(other).Milliseconds())
		_ = res.Set("toMillis", func(goja.FunctionCall) goja.Value { return vm.ToValue(ms) })
		_ = res.Set("as", func(c goja.FunctionCall) goja.Value { return vm.ToValue(diffIn(other, c.Argument(0).String())) })
		return res
	}))
	_ = o.Set("diffTo", fn(func(call goja.FunctionCall) goja.Value {
		other, ok := f.argTime(call.Argument(0))
		if !ok {
			return goja.Undefined()
		}
		unit := "days"
		if a := call.Argument(1); !goja.IsUndefined(a) {
			unit = a.String()
		}
		return vm.ToValue(math.Floor(-diffIn(other, unit)*1000) / 1000)
	}))
	_ = o.Set("equals", fn(func(call goja.FunctionCall) goja.Value {
		other, ok := f.argTime(call.Argument(0))
		return vm.ToValue(ok && other.Equal(t))
	}))
	_ = o.Set("hasSame", fn(func(call goja.FunctionCall) goja.Value {
		other, ok := f.argTime(call.Argument(0))
		unit := call.Argument(1).String()
		return vm.ToValue(ok && startOf(t, unit).Equal(startOf(other.In(t.Location()), unit)))
	}))
	_ = o.Set("isBetween", fn(func(call goja.FunctionCall) goja.Value {
		a, ok1 := f.argTime(call.Argument(0))
		b, ok2 := f.argTime(call.Argument(1))
		return vm.ToValue(ok1 && ok2 && t.After(a) && t.Before(b))
	}))
	_ = o.Set("extract", fn(func(call goja.FunctionCall) goja.Value {
		u := "week"
		if a := call.Argument(0); !goja.IsUndefined(a) {
			u = a.String()
		}
		switch normalizeUnit(u) {
		case "years":
			return vm.ToValue(t.Year())
		case "months":
			return vm.ToValue(int(t.Month()))
		case "days":
			return vm.ToValue(t.Day())
		case "hours":
			return vm.ToValue(t.Hour())
		case "minutes":
			return vm.ToValue(t.Minute())
		case "seconds":
			return vm.ToValue(t.Second())
		case "weeks":
			_, w := t.ISOWeek()
			return vm.ToValue(w)
		}
		return vm.ToValue(t.YearDay())
	}))
	_ = o.Set("isWeekend", fn(func(goja.FunctionCall) goja.Value {
		return vm.ToValue(t.Weekday() == time.Saturday || t.Weekday() == time.Sunday)
	}))
	return o
}

// Global returns the DateTime namespace object (DateTime.now(), ...).
func (f *dateTimeFactory) Global() *goja.Object {
	vm := f.vm
	dt := vm.NewObject()
	_ = dt.Set("now", func(goja.FunctionCall) goja.Value { return f.New(time.Now().In(f.loc)) })
	_ = dt.Set("local", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 {
			return f.New(time.Now().In(f.loc))
		}
		parts := []int{1970, 1, 1, 0, 0, 0, 0}
		for i, a := range call.Arguments {
			if i < len(parts) {
				parts[i] = int(a.ToInteger())
			}
		}
		return f.New(time.Date(parts[0], time.Month(parts[1]), parts[2], parts[3], parts[4], parts[5], parts[6]*int(time.Millisecond), f.loc))
	})
	_ = dt.Set("utc", func(goja.FunctionCall) goja.Value { return f.New(time.Now().UTC()) })
	_ = dt.Set("fromISO", func(call goja.FunctionCall) goja.Value {
		t, ok := ParseDateTimeString(call.Argument(0).String(), f.loc)
		if !ok {
			return invalidDateTime(vm)
		}
		return f.New(t)
	})
	_ = dt.Set("fromSQL", dt.Get("fromISO"))
	_ = dt.Set("fromHTTP", dt.Get("fromISO"))
	_ = dt.Set("fromRFC2822", dt.Get("fromISO"))
	_ = dt.Set("fromMillis", func(call goja.FunctionCall) goja.Value {
		return f.New(time.UnixMilli(call.Argument(0).ToInteger()).In(f.loc))
	})
	_ = dt.Set("fromSeconds", func(call goja.FunctionCall) goja.Value {
		sec := call.Argument(0).ToFloat()
		return f.New(time.UnixMilli(int64(sec * 1000)).In(f.loc))
	})
	_ = dt.Set("fromJSDate", func(call goja.FunctionCall) goja.Value {
		t, ok := f.argTime(call.Argument(0))
		if !ok {
			return invalidDateTime(vm)
		}
		return f.New(t)
	})
	_ = dt.Set("fromFormat", func(call goja.FunctionCall) goja.Value {
		t, err := time.ParseInLocation(luxonToGoLayout(call.Argument(1).String()), call.Argument(0).String(), f.loc)
		if err != nil {
			return invalidDateTime(vm)
		}
		return f.New(t)
	})
	_ = dt.Set("fromObject", func(call goja.FunctionCall) goja.Value {
		base := f.New(time.Date(time.Now().In(f.loc).Year(), 1, 1, 0, 0, 0, 0, f.loc))
		set, _ := goja.AssertFunction(base.Get("set"))
		m, _ := call.Argument(0).Export().(map[string]interface{})
		if _, ok := m["month"]; !ok {
			m["month"] = 1
		}
		if _, ok := m["day"]; !ok {
			m["day"] = 1
		}
		v, err := set(base, vm.ToValue(m))
		if err != nil {
			return invalidDateTime(vm)
		}
		return v
	})
	_ = dt.Set("isDateTime", func(call goja.FunctionCall) goja.Value {
		obj, ok := call.Argument(0).(*goja.Object)
		return vm.ToValue(ok && obj.Get(dateTimeMarker) != nil && obj.Get(dateTimeMarker).ToBoolean())
	})
	return dt
}

func invalidDateTime(vm *goja.Runtime) goja.Value {
	o := vm.NewObject()
	_ = o.Set("isValid", false)
	_ = o.Set("toISO", func(goja.FunctionCall) goja.Value { return goja.Null() })
	_ = o.Set("toString", func(goja.FunctionCall) goja.Value { return vm.ToValue("Invalid DateTime") })
	return o
}

// durationGlobal returns a small Duration namespace: Duration.fromObject
// and Duration.fromMillis, with as(unit) and toMillis().
func durationGlobal(vm *goja.Runtime) *goja.Object {
	mk := func(ms float64) goja.Value {
		d := vm.NewObject()
		_ = d.Set("toMillis", func(goja.FunctionCall) goja.Value { return vm.ToValue(ms) })
		_ = d.Set("as", func(call goja.FunctionCall) goja.Value {
			per := map[string]float64{"milliseconds": 1, "seconds": 1e3, "minutes": 6e4, "hours": 3.6e6, "days": 8.64e7, "weeks": 6.048e8}
			if p, ok := per[normalizeUnit(call.Argument(0).String())]; ok {
				return vm.ToValue(ms / p)
			}
			return vm.ToValue(ms)
		})
		return d
	}
	g := vm.NewObject()
	_ = g.Set("fromMillis", func(call goja.FunctionCall) goja.Value { return mk(call.Argument(0).ToFloat()) })
	_ = g.Set("fromObject", func(call goja.FunctionCall) goja.Value {
		m, _ := call.Argument(0).Export().(map[string]interface{})
		per := map[string]float64{"milliseconds": 1, "seconds": 1e3, "minutes": 6e4, "hours": 3.6e6, "days": 8.64e7, "weeks": 6.048e8}
		total := 0.0
		for k, v := range m {
			total += toFloat(v) * per[normalizeUnit(k)]
		}
		return mk(total)
	})
	return g
}
