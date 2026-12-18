package trigger

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// FormTriggerNode implements n8n-nodes-base.formTrigger (typeVersion 2,
// 2.1, 2.2). The webhook server hands it one item per submission shaped
// like n8n's webhook output ({headers, params, query, body, method, path,
// webhookUrl}); body holds the posted form fields. A flat item without a
// body key is read as the submission itself, for tests and manual runs.
//
// Output, as in n8n: one key per form field label holding the submitted
// value (null when missing), plus submittedAt (ISO 8601) and formMode
// ("production" or "test"). n8n's form posts its fields as field-0,
// field-1...; keys equal to the labels are accepted too.
type FormTriggerNode struct {
	*base.BaseNode
	now func() time.Time
}

// NewFormTriggerNode creates the n8n Form Trigger node.
func NewFormTriggerNode() *FormTriggerNode {
	return &FormTriggerNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "On form submission",
			Description: "Starts the workflow when an n8n form is submitted",
			Category:    "Trigger",
		}),
		now: time.Now,
	}
}

// Execute shapes each submission like n8n's form trigger output.
func (n *FormTriggerNode) Execute(items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	fields := formFields(params)
	if len(items) == 0 {
		items = []model.DataItem{{JSON: map[string]interface{}{}}}
	}
	out := make([]model.DataItem, 0, len(items))
	for i, item := range items {
		body := submittedBody(item.JSON)
		j := map[string]interface{}{}
		for idx, f := range fields {
			key := f.label
			if f.fieldType == "hiddenField" && f.name != "" {
				key = f.name
			}
			raw, ok := body[fmt.Sprintf("field-%d", idx)]
			if !ok {
				raw, ok = body[key]
			}
			if !ok || raw == nil {
				j[key] = nil
				continue
			}
			v, err := f.convert(raw)
			if err != nil {
				return nil, fmt.Errorf("form trigger: field %q: %w", key, err)
			}
			j[key] = v
		}
		j["submittedAt"] = n.now().UTC().Format("2006-01-02T15:04:05.000Z07:00")
		j["formMode"] = formMode(item.JSON, body)
		out = append(out, model.DataItem{JSON: j, Binary: item.Binary, PairedItem: map[string]interface{}{"item": i}})
	}
	return out, nil
}

type formField struct {
	label, name, fieldType string
	multiselect            bool
}

func formFields(params map[string]interface{}) []formField {
	ff, _ := params["formFields"].(map[string]interface{})
	values, _ := ff["values"].([]interface{})
	out := make([]formField, 0, len(values))
	for _, v := range values {
		m, _ := v.(map[string]interface{})
		if m == nil {
			continue
		}
		f := formField{
			label:     fmt.Sprint(formNonNil(m["fieldLabel"])),
			name:      fmt.Sprint(formNonNil(m["fieldName"])),
			fieldType: fmt.Sprint(formNonNil(m["fieldType"])),
		}
		if f.fieldType == "" {
			f.fieldType = "text"
		}
		f.multiselect, _ = m["multiselect"].(bool)
		out = append(out, f)
	}
	return out
}

func formNonNil(v interface{}) interface{} {
	if v == nil {
		return ""
	}
	return v
}

// convert applies n8n's per-type handling of a submitted value.
func (f formField) convert(v interface{}) (interface{}, error) {
	switch f.fieldType {
	case "number":
		switch t := v.(type) {
		case float64, int, int64:
			return t, nil
		case string:
			if strings.TrimSpace(t) == "" {
				return nil, nil
			}
			n, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
			if err != nil {
				return nil, fmt.Errorf("not a number: %q", t)
			}
			return n, nil
		}
	case "text":
		if s, ok := v.(string); ok {
			return strings.TrimSpace(s), nil
		}
	case "dropdown", "checkbox":
		if s, ok := v.(string); ok && (f.multiselect || f.fieldType == "checkbox") && strings.HasPrefix(strings.TrimSpace(s), "[") {
			var list []interface{}
			if err := json.Unmarshal([]byte(s), &list); err == nil {
				return list, nil
			}
		}
	}
	return v, nil
}

// submittedBody returns the submitted data: item.body when the item is a
// webhook request, else the item itself.
func submittedBody(j map[string]interface{}) map[string]interface{} {
	if b, ok := j["body"].(map[string]interface{}); ok {
		return b
	}
	if j == nil {
		return map[string]interface{}{}
	}
	return j
}

func formMode(item, body map[string]interface{}) string {
	for _, src := range []map[string]interface{}{item, body} {
		if m, ok := src["formMode"].(string); ok && (m == "test" || m == "production") {
			return m
		}
	}
	for _, key := range []string{"webhookUrl", "path"} {
		if s, ok := item[key].(string); ok && (strings.Contains(s, "form-test") || strings.Contains(s, "webhook-test")) {
			return "test"
		}
	}
	return "production"
}
