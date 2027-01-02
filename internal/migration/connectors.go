package migration

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
)

// Only these pinned actions can be terminal deliveries. Neither replay nor
// migration loads JavaScript, contacts a provider, or resolves credentials.
//
//go:embed connectors.json
var connectorJSON []byte

type connector struct {
	Piece    string   `json:"piece"`
	Version  string   `json:"version"`
	Action   string   `json:"action"`
	Label    string   `json:"label"`
	Fields   []string `json:"fields"`
	Optional []string `json:"optional,omitempty"`
	Target   []string `json:"target"`
	Auth     string   `json:"auth"`
}

var connectors = func() map[string]connector {
	var entries map[string]connector
	if err := json.Unmarshal(connectorJSON, &entries); err != nil {
		panic(err)
	}
	return entries
}()

func (c connector) check(data object, mapped bool) error {
	for _, k := range c.Fields {
		if data[k] == nil {
			return fmt.Errorf("%s requires %s", c.Label, k)
		}
	}
	for k, v := range data {
		required := slices.Contains(c.Fields, k)
		if !required && !slices.Contains(c.Optional, k) {
			return fmt.Errorf("%s accepts only its declared message fields", c.Label)
		}
		if mapped {
			continue
		}
		if s, ok := v.(string); !ok || (required && strings.TrimSpace(s) == "") {
			return fmt.Errorf("%s expects text for %s", c.Label, k)
		}
	}
	return nil
}

func (c connector) validateMapping(params object) error {
	if params["keep"] != false {
		return errors.New("connector mappings must discard unmapped fields")
	}
	return c.check(obj(params["fields"]), true)
}

// Destination IDs are deliberately rebound by the operator. Dynamic routing
// and non-default options cannot safely be translated to a fixed binding.
func (r *Report) pieceDelivery(action, conf, input object) bool {
	for id, c := range connectors {
		if conf["pieceName"] != "@activepieces/piece-"+c.Piece || conf["actionName"] != c.Action {
			continue
		}
		if action["nextAction"] != nil || action["skip"] == true ||
			!emptyOptions(conf["errorHandlingOptions"]) ||
			(conf["pieceVersion"] != nil && conf["pieceVersion"] != c.Version) {
			r.issue(c.Label, "expected one enabled final action with default error handling and the supported version")
			return true
		}
		data := object{}
		for k, v := range input {
			switch {
			case k == "auth":
				// Never transfer an exported account or auth expression.
			case slices.Contains(c.Target, k):
				b, _ := json.Marshal(v)
				if strings.Contains(string(b), "{{") {
					r.issue(c.Label, "dynamic destinations require manual review")
				}
			case id == "slack.message.send" && k == "sendAsBot" && v == true:
			case slices.Contains(c.Fields, k) || slices.Contains(c.Optional, k):
				data[k] = v
			default:
				r.issue(c.Label, "unsupported action options")
			}
		}
		if id == "slack.message.send" && input["sendAsBot"] != true {
			r.issue(c.Label, "only explicit bot delivery is supported")
		}
		r.Connections = append(r.Connections, c.Label+" · rebind account and "+strings.Join(c.Target, ", "))
		r.Package.Delivery = id
		r.mapValues(data, pieceField)
		return true
	}
	return false
}

func pieceField(s string) object {
	if !strings.HasPrefix(s, "{{trigger.") || !strings.HasSuffix(s, "}}") {
		return nil
	}
	return pathField(strings.TrimSuffix(strings.TrimPrefix(s, "{{trigger."), "}}"))
}

func fixedID(v any) bool {
	if selector := obj(v); selector != nil {
		v = selector["value"]
	}
	id := strings.TrimSpace(text(v))
	return id != "" && !strings.HasPrefix(id, "=") && !strings.Contains(id, "{{")
}

func (r *Report) githubIssue(n *model.Node, params object, trigger string) {
	data := object{"title": params["title"]}
	if params["body"] != nil {
		data["description"] = params["body"]
	}
	r.Package.Delivery = "github.issue.create"
	r.Connections = append(r.Connections, "GitHub · rebind account and repository")
	r.mapping(n, data, trigger)
}
