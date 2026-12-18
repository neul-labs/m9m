package nodes

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/timer"
)

// goldenPath returns the path of an n8n export fixture.
func goldenPath(name string) string {
	return filepath.Join("testdata", "n8n", name+".json")
}

// runWorkflowCtx runs wf with ctx on an engine with every node registered.
func runWorkflowCtx(t *testing.T, ctx context.Context, wf *model.Workflow, input []model.DataItem) []model.DataItem {
	t.Helper()
	eng := engine.NewWorkflowEngine()
	RegisterAll(eng)
	ce, ok := eng.(interface {
		ExecuteWorkflowWithContext(context.Context, *model.Workflow, []model.DataItem) (*engine.ExecutionResult, error)
	})
	require.True(t, ok, "engine does not support ExecuteWorkflowWithContext")
	res, err := ce.ExecuteWorkflowWithContext(ctx, wf, input)
	require.NoError(t, err)
	require.NoError(t, res.Error)
	return res.Data
}

func TestN8nGoldenRespondToWebhook(t *testing.T) {
	wf := loadWorkflow(t, goldenPath("respondToWebhook"))
	r := &base.WebhookResponder{}
	ctx := base.WithWebhookResponder(context.Background(), r)
	input := []model.DataItem{{JSON: map[string]interface{}{
		"headers": map[string]interface{}{"content-type": "application/json"},
		"params":  map[string]interface{}{},
		"query":   map[string]interface{}{},
		"body":    map[string]interface{}{"name": "Ada"},
	}}}
	out := runWorkflowCtx(t, ctx, wf, input)
	_ = out
	resp, ok := r.Get()
	require.True(t, ok, "Respond to Webhook did not set a response")
	assert.Equal(t, 201, resp.StatusCode)
	assert.Equal(t, "m9m", resp.Headers["x-powered-by"])
	assert.JSONEq(t, `{"greeting":"Hello Ada","method":"POST"}`, string(resp.Body))
}

// orders is the input used by the item-list goldens.
func orders() []model.DataItem {
	mk := func(id, name, email string, total float64, lines ...string) model.DataItem {
		ls := make([]interface{}, len(lines))
		for i, l := range lines {
			ls[i] = map[string]interface{}{"sku": l}
		}
		return model.DataItem{JSON: map[string]interface{}{
			"orderId":  id,
			"customer": map[string]interface{}{"name": name, "email": email},
			"total":    total,
			"lines":    ls,
		}}
	}
	return []model.DataItem{
		mk("A1", "Ada", "ada@example.com", 40, "x", "y"),
		mk("B2", "Bob", "bob@example.com", 10, "z"),
		mk("C3", "Ada", "ada@example.com", 25),
		mk("D4", "Cy", "cy@example.com", 40, "x"),
	}
}

func golden(t *testing.T, name string, input []model.DataItem) []model.DataItem {
	t.Helper()
	return runWorkflow(t, loadWorkflow(t, goldenPath(name)), input)
}

func field(items []model.DataItem, key string) []interface{} {
	out := make([]interface{}, len(items))
	for i, it := range items {
		out[i] = it.JSON[key]
	}
	return out
}

func TestN8nGoldenLimit(t *testing.T) {
	out := golden(t, "limit", orders())
	assert.Equal(t, []interface{}{"C3", "D4"}, field(out, "orderId"))
}

func TestN8nGoldenSort(t *testing.T) {
	out := golden(t, "sort", orders())
	assert.Equal(t, []interface{}{"A1", "D4", "C3", "B2"}, field(out, "orderId"))
}

func TestN8nGoldenRemoveDuplicates(t *testing.T) {
	out := golden(t, "removeDuplicates", orders())
	assert.Equal(t, []interface{}{"A1", "B2", "D4"}, field(out, "orderId"))
}

func TestN8nGoldenSplitOut(t *testing.T) {
	out := golden(t, "splitOut", orders())
	require.Len(t, out, 4)
	assert.Equal(t, map[string]interface{}{"orderId": "A1", "line": map[string]interface{}{"sku": "x"}}, out[0].JSON)
	assert.Equal(t, map[string]interface{}{"orderId": "D4", "line": map[string]interface{}{"sku": "x"}}, out[3].JSON)
}

func TestN8nGoldenAggregate(t *testing.T) {
	out := golden(t, "aggregate", orders())
	require.Len(t, out, 1)
	assert.Equal(t, []interface{}{"ada@example.com", "bob@example.com", "ada@example.com", "cy@example.com"}, out[0].JSON["emails"])
	assert.Equal(t, []interface{}{40.0, 10.0, 25.0, 40.0}, out[0].JSON["total"])
}

func TestN8nGoldenSummarize(t *testing.T) {
	out := golden(t, "summarize", orders())
	require.Len(t, out, 3)
	assert.Equal(t, map[string]interface{}{"customer.email": "ada@example.com", "sum_total": 65.0, "count_orderId": 2.0, "max_total": 40.0}, out[0].JSON)
	assert.Equal(t, 10.0, out[1].JSON["sum_total"])
}

func TestN8nGoldenRenameKeys(t *testing.T) {
	out := golden(t, "renameKeys", orders()[:1])
	require.Len(t, out, 1)
	assert.Equal(t, "A1", out[0].JSON["id"])
	assert.Equal(t, "ada@example.com", out[0].JSON["email"])
	assert.Equal(t, 40.0, out[0].JSON["amount"])
	assert.NotContains(t, out[0].JSON, "orderId")
	assert.Equal(t, map[string]interface{}{"name": "Ada"}, out[0].JSON["customer"])
}

func TestN8nGoldenScheduleTrigger(t *testing.T) {
	wf := loadWorkflow(t, goldenPath("scheduleTrigger"))
	specs, err := timer.ScheduleTriggerCronExpressions(wf.Nodes[0].Parameters)
	require.NoError(t, err)
	assert.Equal(t, []string{"0 0 9 * * 1,2,3,4,5", "0 */15 * * * *"}, specs)
	out := runWorkflow(t, wf, nil)
	require.Len(t, out, 1)
	assert.Contains(t, out[0].JSON, "timestamp")
	assert.Contains(t, out[0].JSON, "Timezone")
	assert.NotEmpty(t, out[0].JSON["day"])
	assert.Equal(t, out[0].JSON["Day of week"], out[0].JSON["day"])
}

func TestN8nGoldenExecuteWorkflowTrigger(t *testing.T) {
	out := golden(t, "executeWorkflowTrigger", orders()[:2])
	require.Len(t, out, 2)
	assert.Equal(t, "B2", out[1].JSON["orderId"])
	assert.Equal(t, true, out[1].JSON["tagged"])
}

func TestN8nGoldenStickyNote(t *testing.T) {
	eng := engine.NewWorkflowEngine()
	RegisterAll(eng)
	_, err := eng.GetNodeExecutor("n8n-nodes-base.stickyNote")
	require.NoError(t, err)
	out := golden(t, "stickyNote", orders()[:1])
	require.Len(t, out, 1)
	assert.Equal(t, "A1", out[0].JSON["orderId"])
}

func TestN8nGoldenDateTime(t *testing.T) {
	out := golden(t, "dateTime", []model.DataItem{{JSON: map[string]interface{}{"invoice": "INV-1", "issuedAt": "2024-01-15T10:00:00Z"}}})
	require.Len(t, out, 1)
	assert.Equal(t, "INV-1", out[0].JSON["invoice"])
	assert.Equal(t, "2024-02-14T10:00:00.000Z", out[0].JSON["dueAt"])
	assert.Equal(t, "14 Feb 2024", out[0].JSON["dueLabel"])
}

func TestN8nGoldenCrypto(t *testing.T) {
	out := golden(t, "crypto", []model.DataItem{{JSON: map[string]interface{}{"payload": "hello"}}})
	require.Len(t, out, 1)
	// HMAC-SHA256("s3cret", "hello") and MD5("hello").
	assert.Equal(t, hmacHex("s3cret", "hello"), out[0].JSON["signature"])
	assert.Equal(t, "5d41402abc4b2a76b9719d911017c592", out[0].JSON["md5"])
}

func TestN8nGoldenMarkdown(t *testing.T) {
	out := golden(t, "markdown", []model.DataItem{{JSON: map[string]interface{}{"notes": "# Release 1.2\n\n* Faster **imports**\n* Fixed [bug](https://example.com/1)"}}})
	require.Len(t, out, 1)
	assert.Contains(t, out[0].JSON["html"], `<h1 id="release12">Release 1.2</h1>`)
	assert.Contains(t, out[0].JSON["html"], `<li>Faster <strong>imports</strong></li>`)
	assert.Equal(t, "# Release 1.2\n\n* Faster **imports**\n* Fixed [bug](https://example.com/1)", out[0].JSON["roundTrip"])
}

func TestN8nGoldenHTML(t *testing.T) {
	page := `<html><body><h1 class="product">Desk Lamp</h1><span class="price">$25</span><img src="/1.jpg"><img src="/2.jpg"></body></html>`
	out := golden(t, "html", []model.DataItem{{JSON: map[string]interface{}{"data": page}}})
	require.Len(t, out, 1)
	assert.Equal(t, `<table><thead><tr><th>Images</th><th>Name</th><th>Price</th></tr></thead><tbody><tr><td>[&#34;/1.jpg&#34;,&#34;/2.jpg&#34;]</td><td>Desk Lamp</td><td>$25</td></tr></tbody></table>`, out[0].JSON["table"])
}

func TestN8nGoldenXML(t *testing.T) {
	feed := `<?xml version="1.0" encoding="UTF-8"?><feed><entry id="1"><title>One</title></entry><entry id="2"><title>Two</title></entry></feed>`
	wf := loadWorkflow(t, goldenPath("xml"))
	// Stop after the parse to check the JSON, then run the round trip.
	parsed := runWorkflow(t, &model.Workflow{Name: wf.Name, Nodes: wf.Nodes[:2], Connections: map[string]model.Connections{"When clicking ‘Test workflow’": wf.Connections["When clicking ‘Test workflow’"]}}, []model.DataItem{{JSON: map[string]interface{}{"body": feed}}})
	require.Len(t, parsed, 1)
	assert.Equal(t, map[string]interface{}{"feed": map[string]interface{}{"entry": []interface{}{
		map[string]interface{}{"id": "1", "title": "One"},
		map[string]interface{}{"id": "2", "title": "Two"},
	}}}, parsed[0].JSON)
	out := runWorkflow(t, wf, []model.DataItem{{JSON: map[string]interface{}{"body": feed}}})
	require.Len(t, out, 1)
	assert.Equal(t, "<feed>\n  <entry>\n    <id>1</id>\n    <title>One</title>\n  </entry>\n  <entry>\n    <id>2</id>\n    <title>Two</title>\n  </entry>\n</feed>", out[0].JSON["data"])
}

func hmacHex(key, msg string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}
