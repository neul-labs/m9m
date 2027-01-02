// Package migration compiles exports into inactive workflows. Only the three
// data-only executors below are available during replay and release execution.
package migration

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/core"
	"github.com/neul-labs/m9m/internal/nodes/projection"
)

const (
	start    = "n8n-nodes-base.start"
	noop     = "n8n-nodes-base.noOp"
	MaxBytes = 8 << 20
)

type object = map[string]any

type Report struct {
	children     map[string][]model.Node
	SourceID     string   `json:"sourceId,omitempty"`
	WasActive    bool     `json:"wasActive,omitempty"`
	Connections  []string `json:"connections,omitempty"`
	Dependencies []string `json:"dependencies,omitempty"`
	Source       string   `json:"source"`
	Name         string   `json:"name"`
	Steps        []string `json:"steps"`
	Issues       []string `json:"issues"`
	Status       string   `json:"status"`
	Package      *Package `json:"package,omitempty"`
}

// Delivery is an operator-bound destination, never a URL from the export.
type Package struct {
	Version         int            `json:"version"`
	Source          string         `json:"source"`
	Delivery        string         `json:"delivery"`
	PieceTrigger    string         `json:"pieceTrigger,omitempty"`
	Workflow        model.Workflow `json:"workflow"`
	Decision        *Decision      `json:"decision,omitempty"`
	IntervalMinutes int            `json:"intervalMinutes,omitempty"`
}

type Case struct {
	Input    object `json:"input"`
	Expected object `json:"expected"`
	Skip     bool   `json:"skip,omitempty"`
}

type Check struct {
	ID     string   `json:"id"`
	Status string   `json:"status"`
	Actual []object `json:"actual"`
	Failed []int    `json:"failed"`
	Paths  []string `json:"paths,omitempty"`
}

func (r *Report) issue(step, message string) {
	r.Issues = append(r.Issues, step+": "+message)
}

func (r *Report) add(node model.Node) {
	w := &r.Package.Workflow
	if len(w.Nodes) > 0 {
		prev := w.Nodes[len(w.Nodes)-1].Name
		w.Connections[prev] = model.Connections{Main: [][]model.Connection{{{Node: node.Name, Type: "main"}}}}
	}
	if node.ID == "" {
		node.ID = fmt.Sprintf("step-%d", len(w.Nodes)+1)
	}
	if len(node.Position) != 2 {
		node.Position = []int{len(w.Nodes) * 240, 100}
	}
	if node.Parameters == nil {
		node.Parameters = object{}
	}
	w.Nodes = append(w.Nodes, node)
}

func Analyze(raw []byte) ([]Report, error) {
	if len(raw) > MaxBytes {
		return nil, errors.New("export exceeds 8 MiB")
	}
	var data any
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &data); err != nil {
		return nil, errors.New("invalid export JSON")
	}
	if obj, ok := data.(object); ok {
		if looksLikeVendor(obj) {
			data = []any{obj}
		} else if zaps, found := obj["zaps"]; found {
			data = zaps
		} else if list, found := obj["data"]; found && obj["nodes"] == nil {
			data = list
		} else {
			data = []any{obj}
		}
	}
	list, ok := data.([]any)
	if ok && isNodeRed(list) {
		list = []any{object{"nodeRed": list}}
	}
	if !ok || len(list) == 0 || len(list) > 1000 {
		return nil, errors.New("expected 1–1000 workflows")
	}
	reports := make([]Report, 0, len(list))
	children := childWorkflows(list)
	for _, item := range list {
		obj, _ := item.(object)
		r := Report{Source: "unknown", Name: "Untitled", Issues: []string{}, Steps: []string{}, Status: "blocked",
			Package: &Package{Version: 1, Delivery: "return", Workflow: model.Workflow{Connections: map[string]model.Connections{}}}}
		r.SourceID = text(obj["id"])
		if id, ok := obj["id"].(float64); ok {
			r.SourceID = fmt.Sprint(id)
		}
		r.WasActive = obj["active"] == true || obj["paused"] == false
		if looksLikeVendor(obj) {
			r.vendor(obj)
		} else {
			switch nodes := obj["nodes"].(type) {
			case []any:
				r.children = children
				r.Source = "n8n"
				r.Name, _ = obj["name"].(string)
				r.n8n(obj, nodes)
			case object:
				r.Source = "zapier"
				r.Name, _ = obj["title"].(string)
				if r.Name == "" {
					r.Name, _ = obj["name"].(string)
				}
				r.zap(nodes)
			default:
				r.issue("Export", "unrecognized workflow; use a supported JSON export or map it to m9m.portable/v1")
			}
		}
		r.Package.Source = r.Source
		r.Package.Workflow.Name = r.Name
		if len(r.Issues) == 0 {
			if err := r.Package.Validate(); err != nil {
				r.issue("Workflow", err.Error())
			}
		}
		if len(r.Issues) > 0 {
			r.Package = nil
		} else {
			r.Status = "ready_to_test"
		}
		r.children = nil
		reports = append(reports, r)
	}
	return reports, nil
}

// Resolve only one level of synchronous, data-only child workflows. The
// child's compiled steps become part of the parent's immutable release.
func childWorkflows(items []any) map[string][]model.Node {
	result := map[string][]model.Node{}
	seen := map[string]bool{}
	for _, raw := range items {
		w := obj(raw)
		nodes, ok := w["nodes"].([]any)
		id := text(w["id"])
		if !ok || id == "" {
			continue
		}
		if seen[id] {
			delete(result, id)
			continue
		}
		seen[id] = true
		hasTrigger := false
		for _, node := range nodes {
			if obj(node)["type"] == "n8n-nodes-base.executeWorkflowTrigger" {
				hasTrigger = true
			}
		}
		if !hasTrigger {
			continue
		}
		child := Report{Source: "n8n", Name: text(w["name"]), Package: &Package{Source: "n8n", Version: 1, Delivery: "return", Workflow: model.Workflow{Name: text(w["name"]), Connections: map[string]model.Connections{}}}}
		child.n8n(w, nodes)
		p := child.Package
		if len(child.Issues) == 0 && p.Decision == nil && p.Delivery == "return" && p.Validate() == nil {
			result[id] = p.Workflow.Nodes[1:]
		}
	}
	return result
}

// Validate checks the compiled representation again at every trust boundary.
func (p *Package) Validate() error {
	if p == nil || p.Version != 1 || (vendors[p.Source] == "" && p.Source != "studio") {
		return errors.New("invalid migration package")
	}
	w := p.Workflow
	if p.PieceTrigger != "" {
		if p.IntervalMinutes != 0 {
			return errors.New("piece triggers cannot also be scheduled")
		}
		if _, err := operation(p.PieceTrigger, true); err != nil {
			return err
		}
	}
	if p.IntervalMinutes < 0 || p.IntervalMinutes > 1440 {
		return errors.New("invalid schedule interval")
	}
	if d := p.Decision; d != nil {
		if err := d.validate(); err != nil {
			return err
		}
		if d.Otherwise != nil {
			if p.Delivery != "return" {
				return errors.New("external delivery on dual branches requires review")
			}
			alt := Package{Version: p.Version, Source: p.Source, Workflow: *d.Otherwise, Delivery: "return"}
			if err := alt.Validate(); err != nil {
				return err
			}
		}
	}
	if w.Active || w.ID != "" || w.WorkspaceID != "" || w.StaticData != nil || w.PinData != nil || w.Settings != nil || len(w.Nodes) < 1 || len(w.Nodes) > 128 || len(w.Connections) != len(w.Nodes)-1 {
		return errors.New("expected an inactive linear workflow with 1–128 nodes")
	}
	if strings.TrimSpace(w.Name) == "" || len(w.Name) > 255 {
		return errors.New("set a workflow name of up to 255 bytes")
	}
	if strings.HasPrefix(p.Delivery, "ap:") {
		params := w.Nodes[len(w.Nodes)-1].Parameters
		if params["keep"] != false {
			return errors.New("map only declared piece inputs")
		}
		if _, err := piecePayload(p.Delivery, obj(params["fields"]), true); err != nil {
			return err
		}
	} else if c, ok := connectors[p.Delivery]; ok {
		if err := c.validateMapping(w.Nodes[len(w.Nodes)-1].Parameters); err != nil {
			return err
		}
	} else if p.Delivery != "return" && p.Delivery != "post" && p.Delivery != "slack" && p.Delivery != "sheets" && p.Delivery != "discord" {
		return errors.New("unsupported delivery")
	}
	if p.Delivery != "return" && w.Nodes[len(w.Nodes)-1].Type != projection.Type {
		return errors.New("expected a final payload mapping")
	}
	if p.Delivery != "return" && w.Nodes[len(w.Nodes)-1].Parameters["fields"] == nil {
		return errors.New("delivery requires explicit field mappings")
	}
	seen, ids := map[string]bool{}, map[string]bool{}
	for i, n := range w.Nodes {
		if n.Name == "" || len(n.Name) > 255 || seen[n.Name] || n.ID == "" || ids[n.ID] || n.Disabled != nil || n.Credentials != nil || n.WebhookID != "" {
			return errors.New("invalid, duplicate or credential-bearing step")
		}
		seen[n.Name], ids[n.ID] = true, true
		if i == 0 && n.Type != start {
			return errors.New("expected a trigger as the first step")
		}
		switch n.Type {
		case start, noop:
			if (i > 0 && n.Type == start) || len(n.Parameters) > 0 {
				return errors.New("unexpected trigger or parameters")
			}
		case projection.Type:
			if err := projection.New().ValidateParameters(n.Parameters); err != nil {
				return err
			}
		default:
			return errors.New("executor unavailable for safe replay")
		}
		if i > 0 {
			main := w.Connections[w.Nodes[i-1].Name].Main
			if len(main) != 1 || len(main[0]) != 1 || main[0][0] != (model.Connection{Node: n.Name, Type: "main"}) {
				return errors.New("invalid connection")
			}
		}
	}
	return nil
}

func (p *Package) Run(input object) (object, error) {
	return p.run(input, nil)
}

func (p *Package) run(input object, trace *recording) (object, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if input == nil {
		return nil, errors.New("expected an input object")
	}
	w := &p.Workflow
	if p.Decision != nil {
		at := time.Now()
		pass, err := p.Decision.match(input)
		if trace != nil {
			trace.record("decision", "condition", at, err, nil)
			if err == nil {
				trace.Branch = fmt.Sprint(pass)
			}
		}
		if err != nil {
			return nil, err
		}
		if !pass {
			w = p.Decision.Otherwise
		}
		if w == nil {
			return nil, nil
		}
	}
	e := engine.NewWorkflowEngine()
	register := func(kind string, node base.NodeExecutor) {
		if trace != nil {
			node = &recordedExecutor{NodeExecutor: node, trace: trace, workflow: w}
		}
		e.RegisterNodeExecutor(kind, node)
	}
	register(start, core.NewStartNode())
	register(noop, core.NewNoOpNode())
	register(projection.Type, projection.New())
	res, err := e.ExecuteWorkflow(w, []model.DataItem{{JSON: input}})
	if err != nil {
		return nil, err
	}
	if res.Error != nil {
		return nil, res.Error
	}
	if len(res.Data) != 1 {
		return nil, errors.New("expected one output")
	}
	if p.Delivery == "slack" && (len(res.Data[0].JSON) != 1 || text(res.Data[0].JSON["text"]) == "") {
		return nil, errors.New("Slack delivery requires one non-empty text field")
	}
	if p.Delivery == "discord" && (len(res.Data[0].JSON) != 1 || text(res.Data[0].JSON["content"]) == "") {
		return nil, errors.New("Discord requires one non-empty content field")
	}
	if c, ok := connectors[p.Delivery]; ok {
		if err := c.check(res.Data[0].JSON, false); err != nil {
			return nil, err
		}
	}
	if strings.HasPrefix(p.Delivery, "ap:") {
		return piecePayload(p.Delivery, res.Data[0].JSON, false)
	}
	return res.Data[0].JSON, nil
}

func (p *Package) Verify(cases []Case) (*Check, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if len(cases) < 1 || len(cases) > 100 {
		return nil, errors.New("provide 1–100 replay cases")
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	check := &Check{ID: fmt.Sprintf("%x", sha256.Sum256(b)), Status: "verified", Failed: []int{}}
	size := 0
	seen := map[bool]bool{}
	for i, c := range cases {
		if (c.Expected == nil) != c.Skip {
			return nil, errors.New("each case needs either expected output or skip: true")
		}
		out, err := p.Run(c.Input)
		if err != nil {
			return nil, fmt.Errorf("case %d: %w", i+1, err)
		}
		if p.Decision != nil {
			pass, _ := p.Decision.match(c.Input)
			seen[pass] = true
			path := fmt.Sprint(pass)
			if out == nil {
				path = "filtered"
			}
			check.Paths = append(check.Paths, path)
		}
		encoded, _ := json.Marshal(out)
		size += len(encoded)
		if size > MaxBytes {
			return nil, errors.New("replay output exceeds 8 MiB")
		}
		check.Actual = append(check.Actual, out)
		if !reflect.DeepEqual(out, c.Expected) {
			check.Status = "mismatch"
			check.Failed = append(check.Failed, i+1)
		}
	}
	if p.Decision != nil && len(seen) != 2 && check.Status == "verified" {
		check.Status = "incomplete"
	}
	return check, nil
}
