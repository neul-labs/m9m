package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"

	"github.com/spf13/cobra"

	mcpcli "github.com/neul-labs/m9m/internal/mcp/cli"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/plugins"
)

var (
	nodeCreateType        string
	nodeCreateDir         string
	nodeCreateFrom        string
	nodeCreateForce       bool
	nodeCreateDisplayName string
	nodeCreateDescription string
	nodeCreateCategory    string
	nodeCreateEndpoint    string
)

var nodeCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Scaffold a custom node plugin",
	Long: `Scaffold a custom node plugin that m9m loads at start-up.

Writes into the plugin directory (default $M9M_DATA_DIR/plugins, which is
~/.m9m/data/plugins, the directory ` + "`m9m mcp`" + ` loads):

  --type js    <name>.js            a JavaScript node (runs in-process)
  --type rest  <name>.rest.yaml     a node backed by your HTTP service
  --type grpc  <name>.grpc.yaml     a node backed by your gRPC service

plus <name>.workflow.json, an n8n-format workflow (Manual Trigger, then your
node) to import with workflow_import.

The node's type is "n8n-nodes-base.<name>". A JavaScript scaffold is loaded
and run once on sample input before the command returns.

With --from FILE.js an existing JavaScript node is validated the same way and
copied into the plugin directory.

Examples:
  m9m node create slugify
  m9m node create enrichLead --type rest --endpoint http://localhost:9000/execute
  m9m node create --from ./mynode.js`,
	Args:         cobra.MaximumNArgs(1),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		name := ""
		if len(args) == 1 {
			name = args[0]
		}
		res, err := createNodePlugin(nodeCreateOptions{
			Name: name, Type: nodeCreateType, Dir: nodeCreateDir, From: nodeCreateFrom, Force: nodeCreateForce,
			DisplayName: nodeCreateDisplayName, Description: nodeCreateDescription, Category: nodeCreateCategory,
			Endpoint: nodeCreateEndpoint,
		})
		if err != nil {
			return err
		}
		if outputFlag == "json" {
			return printJSON(cmd, res)
		}
		printNodeCreateResult(cmd.OutOrStdout(), res)
		return nil
	},
}

func init() {
	f := nodeCreateCmd.Flags()
	f.StringVar(&nodeCreateType, "type", "js", "Plugin kind: js, rest or grpc")
	f.StringVar(&nodeCreateDir, "dir", "", "Plugin directory (default $M9M_DATA_DIR/plugins)")
	f.StringVar(&nodeCreateFrom, "from", "", "Validate and install an existing JavaScript node file")
	f.BoolVar(&nodeCreateForce, "force", false, "Overwrite existing files")
	f.StringVar(&nodeCreateDisplayName, "display-name", "", "Display name (default derived from the name)")
	f.StringVar(&nodeCreateDescription, "description", "", "One-line description")
	f.StringVar(&nodeCreateCategory, "category", "transform", "Category")
	f.StringVar(&nodeCreateEndpoint, "endpoint", "", "Service endpoint for rest (URL) or grpc (host:port)")
}

type nodeCreateOptions struct {
	Name, Type, Dir, From    string
	Force                    bool
	DisplayName, Description string
	Category, Endpoint       string
}

// nodeCreateResult is what `m9m node create` reports.
type nodeCreateResult struct {
	Name     string   `json:"name"`
	NodeType string   `json:"nodeType"`
	Kind     string   `json:"kind"`
	Dir      string   `json:"dir"`
	Files    []string `json:"files"`
	// Sample is the node's output on sample input (JavaScript only).
	Sample []model.DataItem `json:"sample,omitempty"`
}

var nodeNameRe = regexp.MustCompile(`^[a-z][A-Za-z0-9]{1,63}$`)

func defaultPluginDir() string { return filepath.Join(mcpcli.DefaultDataDir(), "plugins") }

func createNodePlugin(o nodeCreateOptions) (*nodeCreateResult, error) {
	dir := o.Dir
	if dir == "" {
		dir = defaultPluginDir()
	}
	if o.From != "" {
		return installNodePlugin(o, dir)
	}
	if !nodeNameRe.MatchString(o.Name) {
		return nil, fmt.Errorf("node name %q must be camelCase: a lowercase letter, then letters or digits (2-64 chars), e.g. slugify or enrichLead", o.Name)
	}
	data := scaffoldData{Name: o.Name, DisplayName: o.DisplayName, Description: o.Description, Category: o.Category, Endpoint: o.Endpoint}
	if data.DisplayName == "" {
		data.DisplayName = humanize(o.Name)
	}
	if data.Description == "" {
		data.Description = data.DisplayName + " (custom m9m node)"
	}
	if data.Category == "" {
		data.Category = "transform"
	}

	var files []scaffoldFile
	switch o.Type {
	case "js", "javascript", "":
		o.Type = "js"
		files = append(files, scaffoldFile{o.Name + ".js", jsNodeTemplate})
	case "rest":
		if data.Endpoint == "" {
			data.Endpoint = "http://localhost:9000/execute"
		}
		files = append(files, scaffoldFile{o.Name + ".rest.yaml", restNodeTemplate})
	case "grpc":
		if data.Endpoint == "" {
			data.Endpoint = "localhost:50051"
		}
		files = append(files, scaffoldFile{o.Name + ".grpc.yaml", grpcNodeTemplate})
	default:
		return nil, fmt.Errorf("unknown --type %q: use js, rest or grpc", o.Type)
	}
	files = append(files, scaffoldFile{o.Name + ".workflow.json", workflowTemplate})

	for _, f := range files {
		path := filepath.Join(dir, f.name)
		if _, err := os.Stat(path); err == nil && !o.Force {
			return nil, fmt.Errorf("%s already exists (use --force to overwrite)", path)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	res := &nodeCreateResult{Name: o.Name, NodeType: "n8n-nodes-base." + o.Name, Kind: o.Type, Dir: dir}
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		var b strings.Builder
		if err := template.Must(template.New(f.name).Parse(f.tmpl)).Execute(&b, data); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			return nil, err
		}
		res.Files = append(res.Files, path)
	}
	if o.Type == "js" {
		sample, err := smokeJSNode(filepath.Join(dir, o.Name+".js"))
		if err != nil {
			return nil, fmt.Errorf("the scaffold does not load: %w", err)
		}
		res.Sample = sample
	}
	return res, nil
}

func installNodePlugin(o nodeCreateOptions, dir string) (*nodeCreateResult, error) {
	if !strings.HasSuffix(o.From, ".js") {
		return nil, errors.New("--from takes a JavaScript node file (*.js); copy .rest.yaml/.grpc.yaml files into the plugin directory yourself")
	}
	p, err := plugins.LoadJavaScriptPlugin(o.From, nil)
	if err != nil {
		return nil, fmt.Errorf("%s does not load as an m9m node: %w", o.From, err)
	}
	sample, err := smokeJSNode(o.From)
	if err != nil {
		return nil, fmt.Errorf("%s fails on sample input: %w", o.From, err)
	}
	name := p.GetDescription().Name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(o.From), ".js")
	}
	dst := filepath.Join(dir, filepath.Base(o.From))
	if _, err := os.Stat(dst); err == nil && !o.Force {
		return nil, fmt.Errorf("%s already exists (use --force to overwrite)", dst)
	}
	src, err := os.ReadFile(o.From)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(dst, src, 0o644); err != nil {
		return nil, err
	}
	return &nodeCreateResult{Name: name, NodeType: "n8n-nodes-base." + name, Kind: "js", Dir: dir, Files: []string{dst}, Sample: sample}, nil
}

// smokeJSNode loads a JavaScript node and runs it once on a sample item.
func smokeJSNode(path string) ([]model.DataItem, error) {
	p, err := plugins.LoadJavaScriptPlugin(path, nil)
	if err != nil {
		return nil, err
	}
	return p.Execute([]model.DataItem{{JSON: map[string]interface{}{"text": "Hello m9m", "id": 1}}}, map[string]interface{}{})
}

func printNodeCreateResult(w io.Writer, r *nodeCreateResult) {
	fmt.Fprintf(w, "Created %s node %q (type %s) in %s:\n", r.Kind, r.Name, r.NodeType, r.Dir)
	for _, f := range r.Files {
		fmt.Fprintf(w, "  %s\n", f)
	}
	if len(r.Sample) > 0 {
		b, _ := json.Marshal(r.Sample[0].JSON)
		fmt.Fprintf(w, "\nSample run on {\"id\":1,\"text\":\"Hello m9m\"}: %s\n", b)
	}
	fmt.Fprintf(w, "\nNext:\n  1. Edit the node.\n  2. Restart `m9m mcp` (or the server) so it loads the plugin.\n  3. Import %s.workflow.json with workflow_import and run it.\n", r.Name)
}

func humanize(name string) string {
	var b strings.Builder
	for i, r := range name {
		switch {
		case i == 0:
			b.WriteString(strings.ToUpper(string(r)))
		case r >= 'A' && r <= 'Z':
			b.WriteByte(' ')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

type scaffoldFile struct{ name, tmpl string }

type scaffoldData struct {
	Name, DisplayName, Description, Category, Endpoint string
}

const jsNodeTemplate = `// {{.DisplayName}}: a custom m9m node (type n8n-nodes-base.{{.Name}}).
//
// m9m loads every *.js file in its plugin directory at start-up and runs it
// in an embedded JavaScript engine (no require(), no network or file
// access). execute() receives n8n-style items ([{json: {...}}]) and the
// node's parameters, and returns the output items.
module.exports = {
    description: {
        displayName: {{printf "%q" .DisplayName}},
        name: {{printf "%q" .Name}},
        description: {{printf "%q" .Description}},
        category: {{printf "%q" .Category}},
        version: 1,
        inputs: 1,
        outputs: 1,
        properties: [
            {
                displayName: "Field",
                name: "field",
                type: "string",
                default: "text",
                description: "The field to read from each item"
            },
            {
                displayName: "Output Field",
                name: "outputField",
                type: "string",
                default: "result",
                description: "Where to write the result"
            }
        ]
    },

    execute: function (items, parameters) {
        var field = parameters.field || "text";
        var outputField = parameters.outputField || "result";
        var out = [];
        for (var i = 0; i < items.length; i++) {
            var src = items[i].json || {};
            var json = {};
            for (var k in src) {
                json[k] = src[k];
            }
            // Replace this with your node's logic.
            var value = src[field];
            json[outputField] = typeof value === "string" ? value.toUpperCase() : value;
            out.push({ json: json });
        }
        return out;
    }
};
`

const restNodeTemplate = `# {{.DisplayName}}: a custom m9m node backed by an HTTP service
# (type n8n-nodes-base.{{.Name}}). See plugins/README.md for the request and
# response format.
name: {{.Name}}
description: {{printf "%q" .Description}}
category: {{.Category}}

endpoint: {{.Endpoint}}
method: POST
timeout: 30s

headers:
  X-Node-Type: "{{.Name}}"

parameters:
  field:
    type: string
    required: false
    default: text
    description: The field to read from each item
`

const grpcNodeTemplate = `# {{.DisplayName}}: a custom m9m node backed by a gRPC service
# (type n8n-nodes-base.{{.Name}}). See plugins/README.md for the service
# definition.
name: {{.Name}}
description: {{printf "%q" .Description}}
category: {{.Category}}

address: {{.Endpoint}}
timeout: 30s

parameters:
  field:
    type: string
    required: false
    default: text
    description: The field to read from each item
`

const workflowTemplate = `{
  "name": "Try {{.DisplayName}}",
  "nodes": [
    {
      "parameters": {},
      "id": "a0d7c1e2-0000-4000-8000-000000000001",
      "name": "When clicking 'Test workflow'",
      "type": "n8n-nodes-base.manualTrigger",
      "typeVersion": 1,
      "position": [0, 0]
    },
    {
      "parameters": {
        "field": "text",
        "outputField": "result"
      },
      "id": "a0d7c1e2-0000-4000-8000-000000000002",
      "name": {{printf "%q" .DisplayName}},
      "type": "n8n-nodes-base.{{.Name}}",
      "typeVersion": 1,
      "position": [220, 0]
    }
  ],
  "connections": {
    "When clicking 'Test workflow'": {
      "main": [[{ "node": {{printf "%q" .DisplayName}}, "type": "main", "index": 0 }]]
    }
  },
  "settings": { "executionOrder": "v1" }
}
`
