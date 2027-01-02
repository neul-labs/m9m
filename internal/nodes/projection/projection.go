// Package projection implements a data-only field mapper for imported workflows.
// Path lookups never invoke a template or JavaScript engine.
package projection

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

const Type = "m9m.project"

var pathPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9-]*(\.[a-zA-Z_][a-zA-Z_0-9-]*)*$`)

type Node struct{ *base.BaseNode }

func New() *Node {
	return &Node{base.NewBaseNode(base.NodeDescription{Name: "Project fields", Category: "Data Transformation", Description: "Copy fields or assign literal values"})}
}

func (n *Node) ValidateParameters(p map[string]any) error {
	if key, ok := p["select"].(string); ok && len(p) == 1 && pathPattern.MatchString(key) {
		return nil
	}
	fields, ok := p["fields"].(map[string]any)
	_, keep := p["keep"].(bool)
	if !ok || !keep || len(fields) == 0 || len(fields) > 128 || len(p) != 2 {
		return fmt.Errorf("expected 1–128 fields and a keep flag")
	}
	for key, raw := range fields {
		f, ok := raw.(map[string]any)
		if !ok || len(f) != 1 || !pathPattern.MatchString(key) || strings.Contains(key, ".") {
			return fmt.Errorf("invalid field definition")
		}
		if parts, ok := f["parts"].([]any); ok {
			if len(parts) == 0 || len(parts) > 64 {
				return fmt.Errorf("use 1–64 message segments")
			}
			for _, rawPart := range parts {
				part, ok := rawPart.(map[string]any)
				if !ok || len(part) != 1 {
					return fmt.Errorf("invalid message segment")
				}
				if _, literal := part["literal"].(string); literal {
					continue
				}
				if path, ok := part["path"].(string); !ok || !pathPattern.MatchString(path) {
					return fmt.Errorf("invalid message path")
				}
			}
			continue
		}
		if v, literal := f["literal"]; literal {
			switch v.(type) {
			case string, float64, bool, nil:
				continue
			}
		}
		if path, ok := f["path"].(string); !ok || !pathPattern.MatchString(path) {
			return fmt.Errorf("invalid field path")
		}
	}
	return nil
}

// Lookup follows object keys only. Expression syntax is never evaluated.
func Lookup(input map[string]any, path string) (any, bool) {
	var value any = input
	for _, key := range strings.Split(path, ".") {
		fields, _ := value.(map[string]any)
		var ok bool
		value, ok = fields[key]
		if !ok {
			return nil, false
		}
	}
	switch value.(type) {
	case string, float64, bool, nil:
		return value, true
	}
	return nil, false
}

func resolve(f, input map[string]any) (any, bool) {
	if path, ok := f["path"].(string); ok {
		return Lookup(input, path)
	}
	if parts, ok := f["parts"].([]any); ok {
		var msg strings.Builder
		for _, part := range parts {
			v, ok := resolve(part.(map[string]any), input)
			if !ok || v == nil {
				return nil, false
			}
			var s string
			switch v := v.(type) {
			case string:
				s = v
			case float64:
				s = strconv.FormatFloat(v, 'f', -1, 64)
			case bool:
				s = strconv.FormatBool(v)
			default:
				return nil, false
			}
			if msg.Len()+len(s) > 1<<20 {
				return nil, false
			}
			msg.WriteString(s)
		}
		return msg.String(), true
	}
	return f["literal"], true
}

func (n *Node) Execute(input []model.DataItem, p map[string]any) ([]model.DataItem, error) {
	if err := n.ValidateParameters(p); err != nil {
		return nil, err
	}
	items := make([]model.DataItem, len(input))
	for i, item := range input {
		if path, ok := p["select"].(string); ok {
			current := item.JSON
			for _, key := range strings.Split(path, ".") {
				current, _ = current[key].(map[string]any)
				if current == nil {
					return nil, fmt.Errorf("expected object at %s", path)
				}
			}
			items[i] = model.DataItem{JSON: current}
			continue
		}
		out := map[string]any{}
		if p["keep"].(bool) {
			for k, v := range item.JSON {
				out[k] = v
			}
		}
		// Limit repeated copies of a large input string before serialisation.
		stringBytes := 0
		for k, raw := range p["fields"].(map[string]any) {
			v, ok := resolve(raw.(map[string]any), item.JSON)
			if !ok {
				return nil, fmt.Errorf("missing, non-scalar or oversized value for field %s", k)
			}
			if s, ok := v.(string); ok {
				stringBytes += len(s)
				if stringBytes > 1<<20 {
					return nil, fmt.Errorf("mapped strings exceed 1 MiB")
				}
			}
			out[k] = v
		}
		items[i] = model.DataItem{JSON: out}
	}
	return items, nil
}
