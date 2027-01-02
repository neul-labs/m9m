package migration

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Each line is [id, contract]. Decode only the requested piece in the CLI:
// a fresh process is used for every replay and invocation.
//
//go:embed pieces.ndjson
var pieceData string

var pieceRows = sync.OnceValue(func() map[string]string {
	rows := map[string]string{}
	for line := range strings.SplitSeq(pieceData, "\n") {
		id, data, ok := strings.Cut(strings.TrimSuffix(strings.TrimSuffix(line, "\r"), "]"), `",`)
		if ok {
			rows[strings.TrimPrefix(id, `["`)] = data
		}
	}
	return rows
})

type pieceContract struct {
	Name     string  `json:"name"`
	Label    string  `json:"label"`
	Version  string  `json:"version"`
	Actions  [][]any `json:"actions"`
	Triggers [][]any `json:"triggers"`
}

func lookupPiece(id string) (*pieceContract, error) {
	row, ok := pieceRows()[id]
	if !ok {
		return nil, errors.New("unknown piece ID")
	}
	var p pieceContract
	if err := json.Unmarshal([]byte(row), &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func pieceID(name string) string {
	if id, ok := strings.CutPrefix(name, "@activepieces/piece-"); ok {
		return id
	}
	if name == "@activepieces/cashfree-payments" {
		return "legacy-cashfree-payments"
	}
	return ""
}

func operation(key string, trigger bool) ([]any, error) {
	parts := strings.SplitN(key, ":", 4)
	if len(parts) != 4 || parts[0] != "ap" {
		return nil, errors.New("expected ap:piece:version:operation")
	}
	p, err := lookupPiece(parts[1])
	if err != nil {
		return nil, err
	}
	if parts[2] != p.Version {
		return nil, errors.New("unsupported piece version")
	}
	ops := p.Actions
	if trigger {
		ops = p.Triggers
	}
	for _, op := range ops {
		if op[0] == parts[3] {
			return op, nil
		}
	}
	return nil, errors.New("unknown piece operation")
}

// Auth and secret properties are operator-only. A fixed marker allows a
// zero-argument operation without forwarding the incoming event.
func piecePayload(key string, data object, mapping bool) (object, error) {
	op, err := operation(key, false)
	if err != nil {
		return nil, err
	}
	allowed := map[string]string{}
	for _, raw := range op[2].([]any) {
		prop := raw.([]any)
		name := prop[0].(string)
		if sensitive.MatchString(name) {
			continue
		}
		allowed[name] = prop[1].(string)
		if prop[2] == float64(1) && data[name] == nil {
			return nil, fmt.Errorf("map required input %s", name)
		}
	}
	if len(data) == 1 && data["m9mEmpty"] != nil {
		if mapping && obj(data["m9mEmpty"])["literal"] == true || !mapping && data["m9mEmpty"] == true {
			return object{}, nil
		}
	}
	out := object{}
	for name, value := range data {
		kind, ok := allowed[name]
		if !ok {
			return nil, fmt.Errorf("unexpected or operator-only input %s", name)
		}
		if mapping {
			continue
		}
		switch kind {
		case "ARRAY", "MULTI_SELECT_DROPDOWN", "STATIC_MULTI_SELECT_DROPDOWN", "OBJECT", "JSON", "DYNAMIC", "DATE_RANGE":
			var decoded any
			if json.Unmarshal([]byte(text(value)), &decoded) != nil {
				return nil, fmt.Errorf("map %s as JSON text", name)
			}
			if kind == "ARRAY" || strings.Contains(kind, "MULTI_SELECT") {
				if _, ok := decoded.([]any); !ok {
					return nil, fmt.Errorf("%s needs an array", name)
				}
			}
			if (kind == "OBJECT" || kind == "DYNAMIC") && obj(decoded) == nil {
				return nil, fmt.Errorf("%s needs an object", name)
			}
			value = decoded
		case "NUMBER":
			if _, ok := value.(float64); !ok {
				return nil, fmt.Errorf("%s needs a number", name)
			}
		case "CHECKBOX":
			if _, ok := value.(bool); !ok {
				return nil, fmt.Errorf("%s needs a boolean", name)
			}
		}
		out[name] = value
	}
	return out, nil
}

func (r *Report) catalogAction(action, conf, input object) bool {
	id := pieceID(text(conf["pieceName"]))
	if id == "" || id == "http" && conf["actionName"] == "send_request" {
		return false
	}
	p, err := lookupPiece(id)
	if err != nil || p.Name != conf["pieceName"] {
		return false
	}
	key := "ap:" + id + ":" + p.Version + ":" + text(conf["actionName"])
	op, err := operation(key, false)
	if err != nil {
		return false
	}
	if action["nextAction"] != nil || action["skip"] == true || !emptyOptions(conf["errorHandlingOptions"]) ||
		(conf["pieceVersion"] != nil && conf["pieceVersion"] != p.Version) {
		r.issue(p.Label, "review action version, extra steps, skip or error handling")
		return true
	}
	data := object{}
	for k, v := range input {
		if k == "auth" {
			continue
		}
		if sensitive.MatchString(k) {
			r.issue(p.Label, "remove secrets and configure the account on Platform")
			continue
		}
		if obj(v) != nil || isArray(v) {
			b, _ := json.Marshal(v)
			if strings.Contains(string(b), "{{") || sensitive.Match(b) {
				r.issue(p.Label, "review nested expressions or sensitive inputs")
				continue
			}
			v = string(b)
		}
		data[k] = v
	}
	r.Connections = append(r.Connections, fmt.Sprintf("%s · %v · bind on Platform", p.Label, op[1]))
	r.Package.Delivery = key
	if len(data) == 0 {
		data["m9mEmpty"] = true
	}
	r.mapValues(data, pieceField)
	return true
}

func isArray(v any) bool { _, ok := v.([]any); return ok }
