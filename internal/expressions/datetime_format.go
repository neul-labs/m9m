package expressions

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// goLayouts maps Luxon format tokens to the Go layouts with the same result.
var goLayouts = map[string]string{
	"yy": "06", "yyyy": "2006",
	"M": "1", "MM": "01", "MMM": "Jan", "MMMM": "January",
	"L": "1", "LL": "01", "LLL": "Jan", "LLLL": "January",
	"d": "2", "dd": "02",
	"EEE": "Mon", "EEEE": "Monday",
	"ccc": "Mon", "cccc": "Monday",
	"HH": "15", "h": "3", "hh": "03",
	"m": "4", "mm": "04",
	"s": "5", "ss": "05",
	"a":  "PM",
	"ZZ": "-07:00", "ZZZ": "-0700",
}

// unsupportedTokens matches the Luxon tokens that depend on a locale or on time
// zone names. Formatting fails on them, so that the result is never wrong.
var unsupportedTokens = regexp.MustCompile(`^([DtTfF]{1,4}|MMMMM|LLLLL|EEEEE|ccccc|yyyyyy|z|ZZZZZ?|G|GG|GGGGG|nn?|ii|iiii)$`)

// formatLuxon formats t with a Luxon format string, in English. As in Luxon, a
// token is a run of one letter, text in single quotes is copied, and so are
// letters that are not a token.
func formatLuxon(t time.Time, format string) (string, error) {
	var out, quoted strings.Builder
	inQuotes := false
	for i := 0; i < len(format); {
		c := format[i]
		if c == '\'' {
			if inQuotes && quoted.Len() == 0 {
				quoted.WriteByte('\'')
			}
			out.WriteString(quoted.String())
			quoted.Reset()
			inQuotes = !inQuotes
			i++
			continue
		}
		if inQuotes {
			quoted.WriteByte(c)
			i++
			continue
		}

		end := i + 1
		for end < len(format) && format[end] == c {
			end++
		}
		text, err := formatToken(t, format[i:end])
		if err != nil {
			return "", err
		}
		out.WriteString(text)
		i = end
	}
	out.WriteString(quoted.String())
	return out.String(), nil
}

func formatToken(t time.Time, token string) (string, error) {
	if layout, ok := goLayouts[token]; ok {
		return t.Format(layout), nil
	}

	millis := t.Nanosecond() / int(time.Millisecond)
	weekYear, week := t.ISOWeek()
	quarter := (int(t.Month()) + 2) / 3

	switch token {
	case "y":
		return strconv.Itoa(t.Year()), nil
	case "q":
		return strconv.Itoa(quarter), nil
	case "qq":
		return fmt.Sprintf("%02d", quarter), nil
	case "kk":
		return fmt.Sprintf("%02d", weekYear%100), nil
	case "kkkk":
		return fmt.Sprintf("%04d", weekYear), nil
	case "W":
		return strconv.Itoa(week), nil
	case "WW":
		return fmt.Sprintf("%02d", week), nil
	case "o":
		return strconv.Itoa(t.YearDay()), nil
	case "ooo":
		return fmt.Sprintf("%03d", t.YearDay()), nil
	case "E", "c":
		return strconv.Itoa((int(t.Weekday())+6)%7 + 1), nil // Monday is 1
	case "H":
		return strconv.Itoa(t.Hour()), nil
	case "S":
		return strconv.Itoa(millis), nil
	case "SSS", "u":
		return fmt.Sprintf("%03d", millis), nil
	case "uu":
		return fmt.Sprintf("%02d", millis/10), nil
	case "uuu":
		return strconv.Itoa(millis / 100), nil
	case "Z":
		return narrowOffset(t), nil
	case "X":
		return strconv.FormatInt(t.Unix(), 10), nil
	case "x":
		return strconv.FormatInt(t.UnixMilli(), 10), nil
	}

	if unsupportedTokens.MatchString(token) {
		return "", unsupportedTokenError(token)
	}
	return token, nil
}

// unsupportedTokenError is the error for a Luxon token that depends on a locale
// or on time zone names. Formatting fails on it, so that the result is never
// wrong. The caller names the function that was given the format.
func unsupportedTokenError(token string) error {
	return fmt.Errorf("does not support the token %q; put text in single quotes", token)
}

// narrowOffset returns the UTC offset without padding, such as +5 or +5:30.
func narrowOffset(t time.Time) string {
	offset := t.Format("-07:00")
	hours, minutes := strings.TrimPrefix(offset[1:3], "0"), offset[3:]
	if minutes == ":00" {
		minutes = ""
	}
	return offset[:1] + hours + minutes
}
