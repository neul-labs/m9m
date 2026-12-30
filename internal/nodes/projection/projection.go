// Package projection implements a data-only field mapper for imported workflows.
// Path lookups never invoke a template or JavaScript engine.
package projection

import (
	"fmt"
	"regexp"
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

func (n *Node) Execute(input []model.DataItem, p map[string]any) ([]model.DataItem, error) {
	if err := n.ValidateParameters(p); err != nil {
		return nil, err
	}
	items := make([]model.DataItem, len(input))
	for i, item := range input {
		out := map[string]any{}
		if p["keep"].(bool) {
			for k, v := range item.JSON {
				out[k] = v
			}
		}
		// Limit repeated copies of a large input string before serialisation.
		stringBytes := 0
		for k, raw := range p["fields"].(map[string]any) {
			f := raw.(map[string]any)
			v := f["literal"]
			if path, ok := f["path"].(string); ok {
				v = item.JSON
				for _, segment := range strings.Split(path, ".") {
					obj, _ := v.(map[string]any)
					value, exists := obj[segment]
					if !exists {
						return nil, fmt.Errorf("missing input for field %s", k)
					}
					v = value
				}
				switch v.(type) {
				case map[string]any, []any:
					return nil, fmt.Errorf("expected scalar input for %s", k)
				}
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
