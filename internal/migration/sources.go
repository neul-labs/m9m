package migration

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/projection"
)

func text(v any) string { s, _ := v.(string); return s }
func obj(v any) object  { o, _ := v.(object); return o }

func emptyOptions(v any) bool {
	return v == nil || (obj(v) != nil && len(obj(v)) == 0)
}

func only(p object, keys ...string) bool {
	for k := range p {
		found := false
		for _, key := range keys {
			if k == key {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (r *Report) n8n(w object, nodes []any) {
	if len(nodes) == 0 || len(nodes) > 128 {
		r.issue("Export", "expected 1–128 steps")
		return
	}
	byName := map[string]object{}
	gate, fallback := "", ""
	for _, v := range nodes {
		n := obj(v)
		name, kind := text(n["name"]), text(n["type"])
		r.Steps = append(r.Steps, name+" · "+kind)
		for key := range obj(n["credentials"]) {
			r.Connections = append(r.Connections, key)
		}
		if kind == "n8n-nodes-base.executeWorkflow" {
			id := obj(n["parameters"])["workflowId"]
			if obj(id) != nil {
				id = obj(id)["value"]
			}
			label := text(id)
			if label == "" || strings.HasPrefix(label, "=") {
				label = "dynamic workflow"
			}
			r.Dependencies = append(r.Dependencies, label)
		}
		if name == "" || byName[name] != nil {
			r.issue("Graph", "give each node a unique name")
			return
		}
		byName[name] = n
		if kind == "n8n-nodes-base.if" || kind == "n8n-nodes-base.filter" {
			if gate != "" {
				r.issue(name, "only one condition per workflow is supported")
				return
			}
			gate = name
		}
	}
	next := map[string]string{}
	incoming := map[string]bool{}
	if w["connections"] != nil && obj(w["connections"]) == nil {
		r.issue("Graph", "expected a connections object")
	}
	if obj(w["settings"])["errorWorkflow"] != nil {
		r.issue("Workflow", "migrate the error workflow separately before cutover")
	}
	for from, raw := range obj(w["connections"]) {
		c := obj(raw)
		outputs, ok := c["main"].([]any)
		if from == gate && byName[from]["type"] == "n8n-nodes-base.if" && len(outputs) == 2 {
			edges, valid := outputs[1].([]any)
			if !valid || len(edges) > 1 {
				r.issue(from, "connect at most one false branch")
				return
			}
			if len(edges) == 1 {
				edge := obj(edges[0])
				fallback = text(edge["node"])
				if byName[fallback] == nil || incoming[fallback] || edge["type"] != "main" || edge["index"] != float64(0) {
					r.issue(from, "invalid false branch or merge")
					return
				}
				incoming[fallback] = true
			}
			outputs = outputs[:1]
		}
		if byName[from] == nil || !only(c, "main") || !ok || len(outputs) > 1 {
			r.issue(from, "only one main output is supported")
			continue
		}
		if len(outputs) == 0 {
			continue
		}
		edges, ok := outputs[0].([]any)
		if !ok || len(edges) > 1 {
			r.issue(from, "split branches into separate workflows")
			continue
		}
		if len(edges) == 0 {
			continue
		}
		edge := obj(edges[0])
		to := text(edge["node"])
		if byName[to] == nil || incoming[to] || edge["type"] != "main" || edge["index"] != float64(0) {
			r.issue(from, "check target and input index; merges require review")
			continue
		}
		next[from], incoming[to] = to, true
	}
	head := ""
	for name := range byName {
		if !incoming[name] {
			if head != "" {
				r.issue("Graph", "connect all steps in one chain")
				return
			}
			head = name
		}
	}
	if gate != "" {
		r.split(byName, next, head, gate, fallback)
		return
	}
	for head != "" {
		n := byName[head]
		delete(byName, head)
		if n == nil {
			break
		}
		node := model.Node{Name: head, ID: text(n["id"])}
		node.TypeVersion, _ = n["typeVersion"].(float64)
		if pos, ok := n["position"].([]any); ok && len(pos) == 2 {
			x, _ := pos[0].(float64)
			y, _ := pos[1].(float64)
			node.Position = []int{int(x), int(y)}
		}
		if n["disabled"] == true || n["retryOnFail"] == true || n["continueOnFail"] == true || n["executeOnce"] == true || n["alwaysOutputData"] == true || (n["onError"] != nil && n["onError"] != "stopWorkflow") {
			r.issue(head, "review disabled steps, retry and error behaviour")
		}
		params := obj(n["parameters"])
		if n["parameters"] != nil && params == nil {
			r.issue(head, "expected a parameters object")
		}
		if !emptyOptions(n["credentials"]) && n["type"] != "n8n-nodes-base.slack" && n["type"] != "n8n-nodes-base.googleSheets" && n["type"] != "n8n-nodes-base.discord" && n["type"] != "n8n-nodes-base.github" {
			r.issue(head, "remove source credentials and bind a destination on Platform")
		}
		switch n["type"] {
		case "n8n-nodes-base.executeWorkflowTrigger":
			node.Type = start
			if !only(params, "inputSource") || (params["inputSource"] != nil && params["inputSource"] != "passthrough") {
				r.issue(head, "use a pass-through child workflow trigger")
			}
		case "n8n-nodes-base.executeWorkflow":
			childID := params["workflowId"]
			if obj(childID) != nil {
				childID = obj(childID)["value"]
			}
			steps, found := r.children[text(childID)]
			if !found || strings.HasPrefix(text(childID), "=") || !only(params, "workflowId", "source", "mode", "options") ||
				(params["source"] != nil && params["source"] != "database") || (params["mode"] != nil && params["mode"] != "once" && params["mode"] != "each") ||
				!only(obj(params["options"]), "waitForSubWorkflow") || obj(params["options"])["waitForSubWorkflow"] == false {
				r.issue(head, "include a unique, synchronous pass-through child in the same export; nested calls and explicit input mappings require review")
				break
			}
			if len(steps)+len(r.Package.Workflow.Nodes) >= 128 {
				r.issue(head, "expanded workflow exceeds 128 nodes")
				return
			}
			node.Type = noop
			r.add(node)
			for _, step := range steps {
				step.ID = ""
				step.Name = head + " / " + step.Name
				r.add(step)
			}
			head = next[head]
			continue
		case start, "n8n-nodes-base.manualTrigger":
			node.Type = start
			if len(params) > 0 {
				r.issue(head, "review trigger parameters")
			}
		case "n8n-nodes-base.scheduleTrigger":
			node.Type = start
			intervals, _ := obj(params["rule"])["interval"].([]any)
			if len(intervals) != 1 || !only(params, "rule") || !only(obj(params["rule"]), "interval") {
				r.issue(head, "use one fixed minute interval")
				break
			}
			interval := obj(intervals[0])
			minutes, _ := interval["minutesInterval"].(float64)
			if interval["field"] != "minutes" || !only(interval, "field", "minutesInterval") || minutes < 1 || minutes > 1440 || minutes != float64(int(minutes)) {
				r.issue(head, "only fixed minute intervals are supported")
				break
			}
			r.Package.IntervalMinutes = int(minutes)
		case "n8n-nodes-base.webhook":
			node.Type = start
			if params["httpMethod"] != "POST" || !only(params, "httpMethod", "path", "options", "authentication") || !emptyOptions(params["options"]) || (params["authentication"] != nil && params["authentication"] != "none") {
				r.issue(head, "requires a simple POST trigger; send its captured output to the new endpoint")
			}
		case noop:
			node.Type = noop
			if len(params) > 0 {
				r.issue(head, "unexpected NoOp parameters")
			}
		case "n8n-nodes-base.set":
			r.set(&node, params)
		case "n8n-nodes-base.github":
			if next[head] != "" || params["resource"] != "issue" || params["operation"] != "create" ||
				!only(params, "authentication", "resource", "operation", "owner", "repository", "title", "body", "additionalFields") ||
				!emptyOptions(params["additionalFields"]) || !fixedID(params["owner"]) || !fixedID(params["repository"]) {
				r.issue(head, "use a final GitHub create issue with a fixed owner/repository and plain title and body")
			}
			r.githubIssue(&node, params, "")
		case "n8n-nodes-base.googleSheets":
			columns := obj(params["columns"])
			if next[head] != "" || params["operation"] != "append" || (params["resource"] != nil && params["resource"] != "sheet") ||
				!only(params, "operation", "resource", "authentication", "documentId", "sheetName", "columns", "options") ||
				!emptyOptions(params["options"]) || columns["mappingMode"] != "defineBelow" || columns["attemptToConvertTypes"] == true || columns["convertFieldsToString"] == true {
				r.issue(head, "use a final Google Sheets append with manually mapped columns and default options")
			}
			r.Package.Delivery = "sheets"
			r.mapping(&node, obj(columns["value"]), "")
		case "n8n-nodes-base.discord":
			if next[head] != "" || !only(params, "authentication", "resource", "operation", "content", "options") ||
				params["authentication"] != "webhook" || (params["operation"] != nil && params["operation"] != "send") || !emptyOptions(params["options"]) || text(params["content"]) == "" {
				r.issue(head, "use a final Discord webhook with plain content")
			}
			r.Package.Delivery = "discord"
			r.mapping(&node, object{"content": params["content"]}, "")
		case "n8n-nodes-base.slack":
			if next[head] != "" || !only(params, "resource", "operation", "select", "channelId", "channel", "text", "otherOptions", "authentication") ||
				(params["resource"] != nil && params["resource"] != "message") || (params["operation"] != nil && params["operation"] != "post") ||
				!emptyOptions(params["otherOptions"]) || text(params["text"]) == "" || (params["select"] != nil && params["select"] != "channel") {
				r.issue(head, "only a final plain Slack channel message can use a replacement webhook")
			}
			channel := params["channelId"]
			if channel == nil {
				channel = params["channel"]
			}
			if obj(channel) != nil {
				channel = obj(channel)["value"]
			}
			if text(channel) == "" || strings.Contains(text(channel), "{{") || strings.HasPrefix(text(channel), "=") {
				r.issue(head, "use a fixed Slack channel and bind its incoming webhook on Platform")
			}
			r.Package.Delivery = "slack"
			r.fields(&node, []any{object{"name": "text", "value": params["text"]}}, false)
		case "n8n-nodes-base.httpRequest":
			if next[head] != "" || params["method"] != "POST" || params["sendBody"] != true || !only(params, "method", "url", "sendBody", "contentType", "bodyParameters", "options") || !emptyOptions(params["options"]) || (params["contentType"] != nil && params["contentType"] != "json") || !fixedURL(params["url"]) {
				r.issue(head, "only terminal JSON POST with individual body fields is supported")
			}
			r.Package.Delivery = "post"
			r.fields(&node, obj(params["bodyParameters"])["parameters"], false)
		default:
			r.issue(head, "unsupported operation "+text(n["type"])+"; replace or split before importing")
		}
		r.add(node)
		head = next[head]
	}
	if len(byName) > 0 {
		r.issue("Graph", "remove cycles or disconnected steps")
	}
}

func (r *Report) set(n *model.Node, p object) {
	if !only(p, "assignments", "includeOtherFields", "options", "mode", "values", "keepOnlySet") || !emptyOptions(p["options"]) || (p["mode"] != nil && p["mode"] != "manual") {
		r.issue(n.Name, "only manual field assignments with default options are supported")
	}
	if values := obj(p["values"]); values != nil {
		if !only(values, "string", "number", "boolean") || p["assignments"] != nil || p["includeOtherFields"] != nil {
			r.issue(n.Name, "review legacy Set types")
		}
		var rows []any
		for _, k := range []string{"string", "number", "boolean"} {
			items, ok := values[k].([]any)
			if !ok && values[k] != nil {
				r.issue(n.Name, "invalid legacy field list")
			}
			rows = append(rows, items...)
		}
		r.fields(n, rows, p["keepOnlySet"] != true)
		return
	}
	rows := p["assignments"]
	if p["keepOnlySet"] != nil || p["values"] != nil {
		r.issue(n.Name, "do not mix legacy and current Set options")
	}
	if group := obj(rows); group != nil {
		rows = group["assignments"]
	}
	r.fields(n, rows, p["includeOtherFields"] == true)
}

var reference = regexp.MustCompile(`^=\{\{\s*\$json\.([A-Za-z0-9_.-]+)\s*\}\}$`)
var zapReference = regexp.MustCompile(`^\{\{([0-9]+)__([A-Za-z0-9_-]+)\}\}$`)
var placeholder = regexp.MustCompile(`\{\{[^{}]+\}\}`)
var sensitive = regexp.MustCompile(`(?i)password|authorization|secret|token|api[_-]?key|cookie`)

func fixedURL(v any) bool {
	s := text(v)
	return (strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")) && !strings.Contains(s, "{{")
}

func field(v any, trigger string) (object, bool) {
	switch s := v.(type) {
	case string:
		if sensitive.MatchString(s) {
			return nil, false
		}
		if strings.Contains(s, "{{") {
			if trigger == "" && !strings.HasPrefix(s, "=") {
				return nil, false
			}
			if trigger == "" {
				s = s[1:]
			}
			var parts []any
			for _, token := range placeholder.FindAllString(s, 65) {
				prefix, rest, _ := strings.Cut(s, token)
				if strings.Contains(prefix, "{{") || strings.Contains(prefix, "}}") {
					return nil, false
				}
				if prefix != "" {
					parts = append(parts, object{"literal": prefix})
				}
				path := ""
				if trigger == "" {
					if match := reference.FindStringSubmatch("=" + token); match != nil {
						path = match[1]
					}
				} else if match := zapReference.FindStringSubmatch(token); match != nil && match[1] == trigger {
					path = strings.ReplaceAll(match[2], "__", ".")
				}
				if path == "" {
					return nil, false
				}
				parts = append(parts, object{"path": path})
				s = rest
			}
			if strings.Contains(s, "{{") || strings.Contains(s, "}}") {
				return nil, false
			}
			if s != "" {
				parts = append(parts, object{"literal": s})
			}
			if len(parts) == 1 {
				return obj(parts[0]), true
			}
			return object{"parts": parts}, true
		}
		if strings.HasPrefix(s, "=") || strings.Contains(s, "}}") {
			return nil, false
		}
	case float64, bool, nil:
	default:
		return nil, false
	}
	return object{"literal": v}, true
}

func (r *Report) fields(n *model.Node, raw any, keep bool) {
	rows, _ := raw.([]any)
	fields := object{}
	for _, v := range rows {
		row := obj(v)
		key := text(row["name"])
		value, exists := row["value"]
		f, ok := field(value, "")
		if !ok || !exists || sensitive.MatchString(key) || fields[key] != nil || !only(row, "id", "name", "type", "value") {
			r.issue(n.Name, "use unique, non-sensitive scalar fields or ={{ $json.field }} expressions")
			return
		}
		fields[key] = f
	}
	n.Type = projection.Type
	n.Parameters = object{"fields": fields, "keep": keep}
}

func (r *Report) mapping(n *model.Node, data object, trigger string) {
	fields := object{}
	for key, v := range data {
		f, ok := field(v, trigger)
		if !ok || sensitive.MatchString(key) {
			r.issue(n.Name, "use simple field names, literal values or message templates with trigger fields")
			return
		}
		fields[key] = f
	}
	n.Type = projection.Type
	n.Parameters = object{"fields": fields, "keep": false}
}

// Classic Zap exports key steps by ID. Parent IDs define order; JSON member
// order and lexical ordering of step numbers do not.
func (r *Report) zap(nodes object) {
	if len(nodes) < 1 || len(nodes) > 128 {
		r.issue("Zap", "expected 1–128 steps")
		return
	}
	keys := make([]string, 0, len(nodes))
	for k := range nodes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	children := map[string]string{}
	for _, k := range keys {
		step := obj(nodes[k])
		r.Steps = append(r.Steps, k+" · "+text(step["selected_api"])+" / "+text(step["action"]))
		if step["authentication_id"] != nil {
			r.Connections = append(r.Connections, text(step["selected_api"]))
		}
		parent := ""
		if v := step["parent_id"]; v != nil {
			parent = fmt.Sprint(v)
		}
		if k == "" || children[parent] != "" || (parent != "" && nodes[parent] == nil) {
			r.issue("Zap", "check parent IDs; paths require manual review")
			return
		}
		children[parent] = k
	}
	trigger := children[""]
	for id := trigger; id != ""; id = children[id] {
		step := obj(nodes[id])
		if step == nil {
			break
		}
		delete(nodes, id)
		app, _, _ := strings.Cut(text(step["selected_api"]), "@")
		action := text(step["action"])
		name := id + " " + action
		p := obj(step["params"])
		n := model.Node{ID: id, Name: name, TypeVersion: 1}
		if step["params"] != nil && p == nil {
			r.issue(name, "invalid Zap parameters")
		}
		if id == trigger {
			n.Type = start
			if app != "WebHookAPI" || (action != "hook_v2" && action != "hook" && action != "catch_hook") || len(p) != 0 {
				r.issue(name, "requires Webhooks by Zapier Catch Hook without child key")
			}
		} else {
			data := object{}
			switch {
			case app == "GitHubAPI" && action == "create_issue":
				if children[id] != "" || !only(p, "repo", "title", "body") || !fixedID(p["repo"]) {
					r.issue(name, "use a final GitHub create issue with a fixed repository and plain title and body")
				}
				r.githubIssue(&n, p, trigger)
				r.add(n)
				continue
			case app == "WebHookAPI" && (action == "post" || action == "post_v2"):
				r.Package.Delivery = "post"
				if !only(p, "url", "payload_type", "data") || p["payload_type"] != "json" || !fixedURL(p["url"]) {
					r.issue(name, "use a JSON POST without extra options")
				}
				data = obj(p["data"])
			case app == "SlackAPI" && (action == "channel_message" || action == "send_channel_message"):
				r.Package.Delivery = "slack"
				if !only(p, "channel", "text") || text(p["text"]) == "" || strings.Contains(text(p["channel"]), "{{") {
					r.issue(name, "use a fixed channel and plain message text")
				}
				data["text"] = p["text"]
			case app == "GoogleSheetsV2API" && (action == "add_row" || action == "create_row"):
				r.Package.Delivery = "sheets"
				for k, v := range p {
					if k == "spreadsheet" || k == "worksheet" || k == "drive" {
						continue
					}
					if !strings.HasPrefix(k, "COL$") {
						r.issue(name, "only fixed Google Sheets columns are supported")
						break
					}
					data[strings.TrimPrefix(k, "COL$")] = v
				}
			case app == "FilterAPI" && action == "filter":
				if r.Package.Decision != nil || children[id] == "" || !only(p, "filter_criteria") {
					r.issue(name, "use a single filter before delivery")
				}
				d := &Decision{}
				rows, _ := p["filter_criteria"].([]any)
				for _, raw := range rows {
					row := obj(raw)
					f, ok := field(row["key"], trigger)
					op := map[string]string{"exact": "equals", "icontains": "contains", "iexact": "equals", "contains": "contains", "startswith": "startsWith", "endswith": "endsWith"}[text(row["match"])]
					if !ok || text(f["path"]) == "" || op == "" || !only(row, "key", "match", "value", "action", "group") ||
						(row["action"] != nil && row["action"] != "continue") || (row["group"] != nil && row["group"] != float64(1)) ||
						strings.Contains(text(row["value"]), "{{") || sensitive.MatchString(text(row["value"])) {
						r.issue(name, "review filter comparison")
						break
					}
					d.Rules = append(d.Rules, Rule{Path: text(f["path"]), Op: op, Value: row["value"], Fold: strings.HasPrefix(text(row["match"]), "i")})
				}
				r.Package.Decision = d
				n.Type = noop
				r.add(n)
				continue
			default:
				r.issue(name, "unsupported Zap operation "+app+" / "+action)
			}
			if children[id] != "" {
				r.issue(name, "delivery must be the last step")
			}
			r.mapping(&n, data, trigger)
		}
		r.add(n)
	}
	if len(nodes) > 0 {
		r.issue("Zap", "cyclic or disconnected steps")
	}
}

// Decode rejects trailing input and misspelled release fields.
func Decode(raw []byte, v any) error {
	if len(raw) > MaxBytes || !json.Valid(raw) {
		return fmt.Errorf("provide valid JSON up to 8 MiB")
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil {
		return fmt.Errorf("unexpected JSON format")
	}
	return nil
}
