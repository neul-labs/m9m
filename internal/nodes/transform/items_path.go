package transform

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// splitFieldPath splits an n8n (lodash-style) field path such as
// "a.b[0].c" into its parts. With dot notation off the path is one key.
func splitFieldPath(path string, dotNotation bool) []string {
	if !dotNotation {
		return []string{path}
	}
	var parts []string
	for _, seg := range strings.Split(path, ".") {
		for seg != "" {
			i := strings.Index(seg, "[")
			if i < 0 {
				parts = append(parts, seg)
				break
			}
			if i > 0 {
				parts = append(parts, seg[:i])
			}
			j := strings.Index(seg[i:], "]")
			if j < 0 {
				parts = append(parts, seg[i:])
				break
			}
			parts = append(parts, strings.Trim(seg[i+1:i+j], `"'`))
			seg = seg[i+j+1:]
		}
	}
	return parts
}

// getField reads path from data; ok is false when it is missing.
func getField(data map[string]interface{}, path string, dotNotation bool) (interface{}, bool) {
	var cur interface{} = data
	for _, p := range splitFieldPath(path, dotNotation) {
		switch c := cur.(type) {
		case map[string]interface{}:
			v, ok := c[p]
			if !ok {
				return nil, false
			}
			cur = v
		case []interface{}:
			i, err := strconv.Atoi(p)
			if err != nil || i < 0 || i >= len(c) {
				return nil, false
			}
			cur = c[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

// setField writes value at path in data, creating maps on the way.
func setField(data map[string]interface{}, path string, value interface{}, dotNotation bool) {
	parts := splitFieldPath(path, dotNotation)
	cur := data
	for i, p := range parts {
		if i == len(parts)-1 {
			cur[p] = value
			return
		}
		next, ok := cur[p].(map[string]interface{})
		if !ok {
			next = map[string]interface{}{}
			cur[p] = next
		}
		cur = next
	}
}

// deleteField removes path from data.
func deleteField(data map[string]interface{}, path string, dotNotation bool) {
	parts := splitFieldPath(path, dotNotation)
	cur := data
	for i, p := range parts {
		if i == len(parts)-1 {
			delete(cur, p)
			return
		}
		next, ok := cur[p].(map[string]interface{})
		if !ok {
			return
		}
		cur = next
	}
}

// deepCopyJSON copies a JSON-like value.
func deepCopyJSON(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, inner := range x {
			out[k] = deepCopyJSON(inner)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, inner := range x {
			out[i] = deepCopyJSON(inner)
		}
		return out
	}
	return v
}

func deepCopyMap(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return map[string]interface{}{}
	}
	return deepCopyJSON(m).(map[string]interface{})
}

// splitCommaList splits n8n's comma-separated field lists ("a, b,c").
// Values may also arrive as arrays.
func splitCommaList(v interface{}) []string {
	var out []string
	switch x := v.(type) {
	case string:
		for _, s := range strings.Split(x, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	case []interface{}:
		for _, e := range x {
			if s := strings.TrimSpace(fmt.Sprint(e)); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// fixedCollection returns the entries of an n8n fixedCollection parameter:
// params[name][key] as a list of maps.
func fixedCollection(params map[string]interface{}, name, key string) []map[string]interface{} {
	outer, ok := params[name].(map[string]interface{})
	if !ok {
		return nil
	}
	var out []map[string]interface{}
	switch v := outer[key].(type) {
	case []interface{}:
		for _, e := range v {
			if m, ok := e.(map[string]interface{}); ok {
				out = append(out, m)
			}
		}
	case map[string]interface{}:
		out = append(out, v)
	}
	return out
}

func optionsOf(params map[string]interface{}, name string) map[string]interface{} {
	if m, ok := params[name].(map[string]interface{}); ok {
		return m
	}
	return map[string]interface{}{}
}

func boolOpt(m map[string]interface{}, key string, def bool) bool {
	switch v := m[key].(type) {
	case bool:
		return v
	case string:
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
	}
	return def
}

func stringOpt(m map[string]interface{}, key, def string) string {
	if v, ok := m[key]; ok && v != nil {
		if s, ok := v.(string); ok {
			return s
		}
		return fmt.Sprint(v)
	}
	return def
}

func numberOf(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

func intOpt(m map[string]interface{}, key string, def int) int {
	if f, ok := numberOf(m[key]); ok {
		return int(f)
	}
	if s, ok := m[key].(string); ok {
		if i, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return i
		}
	}
	return def
}

// compareValues orders two JSON values the way lodash's lt/gt do for the
// common cases: numbers numerically, strings lexically, booleans false<true.
// Missing values sort last.
func compareValues(a, b interface{}) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return 1
	}
	if b == nil {
		return -1
	}
	af, aNum := numberOf(a)
	bf, bNum := numberOf(b)
	if aNum && bNum {
		switch {
		case af < bf:
			return -1
		case af > bf:
			return 1
		}
		return 0
	}
	if ab, ok := a.(bool); ok {
		if bb, ok := b.(bool); ok {
			switch {
			case ab == bb:
				return 0
			case !ab:
				return -1
			}
			return 1
		}
	}
	return strings.Compare(stableString(a), stableString(b))
}

// stableString renders a value for comparison and deduplication: strings as
// themselves, everything else as canonical JSON (sorted keys).
func stableString(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	if f, ok := numberOf(v); ok {
		if f == math.Trunc(f) && math.Abs(f) < 1e15 {
			return strconv.FormatInt(int64(f), 10)
		}
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	b, err := json.Marshal(canonical(v))
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func canonical(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([][2]interface{}, 0, len(keys))
		for _, k := range keys {
			out = append(out, [2]interface{}{k, canonical(x[k])})
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = canonical(e)
		}
		return out
	}
	if f, ok := numberOf(v); ok {
		return f
	}
	return v
}

// pairedWith returns item with pairedItem pointing at input index i.
func pairedIndex(i int) map[string]interface{} {
	return map[string]interface{}{"item": i}
}
