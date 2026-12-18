// Package utility implements n8n's data utility nodes: Date & Time, Crypto,
// Markdown, HTML and XML.
package utility

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
)

func str(m map[string]interface{}, key, def string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func boolean(m map[string]interface{}, key string, def bool) bool {
	switch v := m[key].(type) {
	case bool:
		return v
	case string:
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func number(m map[string]interface{}, key string, def float64) float64 {
	switch v := m[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	}
	return def
}

func opts(m map[string]interface{}, key string) map[string]interface{} {
	if o, ok := m[key].(map[string]interface{}); ok {
		return o
	}
	return map[string]interface{}{}
}

func copyJSON(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, inner := range x {
			out[k] = copyJSON(inner)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, inner := range x {
			out[i] = copyJSON(inner)
		}
		return out
	}
	return v
}

func copyItem(it model.DataItem) map[string]interface{} {
	if it.JSON == nil {
		return map[string]interface{}{}
	}
	return copyJSON(it.JSON).(map[string]interface{})
}

// setPath sets a dotted (lodash-style) path in m.
func setPath(m map[string]interface{}, path string, v interface{}) {
	parts := strings.Split(path, ".")
	cur := m
	for i, p := range parts {
		if i == len(parts)-1 {
			cur[p] = v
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

// getPath reads a dotted path from m.
func getPath(m map[string]interface{}, path string) (interface{}, bool) {
	var cur interface{} = m
	for _, p := range strings.Split(path, ".") {
		mm, ok := cur.(map[string]interface{})
		if !ok {
			return nil, false
		}
		cur, ok = mm[p]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func paired(i int) map[string]interface{} { return map[string]interface{}{"item": i} }
