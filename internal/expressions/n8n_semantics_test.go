package expressions

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/neul-labs/m9m/internal/model"
)

// n8nRun builds a run: Trigger -> Fetch -> Set (active), with recorded
// outputs, so $node/$()/$items and paired items can be exercised.
func n8nRun(t *testing.T) (*RunContext, []model.DataItem) {
	t.Helper()
	main := func(to string) model.Connections {
		return model.Connections{Main: [][]model.Connection{{{Node: to, Type: "main"}}}}
	}
	wf := &model.Workflow{
		ID:   "wf-1",
		Name: "Orders",
		Nodes: []model.Node{
			{Name: "Trigger", Type: "n8n-nodes-base.manualTrigger"},
			{Name: "Fetch", Type: "n8n-nodes-base.httpRequest", Parameters: map[string]interface{}{"url": "https://x"}},
			{Name: "Set", Type: "n8n-nodes-base.set"},
		},
		Connections: map[string]model.Connections{"Trigger": main("Fetch"), "Fetch": main("Set")},
		Settings:    &model.WorkflowSettings{Timezone: "UTC"},
		StaticData:  map[string]interface{}{"legacy": true},
	}
	rc := NewRunContext(wf, "exec-42", ModeManual)
	trig := []model.DataItem{{JSON: map[string]interface{}{"customer": "ann"}}, {JSON: map[string]interface{}{"customer": "bob"}}}
	rc.RecordNode("Trigger", nil, [][]model.DataItem{trig})
	fetch := []model.DataItem{
		{JSON: map[string]interface{}{"order": 1, "total": 10.5}, PairedItem: map[string]interface{}{"item": 0}},
		{JSON: map[string]interface{}{"order": 2, "total": 20}, PairedItem: map[string]interface{}{"item": 1}},
	}
	rc.RecordNode("Fetch", trig, [][]model.DataItem{fetch})
	rc = rc.ForNode("Set")
	input := []model.DataItem{
		{JSON: map[string]interface{}{"name": "Ann", "obj": map[string]interface{}{"a": map[string]interface{}{"b": 7}}, "tags": []interface{}{"x", "y"}, "email": "ann@Example.com", "n": "42", "empty": ""}},
		{JSON: map[string]interface{}{"name": "Bob", "obj": map[string]interface{}{"a": map[string]interface{}{"b": 8}}, "tags": []interface{}{}, "email": "bob@test.org", "n": "7", "empty": "z"}},
	}
	return rc, input
}

func TestN8nExpressionSemantics(t *testing.T) {
	rc, input := n8nRun(t)
	ctx := WithRunContext(context.Background(), rc)
	os.Setenv("M9M_TEST_ENV_VALUE", "hello-env")
	defer os.Unsetenv("M9M_TEST_ENV_VALUE")
	rc.Vars = map[string]interface{}{"region": "eu"}

	tests := []struct {
		name string
		expr interface{}
		item int
		want interface{}
	}{
		// "=" prefix semantics
		{"literal without =", "Hello {{ $json.name }}", 0, "Hello {{ $json.name }}"},
		{"= without braces is literal", "=plain", 0, "plain"},
		{"mixed template", "=Hello {{ $json.name }}!", 0, "Hello Ann!"},
		{"mixed template object is JSON", "=v={{ $json.obj.a }}", 0, `v={"b":7}`},
		{"mixed template undefined is empty", "=[{{ $json.missing }}]", 0, "[]"},
		{"whole expression keeps native object", "={{ $json.obj }}", 0, map[string]interface{}{"a": map[string]interface{}{"b": 7}}},
		{"whole expression keeps number", "={{ $json.obj.a.b }}", 0, int64(7)},
		{"whole expression keeps array", "={{ $json.tags }}", 0, []interface{}{"x", "y"}},
		{"whole expression boolean", "={{ $json.tags.length > 1 }}", 0, true},
		// item access
		{"$json nested", "={{ $json.obj.a.b }}", 1, int64(8)},
		{"$input.item", "={{ $input.item.json.name }}", 1, "Bob"},
		{"$input.first", "={{ $input.first().json.name }}", 1, "Ann"},
		{"$input.last", "={{ $input.last().json.name }}", 0, "Bob"},
		{"$input.all", "={{ $input.all().length }}", 0, int64(2)},
		{"$itemIndex", "={{ $itemIndex }}", 1, int64(1)},
		{"$runIndex", "={{ $runIndex }}", 0, int64(0)},
		// other nodes
		{"$node[] json pairs with item", `={{ $node["Fetch"].json.order }}`, 1, int64(2)},
		{"$node[] two steps back", `={{ $node["Trigger"].json.customer }}`, 1, "bob"},
		{"$node dot access", `={{ $node.Fetch.json.order }}`, 0, int64(1)},
		{"$node legacy call", `={{ $node("Fetch").json.total }}`, 0, 10.5},
		{"$node parameter", `={{ $node["Fetch"].parameter.url }}`, 0, "https://x"},
		{"$() item (paired)", `={{ $("Trigger").item.json.customer }}`, 1, "bob"},
		{"$() first", `={{ $("Fetch").first().json.order }}`, 1, int64(1)},
		{"$() last", `={{ $("Fetch").last().json.order }}`, 0, int64(2)},
		{"$() all", `={{ $("Fetch").all().map(i => i.json.order) }}`, 0, []interface{}{int64(1), int64(2)}},
		{"$() itemMatching", `={{ $("Trigger").itemMatching(0).json.customer }}`, 1, "ann"},
		{"$() isExecuted", `={{ $("Fetch").isExecuted }}`, 0, true},
		{"$items", `={{ $items("Fetch")[1].json.order }}`, 0, int64(2)},
		{"$items() input", `={{ $items().length }}`, 0, int64(2)},
		{"$prevNode", `={{ $prevNode.name }}`, 0, "Fetch"},
		// workflow, execution, env, vars
		{"$execution.id", "={{ $execution.id }}", 0, "exec-42"},
		{"$execution.mode", "={{ $execution.mode }}", 0, "test"},
		{"$workflow.id", "={{ $workflow.id }}", 0, "wf-1"},
		{"$workflow.name", "={{ $workflow.name }}", 0, "Orders"},
		{"$env dot", "={{ $env.M9M_TEST_ENV_VALUE }}", 0, "hello-env"},
		{"$env index", `={{ $env["M9M_TEST_ENV_VALUE"] }}`, 0, "hello-env"},
		{"$vars", "={{ $vars.region }}", 0, "eu"},
		// helpers
		{"$jmespath", `={{ $jmespath($json, "obj.a.b") }}`, 0, int64(7)},
		{"$jmespath list", `={{ $jmespath($("Fetch").all(), "[].json.order") }}`, 0, []interface{}{float64(1), float64(2)}},
		{"$if true", `={{ $if($json.name === "Ann", "yes", "no") }}`, 0, "yes"},
		{"$if false", `={{ $if($json.name === "Ann", "yes", "no") }}`, 1, "no"},
		{"$ifEmpty", `={{ $ifEmpty($json.empty, "fallback") }}`, 0, "fallback"},
		{"$min", `={{ $min(4, 2, 9) }}`, 0, int64(2)},
		{"$max", `={{ $max(4, 2, 9) }}`, 0, int64(9)},
		{"if statement in IIFE untouched", `={{ (() => { if ($json.name) { return 1 } return 2 })() }}`, 0, int64(1)},
		// extension functions
		{"string isEmpty", `={{ $json.empty.isEmpty() }}`, 0, true},
		{"string isNotEmpty", `={{ $json.name.isNotEmpty() }}`, 0, true},
		{"string toInt", `={{ $json.n.toInt() + 1 }}`, 0, int64(43)},
		{"string toNumber", `={{ "3.5".toNumber() }}`, 0, 3.5},
		{"string extractDomain email", `={{ $json.email.extractDomain() }}`, 0, "example.com"},
		{"string extractDomain url", `={{ "https://www.n8n.io/path?q=1".extractDomain() }}`, 0, "www.n8n.io"},
		{"string isEmail", `={{ $json.email.isEmail() }}`, 1, true},
		{"string toTitleCase", `={{ "hello big world".toTitleCase() }}`, 0, "Hello Big World"},
		{"string toSnakeCase", `={{ "helloWorld foo".toSnakeCase() }}`, 0, "hello_world_foo"},
		{"string hash", `={{ "abc".hash("sha256") }}`, 0, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{"string base64", `={{ "hi".base64Encode() }}`, 0, "aGk="},
		{"string toUpperCase (JS)", `={{ $json.name.toUpperCase() }}`, 0, "ANN"},
		{"array first", `={{ $json.tags.first() }}`, 0, "x"},
		{"array last", `={{ $json.tags.last() }}`, 0, "y"},
		{"array isEmpty", `={{ $json.tags.isEmpty() }}`, 1, true},
		{"array sum", `={{ [1, 2, 3].sum() }}`, 0, int64(6)},
		{"array unique", `={{ [1, 1, 2].unique() }}`, 0, []interface{}{int64(1), int64(2)}},
		{"array pluck", `={{ $("Fetch").all().map(i => i.json).pluck("order") }}`, 0, []interface{}{int64(1), int64(2)}},
		{"number round", `={{ (3.14159).round(2) }}`, 0, 3.14},
		{"object keys", `={{ $json.obj.keys() }}`, 0, []interface{}{"a"}},
		{"object isEmpty", `={{ ({}).isEmpty() }}`, 0, true},
		{"object hasField", `={{ $json.hasField("name") }}`, 0, true},
		{"extensions are not enumerable", `={{ Object.keys($json.obj).length }}`, 0, int64(1)},
		// nested params
		{"nested map", map[string]interface{}{"a": "={{ $json.name }}", "b": []interface{}{"=x{{ 1 + 1 }}", 3}}, 0,
			map[string]interface{}{"a": "Ann", "b": []interface{}{"x2", 3}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveValue(ctx, tt.expr, input, tt.item)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v (%T), want %#v (%T)", got, got, tt.want, tt.want)
			}
		})
	}
}

func TestN8nDateTime(t *testing.T) {
	rc, input := n8nRun(t)
	ctx := WithRunContext(context.Background(), rc)
	eval := func(expr string) interface{} {
		t.Helper()
		v, err := ResolveValue(ctx, expr, input, 0)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		return v
	}
	today := time.Now().UTC().Format("2006-01-02")
	if got := eval("={{ $today.toISODate() }}"); got != today {
		t.Fatalf("$today: %v", got)
	}
	if got := eval("={{ $today.toFormat('yyyy-MM-dd') }}"); got != today {
		t.Fatalf("$today.toFormat: %v", got)
	}
	if got := eval("={{ $today.toISO() }}"); got != today+"T00:00:00.000Z" {
		t.Fatalf("$today.toISO: %v", got)
	}
	tomorrow := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	if got := eval("={{ $today.plus({days: 1}).toFormat('yyyy-MM-dd') }}"); got != tomorrow {
		t.Fatalf("plus object: %v", got)
	}
	if got := eval("={{ $today.plus(1, 'day').toISODate() }}"); got != tomorrow {
		t.Fatalf("plus unit: %v", got)
	}
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	if got := eval("={{ $today.minus({days: 1}).toISODate() }}"); got != yesterday {
		t.Fatalf("minus: %v", got)
	}
	// A whole expression returning a DateTime resolves to its ISO string.
	s, ok := eval("={{ $now }}").(string)
	if !ok || !strings.HasSuffix(s, "Z") || !strings.HasPrefix(s, today[:4]) {
		t.Fatalf("$now native: %#v", eval("={{ $now }}"))
	}
	if got := eval("=Date: {{ $today }}"); got != "Date: "+today+"T00:00:00.000Z" {
		t.Fatalf("template DateTime: %v", got)
	}
	if got := eval("={{ DateTime.fromISO('2024-03-05T14:07:09Z').toFormat(\"dd/MM/yyyy HH:mm:ss 'at' EEE\") }}"); got != "05/03/2024 14:07:09 at Tue" {
		t.Fatalf("fromISO toFormat: %v", got)
	}
	if got := eval("={{ '2024-01-31'.toDateTime().plus(1, 'month').toISODate() }}"); got != "2024-03-02" {
		// Go's AddDate normalises Jan 31 + 1 month to Mar 2; Luxon clamps
		// to Feb 29. Accept either.
		if got != "2024-02-29" {
			t.Fatalf("toDateTime plus month: %v", got)
		}
	}
	if got := eval("={{ $now > $today }}"); got != true {
		t.Fatalf("comparison: %v", got)
	}
	if got := eval("={{ DateTime.fromISO('2024-01-01T00:00:00Z').diff(DateTime.fromISO('2023-12-25T00:00:00Z'), 'days').days }}"); got != int64(7) && got != 7.0 {
		t.Fatalf("diff: %#v", got)
	}
}

func TestEnvAccessBlocked(t *testing.T) {
	rc, input := n8nRun(t)
	ctx := WithRunContext(context.Background(), rc)
	t.Setenv("M9M_TEST_ENV_VALUE", "x")
	t.Setenv("N8N_BLOCK_ENV_ACCESS_IN_NODE", "true")
	if _, err := ResolveValue(ctx, "={{ $env.M9M_TEST_ENV_VALUE }}", input, 0); err == nil || !strings.Contains(err.Error(), "access to env vars denied") {
		t.Fatalf("expected env access denied, got %v", err)
	}
}

func TestUnknownNodeReferenceFails(t *testing.T) {
	rc, input := n8nRun(t)
	ctx := WithRunContext(context.Background(), rc)
	if _, err := ResolveValue(ctx, `={{ $("Nope").first().json }}`, input, 0); err == nil {
		t.Fatal("expected error for unknown node")
	}
}

func TestBoundItemsEnrichContext(t *testing.T) {
	rc, input := n8nRun(t)
	items := append([]model.DataItem(nil), input...)
	unbind := BindItems(items, rc)
	// A node that builds its own context (no run data) still sees the run.
	ctx := &ExpressionContext{ActiveNodeName: "Set", ConnectionInputData: items, ItemIndex: 1, Workflow: &model.Workflow{Name: "Set"}, AdditionalKeys: &AdditionalKeys{ExecutionId: "local"}}
	got, err := ParamEvaluator().ResolveParameterValue(`={{ $("Trigger").item.json.customer }} {{ $execution.id }}`, ctx)
	if err != nil || got != "bob exec-42" {
		t.Fatalf("bound: %v %v", got, err)
	}
	unbind()
	if _, err := ParamEvaluator().ResolveParameterValue(`={{ $("Trigger").item.json.customer }}`, ctx); err == nil {
		t.Fatal("expected failure after unbind")
	}
}

func TestItemDependence(t *testing.T) {
	cases := map[string]bool{
		"={{ $json.a }}":                 true,
		`={{ $("X").item.json.a }}`:      true,
		`={{ $node["X"].json.a }}`:       true,
		"={{ $input.item.json.a }}":      true,
		"={{ $itemIndex }}":              true,
		`={{ $("X").first().json.a }}`:   false,
		"={{ $now.toISO() }}":            false,
		"={{ $execution.id }}":           false,
		"$json.a":                        false, // not an expression
		"=plain":                         false,
		`={{ $input.all().length }}`:     false,
		`={{ $items("X").length }}`:      false,
		`={{ $workflow.name + "-x" }}`:   false,
		`=a {{ $binary.data.fileName }}`: true,
	}
	for expr, want := range cases {
		if got := IsItemDependent(expr); got != want {
			t.Errorf("IsItemDependent(%q) = %v, want %v", expr, got, want)
		}
	}
	if !HasExpressions(map[string]interface{}{"x": []interface{}{"={{1}}"}}) || HasExpressions(map[string]interface{}{"x": "{{1}}"}) {
		t.Error("HasExpressions wrong")
	}
}

func TestFormatLuxonTokens(t *testing.T) {
	tm := time.Date(2024, 7, 4, 9, 5, 3, 120*int(time.Millisecond), time.UTC)
	cases := map[string]string{
		"yyyy-MM-dd":          "2024-07-04",
		"d/M/yy":              "4/7/24",
		"HH:mm:ss.SSS":        "09:05:03.120",
		"h:mm a":              "9:05 AM",
		"MMMM d, yyyy":        "July 4, 2024",
		"MMM EEE EEEE":        "Jul Thu Thursday",
		"'Week' WW 'of' kkkk": "Week 27 of 2024",
		"ZZ":                  "+00:00",
		"x":                   "1720083903120",
	}
	for f, want := range cases {
		if got := FormatLuxon(tm, f); got != want {
			t.Errorf("FormatLuxon(%q) = %q, want %q", f, got, want)
		}
	}
}

func TestBinaryUsesN8nFieldNames(t *testing.T) {
	items := []model.DataItem{{
		JSON:   map[string]interface{}{},
		Binary: map[string]model.BinaryData{"data": {Data: "aGk=", MimeType: "text/plain", FileName: "hi.txt", FileExtension: "txt", FileSize: "2 B"}},
	}}
	ctx := WithRunContext(context.Background(), NewRunContext(nil, "", ModeManual))
	for expr, want := range map[string]interface{}{
		"={{ $binary.data.fileName }}":                 "hi.txt",
		"={{ $binary.data.mimeType }}":                 "text/plain",
		"={{ $input.item.binary.data.fileExtension }}": "txt",
		"={{ $input.first().binary.data.fileSize }}":   "2 B",
	} {
		got, err := ResolveValue(ctx, expr, items, 0)
		if err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", expr, got, err, want)
		}
	}
}
