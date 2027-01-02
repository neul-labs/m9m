package migration

import (
	"encoding/json"
	"time"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// Only local inspection captures intermediate payloads. The Platform receives
// timing and outcome metadata separately from the final delivery payload.
type span struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	DurationUS int64           `json:"durationUs"`
	Sample     json.RawMessage `json:"sample,omitempty"`
}
type recording struct {
	Steps  []span `json:"steps"`
	Branch string `json:"branch,omitempty"`
	Output object `json:"output"`
	Error  string `json:"error,omitempty"`
	local  bool
	index  int
	budget int
}

func (r *recording) record(id, kind string, at time.Time, err error, out []model.DataItem) {
	s := span{ID: id, Kind: kind, Status: "completed", DurationUS: time.Since(at).Microseconds()}
	if err != nil {
		s.Status = "failed"
	}
	if r.local && len(out) == 1 && r.budget > 0 {
		if data, e := json.Marshal(out[0].JSON); e == nil && len(data) <= r.budget {
			s.Sample = data
			r.budget -= len(data)
		} else {
			r.budget = 0
		}
	}
	r.Steps = append(r.Steps, s)
}

type recordedExecutor struct {
	base.NodeExecutor
	trace    *recording
	workflow *model.Workflow
}

func (e *recordedExecutor) Execute(input []model.DataItem, params object) ([]model.DataItem, error) {
	// Package validation guarantees a single chain in execution order.
	n := e.workflow.Nodes[e.trace.index]
	e.trace.index++
	at := time.Now()
	out, err := e.NodeExecutor.Execute(input, params)
	e.trace.record(n.ID, n.Type, at, err, out)
	return out, err
}

func (p *Package) inspect(input object, local bool) (*recording, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	r := &recording{local: local, budget: 1 << 20, Steps: []span{}}
	out, err := p.run(input, r)
	if err != nil {
		r.Error = "Execution failed"
		if local {
			r.Error = err.Error()
		}
	} else {
		r.Output = out
	}
	return r, nil
}
