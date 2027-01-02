package migration

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/projection"
)

// Decision runs against the captured trigger output. Each path is compiled
// independently. A missing false path means the event must be filtered out.
type Decision struct {
	Any       bool            `json:"any"`
	Rules     []Rule          `json:"rules"`
	Otherwise *model.Workflow `json:"otherwise,omitempty"`
}

type Rule struct {
	Path  string `json:"path"`
	Op    string `json:"op"`
	Value any    `json:"value"`
	Fold  bool   `json:"fold,omitempty"`
}

var safePath = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9-]*(\.[a-zA-Z_][a-zA-Z_0-9-]*)*$`)

func (d *Decision) validate() error {
	if len(d.Rules) < 1 || len(d.Rules) > 32 {
		return errors.New("use 1–32 trigger conditions")
	}
	for _, r := range d.Rules {
		ok := false
		switch r.Op {
		case "equals", "notEquals":
			switch r.Value.(type) {
			case string, bool, float64:
				ok = true
			}
		case "contains", "notContains", "startsWith", "endsWith":
			_, ok = r.Value.(string)
		case "gt", "gte", "lt", "lte":
			_, ok = r.Value.(float64)
		}
		if !ok || !safePath.MatchString(r.Path) || sensitive.MatchString(r.Path) {
			return errors.New("unsupported condition: use a trigger field, a typed comparison and a literal")
		}
	}
	return nil
}

func (d *Decision) match(input object) (bool, error) {
	result := !d.Any
	for _, rule := range d.Rules {
		left, ok := projection.Lookup(input, rule.Path)
		if !ok || left == nil || reflect.TypeOf(left) != reflect.TypeOf(rule.Value) {
			return false, fmt.Errorf("missing or wrong type for condition field %s", rule.Path)
		}
		right := rule.Value
		if _, str := left.(string); str && rule.Fold {
			left = strings.ToLower(text(left))
			right = strings.ToLower(text(right))
		}
		var pass bool
		switch rule.Op {
		case "equals":
			pass = left == right
		case "notEquals":
			pass = left != right
		case "contains":
			pass = strings.Contains(text(left), text(right))
		case "notContains":
			pass = !strings.Contains(text(left), text(right))
		case "startsWith":
			pass = strings.HasPrefix(text(left), text(right))
		case "endsWith":
			pass = strings.HasSuffix(text(left), text(right))
		case "gt":
			pass = left.(float64) > right.(float64)
		case "gte":
			pass = left.(float64) >= right.(float64)
		case "lt":
			pass = left.(float64) < right.(float64)
		case "lte":
			pass = left.(float64) <= right.(float64)
		}
		if d.Any {
			result = result || pass
		} else {
			result = result && pass
		}
	}
	return result, nil
}

func n8nDecision(params object) (*Decision, error) {
	group := obj(params["conditions"])
	options := obj(group["options"])
	errUnsupported := errors.New("use strict AND/OR conditions on trigger fields with literal comparison values")
	if !only(params, "conditions", "options") || !emptyOptions(params["options"]) || !only(group, "combinator", "conditions", "options") ||
		!only(options, "caseSensitive", "leftValue", "typeValidation", "version") || options["typeValidation"] == "loose" ||
		(group["combinator"] != nil && group["combinator"] != "and" && group["combinator"] != "or") {
		return nil, errUnsupported
	}
	d := &Decision{Any: group["combinator"] == "or"}
	rows, _ := group["conditions"].([]any)
	for _, raw := range rows {
		row := obj(raw)
		left := reference.FindStringSubmatch(text(row["leftValue"]))
		op := obj(row["operator"])
		if left == nil {
			return nil, errUnsupported
		}
		rule := Rule{Path: left[1], Op: text(op["operation"]), Value: row["rightValue"], Fold: options["caseSensitive"] == false}
		if rule.Op == "true" || rule.Op == "false" {
			rule.Value = rule.Op == "true"
			rule.Op = "equals"
		}
		if v, ok := rule.Value.(string); ok && (strings.HasPrefix(v, "=") || strings.Contains(v, "{{") || sensitive.MatchString(v)) {
			return nil, errUnsupported
		}
		switch op["type"] {
		case "string":
			if _, ok := rule.Value.(string); !ok {
				return nil, errUnsupported
			}
		case "number":
			if _, ok := rule.Value.(float64); !ok {
				return nil, errUnsupported
			}
		case "boolean":
			if _, ok := rule.Value.(bool); !ok {
				return nil, errUnsupported
			}
		default:
			return nil, errUnsupported
		}
		d.Rules = append(d.Rules, rule)
	}
	return d, d.validate()
}

// Compile both paths of a single IF directly after the trigger. Reject joins,
// cycles, nested conditions and disconnected nodes before compiling either.
func (r *Report) split(byName map[string]object, next map[string]string, head, gate, fallback string) {
	if next[head] != gate || next[gate] == "" || head == gate {
		r.issue(gate, "put one condition immediately after the trigger and connect the true output")
		return
	}
	n := byName[gate]
	if n["disabled"] == true || !emptyOptions(n["credentials"]) || n["continueOnFail"] == true || n["retryOnFail"] == true || n["onError"] != nil && n["onError"] != "stopWorkflow" {
		r.issue(gate, "review condition execution options")
		return
	}
	d, err := n8nDecision(obj(n["parameters"]))
	if err != nil {
		r.issue(gate, err.Error())
		return
	}
	seen := map[string]bool{head: true, gate: true}
	for i, first := range []string{next[gate], fallback} {
		if first == "" {
			continue
		}
		nodes := []any{byName[head]}
		conns := object{}
		prev := head
		for k := first; k != ""; k = next[k] {
			if seen[k] || byName[k] == nil {
				r.issue(k, "paths must be disjoint and acyclic")
				return
			}
			seen[k] = true
			nodes = append(nodes, byName[k])
			conns[prev] = object{"main": []any{[]any{object{"node": k, "type": "main", "index": float64(0)}}}}
			prev = k
		}
		branch := Report{Package: &Package{Version: 1, Source: "n8n", Delivery: "return", Workflow: model.Workflow{Name: r.Name, Connections: map[string]model.Connections{}}}}
		branch.children = r.children
		branch.n8n(object{"connections": conns}, nodes)
		r.Issues = append(r.Issues, branch.Issues...)
		if i == 0 {
			r.Package = branch.Package
		} else {
			if branch.Package.Delivery != "return" || r.Package.Delivery != "return" {
				r.issue(gate, "two connected paths must both return data; split external actions into separate workflows")
			}
			d.Otherwise = &branch.Package.Workflow
		}
	}
	if len(seen) != len(byName) {
		r.issue(gate, "disconnected steps")
	}
	r.Package.Decision = d
}
