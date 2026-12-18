package expressions

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dop251/goja"
	"github.com/jmespath/go-jmespath"

	"github.com/neul-labs/m9m/internal/model"
)

// variables returns every n8n context variable for one evaluation.
func (p *WorkflowDataProxy) variables() map[string]goja.Value {
	vm := p.vm
	loc := ResolveTimezone(p.timezoneSetting())
	dtf := &dateTimeFactory{vm: vm, loc: loc}
	now := time.Now().In(loc)
	y, m, d := now.Date()

	return map[string]goja.Value{
		"$json":               p.jsonValue(),
		"$data":               p.jsonValue(),
		"$binary":             p.binaryValue(),
		"$input":              p.createInputProxy(),
		"$node":               p.legacyNodeAccessor(),
		"$":                   vm.ToValue(func(call goja.FunctionCall) goja.Value { return p.nodeSelector(call.Argument(0).String()) }),
		"$items":              vm.ToValue(p.itemsFunc),
		"$item":               vm.ToValue(p.itemFunc),
		"$prevNode":           p.prevNodeValue(),
		"$parameter":          p.createParameterProxy(),
		"$workflow":           p.workflowValue(),
		"$execution":          p.executionValue(),
		"$env":                p.envAccessor(),
		"$vars":               p.varsValue(),
		"$now":                dtf.New(now),
		"$today":              dtf.New(time.Date(y, m, d, 0, 0, 0, 0, loc)),
		"$runIndex":           vm.ToValue(p.runIndex),
		"$itemIndex":          vm.ToValue(p.itemIndex),
		"$mode":               vm.ToValue(string(p.mode)),
		"$jmespath":           vm.ToValue(p.jmespathFunc),
		"$evaluateExpression": p.createEvaluateExpressionProxy(),
		"DateTime":            dtf.Global(),
		"Duration":            durationGlobal(vm),
	}
}

func (p *WorkflowDataProxy) workflowRef() *model.Workflow {
	if p.workflow != nil && (p.workflow.ID != "" || len(p.workflow.Nodes) > 0) {
		return p.workflow
	}
	if p.run != nil && p.run.Workflow != nil {
		return p.run.Workflow
	}
	return p.workflow
}

func (p *WorkflowDataProxy) timezoneSetting() string {
	if wf := p.workflowRef(); wf != nil && wf.Settings != nil {
		return wf.Settings.Timezone
	}
	return ""
}

func (p *WorkflowDataProxy) currentItem() (model.DataItem, bool) {
	if p.itemIndex >= 0 && p.itemIndex < len(p.connectionInputData) {
		return p.connectionInputData[p.itemIndex], true
	}
	return model.DataItem{}, false
}

func (p *WorkflowDataProxy) jsonValue() goja.Value {
	item, ok := p.currentItem()
	if !ok {
		return goja.Undefined()
	}
	if item.JSON == nil {
		return p.vm.ToValue(map[string]interface{}{})
	}
	return p.vm.ToValue(item.JSON)
}

func (p *WorkflowDataProxy) binaryValue() goja.Value {
	item, ok := p.currentItem()
	if !ok || item.Binary == nil {
		return p.vm.ToValue(map[string]interface{}{})
	}
	return p.vm.ToValue(BinaryMap(item.Binary))
}

// nodeOutput returns output branch of the named node.
func (p *WorkflowDataProxy) nodeOutput(name string, branch int) ([]model.DataItem, bool) {
	if p.run != nil {
		return p.run.NodeOutput(name, branch)
	}
	data := p.getNodeExecutionData(name)
	if branch != 0 {
		return nil, data != nil
	}
	return data, data != nil
}

func (p *WorkflowDataProxy) nodeExists(name string) bool {
	wf := p.workflowRef()
	if wf == nil || len(wf.Nodes) == 0 {
		return true // nothing to check against
	}
	for _, n := range wf.Nodes {
		if n.Name == name {
			return true
		}
	}
	return false
}

func (p *WorkflowDataProxy) nodeParams(name string) map[string]interface{} {
	if wf := p.workflowRef(); wf != nil {
		for _, n := range wf.Nodes {
			if n.Name == name {
				return n.Parameters
			}
		}
	}
	return map[string]interface{}{}
}

// pairedItemOf returns the item of node name that input item idx derives
// from, following pairedItem lineage when the run is known.
func (p *WorkflowDataProxy) pairedItemOf(name string, idx int) (model.DataItem, error) {
	if p.run != nil && p.activeNodeName != "" {
		if item, ok := p.run.PairedItem(p.activeNodeName, p.connectionInputData, idx, name); ok {
			return item, nil
		}
	}
	out, _ := p.nodeOutput(name, 0)
	if idx >= 0 && idx < len(out) {
		return out[idx], nil
	}
	if len(out) == 1 {
		return out[0], nil
	}
	return model.DataItem{}, fmt.Errorf("paired item data for item %d from node '%s' is unavailable", idx, name)
}

func (p *WorkflowDataProxy) throw(format string, args ...interface{}) {
	panic(p.vm.NewGoError(fmt.Errorf(format, args...)))
}

func intArg(call goja.FunctionCall, i int) int {
	if len(call.Arguments) > i && !goja.IsUndefined(call.Arguments[i]) && !goja.IsNull(call.Arguments[i]) {
		return int(call.Arguments[i].ToInteger())
	}
	return 0
}

// nodeSelector implements $("Node"): .item, .first(), .last(), .all(),
// .itemMatching(i), .pairedItem(i), .isExecuted, .params. Items are
// n8n item objects ({json, binary?, pairedItem?}).
func (p *WorkflowDataProxy) nodeSelector(name string) goja.Value {
	vm := p.vm
	if !p.nodeExists(name) {
		p.throw("referenced node doesn't exist: %s", name)
	}
	obj := vm.NewObject()
	branch := func(call goja.FunctionCall) []model.DataItem {
		out, _ := p.nodeOutput(name, intArg(call, 0))
		return out
	}
	_ = obj.Set("first", func(call goja.FunctionCall) goja.Value {
		out := branch(call)
		if len(out) == 0 {
			return goja.Undefined()
		}
		return vm.ToValue(n8nItem(out[0]))
	})
	_ = obj.Set("last", func(call goja.FunctionCall) goja.Value {
		out := branch(call)
		if len(out) == 0 {
			return goja.Undefined()
		}
		return vm.ToValue(n8nItem(out[len(out)-1]))
	})
	_ = obj.Set("all", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(N8nItems(branch(call)))
	})
	matching := func(call goja.FunctionCall) goja.Value {
		idx := p.itemIndex
		if len(call.Arguments) > 0 {
			idx = intArg(call, 0)
		}
		item, err := p.pairedItemOf(name, idx)
		if err != nil {
			p.throw("%v", err)
		}
		return vm.ToValue(n8nItem(item))
	}
	_ = obj.Set("itemMatching", matching)
	_ = obj.Set("pairedItem", matching)
	_ = obj.DefineAccessorProperty("item", vm.ToValue(func(goja.FunctionCall) goja.Value {
		item, err := p.pairedItemOf(name, p.itemIndex)
		if err != nil {
			p.throw("%v", err)
		}
		return vm.ToValue(n8nItem(item))
	}), nil, goja.FLAG_TRUE, goja.FLAG_TRUE)
	_, ran := p.nodeOutput(name, 0)
	_ = obj.Set("isExecuted", ran)
	_ = obj.Set("params", p.nodeParams(name))
	_ = obj.Set("context", map[string]interface{}{})
	_ = obj.Set("runIndex", 0)
	return obj
}

// legacyNode implements $node["Node"]: .json (the item paired with the
// current item, else the first), .binary, .data, .parameter, .runIndex,
// .context, plus first()/last()/all()/item(i) returning JSON as m9m's
// older $node("Node") form did.
func (p *WorkflowDataProxy) legacyNode(name string) goja.Value {
	vm := p.vm
	if !p.nodeExists(name) {
		p.throw("referenced node doesn't exist: %s", name)
	}
	obj := vm.NewObject()
	out, _ := p.nodeOutput(name, 0)
	var item *model.DataItem
	if it, err := p.pairedItemOf(name, p.itemIndex); err == nil {
		item = &it
	} else if len(out) > 0 {
		item = &out[0]
	}
	if item != nil {
		j := item.JSON
		if j == nil {
			j = map[string]interface{}{}
		}
		_ = obj.Set("json", j)
		_ = obj.Set("data", j)
		_ = obj.Set("binary", BinaryMap(item.Binary))
	} else {
		_ = obj.Set("json", goja.Undefined())
		_ = obj.Set("binary", goja.Undefined())
	}
	_ = obj.Set("parameter", p.nodeParams(name))
	_ = obj.Set("runIndex", 0)
	_ = obj.Set("context", map[string]interface{}{})
	_ = obj.Set("first", func(goja.FunctionCall) goja.Value {
		if len(out) == 0 {
			return goja.Undefined()
		}
		return vm.ToValue(out[0].JSON)
	})
	_ = obj.Set("last", func(goja.FunctionCall) goja.Value {
		if len(out) == 0 {
			return goja.Undefined()
		}
		return vm.ToValue(out[len(out)-1].JSON)
	})
	_ = obj.Set("all", func(goja.FunctionCall) goja.Value {
		js := make([]interface{}, len(out))
		for i, it := range out {
			js[i] = it.JSON
		}
		return vm.ToValue(js)
	})
	_ = obj.Set("item", func(call goja.FunctionCall) goja.Value {
		i := intArg(call, 0)
		if i >= 0 && i < len(out) {
			return vm.ToValue(out[i].JSON)
		}
		return goja.Undefined()
	})
	_ = obj.Set("pairedItem", func(call goja.FunctionCall) goja.Value {
		idx := p.itemIndex
		if len(call.Arguments) > 0 {
			idx = intArg(call, 0)
		}
		return p.getPairedItemData(name, idx)
	})
	return obj
}

// legacyNodeAccessor returns $node: indexable ($node["X"], $node.X) and,
// for older m9m workflows, callable ($node("X")).
func (p *WorkflowDataProxy) legacyNodeAccessor() goja.Value {
	vm := p.vm
	target := vm.ToValue(func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 {
			panic(vm.NewTypeError("Node name is required"))
		}
		return p.legacyNode(call.Arguments[0].String())
	}).(*goja.Object)
	return vm.ToValue(vm.NewProxy(target, &goja.ProxyTrapConfig{
		Get: func(t *goja.Object, property string, receiver goja.Value) goja.Value {
			if hasOwn(t, property) {
				return t.Get(property)
			}
			return p.legacyNode(property)
		},
	}))
}

func hasOwn(o *goja.Object, key string) bool {
	for _, k := range o.GetOwnPropertyNames() {
		if k == key {
			return true
		}
	}
	return false
}

// itemsFunc implements $items(nodeName?, outputIndex?, runIndex?).
func (p *WorkflowDataProxy) itemsFunc(call goja.FunctionCall) goja.Value {
	if len(call.Arguments) == 0 || goja.IsUndefined(call.Arguments[0]) {
		return p.vm.ToValue(N8nItems(p.connectionInputData))
	}
	name := call.Arguments[0].String()
	if !p.nodeExists(name) {
		p.throw("referenced node doesn't exist: %s", name)
	}
	out, _ := p.nodeOutput(name, intArg(call, 1))
	return p.vm.ToValue(N8nItems(out))
}

// itemFunc implements legacy $item(index): {$json, $binary, $node} for
// another input item.
func (p *WorkflowDataProxy) itemFunc(call goja.FunctionCall) goja.Value {
	cp := &WorkflowDataProxy{
		workflow: p.workflow, runExecutionData: p.runExecutionData, runIndex: p.runIndex,
		itemIndex: intArg(call, 0), activeNodeName: p.activeNodeName,
		connectionInputData: p.connectionInputData, siblingParameters: p.siblingParameters,
		mode: p.mode, additionalKeys: p.additionalKeys, run: p.run,
		dataCache: map[string]interface{}{}, vm: p.vm,
	}
	obj := p.vm.NewObject()
	_ = obj.Set("$json", cp.jsonValue())
	_ = obj.Set("$binary", cp.binaryValue())
	_ = obj.Set("$node", cp.legacyNodeAccessor())
	return obj
}

func (p *WorkflowDataProxy) prevNodeValue() goja.Value {
	obj := p.vm.NewObject()
	if p.run != nil && p.activeNodeName != "" {
		if parents := p.run.mainParents(p.activeNodeName); len(parents) > 0 {
			_ = obj.Set("name", parents[0].name)
			_ = obj.Set("outputIndex", parents[0].output)
			_ = obj.Set("runIndex", 0)
		}
	}
	return obj
}

func (p *WorkflowDataProxy) workflowValue() goja.Value {
	obj := p.vm.NewObject()
	if wf := p.workflowRef(); wf != nil {
		_ = obj.Set("id", wf.ID)
		_ = obj.Set("name", wf.Name)
		_ = obj.Set("active", wf.Active)
		_ = obj.Set("versionId", wf.VersionID)
		if wf.Settings != nil {
			_ = obj.Set("settings", map[string]interface{}{
				"timezone":       wf.Settings.Timezone,
				"executionOrder": wf.Settings.ExecutionOrder,
			})
		}
	}
	return obj
}

func (p *WorkflowDataProxy) executionValue() goja.Value {
	vm := p.vm
	obj := vm.NewObject()
	id := ""
	if p.additionalKeys != nil {
		id = p.additionalKeys.ExecutionId
	}
	if (id == "" || id == "local") && p.run != nil && p.run.ExecutionID != "" {
		id = p.run.ExecutionID
	}
	_ = obj.Set("id", id)
	mode := "test"
	switch p.mode {
	case ModeTrigger, ModeWebhook, ModeInternal, ModeIntegrated:
		mode = "production"
	}
	_ = obj.Set("mode", mode)
	if p.runExecutionData != nil {
		_ = obj.Set("startedAt", p.runExecutionData.StartedAt.UnixMilli())
	} else if p.run != nil {
		_ = obj.Set("startedAt", p.run.StartedAt.UnixMilli())
	}
	if p.additionalKeys != nil {
		_ = obj.Set("resumeUrl", p.additionalKeys.WebhookWaitingBaseUrl)
		_ = obj.Set("restApiUrl", p.additionalKeys.RestApiUrl)
		_ = obj.Set("instanceBaseUrl", p.additionalKeys.InstanceBaseUrl)
		_ = obj.Set("webhookBaseUrl", p.additionalKeys.WebhookBaseUrl)
		_ = obj.Set("webhookWaitingBaseUrl", p.additionalKeys.WebhookWaitingBaseUrl)
		_ = obj.Set("webhookTestBaseUrl", p.additionalKeys.WebhookTestBaseUrl)
	}
	custom := map[string]interface{}{}
	cd := vm.NewObject()
	_ = cd.Set("set", func(call goja.FunctionCall) goja.Value {
		custom[call.Argument(0).String()] = call.Argument(1).String()
		return goja.Undefined()
	})
	_ = cd.Set("get", func(call goja.FunctionCall) goja.Value {
		if v, ok := custom[call.Argument(0).String()]; ok {
			return vm.ToValue(v)
		}
		return goja.Undefined()
	})
	_ = cd.Set("setAll", func(call goja.FunctionCall) goja.Value {
		if m, ok := call.Argument(0).Export().(map[string]interface{}); ok {
			for k, v := range m {
				custom[k] = fmt.Sprint(v)
			}
		}
		return goja.Undefined()
	})
	_ = cd.Set("getAll", func(goja.FunctionCall) goja.Value { return vm.ToValue(custom) })
	_ = obj.Set("customData", cd)
	return obj
}

// envAccessor returns $env: $env.NAME / $env["NAME"], and the older
// callable form $env("NAME"). Access is refused when
// N8N_BLOCK_ENV_ACCESS_IN_NODE=true (see EnvAccessBlocked).
func (p *WorkflowDataProxy) envAccessor() goja.Value {
	vm := p.vm
	blocked := EnvAccessBlocked()
	get := func(name string) goja.Value {
		if blocked {
			p.throw("access to env vars denied")
		}
		v, ok := os.LookupEnv(name)
		if !ok {
			return goja.Undefined()
		}
		return vm.ToValue(v)
	}
	target := vm.ToValue(func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 {
			if blocked {
				p.throw("access to env vars denied")
			}
			env := map[string]interface{}{}
			for _, kv := range os.Environ() {
				if pair := strings.SplitN(kv, "=", 2); len(pair) == 2 {
					env[pair[0]] = pair[1]
				}
			}
			return vm.ToValue(env)
		}
		return get(call.Arguments[0].String())
	}).(*goja.Object)
	return vm.ToValue(vm.NewProxy(target, &goja.ProxyTrapConfig{
		Get: func(t *goja.Object, property string, receiver goja.Value) goja.Value {
			if hasOwn(t, property) {
				return t.Get(property)
			}
			return get(property)
		},
	}))
}

func (p *WorkflowDataProxy) varsValue() goja.Value {
	if p.run != nil && p.run.Vars != nil {
		return p.vm.ToValue(p.run.Vars)
	}
	if wf := p.workflowRef(); wf != nil && wf.StaticData != nil {
		return p.vm.ToValue(wf.StaticData)
	}
	return p.vm.ToValue(map[string]interface{}{})
}

// jmespathFunc implements $jmespath(object, searchString).
func (p *WorkflowDataProxy) jmespathFunc(call goja.FunctionCall) goja.Value {
	if len(call.Arguments) < 2 {
		p.throw("$jmespath requires an object and a search string")
	}
	res, err := jmespath.Search(call.Arguments[1].String(), normalizeForJMESPath(call.Arguments[0].Export()))
	if err != nil {
		p.throw("$jmespath: %v", err)
	}
	return p.vm.ToValue(res)
}

// normalizeForJMESPath converts goja exports (int64, typed slices) to the
// shapes go-jmespath expects.
func normalizeForJMESPath(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, x := range t {
			out[k] = normalizeForJMESPath(x)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, x := range t {
			out[i] = normalizeForJMESPath(x)
		}
		return out
	case []map[string]interface{}:
		out := make([]interface{}, len(t))
		for i, x := range t {
			out[i] = normalizeForJMESPath(x)
		}
		return out
	case int64:
		return float64(t)
	case int:
		return float64(t)
	}
	return v
}

// BinaryMap renders binary data with n8n's field names (data, mimeType,
// fileName, fileExtension, fileSize, directory), as expressions see it.
func BinaryMap(bin map[string]model.BinaryData) map[string]interface{} {
	out := make(map[string]interface{}, len(bin))
	for k, b := range bin {
		m := map[string]interface{}{"data": b.Data, "mimeType": b.MimeType}
		if b.FileName != "" {
			m["fileName"] = b.FileName
		}
		if b.FileExtension != "" {
			m["fileExtension"] = b.FileExtension
		}
		if b.FileSize != "" {
			m["fileSize"] = b.FileSize
		}
		if b.Directory != "" {
			m["directory"] = b.Directory
		}
		out[k] = m
	}
	return out
}
