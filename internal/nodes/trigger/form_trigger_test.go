package trigger

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func formParams() map[string]interface{} {
	return map[string]interface{}{
		"formTitle": "Contact us",
		"formFields": map[string]interface{}{"values": []interface{}{
			map[string]interface{}{"fieldLabel": "Name", "requiredField": true},
			map[string]interface{}{"fieldLabel": "Age", "fieldType": "number"},
			map[string]interface{}{"fieldLabel": "Topics", "fieldType": "dropdown", "multiselect": true},
			map[string]interface{}{"fieldLabel": "Email", "fieldType": "email"},
		}},
	}
}

func fixedFormNode() *FormTriggerNode {
	n := NewFormTriggerNode()
	n.now = func() time.Time { return time.Date(2024, 5, 1, 10, 30, 0, 0, time.UTC) }
	return n
}

func TestFormTriggerWebhookBody(t *testing.T) {
	in := []model.DataItem{{
		JSON: map[string]interface{}{
			"headers": map[string]interface{}{"content-type": "multipart/form-data"},
			"body":    map[string]interface{}{"field-0": "  Ada ", "field-1": "36", "field-2": `["billing","support"]`},
			"method":  "POST", "webhookUrl": "http://localhost:5678/form/abc",
		},
		Binary: map[string]model.BinaryData{"Upload": {Data: "aGk=", MimeType: "text/plain"}},
	}}
	out, err := fixedFormNode().Execute(in, formParams())
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, map[string]interface{}{
		"Name": "Ada", "Age": float64(36), "Topics": []interface{}{"billing", "support"}, "Email": nil,
		"submittedAt": "2024-05-01T10:30:00.000Z", "formMode": "production",
	}, out[0].JSON)
	assert.Contains(t, out[0].Binary, "Upload")
}

func TestFormTriggerFlatLabelsAndTestMode(t *testing.T) {
	in := []model.DataItem{{JSON: map[string]interface{}{"Name": "Bob", "Email": "bob@example.com", "formMode": "test"}}}
	out, err := fixedFormNode().Execute(in, formParams())
	require.NoError(t, err)
	assert.Equal(t, "Bob", out[0].JSON["Name"])
	assert.Equal(t, "bob@example.com", out[0].JSON["Email"])
	assert.Equal(t, "test", out[0].JSON["formMode"])

	in = []model.DataItem{{JSON: map[string]interface{}{"body": map[string]interface{}{}, "webhookUrl": "http://localhost:5678/form-test/abc"}}}
	out, err = fixedFormNode().Execute(in, formParams())
	require.NoError(t, err)
	assert.Equal(t, "test", out[0].JSON["formMode"])
}

func TestFormTriggerNoInput(t *testing.T) {
	out, err := fixedFormNode().Execute(nil, formParams())
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, map[string]interface{}{
		"Name": nil, "Age": nil, "Topics": nil, "Email": nil,
		"submittedAt": "2024-05-01T10:30:00.000Z", "formMode": "production",
	}, out[0].JSON)
}

func TestFormTriggerBadNumber(t *testing.T) {
	_, err := fixedFormNode().Execute([]model.DataItem{{JSON: map[string]interface{}{"field-1": "abc"}}}, formParams())
	assert.ErrorContains(t, err, "Age")
}
