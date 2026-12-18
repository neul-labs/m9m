package core

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

func runRespond(t *testing.T, items []model.DataItem, params map[string]interface{}) base.WebhookResponse {
	t.Helper()
	r := &base.WebhookResponder{}
	out, err := NewRespondToWebhookNode().ExecuteWithContext(base.WithWebhookResponder(context.Background(), r), items, params)
	require.NoError(t, err)
	assert.Equal(t, items, out)
	resp, ok := r.Get()
	require.True(t, ok)
	return resp
}

func TestRespondToWebhook(t *testing.T) {
	items := []model.DataItem{{JSON: map[string]interface{}{"a": float64(1)}}, {JSON: map[string]interface{}{"a": float64(2)}}}

	resp := runRespond(t, items, map[string]interface{}{"respondWith": "allIncomingItems", "options": map[string]interface{}{}})
	assert.Equal(t, 200, resp.StatusCode)
	assert.JSONEq(t, `[{"a":1},{"a":2}]`, string(resp.Body))
	assert.Contains(t, resp.Headers["content-type"], "application/json")

	resp = runRespond(t, items, map[string]interface{}{})
	assert.JSONEq(t, `{"a":1}`, string(resp.Body))

	resp = runRespond(t, items, map[string]interface{}{
		"respondWith":  "json",
		"responseBody": "={\n  \"value\": {{ $json.a * 10 }}\n}",
		"options": map[string]interface{}{
			"responseCode":    float64(201),
			"responseHeaders": map[string]interface{}{"entries": []interface{}{map[string]interface{}{"name": "X-Test", "value": "yes"}}},
		},
	})
	assert.Equal(t, 201, resp.StatusCode)
	assert.JSONEq(t, `{"value":10}`, string(resp.Body))
	assert.Equal(t, "yes", resp.Headers["x-test"])

	resp = runRespond(t, items, map[string]interface{}{"respondWith": "text", "responseBody": "=got {{ $json.a }}"})
	assert.Equal(t, "got 1", string(resp.Body))

	resp = runRespond(t, items, map[string]interface{}{"respondWith": "redirect", "redirectURL": "https://example.com"})
	assert.Equal(t, 307, resp.StatusCode)
	assert.Equal(t, "https://example.com", resp.Headers["location"])

	resp = runRespond(t, items, map[string]interface{}{"respondWith": "noData"})
	assert.Empty(t, resp.Body)

	bin := []model.DataItem{{JSON: map[string]interface{}{}, Binary: map[string]model.BinaryData{"data": {Data: base64.StdEncoding.EncodeToString([]byte("PNG")), MimeType: "image/png"}}}}
	resp = runRespond(t, bin, map[string]interface{}{"respondWith": "binary"})
	assert.Equal(t, "PNG", string(resp.Body))
	assert.Equal(t, "image/png", resp.Headers["content-type"])

	// No responder: still passes through.
	out, err := NewRespondToWebhookNode().Execute(items, map[string]interface{}{"respondWith": "noData"})
	require.NoError(t, err)
	assert.Len(t, out, 2)

	_, err = NewRespondToWebhookNode().Execute(items, map[string]interface{}{"respondWith": "json", "responseBody": "{bad"})
	assert.Error(t, err)
}
