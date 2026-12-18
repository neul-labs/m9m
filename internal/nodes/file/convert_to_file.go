package file

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// ConvertToFileNode implements n8n-nodes-base.convertToFile (typeVersions 1
// and 1.1): csv, html, toJson, xlsx, toText and toBinary. ods, rtf, xls and
// iCal are refused with a clear error.
type ConvertToFileNode struct {
	*base.BaseNode
}

// NewConvertToFileNode creates the Convert to File node.
func NewConvertToFileNode() *ConvertToFileNode {
	return &ConvertToFileNode{BaseNode: base.NewBaseNode(base.NodeDescription{
		Name:        "Convert to File",
		Description: "Convert JSON data to binary data",
		Category:    "core",
	})}
}

const convertNodeName = "Convert to File"

// Execute converts the input items into files.
func (n *ConvertToFileNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	op := paramString(nodeParams, "operation", "csv")
	switch op {
	case "csv", "html", "xlsx":
		return convertSpreadsheet(op, inputData, nodeParams)
	case "toJson":
		return convertToJSON(inputData, nodeParams)
	case "toText":
		return convertPerItem(inputData, nodeParams, convertTextItem)
	case "toBinary":
		return convertPerItem(inputData, nodeParams, convertBinaryItem)
	case "ods", "rtf", "xls", "iCal":
		return nil, fmt.Errorf("convertToFile: operation %q is not supported by m9m yet (supported: csv, html, toJson, xlsx, toText, toBinary)", op)
	}
	return nil, fmt.Errorf("convertToFile: unknown operation %q", op)
}

func outputProp(params map[string]interface{}) string {
	p := paramString(params, "binaryPropertyName", "data")
	if p == "" {
		return "data"
	}
	return p
}

func binaryItem(prop string, bin model.BinaryData, paired interface{}) model.DataItem {
	return model.DataItem{
		JSON:       map[string]interface{}{},
		Binary:     map[string]model.BinaryData{prop: bin},
		PairedItem: paired,
	}
}

func allPaired(n int) interface{} {
	if n == 0 {
		return nil
	}
	out := make([]interface{}, n)
	for i := range out {
		out[i] = map[string]interface{}{"item": i}
	}
	return out
}

// spreadsheetRows turns items into a header plus rows of raw values.
func spreadsheetRows(items []model.DataItem) ([]string, [][]interface{}) {
	header := unionKeys(items)
	rows := make([][]interface{}, 0, len(items))
	for _, it := range items {
		row := make([]interface{}, len(header))
		for i, k := range header {
			v, ok := it.JSON[k]
			if !ok || v == nil {
				continue
			}
			switch v.(type) {
			case map[string]interface{}, []interface{}:
				row[i] = cellText(v)
			default:
				row[i] = v
			}
		}
		rows = append(rows, row)
	}
	return header, rows
}

func csvField(s, delim string) string {
	if s == "" {
		return s
	}
	if strings.Contains(s, delim) || strings.ContainsAny(s, "\"\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

func convertSpreadsheet(op string, items []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	params, err := base.ResolveItemParams(nodeParams, convertNodeName, items, 0)
	if err != nil {
		return nil, fmt.Errorf("convertToFile: %w", err)
	}
	opts := paramMap(params, "options")
	headerRow := paramBool(opts, "headerRow", true)
	header, rows := spreadsheetRows(items)

	var data []byte
	var mimeType string
	switch op {
	case "csv":
		delim := paramString(opts, "delimiter", ",")
		if delim == "" {
			delim = ","
		}
		var lines []string
		if headerRow && len(header) > 0 {
			cols := make([]string, len(header))
			for i, h := range header {
				cols[i] = csvField(h, delim)
			}
			lines = append(lines, strings.Join(cols, delim))
		}
		for _, r := range rows {
			cols := make([]string, len(r))
			for i, v := range r {
				cols[i] = csvField(cellText(v), delim)
			}
			lines = append(lines, strings.Join(cols, delim))
		}
		data = []byte(strings.Join(lines, "\n"))
		mimeType = "text/csv"
	case "html":
		var b strings.Builder
		b.WriteString(`<html><head><meta charset="utf-8"/><title>SheetJS Table Export</title></head><body><table>`)
		if headerRow && len(header) > 0 {
			b.WriteString("<tr>")
			for _, h := range header {
				b.WriteString("<td>" + html.EscapeString(h) + "</td>")
			}
			b.WriteString("</tr>")
		}
		for _, r := range rows {
			b.WriteString("<tr>")
			for _, v := range r {
				b.WriteString("<td>" + html.EscapeString(cellText(v)) + "</td>")
			}
			b.WriteString("</tr>")
		}
		b.WriteString("</table></body></html>")
		data = []byte(b.String())
		mimeType = "text/html"
	case "xlsx":
		var grid [][]interface{}
		if headerRow && len(header) > 0 {
			h := make([]interface{}, len(header))
			for i, k := range header {
				h[i] = k
			}
			grid = append(grid, h)
		}
		grid = append(grid, rows...)
		data, err = writeXLSX(paramString(opts, "sheetName", "Sheet"), grid)
		if err != nil {
			return nil, fmt.Errorf("convertToFile: %w", err)
		}
		mimeType = xlsxMime
	}

	fileName := paramString(opts, "fileName", "")
	if fileName == "" {
		fileName = "file." + op
	}
	bin := newBinary(data, fileName, mimeType)
	return []model.DataItem{binaryItem(outputProp(params), bin, allPaired(len(items)))}, nil
}

// marshalJSON renders v as n8n's JSON.stringify would: no HTML escaping,
// optionally indented by two spaces.
func marshalJSON(v interface{}, pretty bool) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if pretty {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func jsonFile(v interface{}, opts map[string]interface{}) (model.BinaryData, error) {
	raw, err := marshalJSON(v, paramBool(opts, "format", false))
	if err != nil {
		return model.BinaryData{}, err
	}
	data, err := encodeText(string(raw), paramString(opts, "encoding", "utf8"), paramBool(opts, "addBOM", false))
	if err != nil {
		return model.BinaryData{}, err
	}
	fileName := paramString(opts, "fileName", "")
	if fileName == "" {
		fileName = "file.json"
	}
	return newBinary(data, fileName, "application/json"), nil
}

func convertToJSON(items []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	mode := paramString(nodeParams, "mode", "once")
	if mode == "each" {
		return convertPerItem(items, nodeParams, func(item model.DataItem, params map[string]interface{}, i int) (model.DataItem, error) {
			js := item.JSON
			if js == nil {
				js = map[string]interface{}{}
			}
			bin, err := jsonFile(js, paramMap(params, "options"))
			if err != nil {
				return model.DataItem{}, err
			}
			return binaryItem(outputProp(params), bin, map[string]interface{}{"item": i}), nil
		})
	}
	if mode != "once" {
		return nil, fmt.Errorf("convertToFile: unknown toJson mode %q", mode)
	}
	params, err := base.ResolveItemParams(nodeParams, convertNodeName, items, 0)
	if err != nil {
		return nil, fmt.Errorf("convertToFile: %w", err)
	}
	all := make([]interface{}, len(items))
	for i, it := range items {
		if it.JSON == nil {
			all[i] = map[string]interface{}{}
		} else {
			all[i] = it.JSON
		}
	}
	bin, err := jsonFile(all, paramMap(params, "options"))
	if err != nil {
		return nil, fmt.Errorf("convertToFile: %w", err)
	}
	return []model.DataItem{binaryItem(outputProp(params), bin, allPaired(len(items)))}, nil
}

type itemConverter func(item model.DataItem, params map[string]interface{}, i int) (model.DataItem, error)

func convertPerItem(items []model.DataItem, nodeParams map[string]interface{}, fn itemConverter) ([]model.DataItem, error) {
	out := make([]model.DataItem, 0, len(items))
	for i := range items {
		params, err := base.ResolveItemParams(nodeParams, convertNodeName, items, i)
		if err != nil {
			return nil, fmt.Errorf("convertToFile: %w [item %d]", err, i)
		}
		res, err := fn(items[i], params, i)
		if err != nil {
			return nil, fmt.Errorf("convertToFile: %w [item %d]", err, i)
		}
		out = append(out, res)
	}
	return out, nil
}

func sourceValue(item model.DataItem, params map[string]interface{}) (interface{}, string, error) {
	src := paramString(params, "sourceProperty", "")
	if src == "" {
		return nil, src, fmt.Errorf("sourceProperty is required")
	}
	v, ok := getPath(item.JSON, src)
	if !ok {
		return nil, src, fmt.Errorf("the item has no field called '%s'", src)
	}
	return v, src, nil
}

func convertTextItem(item model.DataItem, params map[string]interface{}, i int) (model.DataItem, error) {
	v, _, err := sourceValue(item, params)
	if err != nil {
		return model.DataItem{}, err
	}
	var s string
	if str, ok := v.(string); ok {
		s = str
	} else {
		raw, err := marshalJSON(v, false)
		if err != nil {
			return model.DataItem{}, err
		}
		s = string(raw)
	}
	opts := paramMap(params, "options")
	data, err := encodeText(s, paramString(opts, "encoding", "utf8"), paramBool(opts, "addBOM", false))
	if err != nil {
		return model.DataItem{}, err
	}
	fileName := paramString(opts, "fileName", "")
	if fileName == "" {
		fileName = "file.txt"
	}
	return binaryItem(outputProp(params), newBinary(data, fileName, "text/plain"), map[string]interface{}{"item": i}), nil
}

func convertBinaryItem(item model.DataItem, params map[string]interface{}, i int) (model.DataItem, error) {
	v, src, err := sourceValue(item, params)
	if err != nil {
		return model.DataItem{}, err
	}
	s, ok := v.(string)
	if !ok {
		return model.DataItem{}, fmt.Errorf("the field '%s' must contain a string", src)
	}
	opts := paramMap(params, "options")
	var data []byte
	if paramBool(opts, "dataIsBase64", true) {
		clean := s
		// Accept data URLs ("data:image/png;base64,...").
		if strings.HasPrefix(clean, "data:") {
			if idx := strings.Index(clean, ","); idx >= 0 {
				clean = clean[idx+1:]
			}
		}
		clean = strings.Map(func(r rune) rune {
			if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, clean)
		data, err = base64.StdEncoding.DecodeString(clean)
		if err != nil {
			data, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(clean, "="))
		}
		if err != nil {
			return model.DataItem{}, fmt.Errorf("the field '%s' is not valid base64: %v", src, err)
		}
	} else {
		data, err = encodeText(s, paramString(opts, "encoding", "utf8"), false)
		if err != nil {
			return model.DataItem{}, err
		}
	}
	bin := newBinary(data, paramString(opts, "fileName", ""), paramString(opts, "mimeType", ""))
	return binaryItem(outputProp(params), bin, map[string]interface{}{"item": i}), nil
}
