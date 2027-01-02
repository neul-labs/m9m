package migration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/neul-labs/m9m/internal/mcp"
	"github.com/neul-labs/m9m/internal/mcp/transport"
)

type toolSpec struct {
	action, description, keys string
	level                     int
}

var specs = []toolSpec{
	{"connectors", "List curated deliveries. Pass piece (e.g. gmail) for all actions/triggers: [operation,label,props,auth or trigger type]. Props: [key,type,required,label]. Use ap:piece:version:operation as delivery or pieceTrigger. Map declared inputs with keep:false; arrays/objects as JSON text. Local replay never sends.", "", 0},
	{"vendors", "List supported workflow export formats and their conversion limits.", "", 0},
	{"scan", "Assess sanitized JSON exports. Lists blockers and inactive packages. No file paths or URLs.", "export", 0},
	{"convert", "Convert one workflow from an export, using a 1-based index. Returns an inactive package.", "export index", 0},
	{"verify", "Compare an inactive package against independent input/expected pairs. Cover both branches; use skip:true for filtered events.", "package cases", 0},
	{"run", "Run a package locally on a captured trigger object. Never delivers actions.", "package input", 0},
	{"discover", "Read inventory from the configured n8n API. Returns workflow metadata and mapped values.", "", 1},
	{"targets", "List Platform deployments without credentials.", "", 1},
	{"status", "Inspect release IDs, revision, run and routing history for a deployment.", "slot", 1},
	{"traces", "Read the latest deployment traces with execution, decision and delivery timings. No event payloads.", "slot", 1},
	{"rehearse", "Rehearse a staged release on Platform without delivery. Records a test run.", "slot release input", 2},
	{"apply", "Verify and stage an inactive package and its cases on Platform. Does not promote.", "slot package cases", 2},
	{"promote", "Activate the specified staged release. May enable live delivery and schedules. Check revision first.", "slot release revision", 3},
	{"pause", "Pause the specified active release at the observed revision.", "slot release revision", 3},
	{"rollback", "Replace the active release with its predecessor at the observed revision.", "slot release revision", 3},
}

type authorizeTool func(context.Context, string, object) error

// RegisterMCP serves the same handlers in the standalone server and the desktop
// sidecar. Scope is fixed by the operator before the session starts.
func RegisterMCP(server *mcp.Server, access string, approve authorizeTool) {
	level := map[string]int{"read": 1, "stage": 2, "operate": 3}[access]
	schemas := object{
		"export":  object{"description": "Workflow JSON object or array", "anyOf": []object{{"type": "object"}, {"type": "array", "items": object{"type": "object"}}}},
		"package": object{"type": "object", "description": "Exact package returned by migration_convert"},
		"input":   object{"type": "object"},
		"cases":   object{"type": "array", "minItems": 1, "maxItems": 100, "items": object{"type": "object", "required": []string{"input"}, "properties": object{"input": object{"type": "object"}, "expected": object{"type": "object"}, "skip": object{"type": "boolean"}}}},
		"index":   object{"type": "integer", "minimum": 1}, "revision": object{"type": "integer", "minimum": 0},
		"slot": object{"type": "string", "pattern": "^[a-z][a-z0-9-]{0,47}$"}, "release": object{"type": "string", "pattern": "^[a-f0-9]{64}$"},
	}
	for _, spec := range specs {
		if spec.level > level {
			continue
		}
		keys := strings.Fields(spec.keys)
		fields := object{}
		for _, k := range keys {
			fields[k] = schemas[k]
		}
		allowed := keys
		if spec.action == "connectors" {
			fields["piece"] = object{"type": "string", "description": "Optional Activepieces ID such as gmail, github or google-sheets"}
			allowed = []string{"piece"}
		}
		if spec.action == "traces" {
			fields["before"] = object{"type": "integer", "minimum": 0, "description": "Optional next cursor from a previous page"}
			allowed = append(slices.Clone(keys), "before")
		}
		t := mcp.Tool{Name: "migration_" + spec.action, Description: spec.description, InputSchema: object{"type": "object", "properties": fields, "required": keys, "additionalProperties": false}}
		server.RegisterDefinition(t, func(ctx context.Context, args object) (*mcp.CallToolResult, error) {
			if !only(args, allowed...) {
				return nil, errors.New("unexpected migration arguments")
			}
			for _, k := range keys {
				if args[k] == nil {
					return nil, fmt.Errorf("missing %s", k)
				}
			}
			data, err := json.Marshal(args)
			if err != nil || len(data) > MaxBytes {
				return nil, errors.New("expected up to 8 MiB of JSON")
			}
			if spec.action == "convert" {
				var c struct {
					Export json.RawMessage `json:"export"`
					Index  int             `json:"index"`
				}
				if Decode(data, &c) != nil || c.Index < 1 {
					return nil, errors.New("provide a 1-based index")
				}
				rows, err := Analyze(c.Export)
				if err != nil {
					return nil, err
				}
				if c.Index > len(rows) || rows[c.Index-1].Package == nil {
					return nil, errors.New("blocked or missing workflow; run migration_scan")
				}
				return mcp.SuccessJSON(rows[c.Index-1].Package), nil
			}
			var req Request
			if err := Decode(data, &req); err != nil {
				return nil, err
			}
			req.Action = spec.action
			if slices.Contains(keys, "revision") && (req.Revision == nil || *req.Revision < 0) {
				return nil, errors.New("provide observed routing revision")
			}
			if spec.level > 0 && approve != nil {
				if err := approve(ctx, spec.action, args); err != nil {
					return nil, err
				}
			}
			result, err := req.execute()
			if err != nil {
				return nil, err
			}
			return mcp.SuccessJSON(result), nil
		})
	}
}

func serveMCP(ctx context.Context, in io.Reader, out io.Writer) error {
	server := mcp.NewServer(mcp.WithName("m9m-migration"), mcp.WithVersion("0.4.0"))
	RegisterMCP(server, os.Getenv("M9M_MCP_ACCESS"), nil)
	return server.Serve(ctx, transport.NewStdioTransport(in, out))
}
