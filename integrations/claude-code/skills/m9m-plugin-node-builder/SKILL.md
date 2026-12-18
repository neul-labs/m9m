---
name: m9m-plugin-node-builder
description: Build a custom m9m node as a JavaScript plugin (runs in the embedded Goja runtime) or a REST plugin (wraps an HTTP service), then use it in a workflow. Use when no built-in node fits, the user wants a reusable integration, or wants to wrap an internal API as a node. Part of m9m: n8n-compatible workflows from Claude/Codex, local or m9m-cloud.
---

# m9m Plugin Node Builder

Check `node_search` first, because a built-in node or a plain `httpRequest` node may already be enough.
Build a plugin when the logic is reused across workflows or needs its own parameters.

| Kind | File in the plugin dir | Use for |
|---|---|---|
| JavaScript | `<name>.js` | Pure data shaping or business rules. No npm and no `require`. |
| REST | `<name>.rest.yaml` | Calling a service you run, in any language. |
| gRPC | `<name>.grpc.yaml` | High-throughput services (see `plugins/README.md`). |

Plugins register as **`n8n-nodes-base.<name>`**. Use a lowercase name with no spaces, and make
`description.name` in the JS identical to the file and tool `name`. The registry keys on `description.name`.

## JavaScript plugin

```javascript
module.exports = {
  description: {
    name: "slugify",
    displayName: "Slugify",
    description: "Turn a text field into a URL slug",
    category: "transform",
    properties: [
      { displayName: "Field", name: "field", type: "string", default: "title" },
      { displayName: "Target", name: "target", type: "string", default: "slug" }
    ]
  },

  // inputData: [{json: {...}, binary?: {...}}], parameters: node.parameters
  execute: function (inputData, parameters) {
    var field = parameters.field || "title";
    var target = parameters.target || "slug";
    return inputData.map(function (item) {
      var out = {};
      for (var k in item.json) out[k] = item.json[k];
      out[target] = String(item.json[field] || "")
        .toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");
      return { json: out, binary: item.binary };
    });
  },

  // Optional. Throw to reject parameters (a returned string is ignored).
  validateParameters: function (parameters) {
    if (parameters.field === "") throw new Error("field must not be empty");
  }
};
```

Rules: always return an array of `{json: {...}}`. Copy `binary` through. Use ES5-style code for
the widest Goja support. `console.log` goes to the m9m log.

Create it over MCP, which writes it to the plugin dir and hot-reloads it:

```
plugin_create_js {"name": "slugify", "category": "transform",
                  "description": "Turn a text field into a URL slug", "code": "<the file above>"}
  -> {"nodeType": "n8n-nodes-base.slugify", ...}
```

Without MCP, put the file in the plugin directory (`m9m mcp --plugins DIR`, by default `~/.m9m/data/plugins`) as
`*.js`, `*.rest.yaml` or `*.grpc.yaml`, then call `plugin_reload` or restart the server.
If `plugin_*` tools are missing, the server is running with the curated default set. Start it with `m9m mcp --tools all`.
`m9m node create` is only a preview today. It does not install anything.

## REST plugin

```yaml
# geocoder.rest.yaml
name: geocoder
description: Convert addresses to coordinates
category: transform
endpoint: http://localhost:8090/api/node/execute
method: POST
timeout: 30s
headers:
  X-API-Version: "1.0"
parameters:
  address: {type: string, required: true, description: Address to geocode}
```

m9m POSTs `{"inputData": [...], "parameters": {...}}` and expects
`{"success": true, "outputData": [{"json": {...}}], "error": ""}`.

Over MCP: `plugin_create_rest {"name": "geocoder", "endpoint": "http://localhost:8090/api/node/execute", "method": "POST", "authType": "bearer"}`.

## Use and test it

```json
{"name": "Slug test",
 "nodes": [
  {"id": "s", "name": "Start", "type": "n8n-nodes-base.start", "typeVersion": 1, "position": [0,0], "parameters": {}},
  {"id": "g", "name": "Slug", "type": "n8n-nodes-base.slugify", "typeVersion": 1, "position": [200,0],
   "parameters": {"field": "title", "target": "slug"}}
 ],
 "connections": {"Start": {"main": [[{"node": "Slug", "type": "main", "index": 0}]]}}}
```

```
plugin_list                                       # confirm it loaded
workflow_validate {...}  then  execution_run {"workflowId", "inputData": [{"title": "Hello World!"}]}
  -> [{"title": "Hello World!", "slug": "hello-world"}]
```


## Guardrails

- JS plugins run in-process. Keep them CPU-light and never loop on unbounded input.
- Do not put secrets in plugin files. Pass them through credentials or REST headers set from the environment.
- Use `plugin_delete` and `plugin_reload` to remove or reload plugins, and only ones you created.
