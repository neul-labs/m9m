package langchain

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"

	"github.com/neul-labs/m9m/internal/connections"
	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// Tool is a tool the agent can call.
type Tool struct {
	Spec ToolSpec
	// stringInput: the tool takes one string ("input"), as LangChain's
	// DynamicTool does.
	stringInput bool
	Run         func(ctx context.Context, args map[string]interface{}) (string, error)
}

func stringInputSchema(desc string) map[string]interface{} {
	return map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"input": map[string]interface{}{"type": "string", "description": desc}},
		"required":   []interface{}{"input"},
	}
}

func inputString(args map[string]interface{}) string {
	if s, ok := args["input"].(string); ok {
		return s
	}
	if len(args) == 1 {
		for _, v := range args {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	b, _ := json.Marshal(args)
	return string(b)
}

// WorkflowLoader loads a workflow by id, for toolWorkflow nodes whose
// source is "database". The server wires one up with SetWorkflowLoader.
type WorkflowLoader func(ctx context.Context, id string) (*model.Workflow, error)

// WorkflowRunner runs a workflow and returns its result items.
type WorkflowRunner func(ctx context.Context, wf *model.Workflow, input []model.DataItem) ([]model.DataItem, error)

var hooks struct {
	sync.RWMutex
	loader WorkflowLoader
	runner WorkflowRunner
}

// SetWorkflowLoader lets toolWorkflow load sub-workflows by id.
func SetWorkflowLoader(l WorkflowLoader) {
	hooks.Lock()
	hooks.loader = l
	hooks.Unlock()
}

// SetWorkflowRunner sets how toolWorkflow runs sub-workflows. Register
// sets it to the engine the nodes are registered on.
func SetWorkflowRunner(r WorkflowRunner) {
	hooks.Lock()
	hooks.runner = r
	hooks.Unlock()
}

// unsupportedTools are imported but fail with a clear error when an agent
// would use them.
var unsupportedTools = map[string]string{
	"toolWikipedia":       "the Wikipedia tool is not supported by m9m yet",
	"toolSerpApi":         "the SerpAPI tool is not supported by m9m yet",
	"toolWolframAlpha":    "the Wolfram|Alpha tool is not supported by m9m yet",
	"toolVectorStore":     "vector store tools are not supported by m9m yet",
	"toolSearXng":         "the SearXNG tool is not supported by m9m yet",
	"mcpClientTool":       "the MCP Client tool is not supported by m9m yet",
	"toolExecutor":        "the tool executor is not supported by m9m yet",
	"retrieverWorkflow":   "workflow retrievers are not supported by m9m yet",
	"agentTool":           "agents as tools are not supported by m9m yet",
	"toolAiAgent":         "agents as tools are not supported by m9m yet",
	"vectorStoreInMemory": "vector stores are not supported by m9m yet",
}

// tools builds the root's connected tools.
func (r *rootContext) tools() ([]Tool, error) {
	var out []Tool
	seen := map[string]bool{}
	for _, sub := range r.ofType("ai_tool") {
		t, err := r.buildTool(sub)
		if err != nil {
			return nil, err
		}
		if seen[t.Spec.Name] {
			return nil, fmt.Errorf("%s: two tools are named %q; tool names must be unique", sub.Node.Name, t.Spec.Name)
		}
		seen[t.Spec.Name] = true
		out = append(out, t)
	}
	return out, nil
}

func (r *rootContext) buildTool(sub connections.SubNode) (Tool, error) {
	short := shortType(sub.Node.Type)
	if why, ok := unsupportedTools[short]; ok || !strings.HasPrefix(short, "tool") {
		if !ok {
			why = "it is not supported as an agent tool by m9m yet"
		}
		return Tool{}, fmt.Errorf("%s (%s): %s", sub.Node.Name, sub.Node.Type, why)
	}
	// toolCode keeps its code raw: only "=" parameters are resolved.
	p, err := r.params(sub)
	if err != nil {
		return Tool{}, err
	}
	switch short {
	case "toolCalculator":
		return calculatorTool(), nil
	case "toolCode":
		return codeTool(sub, p)
	case "toolHttpRequest":
		return httpTool(sub, p)
	case "toolWorkflow":
		return workflowTool(sub, p)
	case "toolThink":
		return Tool{
			Spec:        ToolSpec{Name: "think", Description: str(p, "description", "Use the tool to think about something. It will not obtain new information or change anything, but just append the thought to the log."), Schema: stringInputSchema("A thought to think about.")},
			stringInput: true,
			Run:         func(_ context.Context, args map[string]interface{}) (string, error) { return inputString(args), nil },
		}, nil
	}
	return Tool{}, fmt.Errorf("%s (%s): this tool is not supported by m9m yet", sub.Node.Name, sub.Node.Type)
}

// ---- Calculator ----

var calcAllowed = regexp.MustCompile(`^[0-9+\-*/%().,^ \t\neEa-zA-Z_]*$`)
var calcIdent = regexp.MustCompile(`[a-zA-Z_][a-zA-Z0-9_]*`)
var calcNames = map[string]bool{
	"abs": true, "acos": true, "asin": true, "atan": true, "atan2": true, "ceil": true, "cos": true, "exp": true,
	"floor": true, "log": true, "max": true, "min": true, "pow": true, "round": true, "sin": true, "sqrt": true,
	"tan": true, "PI": true, "E": true, "pi": true, "e": true, "log10": true, "log2": true, "cbrt": true, "trunc": true,
}

// EvaluateMath evaluates an arithmetic expression (numbers, + - * / % ^,
// parentheses, Math functions such as sqrt, pi). Anything else is refused.
func EvaluateMath(expr string) (float64, error) {
	e := strings.TrimSpace(expr)
	if e == "" || !calcAllowed.MatchString(e) {
		return 0, fmt.Errorf("unsupported characters in expression %q", expr)
	}
	for _, id := range calcIdent.FindAllString(e, -1) {
		if !calcNames[id] && !regexp.MustCompile(`^[eE]$`).MatchString(id) {
			return 0, fmt.Errorf("unknown name %q in expression", id)
		}
	}
	e = strings.ReplaceAll(e, "^", "**")
	vm := goja.New()
	prelude := "var pi=Math.PI, e=Math.E, PI=Math.PI, E=Math.E; var abs=Math.abs,acos=Math.acos,asin=Math.asin,atan=Math.atan,atan2=Math.atan2,ceil=Math.ceil,cos=Math.cos,exp=Math.exp,floor=Math.floor,log=Math.log,max=Math.max,min=Math.min,pow=Math.pow,round=Math.round,sin=Math.sin,sqrt=Math.sqrt,tan=Math.tan,log10=Math.log10,log2=Math.log2,cbrt=Math.cbrt,trunc=Math.trunc;"
	timer := time.AfterFunc(2*time.Second, func() { vm.Interrupt("timeout") })
	defer timer.Stop()
	v, err := vm.RunString(prelude + "(" + e + ")")
	if err != nil {
		return 0, fmt.Errorf("cannot evaluate %q: %v", expr, err)
	}
	return v.ToFloat(), nil
}

func calculatorTool() Tool {
	return Tool{
		Spec: ToolSpec{
			Name:        "calculator",
			Description: "Useful for getting the result of a math expression. The input to this tool should be a valid mathematical expression that could be executed by a simple calculator.",
			Schema:      stringInputSchema("A math expression, e.g. (2 + 3) * 4"),
		},
		stringInput: true,
		Run: func(_ context.Context, args map[string]interface{}) (string, error) {
			v, err := EvaluateMath(inputString(args))
			if err != nil {
				return "", err
			}
			return formatNumber(v), nil
		},
	}
}

func formatNumber(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

// ---- Code tool ----

func schemaFromExample(v interface{}) map[string]interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		props := map[string]interface{}{}
		var req []interface{}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			props[k] = schemaFromExample(t[k])
			req = append(req, k)
		}
		return map[string]interface{}{"type": "object", "properties": props, "required": req}
	case []interface{}:
		s := map[string]interface{}{"type": "array"}
		if len(t) > 0 {
			s["items"] = schemaFromExample(t[0])
		}
		return s
	case string:
		return map[string]interface{}{"type": "string"}
	case bool:
		return map[string]interface{}{"type": "boolean"}
	case float64, int, int64:
		return map[string]interface{}{"type": "number"}
	}
	return map[string]interface{}{}
}

// toolSchema reads n8n's specifyInputSchema/schemaType/jsonSchemaExample/
// inputSchema; nil means the tool takes one string.
func toolSchema(p map[string]interface{}) (map[string]interface{}, error) {
	if !boolParam(p, "specifyInputSchema") {
		return nil, nil
	}
	switch str(p, "schemaType", "fromJson") {
	case "manual":
		var s map[string]interface{}
		if err := json.Unmarshal([]byte(str(p, "inputSchema", "{}")), &s); err != nil {
			return nil, fmt.Errorf("invalid input schema: %w", err)
		}
		return s, nil
	default:
		var ex interface{}
		if err := json.Unmarshal([]byte(str(p, "jsonSchemaExample", "{}")), &ex); err != nil {
			return nil, fmt.Errorf("invalid JSON example: %w", err)
		}
		s := schemaFromExample(ex)
		if s["type"] != "object" {
			s = map[string]interface{}{"type": "object", "properties": map[string]interface{}{"input": s}}
		}
		return s, nil
	}
}

func codeTool(sub connections.SubNode, p map[string]interface{}) (Tool, error) {
	lang := str(p, "language", "javaScript")
	if lang != "javaScript" {
		return Tool{}, fmt.Errorf("%s: the Code tool's %s language is not supported by m9m (use JavaScript)", sub.Node.Name, lang)
	}
	code := str(p, "jsCode", str(p, "code", ""))
	if code == "" {
		return Tool{}, fmt.Errorf("%s: the Code tool has no code", sub.Node.Name)
	}
	desc := str(p, "description", "Call this tool to run custom code")
	schema, err := toolSchema(p)
	if err != nil {
		return Tool{}, fmt.Errorf("%s: %w", sub.Node.Name, err)
	}
	t := Tool{Spec: ToolSpec{Name: sanitizeToolName(str(p, "name", sub.Node.Name)), Description: desc, Schema: schema}}
	if schema == nil {
		t.Spec.Schema = stringInputSchema("The input to the tool")
		t.stringInput = true
	}
	t.Run = func(ctx context.Context, args map[string]interface{}) (string, error) {
		var query interface{} = args
		if t.stringInput {
			query = inputString(args)
		}
		qj, _ := json.Marshal(query)
		js := "(function (query) {\n" + code + "\n})(" + string(qj) + ")"
		ectx := &expressions.ExpressionContext{ActiveNodeName: sub.Node.Name, ConnectionInputData: []model.DataItem{{JSON: map[string]interface{}{"query": query}}}, Workflow: &model.Workflow{}, AdditionalKeys: &expressions.AdditionalKeys{}}
		if rc := expressions.RunContextFrom(ctx); rc != nil {
			ectx = rc.ExpressionContext(ectx.ConnectionInputData, 0)
			ectx.ActiveNodeName = sub.Node.Name
		}
		v, err := expressions.ParamEvaluator().EvaluateCode(js, ectx)
		if err != nil {
			return "", err
		}
		switch r := v.(type) {
		case string:
			return r, nil
		case nil:
			return "", nil
		default:
			b, err := json.Marshal(r)
			if err != nil {
				return fmt.Sprint(r), nil
			}
			return string(b), nil
		}
	}
	return t, nil
}

// ---- HTTP Request tool ----

var placeholderRe = regexp.MustCompile(`\{([a-zA-Z0-9_]+)\}`)

type httpParam struct {
	name, provider, value, desc string
}

func httpParams(p map[string]interface{}, key string) []httpParam {
	coll, _ := p[key].(map[string]interface{})
	vals, _ := coll["values"].([]interface{})
	var out []httpParam
	for _, v := range vals {
		m, _ := v.(map[string]interface{})
		hp := httpParam{name: str(m, "name", ""), provider: str(m, "valueProvider", "modelRequired"), value: fmt.Sprint(m["value"])}
		if m["value"] == nil {
			hp.value = ""
		}
		if hp.name != "" {
			out = append(out, hp)
		}
	}
	return out
}

func httpTool(sub connections.SubNode, p map[string]interface{}) (Tool, error) {
	rawURL := str(p, "url", "")
	if rawURL == "" {
		return Tool{}, fmt.Errorf("%s: the HTTP Request tool has no URL", sub.Node.Name)
	}
	method := strings.ToUpper(str(p, "method", "GET"))
	var query, headers, body []httpParam
	if boolParam(p, "sendQuery") {
		query = httpParams(p, "parametersQuery")
	}
	if boolParam(p, "sendHeaders") {
		headers = httpParams(p, "parametersHeaders")
	}
	jsonBody := ""
	if boolParam(p, "sendBody") {
		if str(p, "specifyBody", "keypair") == "json" {
			jsonBody = str(p, "jsonBody", "")
		} else {
			body = httpParams(p, "parametersBody")
		}
	}
	// Placeholder descriptions.
	descs := map[string]string{}
	types := map[string]string{}
	if pd, ok := p["placeholderDefinitions"].(map[string]interface{}); ok {
		vals, _ := pd["values"].([]interface{})
		for _, v := range vals {
			m, _ := v.(map[string]interface{})
			descs[str(m, "name", "")] = str(m, "description", "")
			types[str(m, "name", "")] = str(m, "type", "string")
		}
	}
	props := map[string]interface{}{}
	var required []interface{}
	addProp := func(name string, req bool) {
		if _, ok := props[name]; ok {
			return
		}
		typ := types[name]
		if typ == "" || typ == "not specified" {
			typ = "string"
		}
		if typ == "json" {
			typ = "object"
		}
		props[name] = map[string]interface{}{"type": typ, "description": descs[name]}
		if req {
			required = append(required, name)
		}
	}
	for _, m := range placeholderRe.FindAllStringSubmatch(rawURL+" "+jsonBody, -1) {
		addProp(m[1], true)
	}
	for _, list := range [][]httpParam{query, headers, body} {
		for _, hp := range list {
			for _, m := range placeholderRe.FindAllStringSubmatch(hp.value, -1) {
				addProp(m[1], true)
			}
			switch hp.provider {
			case "modelRequired":
				addProp(hp.name, true)
			case "modelOptional":
				addProp(hp.name, false)
			}
		}
	}
	schema := map[string]interface{}{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	name := sanitizeToolName(str(p, "name", sub.Node.Name))
	desc := str(p, "toolDescription", str(p, "description", "Makes an HTTP request and returns the response data"))

	fill := func(s string, args map[string]interface{}, escape bool) string {
		return placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
			k := m[1 : len(m)-1]
			v, ok := args[k]
			if !ok {
				return m
			}
			var out string
			if sv, ok := v.(string); ok {
				out = sv
			} else {
				b, _ := json.Marshal(v)
				out = string(b)
			}
			if escape {
				return url.PathEscape(out)
			}
			return out
		})
	}
	value := func(hp httpParam, args map[string]interface{}) (string, bool) {
		if hp.provider == "fieldValue" {
			return fill(hp.value, args, false), true
		}
		v, ok := args[hp.name]
		if !ok {
			return "", false
		}
		if s, ok := v.(string); ok {
			return s, true
		}
		b, _ := json.Marshal(v)
		return string(b), true
	}

	run := func(ctx context.Context, args map[string]interface{}) (string, error) {
		u, err := url.Parse(fill(rawURL, args, true))
		if err != nil {
			return "", fmt.Errorf("invalid URL: %w", err)
		}
		q := u.Query()
		for _, hp := range query {
			if v, ok := value(hp, args); ok {
				q.Set(hp.name, v)
			}
		}
		applyQueryAuth(p, q)
		u.RawQuery = q.Encode()
		var reqBody io.Reader
		contentType := ""
		if jsonBody != "" {
			reqBody = strings.NewReader(fill(jsonBody, args, false))
			contentType = "application/json"
		} else if len(body) > 0 {
			m := map[string]interface{}{}
			for _, hp := range body {
				if v, ok := value(hp, args); ok {
					m[hp.name] = v
				}
			}
			b, _ := json.Marshal(m)
			reqBody = strings.NewReader(string(b))
			contentType = "application/json"
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), reqBody)
		if err != nil {
			return "", err
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for _, hp := range headers {
			if v, ok := value(hp, args); ok {
				req.Header.Set(hp.name, v)
			}
		}
		applyHeaderAuth(p, req)
		resp, err := httpClient.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode/100 != 2 {
			return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		return string(raw), nil
	}
	return Tool{Spec: ToolSpec{Name: name, Description: desc, Schema: schema}, Run: run}, nil
}

func applyHeaderAuth(p map[string]interface{}, req *http.Request) {
	if c := base.Credential(p, "httpHeaderAuth"); c != nil && c["name"] != "" {
		req.Header.Set(c["name"], c["value"])
	}
	if c := base.Credential(p, "httpBearerAuth"); c != nil && c["token"] != "" {
		req.Header.Set("Authorization", "Bearer "+c["token"])
	}
	if c := base.Credential(p, "httpBasicAuth"); c != nil && c["user"] != "" {
		req.SetBasicAuth(c["user"], c["password"])
	}
}

func applyQueryAuth(p map[string]interface{}, q url.Values) {
	if c := base.Credential(p, "httpQueryAuth"); c != nil && c["name"] != "" {
		q.Set(c["name"], c["value"])
	}
}

// ---- Workflow tool ----

func workflowTool(sub connections.SubNode, p map[string]interface{}) (Tool, error) {
	name := sanitizeToolName(str(p, "name", sub.Node.Name))
	desc := str(p, "description", "Call this tool to run a workflow")
	schema, err := toolSchema(p)
	if err != nil {
		return Tool{}, fmt.Errorf("%s: %w", sub.Node.Name, err)
	}
	t := Tool{Spec: ToolSpec{Name: name, Description: desc, Schema: schema}}
	if schema == nil {
		t.Spec.Schema = stringInputSchema("The input to the workflow")
		t.stringInput = true
	}
	source := str(p, "source", "database")
	responseField := str(p, "responsePropertyName", "response")
	t.Run = func(ctx context.Context, args map[string]interface{}) (string, error) {
		hooks.RLock()
		loader, runner := hooks.loader, hooks.runner
		hooks.RUnlock()
		if runner == nil {
			return "", fmt.Errorf("%s: no workflow runner configured", sub.Node.Name)
		}
		var wf *model.Workflow
		switch source {
		case "parameter":
			js := str(p, "workflowJson", "")
			w, err := model.FromJSON([]byte(js))
			if err != nil {
				return "", fmt.Errorf("%s: invalid workflow JSON: %w", sub.Node.Name, err)
			}
			wf = w
		case "localFile":
			w, err := model.FromFile(os.ExpandEnv(str(p, "workflowPath", "")))
			if err != nil {
				return "", fmt.Errorf("%s: %w", sub.Node.Name, err)
			}
			wf = w
		default:
			id := modelName(p, "workflowId", "")
			if id == "" {
				return "", fmt.Errorf("%s: no workflow selected", sub.Node.Name)
			}
			if loader == nil {
				return "", fmt.Errorf("%s: cannot load workflow %q by id here (no workflow store is configured); use source \"parameter\" with the workflow JSON", sub.Node.Name, id)
			}
			w, err := loader(ctx, id)
			if err != nil {
				return "", fmt.Errorf("%s: loading workflow %q: %w", sub.Node.Name, id, err)
			}
			wf = w
		}
		in := map[string]interface{}{}
		if t.stringInput {
			in["query"] = inputString(args)
		} else {
			for k, v := range args {
				in[k] = v
			}
			in["query"] = args
		}
		out, err := runner(ctx, wf, []model.DataItem{{JSON: in}})
		if err != nil {
			return "", err
		}
		if len(out) == 0 {
			return "", nil
		}
		last := out[len(out)-1].JSON
		if v, ok := last[responseField]; ok {
			if s, ok := v.(string); ok {
				return s, nil
			}
			b, _ := json.Marshal(v)
			return string(b), nil
		}
		js := make([]interface{}, len(out))
		for i, it := range out {
			js[i] = it.JSON
		}
		var res interface{} = js
		if len(js) == 1 {
			res = js[0]
		}
		b, _ := json.Marshal(res)
		return string(b), nil
	}
	return t, nil
}
