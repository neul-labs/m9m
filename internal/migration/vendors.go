package migration

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/projection"
)

// Keys are the only accepted package provenance tags. Each adapter translates
// a constrained source operation to a data-only step, never executable code.
var vendors = map[string]string{
	"n8n":            "n8n workflow JSON: triggers, field mappings, IF, Filter, static child calls and selected deliveries",
	"zapier":         "Classic Zap JSON: Catch Hook, Filter, JSON POST, Slack and Sheets",
	"make":           "Make blueprint: custom webhook, Set multiple variables, JSON HTTP POST",
	"power-automate": "Power Automate definition JSON: Request, Compose, Response and HTTP POST",
	"logic-apps":     "Azure Logic Apps workflow definition: Request, Compose, Response and HTTP POST",
	"node-red":       "Node-RED single flow: HTTP In, payload Change and HTTP Response",
	"step-functions": "AWS Step Functions ASL: linear Pass parameters and Succeed",
	"activepieces":   "Activepieces flow: catch webhook and HTTP POST",
	"portable":       "m9m.portable/v1: manually normalize other vendors to scalar mappings, optional filter and delivery",
}

func looksLikeVendor(w object) bool {
	for _, k := range []string{"nodeRed", "StartAt", "States", "flow", "blueprint", "triggers", "definition", "trigger"} {
		if w[k] != nil && w["nodes"] == nil {
			return true
		}
	}
	return w["format"] == "m9m.portable/v1" || obj(w["properties"])["definition"] != nil ||
		obj(w["version"])["trigger"] != nil || obj(w["template"])["trigger"] != nil
}

func isNodeRed(list []any) bool {
	for _, raw := range list {
		n := obj(raw)
		if n["nodes"] != nil {
			return false
		}
		if n["type"] == "tab" || n["type"] == "http in" && n["wires"] != nil {
			return true
		}
	}
	return false
}

func (r *Report) vendor(w object) {
	r.Name = text(w["name"])
	if r.Name == "" {
		r.Name = text(w["displayName"])
	}
	r.add(model.Node{Name: "Trigger", Type: start})
	switch {
	case w["format"] == "m9m.portable/v1":
		r.Source = "portable"
		r.portable(w)
	case w["nodeRed"] != nil:
		r.Source = "node-red"
		r.nodeRed(w)
	case w["StartAt"] != nil || w["States"] != nil:
		r.Source = "step-functions"
		r.asl(w)
	case w["flow"] != nil || w["blueprint"] != nil:
		r.Source = "make"
		if b := obj(w["blueprint"]); b != nil {
			w = b
		}
		r.makeFlow(w)
	case w["trigger"] != nil || obj(w["version"])["trigger"] != nil || obj(w["template"])["trigger"] != nil:
		r.Source = "activepieces"
		if v := obj(w["version"]); v != nil {
			w = v
		} else if t := obj(w["template"]); t != nil {
			w = t
		}
		if r.Name == "" {
			r.Name = text(w["displayName"])
		}
		r.pieces(obj(w["trigger"]))
	default:
		r.microsoft(w)
	}
	if r.Name == "" {
		r.Name = r.Source + " workflow"
	}
	if len(r.Steps) == 0 || len(r.Steps) > 128 || len(r.Package.Workflow.Nodes) < 2 {
		r.issue("Workflow", "expected a trigger and a supported data mapping or action")
	}
}

func (r *Report) project(fields object) {
	r.add(model.Node{Name: fmt.Sprintf("Mapping %d", len(r.Package.Workflow.Nodes)), Type: projection.Type, Parameters: object{"fields": fields, "keep": false}})
}

func pathField(value string) object {
	if !safePath.MatchString(value) || sensitive.MatchString(value) {
		return nil
	}
	return object{"path": value}
}

// Any unmatched expression, nested mapping, or dynamic key blocks the entire
// workflow. Do not silently send template syntax as a literal.
func (r *Report) mapValues(data object, parse func(string) object) {
	fields := object{}
	for key, v := range data {
		var f object
		if s, ok := v.(string); ok && (strings.HasPrefix(s, "@") || strings.Contains(s, "{{") || strings.Contains(s, "@{")) {
			f = parse(s)
		} else if scalar, ok := field(v, ""); ok && !strings.Contains(text(v), "{{") {
			f = scalar
		}
		if f == nil || sensitive.MatchString(key) {
			r.issue("Mapping", "unsupported expression, field or value")
			return
		}
		fields[key] = f
	}
	r.project(fields)
}

func (r *Report) portable(w object) {
	r.Steps = append(r.Steps, "Captured event")
	if !only(w, "format", "vendor", "name", "fields", "delivery", "filter") || text(w["vendor"]) == "" {
		r.issue("Portable", "specify vendor, name, fields and optional delivery or filter")
	}
	if filter := w["filter"]; filter != nil {
		b, err := json.Marshal(filter)
		var d Decision
		if err != nil || Decode(b, &d) != nil || d.Otherwise != nil {
			r.issue("Filter", "use a list of comparison rules")
			return
		}
		r.Package.Decision = &d
		r.Steps = append(r.Steps, "Filter")
	}
	if w["delivery"] != nil {
		r.Package.Delivery = text(w["delivery"])
	}
	r.Steps = append(r.Steps, "Map fields · "+r.Package.Delivery)
	fields := obj(w["fields"])
	for k, v := range fields {
		b, _ := json.Marshal(v)
		if sensitive.MatchString(k) || sensitive.Match(b) {
			r.issue("Portable", "remove sensitive fields")
		}
	}
	r.project(fields)
}

func (r *Report) asl(w object) {
	states := obj(w["States"])
	if !only(w, "name", "StartAt", "States", "Comment", "Version", "QueryLanguage") || w["QueryLanguage"] != nil && w["QueryLanguage"] != "JSONPath" || len(states) > 127 {
		r.issue("ASL", "use JSONPath with linear Pass states")
		return
	}
	name := text(w["StartAt"])
	seen := map[string]bool{}
	for name != "" {
		s := obj(states[name])
		r.Steps = append(r.Steps, name+" · "+text(s["Type"]))
		if s == nil || seen[name] {
			r.issue(name, "cycle or missing state")
			return
		}
		seen[name] = true
		if s["Type"] == "Succeed" && only(s, "Type", "Comment") {
			break
		}
		if s["Type"] != "Pass" || !only(s, "Type", "Parameters", "Next", "End", "Comment", "ResultPath", "InputPath", "OutputPath") ||
			(s["End"] == true) == (text(s["Next"]) != "") {
			r.issue(name, "use Pass Parameters and Next or End")
			return
		}
		for _, key := range []string{"InputPath", "ResultPath", "OutputPath"} {
			if v, ok := s[key]; ok && v != "$" {
				r.issue(name, "only the root path is supported")
				return
			}
		}
		fields := object{}
		for key, v := range obj(s["Parameters"]) {
			target, ref := strings.CutSuffix(key, ".$")
			var f object
			if ref {
				if path, ok := strings.CutPrefix(text(v), "$."); ok {
					f = pathField(path)
				}
			} else if scalar, ok := field(v, ""); ok && !strings.Contains(text(v), "{{") {
				f = scalar
			}
			if f == nil || fields[target] != nil || sensitive.MatchString(target) {
				r.issue(name, "expected unique scalar fields and $.path references")
				return
			}
			fields[target] = f
		}
		r.project(fields)
		name = text(s["Next"])
	}
	if len(states) != len(seen) {
		r.issue("ASL", "unreachable states")
	}
}

var makePath = regexp.MustCompile(`^\{\{([0-9]+)\.([a-zA-Z0-9_.-]+)\}\}$`)

func (r *Report) makeFlow(w object) {
	steps, _ := w["flow"].([]any)
	if len(steps) < 2 || len(steps) > 128 {
		r.issue("Make", "expected 2–128 modules")
		return
	}
	from := ""
	seen := map[string]bool{}
	for i, raw := range steps {
		s := obj(raw)
		kind := text(s["module"])
		id := fmt.Sprint(s["id"])
		r.Steps = append(r.Steps, id+" · "+kind)
		if seen[id] || s["id"] == nil || s["filter"] != nil || s["onerror"] != nil || s["routes"] != nil || s["disabled"] == true {
			r.issue(id, "check module IDs, routes, filters or error handling")
			return
		}
		seen[id] = true
		if i == 0 {
			if kind != "gateway:CustomWebHook" || !emptyOptions(s["mapper"]) {
				r.issue(id, "start with a custom webhook")
			}
			from = id
			continue
		}
		m := obj(s["mapper"])
		data := object{}
		switch kind {
		case "util:SetVariables":
			if !only(m, "variables", "scope") || m["scope"] != nil && m["scope"] != "roundtrip" {
				r.issue(id, "use one-cycle variables")
			}
			rows, _ := m["variables"].([]any)
			for _, raw := range rows {
				row := obj(raw)
				key := text(row["name"])
				_, exists := data[key]
				_, has := row["value"]
				if exists || !has || !only(row, "name", "value") {
					r.issue(id, "expected unique variable assignments")
					return
				}
				data[key] = row["value"]
			}
		case "http:ActionSendData":
			if i != len(steps)-1 || !strings.EqualFold(text(m["method"]), "post") || !fixedURL(m["url"]) || m["bodyType"] != "raw" || m["contentType"] != "application/json" ||
				!only(m, "method", "url", "bodyType", "contentType", "data", "parseResponse", "headers", "qs") || !emptyList(m["headers"]) || !emptyList(m["qs"]) || json.Unmarshal([]byte(text(m["data"])), &data) != nil {
				r.issue(id, "use a terminal raw JSON POST without headers or query parameters")
				return
			}
			r.Package.Delivery = "post"
		default:
			r.issue(id, "unsupported Make module "+kind)
			return
		}
		r.mapValues(data, func(s string) object {
			match := makePath.FindStringSubmatch(s)
			if match == nil || match[1] != from {
				return nil
			}
			return pathField(match[2])
		})
		from = id
	}
}

func emptyList(v any) bool { a, ok := v.([]any); return v == nil || ok && len(a) == 0 }

func (r *Report) pieces(trigger object) {
	settings := obj(trigger["settings"])
	r.Steps = append(r.Steps, "Webhook")
	if settings["pieceName"] != "@activepieces/piece-webhook" || settings["triggerName"] != "catch_webhook" || !emptyOptions(settings["input"]) || trigger["skip"] == true {
		r.issue("Activepieces", "use a Catch Webhook trigger without custom options")
	}
	action := obj(trigger["nextAction"])
	conf := obj(action["settings"])
	input := obj(conf["input"])
	r.Steps = append(r.Steps, text(action["name"])+" · "+text(conf["actionName"]))
	body := obj(input["body"])
	if action["nextAction"] != nil || action["skip"] == true || conf["pieceName"] != "@activepieces/piece-http" || conf["actionName"] != "send_request" ||
		!strings.EqualFold(text(input["method"]), "post") || !fixedURL(input["url"]) || !only(input, "method", "url", "body", "body_type", "headers", "queryParams", "authType") ||
		!emptyOptions(input["headers"]) || !emptyOptions(input["queryParams"]) || input["body_type"] != "json" || input["authType"] != nil && input["authType"] != "NONE" ||
		!emptyOptions(conf["errorHandlingOptions"]) || !only(body, "data") {
		r.issue("Activepieces", "use one final HTTP JSON POST with default settings")
		return
	}
	r.Package.Delivery = "post"
	r.mapValues(obj(body["data"]), func(s string) object {
		if !strings.HasPrefix(s, "{{trigger.") || !strings.HasSuffix(s, "}}") {
			return nil
		}
		return pathField(strings.TrimSuffix(strings.TrimPrefix(s, "{{trigger."), "}}"))
	})
}

var triggerBody = regexp.MustCompile(`^@triggerBody\(\)((?:\??\['[A-Za-z_][A-Za-z0-9_-]*'\])+)$`)
var bracket = regexp.MustCompile(`\['([^']+)'\]`)

func (r *Report) microsoft(w object) {
	properties := obj(w["properties"])
	d := w
	if v := obj(properties["definition"]); v != nil {
		d = v
	} else if v := obj(w["definition"]); v != nil {
		d = v
	}
	if text(properties["displayName"]) != "" {
		r.Name = text(properties["displayName"])
	}
	r.Source = "logic-apps"
	if strings.EqualFold(text(w["type"]), "Microsoft.Flow/flows") || properties["connectionReferences"] != nil || strings.Contains(text(d["$schema"]), "Microsoft.Flow") {
		r.Source = "power-automate"
	}
	triggers := obj(d["triggers"])
	actions := obj(d["actions"])
	if len(triggers) != 1 || len(actions) != 1 || !emptyOptions(d["outputs"]) {
		r.issue("Definition", "use one HTTP Request and one Compose, Response or HTTP action")
		return
	}
	for name, raw := range triggers {
		t := obj(raw)
		r.Steps = append(r.Steps, name+" · "+text(t["type"]))
		in := obj(t["inputs"])
		if t["type"] != "Request" || t["kind"] != nil && t["kind"] != "Http" && t["kind"] != "Button" ||
			!only(t, "type", "kind", "inputs", "metadata") || !only(in, "schema", "method") || in["method"] != nil && in["method"] != "POST" {
			r.issue(name, "capture the POST request body; custom triggers and conditions require review")
		}
	}
	for name, raw := range actions {
		a := obj(raw)
		r.Steps = append(r.Steps, name+" · "+text(a["type"]))
		if !only(a, "type", "kind", "inputs", "runAfter", "metadata") || !emptyOptions(a["runAfter"]) {
			r.issue(name, "review action dependencies or settings")
		}
		in := obj(a["inputs"])
		var data object
		switch a["type"] {
		case "Compose":
			data = in
		case "Response":
			if !only(in, "body", "statusCode") || in["statusCode"] != float64(200) {
				r.issue(name, "expected a plain 200 JSON response")
			}
			data = obj(in["body"])
		case "Http":
			if !only(in, "body", "method", "uri") || in["method"] != "POST" || !fixedURL(in["uri"]) || strings.Contains(text(in["uri"]), "@{") {
				r.issue(name, "expected a fixed JSON POST")
			}
			data = obj(in["body"])
			r.Package.Delivery = "post"
		default:
			r.issue(name, "unsupported Microsoft action")
			return
		}
		r.mapValues(data, func(s string) object {
			if !triggerBody.MatchString(s) {
				return nil
			}
			var path []string
			for _, m := range bracket.FindAllStringSubmatch(s, -1) {
				path = append(path, m[1])
			}
			return pathField(strings.Join(path, "."))
		})
	}
}

// Node-RED HTTP nodes operate on msg.payload. Replay captures just the body.
func (r *Report) nodeRed(w object) {
	nodes, _ := w["nodeRed"].([]any)
	byID := map[string]object{}
	head, tab := "", ""
	if len(nodes) > 129 {
		r.issue("Flow", "split into single tabs of up to 128 nodes")
		return
	}
	for _, raw := range nodes {
		node := obj(raw)
		id := text(node["id"])
		if id == "" || byID[id] != nil || id == tab || node["d"] == true {
			r.issue("Flow", "check disabled nodes and unique IDs")
			return
		}
		if node["type"] == "tab" {
			if tab != "" || node["disabled"] == true {
				r.issue("Flow", "export a single enabled tab")
				return
			}
			tab = id
			r.Name = text(node["label"])
			continue
		}
		byID[id] = node
		if node["type"] == "http in" {
			head = id
		}
	}
	for head != "" {
		node := byID[head]
		delete(byID, head)
		if node == nil || tab != "" && node["z"] != tab {
			r.issue("Flow", "check node wiring, tab and cycles")
			return
		}
		r.Steps = append(r.Steps, head+" · "+text(node["type"]))
		switch node["type"] {
		case "http in":
			if len(r.Steps) != 1 || node["method"] != "post" || node["upload"] == true {
				r.issue(head, "use a POST HTTP In node without uploads")
			}
		case "change":
			rules, _ := node["rules"].([]any)
			rule := obj(first(rules))
			if len(rules) != 1 || rule["t"] != "set" || rule["pt"] != "msg" || rule["p"] != "payload" {
				r.issue(head, "set msg.payload once")
				return
			}
			switch rule["tot"] {
			case "json":
				var data object
				if json.Unmarshal([]byte(text(rule["to"])), &data) != nil {
					r.issue(head, "expected a JSON object")
					return
				}
				r.mapValues(data, func(string) object { return nil })
			case "msg":
				path, ok := strings.CutPrefix(text(rule["to"]), "payload.")
				if !ok || pathField(path) == nil {
					r.issue(head, "select a payload object path")
					return
				}
				r.add(model.Node{Name: fmt.Sprintf("Select %d", len(r.Package.Workflow.Nodes)), Type: projection.Type, Parameters: object{"select": path}})
			default:
				r.issue(head, "use a JSON literal or msg.payload object; code requires review")
			}
		case "http response":
			if len(byID) > 0 || !emptyList(node["wires"]) || !emptyOptions(node["headers"]) || node["statusCode"] != nil && node["statusCode"] != "" && node["statusCode"] != "200" && node["statusCode"] != float64(200) {
				r.issue(head, "check disconnected nodes and response options")
			}
			return
		default:
			r.issue(head, "unsupported Node-RED node")
			return
		}
		outputs, _ := node["wires"].([]any)
		edges, _ := first(outputs).([]any)
		if len(outputs) != 1 || len(edges) != 1 || text(edges[0]) == "" {
			r.issue(head, "connect exactly one next node")
			return
		}
		head = text(edges[0])
	}
	r.issue("Flow", "connect HTTP In to Change and HTTP Response")
}

func first(items []any) any {
	if len(items) == 0 {
		return nil
	}
	return items[0]
}
