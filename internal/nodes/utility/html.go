package utility

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// HTMLNode implements n8n's HTML node (n8n-nodes-base.html, v1 to 1.2).
//
//   - generateHtmlTemplate: outputs {html} with the html parameter's
//     expressions resolved per item.
//   - extractHtmlContent: sourceData "json" (dataPropertyName, default
//     "data") or "binary" (the binary property named by dataPropertyName);
//     extractionValues.values[] {key, cssSelector, returnValue (text, html,
//     attribute, value), attribute, skipSelectors, returnArray}; options
//     trimValues (default true) and cleanUpText (default true). Outputs
//     {key: value} per item.
//   - convertToHtmlTable: all items into one {table} item; options
//     capitalize, caption, tableAttributes, headerAttributes,
//     rowAttributes, cellAttributes.
type HTMLNode struct{ *base.BaseNode }

// NewHTMLNode creates an HTML node.
func NewHTMLNode() *HTMLNode {
	return &HTMLNode{base.NewBaseNode(base.NodeDescription{Name: "HTML", Description: "Work with HTML", Category: "Data"})}
}

// ValidateParameters checks the operation.
func (n *HTMLNode) ValidateParameters(params map[string]interface{}) error {
	switch op := str(params, "operation", "generateHtmlTemplate"); op {
	case "generateHtmlTemplate", "extractHtmlContent", "convertToHtmlTable":
		return nil
	default:
		return fmt.Errorf("unknown HTML operation %q", op)
	}
}

// Execute runs the operation.
func (n *HTMLNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if err := n.ValidateParameters(nodeParams); err != nil {
		return nil, err
	}
	op := str(nodeParams, "operation", "generateHtmlTemplate")
	if op == "convertToHtmlTable" {
		p, err := base.ResolveItemParams(nodeParams, "HTML", inputData, 0)
		if err != nil {
			return nil, err
		}
		return []model.DataItem{{JSON: map[string]interface{}{"table": htmlTable(inputData, opts(p, "options"))}}}, nil
	}
	out := make([]model.DataItem, 0, len(inputData))
	for i, it := range inputData {
		p, err := base.ResolveItemParams(nodeParams, "HTML", inputData, i)
		if err != nil {
			return nil, err
		}
		if op == "generateHtmlTemplate" {
			out = append(out, model.DataItem{JSON: map[string]interface{}{"html": str(p, "html", "")}, PairedItem: paired(i)})
			continue
		}
		j, err := extractHTML(it, p)
		if err != nil {
			return nil, fmt.Errorf("item %d: %v", i, err)
		}
		out = append(out, model.DataItem{JSON: j, PairedItem: paired(i)})
	}
	return out, nil
}

var (
	leadTrail = regexp.MustCompile(`^\s+|\s+$`)
	lineBreak = regexp.MustCompile(`\r\n|\n|\r`)
	spaces    = regexp.MustCompile(`\s+`)
)

func extractHTML(it model.DataItem, p map[string]interface{}) (map[string]interface{}, error) {
	prop := str(p, "dataPropertyName", "data")
	var src string
	if str(p, "sourceData", "json") == "binary" {
		bin, ok := it.Binary[prop]
		if !ok {
			return nil, fmt.Errorf("no binary property %q", prop)
		}
		b, err := base64.StdEncoding.DecodeString(bin.Data)
		if err != nil {
			return nil, fmt.Errorf("binary property %q is not valid base64: %v", prop, err)
		}
		src = string(b)
	} else {
		v, ok := getPath(it.JSON, prop)
		if !ok {
			return nil, fmt.Errorf("no property %q to extract HTML from", prop)
		}
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("property %q is not a string", prop)
		}
		src = s
	}
	o := opts(p, "options")
	trim := boolean(o, "trimValues", true)
	clean := boolean(o, "cleanUpText", true)

	var values []interface{}
	if ev, ok := p["extractionValues"].(map[string]interface{}); ok {
		values, _ = ev["values"].([]interface{})
	}
	out := map[string]interface{}{}
	for _, raw := range values {
		v, _ := raw.(map[string]interface{})
		if v == nil {
			continue
		}
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(src))
		if err != nil {
			return nil, err
		}
		key := str(v, "key", "")
		sel := doc.Find(str(v, "cssSelector", ""))
		extract := func(s *goquery.Selection) interface{} {
			var r string
			switch str(v, "returnValue", "text") {
			case "attribute":
				r, _ = s.Attr(str(v, "attribute", ""))
			case "html":
				r, _ = s.Html()
			case "value":
				r, _ = s.Attr("value")
				if goquery.NodeName(s) == "textarea" {
					r = s.Text()
				}
			default:
				if skip := strings.TrimSpace(str(v, "skipSelectors", "")); skip != "" {
					s = s.Clone()
					s.Find(skip).Remove()
				}
				r = s.Text()
				if clean {
					r = leadTrail.ReplaceAllString(r, "")
					r = lineBreak.ReplaceAllString(r, "")
					r = spaces.ReplaceAllString(r, " ")
				}
			}
			if trim {
				r = strings.TrimSpace(r)
			}
			return r
		}
		if boolean(v, "returnArray", false) {
			list := []interface{}{}
			sel.Each(func(_ int, s *goquery.Selection) { list = append(list, extract(s)) })
			out[key] = list
		} else if sel.Length() > 0 {
			out[key] = extract(sel.First())
		} else {
			out[key] = nil
		}
	}
	return out, nil
}

func cellString(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case map[string]interface{}, []interface{}:
		b, _ := json.Marshal(x)
		return string(b)
	}
	return scalarString(v)
}

func attrs(o map[string]interface{}, key string) string {
	if s := strings.TrimSpace(str(o, key, "")); s != "" {
		return " " + s
	}
	return ""
}

func htmlTable(items []model.DataItem, o map[string]interface{}) string {
	var keys []string
	seen := map[string]bool{}
	for _, it := range items {
		for _, k := range sortedKeys(it.JSON) {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	var b strings.Builder
	b.WriteString("<table" + attrs(o, "tableAttributes") + ">")
	if c := str(o, "caption", ""); c != "" {
		b.WriteString("<caption>" + stdhtml.EscapeString(c) + "</caption>")
	}
	b.WriteString("<thead><tr" + attrs(o, "headerAttributes") + ">")
	for _, k := range keys {
		h := k
		if boolean(o, "capitalize", false) && h != "" {
			h = strings.ToUpper(h[:1]) + h[1:]
		}
		b.WriteString("<th>" + stdhtml.EscapeString(h) + "</th>")
	}
	b.WriteString("</tr></thead><tbody>")
	for _, it := range items {
		b.WriteString("<tr" + attrs(o, "rowAttributes") + ">")
		for _, k := range keys {
			b.WriteString("<td" + attrs(o, "cellAttributes") + ">" + stdhtml.EscapeString(cellString(it.JSON[k])) + "</td>")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</tbody></table>")
	return b.String()
}
