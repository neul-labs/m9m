package expressions

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/neul-labs/m9m/internal/model"
)

// RunContext is what the engine knows about a running execution, for
// evaluating n8n expressions: the workflow, the execution id, and every
// node's input and outputs so far (so $node["X"], $("X"), $items("X") and
// paired-item lookups work). The engine puts one on the ctx it passes to
// context-aware nodes (WithRunContext); nodes resolve parameters with
// ResolveParams.
type RunContext struct {
	Workflow    *model.Workflow
	ExecutionID string
	Mode        WorkflowExecuteMode
	StartedAt   time.Time
	// Vars are n8n's $vars. When nil, $vars falls back to workflow static data.
	Vars map[string]interface{}
	// ActiveNode is the node being executed (set by ForNode).
	ActiveNode string
	// RunIndex is the active node's run index ($runIndex).
	RunIndex int

	store *runStore
}

type runStore struct {
	mu      sync.RWMutex
	inputs  map[string][]model.DataItem
	outputs map[string][][]model.DataItem
}

// NewRunContext starts an empty run context.
func NewRunContext(workflow *model.Workflow, executionID string, mode WorkflowExecuteMode) *RunContext {
	if mode == "" {
		mode = ModeManual
	}
	return &RunContext{
		Workflow:    workflow,
		ExecutionID: executionID,
		Mode:        mode,
		StartedAt:   time.Now(),
		store: &runStore{
			inputs:  map[string][]model.DataItem{},
			outputs: map[string][][]model.DataItem{},
		},
	}
}

// ForNode returns a view of rc for evaluating the named node's parameters.
// It shares the recorded node data.
func (rc *RunContext) ForNode(name string) *RunContext {
	cp := *rc
	cp.ActiveNode = name
	return &cp
}

// RecordNode stores a node's input items and its outputs (one slice per
// output index).
func (rc *RunContext) RecordNode(name string, input []model.DataItem, outputs [][]model.DataItem) {
	rc.store.mu.Lock()
	defer rc.store.mu.Unlock()
	rc.store.inputs[name] = input
	rc.store.outputs[name] = outputs
}

// NodeOutput returns output outputIndex of the named node.
func (rc *RunContext) NodeOutput(name string, outputIndex int) ([]model.DataItem, bool) {
	rc.store.mu.RLock()
	defer rc.store.mu.RUnlock()
	outs, ok := rc.store.outputs[name]
	if !ok {
		return nil, false
	}
	if outputIndex < 0 || outputIndex >= len(outs) {
		return nil, true
	}
	return outs[outputIndex], true
}

// NodeOutputs returns all outputs of the named node.
func (rc *RunContext) NodeOutputs(name string) ([][]model.DataItem, bool) {
	rc.store.mu.RLock()
	defer rc.store.mu.RUnlock()
	outs, ok := rc.store.outputs[name]
	return outs, ok
}

// NodeInput returns the input items the named node ran with.
func (rc *RunContext) NodeInput(name string) []model.DataItem {
	rc.store.mu.RLock()
	defer rc.store.mu.RUnlock()
	return rc.store.inputs[name]
}

// HasRun reports whether the named node has executed.
func (rc *RunContext) HasRun(name string) bool {
	rc.store.mu.RLock()
	defer rc.store.mu.RUnlock()
	_, ok := rc.store.outputs[name]
	return ok
}

// ExpressionContext builds the context for evaluating an expression of the
// active node against items[itemIndex].
func (rc *RunContext) ExpressionContext(items []model.DataItem, itemIndex int) *ExpressionContext {
	wf := rc.Workflow
	if wf == nil {
		wf = &model.Workflow{}
	}
	return &ExpressionContext{
		Workflow:            wf,
		RunIndex:            rc.RunIndex,
		ItemIndex:           itemIndex,
		ActiveNodeName:      rc.ActiveNode,
		ConnectionInputData: items,
		Mode:                rc.Mode,
		AdditionalKeys:      &AdditionalKeys{ExecutionId: rc.ExecutionID},
		Run:                 rc,
	}
}

type runContextKey struct{}

// WithRunContext returns ctx carrying rc.
func WithRunContext(ctx context.Context, rc *RunContext) context.Context {
	return context.WithValue(ctx, runContextKey{}, rc)
}

// RunContextFrom returns the run context on ctx, or nil.
func RunContextFrom(ctx context.Context) *RunContext {
	if ctx == nil {
		return nil
	}
	rc, _ := ctx.Value(runContextKey{}).(*RunContext)
	return rc
}

// Item bindings let nodes that build their own ExpressionContext (and so
// have no ctx) still see the run: the engine binds the exact input slice it
// passes to a node, and the evaluator looks the run context up by the
// address of that slice's first item. Bindings are removed when the node
// returns.
var itemBindings sync.Map // *model.DataItem -> *RunContext

// BindItems associates items with rc until the returned function is called.
// items must be a slice no other running node shares (the engine copies).
func BindItems(items []model.DataItem, rc *RunContext) func() {
	if len(items) == 0 || rc == nil {
		return func() {}
	}
	key := &items[0]
	itemBindings.Store(key, rc)
	return func() { itemBindings.Delete(key) }
}

func boundRunContext(items []model.DataItem) *RunContext {
	if len(items) == 0 {
		return nil
	}
	if v, ok := itemBindings.Load(&items[0]); ok {
		return v.(*RunContext)
	}
	return nil
}

// enrichContext fills in run data for contexts built without it, when the
// input items are bound to a run.
func enrichContext(c *ExpressionContext) *ExpressionContext {
	if c == nil || c.Run != nil {
		return c
	}
	rc := boundRunContext(c.ConnectionInputData)
	if rc == nil {
		return c
	}
	cp := *c
	cp.Run = rc
	if cp.Workflow == nil || (len(cp.Workflow.Nodes) == 0 && rc.Workflow != nil) {
		cp.Workflow = rc.Workflow
	}
	if cp.ActiveNodeName == "" {
		cp.ActiveNodeName = rc.ActiveNode
	}
	if cp.AdditionalKeys == nil || cp.AdditionalKeys.ExecutionId == "" || cp.AdditionalKeys.ExecutionId == "local" {
		keys := AdditionalKeys{}
		if cp.AdditionalKeys != nil {
			keys = *cp.AdditionalKeys
		}
		keys.ExecutionId = rc.ExecutionID
		cp.AdditionalKeys = &keys
	}
	return &cp
}

var (
	resolveEvaluatorOnce sync.Once
	resolveEvaluator     *GojaExpressionEvaluator
)

// ParamEvaluator is the shared evaluator for parameter resolution. Result
// caching is off: its key includes the address of the first input item,
// which is reused across executions.
func ParamEvaluator() *GojaExpressionEvaluator {
	resolveEvaluatorOnce.Do(func() {
		cfg := DefaultEvaluatorConfig()
		cfg.EnableCaching = false
		resolveEvaluator = NewGojaExpressionEvaluator(cfg)
	})
	return resolveEvaluator
}

// IsN8nExpression reports whether s is an n8n expression parameter: a
// string starting with "=". n8n stores "={{ $json.a }}" and
// "=Hello {{ $json.name }}"; anything without the "=" is a literal.
func IsN8nExpression(s string) bool {
	return strings.HasPrefix(s, "=")
}

// ResolveValue resolves one n8n parameter value with n8n semantics:
//   - "={{ expr }}" alone evaluates to expr's native value (objects, arrays
//     and numbers stay typed);
//   - "=text {{ expr }} text" evaluates to a string;
//   - "=text" without {{ }} is the literal "text";
//   - strings without the leading "=" are literals, even with {{ }};
//   - maps and slices are resolved recursively.
func ResolveValue(ctx context.Context, value interface{}, items []model.DataItem, itemIndex int) (interface{}, error) {
	rc := RunContextFrom(ctx)
	if rc == nil {
		rc = NewRunContext(nil, "", ModeManual)
	}
	return resolveValue(rc, value, items, itemIndex)
}

func resolveValue(rc *RunContext, value interface{}, items []model.DataItem, itemIndex int) (interface{}, error) {
	switch v := value.(type) {
	case string:
		if !IsN8nExpression(v) {
			return v, nil
		}
		if !strings.Contains(v, "{{") {
			return v[1:], nil
		}
		if len(items) == 0 {
			items = []model.DataItem{{JSON: map[string]interface{}{}}}
			itemIndex = 0
		}
		return ParamEvaluator().EvaluateExpression(v, rc.ExpressionContext(items, itemIndex))
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for k, inner := range v {
			r, err := resolveValue(rc, inner, items, itemIndex)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			out[k] = r
		}
		return out, nil
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, inner := range v {
			r, err := resolveValue(rc, inner, items, itemIndex)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return value, nil
}

// ResolveParams resolves every parameter for items[itemIndex] using the run
// context on ctx (if any). See ResolveValue for the semantics.
func ResolveParams(ctx context.Context, params map[string]interface{}, items []model.DataItem, itemIndex int) (map[string]interface{}, error) {
	r, err := ResolveValue(ctx, params, items, itemIndex)
	if err != nil {
		return nil, err
	}
	out, _ := r.(map[string]interface{})
	if out == nil {
		out = map[string]interface{}{}
	}
	return out, nil
}

// HasExpressions reports whether value contains any n8n expression string.
func HasExpressions(value interface{}) bool {
	found := false
	walkStrings(value, func(s string) {
		if IsN8nExpression(s) {
			found = true
		}
	})
	return found
}

// itemDependentRe matches references whose value depends on the current
// item: $json, $binary, $input.item, $itemIndex, paired-item lookups
// ($("X").item, $node["X"].json) and legacy $item()/$data.
var itemDependentRe = regexp.MustCompile(`\$json\b|\$binary\b|\$data\b|\$itemIndex\b|\$item\s*\(|\$input\.item\b|\.item\b|\.itemMatching\s*\(|\$node\b|\.pairedItem\b`)

// IsItemDependent reports whether any expression in value reads the
// current item, so that it must be evaluated once per input item.
func IsItemDependent(value interface{}) bool {
	dep := false
	walkStrings(value, func(s string) {
		if IsN8nExpression(s) && strings.Contains(s, "{{") && itemDependentRe.MatchString(s) {
			dep = true
		}
	})
	return dep
}

func walkStrings(value interface{}, fn func(string)) {
	switch v := value.(type) {
	case string:
		fn(v)
	case map[string]interface{}:
		for _, inner := range v {
			walkStrings(inner, fn)
		}
	case []interface{}:
		for _, inner := range v {
			walkStrings(inner, fn)
		}
	}
}

// EnvAccessBlocked reports whether $env is disabled. As in n8n, env access
// is allowed by default and blocked with N8N_BLOCK_ENV_ACCESS_IN_NODE=true
// (M9M_BLOCK_ENV_ACCESS_IN_NODE is accepted too).
func EnvAccessBlocked() bool {
	for _, k := range []string{"M9M_BLOCK_ENV_ACCESS_IN_NODE", "N8N_BLOCK_ENV_ACCESS_IN_NODE"} {
		if v := strings.ToLower(os.Getenv(k)); v == "true" || v == "1" {
			return true
		}
	}
	return false
}

// mainParent is a node feeding another along a main connection.
type mainParent struct {
	name   string
	output int
}

func (rc *RunContext) mainParents(node string) []mainParent {
	if rc.Workflow == nil {
		return nil
	}
	var out []mainParent
	for _, n := range rc.Workflow.Nodes {
		conns, ok := rc.Workflow.Connections[n.Name]
		if !ok {
			continue
		}
		for outIdx, list := range conns.Main {
			for _, c := range list {
				if c.Node == node {
					out = append(out, mainParent{name: n.Name, output: outIdx})
				}
			}
		}
	}
	return out
}

// pairedIndex reads the input index an output item came from. n8n writes
// pairedItem as {item: n}, a bare number, or a list of those.
func pairedIndex(p interface{}) (int, bool) {
	switch v := p.(type) {
	case map[string]interface{}:
		return pairedIndex(v["item"])
	case []interface{}:
		if len(v) > 0 {
			return pairedIndex(v[0])
		}
	case []map[string]interface{}:
		if len(v) > 0 {
			return pairedIndex(v[0])
		}
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	}
	return 0, false
}

// PairedItem follows paired-item lineage back from items[itemIndex] (the
// input of node) to the item of target it derives from, as n8n's
// $("target").item does. Items without pairedItem are assumed to map 1:1
// (or to the single input item).
func (rc *RunContext) PairedItem(node string, items []model.DataItem, itemIndex int, target string) (model.DataItem, bool) {
	return rc.tracePaired(node, itemIndex, target, 0)
}

func (rc *RunContext) tracePaired(node string, idx int, target string, depth int) (model.DataItem, bool) {
	if depth > 100 {
		return model.DataItem{}, false
	}
	offset := idx
	for _, p := range rc.mainParents(node) {
		out, ran := rc.NodeOutput(p.name, p.output)
		if !ran {
			continue
		}
		if offset >= len(out) {
			offset -= len(out)
			continue
		}
		item := out[offset]
		if p.name == target {
			return item, true
		}
		parentInput := rc.NodeInput(p.name)
		j, ok := pairedIndex(item.PairedItem)
		if !ok {
			j = offset
			if len(parentInput) == 1 {
				j = 0
			}
		}
		return rc.tracePaired(p.name, j, target, depth+1)
	}
	return model.DataItem{}, false
}
