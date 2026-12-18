package utility

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// DateTimeNode implements n8n's Date & Time node (n8n-nodes-base.dateTime,
// typeVersion 2). Operations:
//
//   - getCurrentDate: includeTime (default true), outputFieldName
//     ("currentDate"), options.timezone.
//   - addToDate / subtractFromDate: magnitude (the date), timeUnit
//     (years, quarters, months, weeks, days, hours, minutes, seconds,
//     milliseconds), duration, outputFieldName ("newDate").
//   - formatDate: date, format (custom with customFormat in Luxon tokens,
//     or a preset such as "yyyy-MM-dd", "X" unix seconds, "x" unix ms),
//     outputFieldName ("formattedDate"), options.timezone.
//   - roundDate: date, mode roundDown (toNearest) / roundUp (to): year,
//     quarter?, month, week, day, hour, minute, second; outputFieldName
//     ("roundedDate").
//   - getTimeBetweenDates: startDate, endDate, units (year, month, week,
//     day, hour, minute, second, millisecond), outputFieldName
//     ("timeDifference"), options.isoString.
//   - extractDate: date, part (year, month, week, day, hour, minute,
//     second), outputFieldName ("datePart").
//
// options.includeInputFields (default false) keeps the input fields; as in
// n8n v2 the output otherwise holds only the new field. Dates are emitted
// as ISO 8601 strings with milliseconds and offset ("Z" for UTC), Luxon's
// toISO. The zone is options.timezone, else GENERIC_TIMEZONE, else the
// process's local zone.
type DateTimeNode struct {
	*base.BaseNode
	// Now returns the current time; tests override it.
	Now func() time.Time
}

// NewDateTimeNode creates a Date & Time node.
func NewDateTimeNode() *DateTimeNode {
	return &DateTimeNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{Name: "Date & Time", Description: "Manipulate date and time values", Category: "Data"}),
		Now:      time.Now,
	}
}

// ValidateParameters checks the operation.
func (n *DateTimeNode) ValidateParameters(params map[string]interface{}) error {
	switch op := str(params, "operation", "getCurrentDate"); op {
	case "getCurrentDate", "addToDate", "subtractFromDate", "formatDate", "roundDate", "getTimeBetweenDates", "extractDate":
		return nil
	default:
		return fmt.Errorf("unknown date & time operation %q (typeVersion 1 actions are not supported)", op)
	}
}

func zoneFor(o map[string]interface{}) (*time.Location, error) {
	tz := strings.TrimSpace(str(o, "timezone", ""))
	if tz == "" {
		tz = strings.TrimSpace(os.Getenv("GENERIC_TIMEZONE"))
	}
	if tz == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown timezone %q", tz)
	}
	return loc, nil
}

// ISO formats t like Luxon's toISO.
func ISO(t time.Time) string {
	if _, off := t.Zone(); off == 0 {
		return t.Format("2006-01-02T15:04:05.000Z")
	}
	return t.Format("2006-01-02T15:04:05.000-07:00")
}

var dateLayouts = []string{
	time.RFC3339Nano, "2006-01-02T15:04:05.000Z07:00", "2006-01-02T15:04:05Z07:00",
	"2006-01-02T15:04:05.000", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05",
	"2006-01-02 15:04", "2006-01-02", "2006/01/02", "2006/01/02 15:04:05", "01/02/2006", "01/02/2006 15:04:05",
	time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822, time.RFC850, time.ANSIC, time.UnixDate,
	"Mon Jan 02 2006 15:04:05 GMT-0700", "January 2, 2006", "January 2 2006", "Jan 2, 2006", "2 January 2006",
}

// ParseDate parses the date values n8n's Date & Time node accepts: ISO and
// common textual formats (zone-less values are read in loc), and numbers
// (unix milliseconds, or seconds when below 1e11).
func ParseDate(v interface{}, loc *time.Location) (time.Time, error) {
	switch x := v.(type) {
	case time.Time:
		return x.In(loc), nil
	case float64:
		return fromUnix(x, loc), nil
	case int:
		return fromUnix(float64(x), loc), nil
	case int64:
		return fromUnix(float64(x), loc), nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return time.Time{}, fmt.Errorf("date is empty")
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return fromUnix(f, loc), nil
		}
		for _, l := range dateLayouts {
			if t, err := time.ParseInLocation(l, s, loc); err == nil {
				return t.In(loc), nil
			}
		}
		return time.Time{}, fmt.Errorf("invalid date %q", s)
	case nil:
		return time.Time{}, fmt.Errorf("date is empty")
	}
	return time.Time{}, fmt.Errorf("invalid date %v", v)
}

func fromUnix(f float64, loc *time.Location) time.Time {
	if math.Abs(f) < 1e11 {
		f *= 1000
	}
	return time.UnixMilli(int64(f)).In(loc)
}

// Execute runs the operation for every item.
func (n *DateTimeNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if err := n.ValidateParameters(nodeParams); err != nil {
		return nil, err
	}
	out := make([]model.DataItem, 0, len(inputData))
	for i, it := range inputData {
		p, err := base.ResolveItemParams(nodeParams, "Date & Time", inputData, i)
		if err != nil {
			return nil, err
		}
		o := opts(p, "options")
		loc, err := zoneFor(o)
		if err != nil {
			return nil, err
		}
		op := str(p, "operation", "getCurrentDate")
		var field string
		var value interface{}
		switch op {
		case "getCurrentDate":
			field = str(p, "outputFieldName", "currentDate")
			now := n.Now().In(loc)
			if !boolean(p, "includeTime", true) {
				now = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
			}
			value = ISO(now)
		case "addToDate", "subtractFromDate":
			field = str(p, "outputFieldName", "newDate")
			t, err := ParseDate(p["magnitude"], loc)
			if err != nil {
				return nil, fmt.Errorf("item %d: %v", i, err)
			}
			d := number(p, "duration", 0)
			if op == "subtractFromDate" {
				d = -d
			}
			t, err = addDuration(t, str(p, "timeUnit", "days"), d)
			if err != nil {
				return nil, err
			}
			value = ISO(t)
		case "formatDate":
			field = str(p, "outputFieldName", "formattedDate")
			t, err := ParseDate(p["date"], loc)
			if err != nil {
				return nil, fmt.Errorf("item %d: %v", i, err)
			}
			format := str(p, "format", "MM/dd/yyyy")
			if format == "custom" {
				format = str(p, "customFormat", "")
			}
			switch format {
			case "X":
				value = strconv.FormatInt(t.Unix(), 10)
			case "x":
				value = strconv.FormatInt(t.UnixMilli(), 10)
			default:
				value = FormatLuxon(t, format)
			}
		case "roundDate":
			field = str(p, "outputFieldName", "roundedDate")
			t, err := ParseDate(p["date"], loc)
			if err != nil {
				return nil, fmt.Errorf("item %d: %v", i, err)
			}
			mode := str(p, "mode", "roundDown")
			unit := str(p, "toNearest", "")
			if mode == "roundUp" {
				unit = str(p, "to", unit)
			}
			if unit == "" {
				unit = "day"
			}
			t, err = roundDate(t, unit, mode == "roundUp")
			if err != nil {
				return nil, err
			}
			value = ISO(t)
		case "getTimeBetweenDates":
			field = str(p, "outputFieldName", "timeDifference")
			start, err := ParseDate(p["startDate"], loc)
			if err != nil {
				return nil, fmt.Errorf("item %d: start date: %v", i, err)
			}
			end, err := ParseDate(p["endDate"], loc)
			if err != nil {
				return nil, fmt.Errorf("item %d: end date: %v", i, err)
			}
			units := []string{"day"}
			if u, ok := p["units"].([]interface{}); ok && len(u) > 0 {
				units = nil
				for _, x := range u {
					units = append(units, fmt.Sprint(x))
				}
			} else if s, ok := p["units"].(string); ok && s != "" {
				units = strings.Split(s, ",")
			}
			diff, err := dateDiff(start, end, units)
			if err != nil {
				return nil, err
			}
			if boolean(o, "isoString", false) {
				value = isoDuration(diff)
			} else {
				value = diff
			}
		case "extractDate":
			field = str(p, "outputFieldName", "datePart")
			t, err := ParseDate(p["date"], loc)
			if err != nil {
				return nil, fmt.Errorf("item %d: %v", i, err)
			}
			switch part := str(p, "part", "month"); part {
			case "year":
				value = float64(t.Year())
			case "month":
				value = float64(t.Month())
			case "week":
				_, w := t.ISOWeek()
				value = float64(w)
			case "day":
				value = float64(t.Day())
			case "hour":
				value = float64(t.Hour())
			case "minute":
				value = float64(t.Minute())
			case "second":
				value = float64(t.Second())
			default:
				return nil, fmt.Errorf("unknown date part %q", part)
			}
		}
		j := map[string]interface{}{}
		if boolean(o, "includeInputFields", false) {
			j = copyItem(it)
		}
		setPath(j, field, value)
		out = append(out, model.DataItem{JSON: j, PairedItem: paired(i)})
	}
	return out, nil
}

func addDuration(t time.Time, unit string, d float64) (time.Time, error) {
	whole := int(d)
	switch strings.TrimSuffix(unit, "s") {
	case "year":
		return addMonths(t, 12*whole), nil
	case "quarter":
		return addMonths(t, 3*whole), nil
	case "month":
		return addMonths(t, whole), nil
	case "week":
		return t.AddDate(0, 0, 7*whole), nil
	case "day":
		return t.AddDate(0, 0, whole), nil
	case "hour":
		return t.Add(time.Duration(d * float64(time.Hour))), nil
	case "minute":
		return t.Add(time.Duration(d * float64(time.Minute))), nil
	case "second":
		return t.Add(time.Duration(d * float64(time.Second))), nil
	case "millisecond":
		return t.Add(time.Duration(d * float64(time.Millisecond))), nil
	}
	return t, fmt.Errorf("unknown time unit %q", unit)
}

// addMonths adds months the way Luxon does: the day is clamped to the end
// of the target month (Jan 31 + 1 month = Feb 29 in a leap year).
func addMonths(t time.Time, months int) time.Time {
	y, m, d := t.Date()
	first := time.Date(y, m+time.Month(months), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	last := first.AddDate(0, 1, -1).Day()
	if d > last {
		d = last
	}
	return time.Date(first.Year(), first.Month(), d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

func roundDate(t time.Time, unit string, up bool) (time.Time, error) {
	loc := t.Location()
	var start, next time.Time
	switch strings.TrimSuffix(unit, "s") {
	case "year":
		start = time.Date(t.Year(), 1, 1, 0, 0, 0, 0, loc)
		next = start.AddDate(1, 0, 0)
	case "quarter":
		m := time.Month((int(t.Month())-1)/3*3 + 1)
		start = time.Date(t.Year(), m, 1, 0, 0, 0, 0, loc)
		next = start.AddDate(0, 3, 0)
	case "month":
		start = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
		next = start.AddDate(0, 1, 0)
	case "week":
		wd := (int(t.Weekday()) + 6) % 7 // Monday = 0, as Luxon
		start = time.Date(t.Year(), t.Month(), t.Day()-wd, 0, 0, 0, 0, loc)
		next = start.AddDate(0, 0, 7)
	case "day":
		start = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		next = start.AddDate(0, 0, 1)
	case "hour":
		start = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, loc)
		next = start.Add(time.Hour)
	case "minute":
		start = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
		next = start.Add(time.Minute)
	case "second":
		start = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, loc)
		next = start.Add(time.Second)
	default:
		return t, fmt.Errorf("unknown rounding unit %q", unit)
	}
	if up && !t.Equal(start) {
		return next, nil
	}
	return start, nil
}

// dateDiff splits end-start into the given units, largest first, the way
// Luxon's diff(units).toObject() does. Keys are Luxon's plural unit names.
func dateDiff(start, end time.Time, units []string) (map[string]interface{}, error) {
	order := []string{"year", "quarter", "month", "week", "day", "hour", "minute", "second", "millisecond"}
	want := map[string]bool{}
	for _, u := range units {
		u = strings.TrimSuffix(strings.TrimSpace(u), "s")
		known := false
		for _, o := range order {
			if o == u {
				known = true
			}
		}
		if !known {
			return nil, fmt.Errorf("unknown unit %q", u)
		}
		want[u] = true
	}
	neg := end.Before(start)
	if neg {
		start, end = end, start
	}
	out := map[string]interface{}{}
	cur := start
	var last string
	for _, u := range order {
		if want[u] {
			last = u
		}
	}
	for _, u := range order {
		if !want[u] {
			continue
		}
		var count float64
		switch u {
		case "year", "quarter", "month":
			months := map[string]int{"year": 12, "quarter": 3, "month": 1}[u]
			k := 0
			for !addMonths(cur, months*(k+1)).After(end) {
				k++
			}
			cur = addMonths(cur, months*k)
			count = float64(k)
			if u == last {
				nextT := addMonths(cur, months)
				count += float64(end.Sub(cur)) / float64(nextT.Sub(cur))
			}
		default:
			unitDur := map[string]time.Duration{"week": 7 * 24 * time.Hour, "day": 24 * time.Hour, "hour": time.Hour,
				"minute": time.Minute, "second": time.Second, "millisecond": time.Millisecond}[u]
			if u == "week" || u == "day" {
				days := 0
				step := 1
				if u == "week" {
					step = 7
				}
				for !cur.AddDate(0, 0, step*(days+1)).After(end) {
					days++
				}
				cur = cur.AddDate(0, 0, step*days)
				count = float64(days)
				if u == last {
					count += float64(end.Sub(cur)) / float64(unitDur)
				}
			} else {
				rem := end.Sub(cur)
				if u == last {
					count = float64(rem) / float64(unitDur)
				} else {
					k := rem / unitDur
					count = float64(k)
					cur = cur.Add(k * unitDur)
				}
			}
		}
		if neg {
			count = -count
		}
		out[u+"s"] = count
	}
	return out, nil
}

func isoDuration(d map[string]interface{}) string {
	f := func(k string) float64 { v, _ := d[k].(float64); return v }
	fmtN := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	var b strings.Builder
	b.WriteString("P")
	for _, p := range []struct{ k, s string }{{"years", "Y"}, {"quarters", "Q"}, {"months", "M"}, {"weeks", "W"}, {"days", "D"}} {
		if _, ok := d[p.k]; ok {
			v := f(p.k)
			if p.k == "quarters" {
				b.WriteString(fmtN(v*3) + "M")
				continue
			}
			b.WriteString(fmtN(v) + p.s)
		}
	}
	timePart := ""
	for _, p := range []struct{ k, s string }{{"hours", "H"}, {"minutes", "M"}, {"seconds", "S"}} {
		if _, ok := d[p.k]; ok {
			timePart += fmtN(f(p.k)) + p.s
		}
	}
	if _, ok := d["milliseconds"]; ok {
		timePart += fmtN(f("milliseconds")/1000) + "S"
	}
	if timePart != "" {
		b.WriteString("T" + timePart)
	}
	if b.Len() == 1 {
		return "PT0S"
	}
	return b.String()
}

// FormatLuxon formats t with a Luxon format string (the tokens n8n users
// write): yyyy yy y, MMMM MMM MM M, LLLL LLL LL L, dd d, EEEE EEE E,
// cccc ccc c, HH H, hh h, mm m, ss s, SSS S, a, ZZZZ ZZ Z, z, ZZZZZ,
// kkkk, WW W, ooo o, X x, and 'quoted literals'.
func FormatLuxon(t time.Time, f string) string {
	var b strings.Builder
	rs := []rune(f)
	for i := 0; i < len(rs); {
		c := rs[i]
		if c == '\'' {
			j := i + 1
			for j < len(rs) && rs[j] != '\'' {
				j++
			}
			if j == i+1 && j < len(rs) {
				b.WriteRune('\'')
			} else {
				b.WriteString(string(rs[i+1 : j]))
			}
			i = j + 1
			continue
		}
		j := i
		for j < len(rs) && rs[j] == c {
			j++
		}
		n := j - i
		tok := string(rs[i:j])
		if s, ok := luxonToken(t, c, n); ok {
			b.WriteString(s)
		} else {
			b.WriteString(tok)
		}
		i = j
	}
	return b.String()
}

func pad(v, n int) string {
	s := strconv.Itoa(v)
	for len(s) < n {
		s = "0" + s
	}
	return s
}

func luxonToken(t time.Time, c rune, n int) (string, bool) {
	h12 := t.Hour() % 12
	if h12 == 0 {
		h12 = 12
	}
	_, off := t.Zone()
	offStr := func(colon bool) string {
		sign := "+"
		o := off
		if o < 0 {
			sign = "-"
			o = -o
		}
		if colon {
			return fmt.Sprintf("%s%02d:%02d", sign, o/3600, (o%3600)/60)
		}
		return fmt.Sprintf("%s%02d%02d", sign, o/3600, (o%3600)/60)
	}
	switch c {
	case 'y':
		switch n {
		case 2:
			return pad(t.Year()%100, 2), true
		case 1:
			return strconv.Itoa(t.Year()), true
		default:
			return pad(t.Year(), n), true
		}
	case 'M', 'L':
		switch n {
		case 1:
			return strconv.Itoa(int(t.Month())), true
		case 2:
			return pad(int(t.Month()), 2), true
		case 3:
			return t.Month().String()[:3], true
		case 4:
			return t.Month().String(), true
		case 5:
			return t.Month().String()[:1], true
		}
	case 'd':
		if n <= 2 {
			return pad(t.Day(), n), true
		}
	case 'E', 'c':
		switch n {
		case 1:
			return strconv.Itoa((int(t.Weekday())+6)%7 + 1), true
		case 3:
			return t.Weekday().String()[:3], true
		case 4:
			return t.Weekday().String(), true
		case 5:
			return t.Weekday().String()[:1], true
		}
	case 'H':
		if n <= 2 {
			return pad(t.Hour(), n), true
		}
	case 'h':
		if n <= 2 {
			return pad(h12, n), true
		}
	case 'm':
		if n <= 2 {
			return pad(t.Minute(), n), true
		}
	case 's':
		if n <= 2 {
			return pad(t.Second(), n), true
		}
	case 'S':
		if n == 3 {
			return pad(t.Nanosecond()/1e6, 3), true
		}
		if n == 1 {
			return strconv.Itoa(t.Nanosecond() / 1e6), true
		}
	case 'u':
		if n == 3 {
			return pad(t.Nanosecond()/1e6, 3), true
		}
	case 'a':
		if n == 1 {
			if t.Hour() < 12 {
				return "AM", true
			}
			return "PM", true
		}
	case 'Z':
		switch n {
		case 1:
			if off%3600 == 0 {
				h := off / 3600
				if h >= 0 {
					return "+" + strconv.Itoa(h), true
				}
				return strconv.Itoa(h), true
			}
			return offStr(true), true
		case 2:
			return offStr(true), true
		case 3:
			return offStr(false), true
		case 4, 5:
			name, _ := t.Zone()
			return name, true
		}
	case 'z':
		if n == 1 {
			return t.Location().String(), true
		}
	case 'k':
		y, _ := t.ISOWeek()
		if n == 4 {
			return pad(y, 4), true
		}
		if n == 2 {
			return pad(y%100, 2), true
		}
	case 'W':
		_, w := t.ISOWeek()
		if n <= 2 {
			return pad(w, n), true
		}
	case 'o':
		if n == 1 {
			return strconv.Itoa(t.YearDay()), true
		}
		if n == 3 {
			return pad(t.YearDay(), 3), true
		}
	case 'X':
		if n == 1 {
			return strconv.FormatInt(t.Unix(), 10), true
		}
	case 'x':
		if n == 1 {
			return strconv.FormatInt(t.UnixMilli(), 10), true
		}
	}
	return "", false
}
