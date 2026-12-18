package file

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

// A minimal OOXML (.xlsx) writer and reader, enough for n8n's Convert to
// File and Extract from File: one sheet, inline strings, numbers and
// booleans on write; shared strings, inline strings, numbers, booleans and
// formula string results on read. Styles, dates and formulas are not
// interpreted.

const xlsxMime = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// colName converts a 0-based column index to letters (0 -> A, 26 -> AA).
func colName(i int) string {
	s := ""
	for i >= 0 {
		s = string(rune('A'+i%26)) + s
		i = i/26 - 1
	}
	return s
}

// parseCellRef parses "B3" into 0-based (col, row).
func parseCellRef(ref string) (int, int, bool) {
	ref = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(ref), "$", ""))
	i := 0
	col := 0
	for i < len(ref) && ref[i] >= 'A' && ref[i] <= 'Z' {
		col = col*26 + int(ref[i]-'A'+1)
		i++
	}
	if i == 0 || i == len(ref) {
		return 0, 0, false
	}
	row, err := strconv.Atoi(ref[i:])
	if err != nil || row < 1 {
		return 0, 0, false
	}
	return col - 1, row - 1, true
}

func xmlText(s string) string {
	var b strings.Builder
	for _, r := range s {
		// Drop characters XML 1.0 cannot carry.
		if r == 0x9 || r == 0xA || r == 0xD || (r >= 0x20 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF) {
			b.WriteRune(r)
		}
	}
	var out bytes.Buffer
	_ = xml.EscapeText(&out, []byte(b.String()))
	return out.String()
}

// sanitizeSheetName applies Excel's sheet name rules.
func sanitizeSheetName(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`[]:*?/\`, r) {
			return '_'
		}
		return r
	}, name)
	if name == "" {
		name = "Sheet"
	}
	if rs := []rune(name); len(rs) > 31 {
		name = string(rs[:31])
	}
	return name
}

// writeXLSX builds a single-sheet workbook. Cells may be nil (left empty),
// numbers, booleans or strings; anything else is written as cellText.
func writeXLSX(sheetName string, rows [][]interface{}) ([]byte, error) {
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheetData>`)
	for r, row := range rows {
		fmt.Fprintf(&sheet, `<row r="%d">`, r+1)
		for c, v := range row {
			ref := colName(c) + strconv.Itoa(r+1)
			switch x := v.(type) {
			case nil:
				continue
			case float64:
				fmt.Fprintf(&sheet, `<c r="%s"><v>%s</v></c>`, ref, strconv.FormatFloat(x, 'g', -1, 64))
			case float32:
				fmt.Fprintf(&sheet, `<c r="%s"><v>%s</v></c>`, ref, strconv.FormatFloat(float64(x), 'g', -1, 32))
			case int:
				fmt.Fprintf(&sheet, `<c r="%s"><v>%d</v></c>`, ref, x)
			case int64:
				fmt.Fprintf(&sheet, `<c r="%s"><v>%d</v></c>`, ref, x)
			case int32:
				fmt.Fprintf(&sheet, `<c r="%s"><v>%d</v></c>`, ref, x)
			case bool:
				b := 0
				if x {
					b = 1
				}
				fmt.Fprintf(&sheet, `<c r="%s" t="b"><v>%d</v></c>`, ref, b)
			default:
				fmt.Fprintf(&sheet, `<c r="%s" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, xmlText(cellText(v)))
			}
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)

	files := []struct{ name, body string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
			`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
			`</Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
			`</Relationships>`},
		{"xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
			`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
			`<sheets><sheet name="` + xmlAttr(sanitizeSheetName(sheetName)) + `" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
			`</Relationships>`},
		{"xl/worksheets/sheet1.xml", sheet.String()},
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, f.body); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func xmlAttr(s string) string {
	return strings.ReplaceAll(xmlText(s), `"`, "&quot;")
}

func attr(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// xlsxCell is one read cell: a string, float64 or bool.
type xlsxCell struct {
	value interface{}
	text  string // formatted text, as SheetJS's "w"
}

const maxXLSXPart = 512 << 20

func readZipPart(zr *zip.Reader, name string) ([]byte, error) {
	name = strings.TrimPrefix(name, "/")
	for _, f := range zr.File {
		if strings.EqualFold(f.Name, name) {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(io.LimitReader(rc, maxXLSXPart))
		}
	}
	return nil, fmt.Errorf("xlsx: missing part %s", name)
}

// readXLSX returns the cells of sheetName (or the first sheet), as rows of
// columns; missing cells are nil.
func readXLSX(data []byte, sheetName string) ([][]*xlsxCell, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("file is not a valid xlsx workbook: %w", err)
	}
	wb, err := readZipPart(zr, "xl/workbook.xml")
	if err != nil {
		return nil, err
	}
	type sheetRef struct{ name, rid string }
	var sheets []sheetRef
	dec := xml.NewDecoder(bytes.NewReader(wb))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("xlsx workbook: %w", err)
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "sheet" {
			sheets = append(sheets, sheetRef{attr(se, "name"), attr(se, "id")})
		}
	}
	if len(sheets) == 0 {
		return nil, errors.New("xlsx workbook has no sheets")
	}
	chosen := sheets[0]
	if sheetName != "" {
		found := false
		for _, s := range sheets {
			if s.name == sheetName {
				chosen, found = s, true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("sheet %q not found in the workbook", sheetName)
		}
	}

	target := "worksheets/sheet1.xml"
	if rels, err := readZipPart(zr, "xl/_rels/workbook.xml.rels"); err == nil {
		dec := xml.NewDecoder(bytes.NewReader(rels))
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "Relationship" && attr(se, "Id") == chosen.rid {
				target = attr(se, "Target")
			}
		}
	}
	sheetPath := path.Join("xl", target)
	if strings.HasPrefix(target, "/") {
		sheetPath = strings.TrimPrefix(target, "/")
	}

	var shared []string
	if ss, err := readZipPart(zr, "xl/sharedStrings.xml"); err == nil {
		shared, err = parseSharedStrings(ss)
		if err != nil {
			return nil, err
		}
	}

	sheetXML, err := readZipPart(zr, sheetPath)
	if err != nil {
		return nil, err
	}
	return parseSheet(sheetXML, shared)
}

func parseSharedStrings(data []byte) ([]string, error) {
	var out []string
	dec := xml.NewDecoder(bytes.NewReader(data))
	var cur strings.Builder
	inSI, inT, inPh := false, false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("xlsx shared strings: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				inT = true
			case "rPh":
				inPh = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				inSI = false
				out = append(out, cur.String())
			case "t":
				inT = false
			case "rPh":
				inPh = false
			}
		case xml.CharData:
			if inSI && inT && !inPh {
				cur.Write(t)
			}
		}
	}
	return out, nil
}

func parseSheet(data []byte, shared []string) ([][]*xlsxCell, error) {
	cells := map[int]map[int]*xlsxCell{}
	maxRow, maxCol := -1, -1
	dec := xml.NewDecoder(bytes.NewReader(data))
	row := -1
	col := -1
	var cType string
	var v, is strings.Builder
	inV, inIsT, inC, hasV, hasIs := false, false, false, false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("xlsx sheet: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				if r, err := strconv.Atoi(attr(t, "r")); err == nil && r > 0 {
					row = r - 1
				} else {
					row++
				}
				col = -1
			case "c":
				inC = true
				cType = attr(t, "t")
				v.Reset()
				is.Reset()
				hasV, hasIs = false, false
				if c, r, ok := parseCellRef(attr(t, "r")); ok {
					col, row = c, r
				} else {
					col++
				}
			case "v":
				inV, hasV = true, true
			case "t":
				if inC {
					inIsT, hasIs = true, true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "t":
				inIsT = false
			case "c":
				inC = false
				cell := buildCell(cType, v.String(), is.String(), hasV, hasIs, shared)
				if cell != nil && row >= 0 && col >= 0 {
					if cells[row] == nil {
						cells[row] = map[int]*xlsxCell{}
					}
					cells[row][col] = cell
					if row > maxRow {
						maxRow = row
					}
					if col > maxCol {
						maxCol = col
					}
				}
			}
		case xml.CharData:
			if inV {
				v.Write(t)
			} else if inIsT {
				is.Write(t)
			}
		}
	}
	out := make([][]*xlsxCell, maxRow+1)
	for r := 0; r <= maxRow; r++ {
		out[r] = make([]*xlsxCell, maxCol+1)
		for c, cell := range cells[r] {
			out[r][c] = cell
		}
	}
	return out, nil
}

func buildCell(cType, v, is string, hasV, hasIs bool, shared []string) *xlsxCell {
	switch cType {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || i < 0 || i >= len(shared) {
			return nil
		}
		return &xlsxCell{value: shared[i], text: shared[i]}
	case "inlineStr":
		if !hasIs {
			return nil
		}
		return &xlsxCell{value: is, text: is}
	case "str", "e", "d":
		if !hasV {
			return nil
		}
		return &xlsxCell{value: v, text: v}
	case "b":
		if !hasV {
			return nil
		}
		b := strings.TrimSpace(v) == "1"
		txt := "FALSE"
		if b {
			txt = "TRUE"
		}
		return &xlsxCell{value: b, text: txt}
	default:
		if !hasV {
			return nil
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return &xlsxCell{value: v, text: v}
		}
		return &xlsxCell{value: f, text: formatGeneral(f)}
	}
}

// formatGeneral renders a number roughly as Excel's General format does.
func formatGeneral(f float64) string {
	s := strconv.FormatFloat(f, 'g', 11, 64)
	if strings.ContainsAny(s, "eE") {
		return s
	}
	if g, err := strconv.ParseFloat(s, 64); err == nil {
		return strconv.FormatFloat(g, 'f', -1, 64)
	}
	return s
}
