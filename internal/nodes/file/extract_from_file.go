package file

import (
	"bytes"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// ExtractFromFileNode implements n8n-nodes-base.extractFromFile
// (typeVersion 1): csv, html, xlsx, fromJson, text, xml and binaryToPropery.
// ods, pdf, rtf, xls and fromIcs are refused with a clear error.
type ExtractFromFileNode struct {
	*base.BaseNode
}

// NewExtractFromFileNode creates the Extract from File node.
func NewExtractFromFileNode() *ExtractFromFileNode {
	return &ExtractFromFileNode{BaseNode: base.NewBaseNode(base.NodeDescription{
		Name:        "Extract from File",
		Description: "Convert binary data to JSON",
		Category:    "core",
	})}
}

const extractNodeName = "Extract from File"

// Execute extracts data from each input item's binary file.
func (n *ExtractFromFileNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	op := paramString(nodeParams, "operation", "csv")
	switch op {
	case "csv", "html", "xlsx", "fromJson", "text", "xml", "binaryToPropery":
	case "ods", "pdf", "rtf", "xls", "fromIcs":
		return nil, fmt.Errorf("extractFromFile: operation %q is not supported by m9m yet (supported: csv, html, xlsx, fromJson, text, xml, binaryToPropery)", op)
	default:
		return nil, fmt.Errorf("extractFromFile: unknown operation %q", op)
	}
	var out []model.DataItem
	for i := range inputData {
		params, err := base.ResolveItemParams(nodeParams, extractNodeName, inputData, i)
		if err != nil {
			return nil, fmt.Errorf("extractFromFile: %w [item %d]", err, i)
		}
		prop := paramString(params, "binaryPropertyName", "data")
		if prop == "" {
			prop = "data"
		}
		data, _, err := binaryBytes(inputData[i], prop, i)
		if err != nil {
			return nil, fmt.Errorf("extractFromFile: %w", err)
		}
		opts := paramMap(params, "options")
		var res []model.DataItem
		switch op {
		case "csv", "html", "xlsx":
			res, err = extractSpreadsheet(op, data, opts, i)
		default:
			var item model.DataItem
			item, err = extractMoveTo(op, inputData[i], data, opts, i)
			res = []model.DataItem{item}
		}
		if err != nil {
			return nil, fmt.Errorf("extractFromFile: %w [item %d]", err, i)
		}
		out = append(out, res...)
	}
	return out, nil
}

// gridCell is one parsed cell; nil means no cell.
type gridCell struct {
	raw  interface{}
	text string
}

func extractSpreadsheet(op string, data []byte, opts map[string]interface{}, itemIndex int) ([]model.DataItem, error) {
	var grid [][]*gridCell
	var err error
	switch op {
	case "csv":
		grid, err = csvGrid(data, opts)
		if err == nil {
			if from := paramInt(opts, "fromLine", 0); from > 0 {
				if from >= len(grid) {
					grid = nil
				} else {
					grid = grid[from:]
				}
			}
		}
	case "html":
		grid, err = htmlGrid(data)
	case "xlsx":
		grid, err = xlsxGrid(data, paramString(opts, "sheetName", ""))
	}
	if err != nil {
		return nil, err
	}
	if op != "csv" {
		grid, err = applyRange(grid, paramString(opts, "range", ""))
		if err != nil {
			return nil, err
		}
	}
	rawData := op == "xlsx" && paramBool(opts, "rawData", false)
	rows := gridToRows(grid, paramBool(opts, "headerRow", true), paramBool(opts, "includeEmptyCells", false), rawData, paramInt(opts, "maxRowCount", -1))
	out := make([]model.DataItem, len(rows))
	for i, r := range rows {
		out[i] = model.DataItem{JSON: r, PairedItem: map[string]interface{}{"item": itemIndex}}
	}
	return out, nil
}

func csvGrid(data []byte, opts map[string]interface{}) ([][]*gridCell, error) {
	text, err := decodeText(data, paramString(opts, "encoding", "utf8"), true)
	if err != nil {
		return nil, err
	}
	delim := paramString(opts, "delimiter", ",")
	switch delim {
	case "", ",":
		delim = ","
	case `\t`, "tab":
		delim = "\t"
	}
	r, size := utf8.DecodeRuneInString(delim)
	if size != len(delim) {
		return nil, fmt.Errorf("delimiter %q is not supported by m9m yet: use a single character", delim)
	}
	cr := csv.NewReader(strings.NewReader(text))
	cr.Comma = r
	cr.LazyQuotes = true
	cr.FieldsPerRecord = -1
	var grid [][]*gridCell
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("could not parse the CSV file: %w", err)
		}
		row := make([]*gridCell, len(rec))
		for i, v := range rec {
			row[i] = &gridCell{raw: v, text: v}
		}
		grid = append(grid, row)
	}
	return grid, nil
}

func htmlGrid(data []byte) ([][]*gridCell, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("could not parse the HTML file: %w", err)
	}
	table := doc.Find("table").First()
	if table.Length() == 0 {
		return nil, errors.New("the HTML file contains no table")
	}
	var grid [][]*gridCell
	table.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		if !tr.Closest("table").IsSelection(table) {
			return // a row of a nested table
		}
		var row []*gridCell
		tr.Children().Filter("td, th").Each(func(_ int, td *goquery.Selection) {
			t := strings.TrimSpace(td.Text())
			row = append(row, &gridCell{raw: t, text: t})
		})
		grid = append(grid, row)
	})
	return grid, nil
}

func xlsxGrid(data []byte, sheetName string) ([][]*gridCell, error) {
	cells, err := readXLSX(data, sheetName)
	if err != nil {
		return nil, err
	}
	grid := make([][]*gridCell, len(cells))
	for r, row := range cells {
		grid[r] = make([]*gridCell, len(row))
		for c, cell := range row {
			if cell != nil {
				grid[r][c] = &gridCell{raw: cell.value, text: cell.text}
			}
		}
	}
	return grid, nil
}

// applyRange crops grid to an A1 range ("A1:C10", "B2") or skips a number of
// leading rows ("2"), as SheetJS's range option does.
func applyRange(grid [][]*gridCell, rng string) ([][]*gridCell, error) {
	rng = strings.TrimSpace(rng)
	if rng == "" {
		return grid, nil
	}
	if n, err := strconv.Atoi(rng); err == nil {
		if n < 0 {
			n = 0
		}
		if n >= len(grid) {
			return nil, nil
		}
		return grid[n:], nil
	}
	parts := strings.SplitN(rng, ":", 2)
	c0, r0, ok := parseCellRef(parts[0])
	if !ok {
		return nil, fmt.Errorf("invalid range %q", rng)
	}
	c1, r1 := int(^uint(0)>>1), int(^uint(0)>>1)
	if len(parts) == 2 {
		if c1, r1, ok = parseCellRef(parts[1]); !ok {
			return nil, fmt.Errorf("invalid range %q", rng)
		}
	}
	var out [][]*gridCell
	for r := r0; r <= r1 && r < len(grid); r++ {
		row := grid[r]
		var cropped []*gridCell
		for c := c0; c <= c1 && c < len(row); c++ {
			cropped = append(cropped, row[c])
		}
		out = append(out, cropped)
	}
	return out, nil
}

func cellEmpty(c *gridCell) bool {
	return c == nil || (c.text == "" && c.raw == "")
}

// gridToRows turns a grid into n8n rows: objects keyed by the header row, or
// {row: [...]} when headerRow is false. Empty rows are skipped.
func gridToRows(grid [][]*gridCell, headerRow, includeEmpty, rawData bool, maxRows int) []map[string]interface{} {
	val := func(c *gridCell) interface{} {
		if rawData {
			return c.raw
		}
		return c.text
	}
	var out []map[string]interface{}
	start := 0
	var header []string
	if headerRow {
		for start < len(grid) && rowEmpty(grid[start]) {
			start++
		}
		if start >= len(grid) {
			return nil
		}
		header = headerNames(grid[start])
		start++
	}
	for _, row := range grid[start:] {
		if maxRows >= 0 && len(out) >= maxRows {
			break
		}
		if rowEmpty(row) {
			continue
		}
		if !headerRow {
			arr := make([]interface{}, len(row))
			for i, c := range row {
				if cellEmpty(c) {
					arr[i] = ""
				} else {
					arr[i] = val(c)
				}
			}
			out = append(out, map[string]interface{}{"row": arr})
			continue
		}
		rec := map[string]interface{}{}
		for i, h := range header {
			var c *gridCell
			if i < len(row) {
				c = row[i]
			}
			if cellEmpty(c) {
				if includeEmpty {
					rec[h] = ""
				}
				continue
			}
			rec[h] = val(c)
		}
		out = append(out, rec)
	}
	return out
}

func rowEmpty(row []*gridCell) bool {
	for _, c := range row {
		if !cellEmpty(c) {
			return false
		}
	}
	return true
}

// headerNames builds keys from a header row the way SheetJS does: empty
// headers become __EMPTY, __EMPTY_1..., duplicates get _1, _2 suffixes.
func headerNames(row []*gridCell) []string {
	used := map[string]bool{}
	out := make([]string, len(row))
	for i, c := range row {
		name := ""
		if c != nil {
			name = c.text
		}
		if name == "" {
			name = "__EMPTY"
		}
		key := name
		for k := 1; used[key]; k++ {
			key = name + "_" + strconv.Itoa(k)
		}
		used[key] = true
		out[i] = key
	}
	return out
}

func extractMoveTo(op string, item model.DataItem, data []byte, opts map[string]interface{}, itemIndex int) (model.DataItem, error) {
	keep := paramString(opts, "keepSource", "json")
	newItem := model.DataItem{JSON: map[string]interface{}{}, PairedItem: map[string]interface{}{"item": itemIndex}}
	if keep == "json" || keep == "both" {
		newItem.JSON = copyJSON(item.JSON)
	}
	if keep == "binary" || keep == "both" {
		newItem.Binary = copyBinary(item.Binary)
	}
	dest := paramString(opts, "destinationKey", "data")
	if dest == "" {
		dest = "data"
	}

	var value interface{}
	if op == "binaryToPropery" {
		value = base64.StdEncoding.EncodeToString(data)
	} else {
		text, err := decodeText(data, paramString(opts, "encoding", "utf8"), paramBool(opts, "stripBOM", true))
		if err != nil {
			return model.DataItem{}, err
		}
		switch op {
		case "fromJson":
			if strings.TrimSpace(text) == "" {
				value = map[string]interface{}{}
			} else {
				dec := json.NewDecoder(strings.NewReader(text))
				if err := dec.Decode(&value); err != nil {
					return model.DataItem{}, errors.New("the file selected in 'Input Binary Field' is not in JSON format")
				}
				if dec.More() {
					return model.DataItem{}, errors.New("the file selected in 'Input Binary Field' is not in JSON format")
				}
			}
		default: // text, xml
			value = text
		}
	}
	setPath(newItem.JSON, dest, value)
	return newItem, nil
}
