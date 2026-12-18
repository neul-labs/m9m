package utility

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// XMLNode implements n8n's XML node (n8n-nodes-base.xml, v1), which wraps
// xml2js. mode "xmlToJson" parses item.json[dataPropertyName] and outputs
// the parsed object; "jsonToxml" builds XML from the item's json into
// dataPropertyName. Options follow xml2js with n8n's defaults: attrkey "$",
// charkey "_", explicitArray false, explicitRoot true, ignoreAttrs false,
// mergeAttrs true, normalize false, normalizeTags false, trim false;
// builder: headless false, rootName "root", cdata false.
type XMLNode struct{ *base.BaseNode }

// NewXMLNode creates an XML node.
func NewXMLNode() *XMLNode {
	return &XMLNode{base.NewBaseNode(base.NodeDescription{Name: "XML", Description: "Convert data from and to XML", Category: "Data"})}
}

// ValidateParameters checks the mode.
func (n *XMLNode) ValidateParameters(params map[string]interface{}) error {
	switch m := str(params, "mode", "jsonToxml"); m {
	case "jsonToxml", "xmlToJson":
		return nil
	default:
		return fmt.Errorf("unknown XML mode %q", m)
	}
}

// Execute converts every item.
func (n *XMLNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if err := n.ValidateParameters(nodeParams); err != nil {
		return nil, err
	}
	out := make([]model.DataItem, 0, len(inputData))
	for i, it := range inputData {
		p, err := base.ResolveItemParams(nodeParams, "XML", inputData, i)
		if err != nil {
			return nil, err
		}
		o := opts(p, "options")
		prop := str(p, "dataPropertyName", "data")
		if str(p, "mode", "jsonToxml") == "xmlToJson" {
			raw, ok := getPath(it.JSON, prop)
			if !ok {
				return nil, fmt.Errorf("item %d has no property %q", i, prop)
			}
			s, ok := raw.(string)
			if !ok {
				return nil, fmt.Errorf("item %d: property %q is not a string", i, prop)
			}
			parsed, err := XMLToJSON(s, xmlParseOptions{
				attrKey:       str(o, "attrkey", "$"),
				charKey:       str(o, "charkey", "_"),
				explicitArray: boolean(o, "explicitArray", false),
				explicitRoot:  boolean(o, "explicitRoot", true),
				ignoreAttrs:   boolean(o, "ignoreAttrs", false),
				mergeAttrs:    boolean(o, "mergeAttrs", true),
				normalize:     boolean(o, "normalize", false),
				normalizeTags: boolean(o, "normalizeTags", false),
				trim:          boolean(o, "trim", false),
			})
			if err != nil {
				return nil, fmt.Errorf("item %d: invalid XML: %v", i, err)
			}
			j, ok := parsed.(map[string]interface{})
			if !ok {
				j = map[string]interface{}{prop: parsed}
			}
			out = append(out, model.DataItem{JSON: j, PairedItem: paired(i)})
			continue
		}
		s, err := JSONToXML(it.JSON, xmlBuildOptions{
			attrKey:  str(o, "attrkey", "$"),
			charKey:  str(o, "charkey", "_"),
			headless: boolean(o, "headless", false),
			rootName: str(o, "rootName", "root"),
			cdata:    boolean(o, "cdata", false),
		})
		if err != nil {
			return nil, err
		}
		out = append(out, model.DataItem{JSON: map[string]interface{}{prop: s}, PairedItem: paired(i)})
	}
	return out, nil
}

type xmlParseOptions struct {
	attrKey, charKey                                     string
	explicitArray, explicitRoot, ignoreAttrs, mergeAttrs bool
	normalize, normalizeTags, trim                       bool
}

type xmlNode struct {
	name     string
	attrs    []xml.Attr
	children []*xmlNode
	text     strings.Builder
}

// XMLToJSON parses s like xml2js.parseString.
func XMLToJSON(s string, o xmlParseOptions) (interface{}, error) {
	dec := xml.NewDecoder(strings.NewReader(s))
	dec.Strict = false
	dec.AutoClose = xml.HTMLAutoClose
	dec.Entity = xml.HTMLEntity
	var stack []*xmlNode
	var root *xmlNode
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xmlNode{name: qname(t.Name), attrs: t.Attr}
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, n)
			} else if root == nil {
				root = n
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text.Write(t)
			}
		}
	}
	if root == nil {
		return nil, fmt.Errorf("no root element")
	}
	name := root.name
	if o.normalizeTags {
		name = strings.ToLower(name)
	}
	v := convertXMLNode(root, o)
	if !o.explicitRoot {
		return v, nil
	}
	return map[string]interface{}{name: v}, nil
}

func qname(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

func convertXMLNode(n *xmlNode, o xmlParseOptions) interface{} {
	text := n.text.String()
	if o.trim {
		text = strings.TrimSpace(text)
	}
	if o.normalize {
		text = strings.Join(strings.Fields(text), " ")
	}
	hasAttrs := len(n.attrs) > 0 && !o.ignoreAttrs
	if len(n.children) == 0 && !hasAttrs {
		return text
	}
	obj := map[string]interface{}{}
	if hasAttrs {
		attrs := map[string]interface{}{}
		for _, a := range n.attrs {
			attrs[qname(a.Name)] = a.Value
		}
		if o.mergeAttrs {
			for k, v := range attrs {
				if o.explicitArray {
					obj[k] = []interface{}{v}
				} else {
					obj[k] = v
				}
			}
		} else {
			obj[o.attrKey] = attrs
		}
	}
	if strings.TrimSpace(text) != "" {
		obj[o.charKey] = text
	}
	for _, c := range n.children {
		name := c.name
		if o.normalizeTags {
			name = strings.ToLower(name)
		}
		v := convertXMLNode(c, o)
		existing, ok := obj[name]
		switch {
		case o.explicitArray:
			list, _ := existing.([]interface{})
			obj[name] = append(list, v)
		case !ok:
			obj[name] = v
		default:
			// Converted children are strings or maps, never lists, so a
			// list here was built by an earlier repeat.
			if list, isList := existing.([]interface{}); isList {
				obj[name] = append(list, v)
			} else {
				obj[name] = []interface{}{existing, v}
			}
		}
	}
	return obj
}

type xmlBuildOptions struct {
	attrKey, charKey, rootName string
	headless, cdata            bool
}

// JSONToXML builds XML from v like xml2js.Builder.buildObject, with
// two-space indentation.
func JSONToXML(v map[string]interface{}, o xmlBuildOptions) (string, error) {
	rootName := o.rootName
	var rootVal interface{} = v
	if len(v) == 1 && rootName == "root" {
		for k, inner := range v {
			rootName, rootVal = k, inner
		}
	}
	var b bytes.Buffer
	if !o.headless {
		b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	}
	writeXMLElement(&b, rootName, rootVal, o, 0)
	return strings.TrimRight(b.String(), "\n"), nil
}

func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func xmlText(s string, cdata bool) string {
	if cdata && strings.ContainsAny(s, "<&") {
		return "<![CDATA[" + strings.ReplaceAll(s, "]]>", "]]]]><![CDATA[>") + "]]>"
	}
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func scalarString(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return fmt.Sprint(v)
}

func writeXMLElement(b *bytes.Buffer, name string, v interface{}, o xmlBuildOptions, depth int) {
	indent := strings.Repeat("  ", depth)
	switch x := v.(type) {
	case []interface{}:
		for _, e := range x {
			writeXMLElement(b, name, e, o, depth)
		}
		return
	case map[string]interface{}:
		b.WriteString(indent + "<" + name)
		if attrs, ok := x[o.attrKey].(map[string]interface{}); ok {
			for _, k := range sortedKeys(attrs) {
				var ab bytes.Buffer
				_ = xml.EscapeText(&ab, []byte(scalarString(attrs[k])))
				b.WriteString(fmt.Sprintf(` %s="%s"`, k, ab.String()))
			}
		}
		var childKeys []string
		for _, k := range orderedKeys(x) {
			if k != o.attrKey && k != o.charKey {
				childKeys = append(childKeys, k)
			}
		}
		text, hasText := x[o.charKey]
		if len(childKeys) == 0 {
			if hasText {
				b.WriteString(">" + xmlText(scalarString(text), o.cdata) + "</" + name + ">\n")
			} else {
				b.WriteString("/>\n")
			}
			return
		}
		b.WriteString(">\n")
		if hasText {
			b.WriteString(indent + "  " + xmlText(scalarString(text), o.cdata) + "\n")
		}
		for _, k := range childKeys {
			writeXMLElement(b, k, x[k], o, depth+1)
		}
		b.WriteString(indent + "</" + name + ">\n")
	default:
		s := scalarString(x)
		if s == "" && x == nil {
			b.WriteString(indent + "<" + name + "/>\n")
			return
		}
		b.WriteString(indent + "<" + name + ">" + xmlText(s, o.cdata) + "</" + name + ">\n")
	}
}

// orderedKeys returns map keys sorted; Go maps lose JSON key order, so the
// output is deterministic rather than insertion-ordered.
func orderedKeys(m map[string]interface{}) []string { return sortedKeys(m) }
