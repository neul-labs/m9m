package file

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"mime"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/neul-labs/m9m/internal/model"
)

// Helpers shared by n8n's file nodes (readWriteFile, convertToFile,
// extractFromFile).

// prettyBytes formats a byte count the way n8n stores binary fileSize (the
// pretty-bytes package: SI units, three significant digits), e.g. "12 B",
// "1.23 kB", "4.5 MB".
func prettyBytes(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"B", "kB", "MB", "GB", "TB", "PB", "EB"}
	exp := int(math.Floor(math.Log10(float64(n)) / 3))
	if exp >= len(units) {
		exp = len(units) - 1
	}
	v := float64(n) / math.Pow(1000, float64(exp))
	s := strconv.FormatFloat(v, 'g', 3, 64)
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		s = strconv.FormatFloat(f, 'f', -1, 64)
	}
	return s + " " + units[exp]
}

// knownMimeTypes pins the common extensions so results do not depend on the
// host's mime.types file.
var knownMimeTypes = map[string]string{
	"txt":  "text/plain",
	"text": "text/plain",
	"log":  "text/plain",
	"md":   "text/markdown",
	"csv":  "text/csv",
	"tsv":  "text/tab-separated-values",
	"html": "text/html",
	"htm":  "text/html",
	"css":  "text/css",
	"js":   "application/javascript",
	"mjs":  "application/javascript",
	"json": "application/json",
	"xml":  "application/xml",
	"yaml": "text/yaml",
	"yml":  "text/yaml",
	"ics":  "text/calendar",
	"rtf":  "application/rtf",
	"pdf":  "application/pdf",
	"zip":  "application/zip",
	"gz":   "application/gzip",
	"tar":  "application/x-tar",
	"png":  "image/png",
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"gif":  "image/gif",
	"webp": "image/webp",
	"svg":  "image/svg+xml",
	"bmp":  "image/bmp",
	"ico":  "image/vnd.microsoft.icon",
	"mp3":  "audio/mpeg",
	"wav":  "audio/wav",
	"ogg":  "audio/ogg",
	"mp4":  "video/mp4",
	"webm": "video/webm",
	"mov":  "video/quicktime",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"xls":  "application/vnd.ms-excel",
	"ods":  "application/vnd.oasis.opendocument.spreadsheet",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"doc":  "application/msword",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
}

// extensionOf returns the extension of name without the dot.
func extensionOf(name string) string {
	return strings.TrimPrefix(filepath.Ext(name), ".")
}

// mimeTypeFor works out a mime type as n8n's prepareBinaryData does: from
// the file name first, then from the content, falling back to text/plain.
func mimeTypeFor(name string, data []byte) string {
	if ext := strings.ToLower(extensionOf(name)); ext != "" {
		if mt, ok := knownMimeTypes[ext]; ok {
			return mt
		}
		if mt := mime.TypeByExtension("." + ext); mt != "" {
			if i := strings.Index(mt, ";"); i >= 0 {
				mt = strings.TrimSpace(mt[:i])
			}
			return mt
		}
	}
	if len(data) > 0 {
		mt := http.DetectContentType(data)
		if i := strings.Index(mt, ";"); i >= 0 {
			mt = strings.TrimSpace(mt[:i])
		}
		if mt != "application/octet-stream" && mt != "text/plain" {
			return mt
		}
	}
	return "text/plain"
}

// extensionForMime returns a file extension for a mime type, used when a
// binary has no file name.
func extensionForMime(mt string) string {
	best := ""
	for ext, m := range knownMimeTypes {
		if m == mt && (best == "" || ext < best) {
			best = ext
		}
	}
	return best
}

// fileTypeFromMimeType mirrors n8n's fileTypeFromMimeType.
func fileTypeFromMimeType(mt string) string {
	switch {
	case strings.HasPrefix(mt, "application/json"):
		return "json"
	case strings.HasPrefix(mt, "text/html"):
		return "html"
	case strings.HasPrefix(mt, "image/"):
		return "image"
	case strings.HasPrefix(mt, "audio/"):
		return "audio"
	case strings.HasPrefix(mt, "video/"):
		return "video"
	case strings.HasPrefix(mt, "text/"), strings.HasPrefix(mt, "application/javascript"):
		return "text"
	case strings.HasPrefix(mt, "application/pdf"):
		return "pdf"
	}
	return ""
}

// newBinary builds a model.BinaryData for data. fileName may be empty.
func newBinary(data []byte, fileName, mimeType string) model.BinaryData {
	if mimeType == "" {
		mimeType = mimeTypeFor(fileName, data)
	}
	b := model.BinaryData{
		Data:     base64.StdEncoding.EncodeToString(data),
		MimeType: mimeType,
		FileSize: prettyBytes(int64(len(data))),
	}
	if fileName != "" {
		b.FileName = filepath.Base(fileName)
		b.FileExtension = extensionOf(fileName)
	} else if ext := extensionForMime(mimeType); ext != "" {
		b.FileExtension = ext
	}
	return b
}

// binaryBytes returns the decoded bytes of item.Binary[prop], or the n8n
// error for a missing binary property.
func binaryBytes(item model.DataItem, prop string, itemIndex int) ([]byte, model.BinaryData, error) {
	b, ok := item.Binary[prop]
	if !ok {
		return nil, b, fmt.Errorf("this operation expects the node's input data to contain a binary file '%s', but none was found [item %d]", prop, itemIndex)
	}
	data, err := base64.StdEncoding.DecodeString(b.Data)
	if err != nil {
		// Tolerate unpadded or URL-safe base64.
		if d2, err2 := base64.RawStdEncoding.DecodeString(strings.TrimRight(b.Data, "=")); err2 == nil {
			return d2, b, nil
		}
		return nil, b, fmt.Errorf("binary property '%s' is not valid base64 [item %d]: %v", prop, itemIndex, err)
	}
	return data, b, nil
}

// Parameter getters. n8n parameters arrive as JSON, so numbers are float64.

func paramString(m map[string]interface{}, key, def string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch s := v.(type) {
	case string:
		return s
	case float64:
		return strconv.FormatFloat(s, 'f', -1, 64)
	case int:
		return strconv.Itoa(s)
	case int64:
		return strconv.FormatInt(s, 10)
	case bool:
		return strconv.FormatBool(s)
	}
	return fmt.Sprint(v)
}

func paramBool(m map[string]interface{}, key string, def bool) bool {
	switch v := m[key].(type) {
	case bool:
		return v
	case string:
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func paramInt(m map[string]interface{}, key string, def int) int {
	switch v := m[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

func paramMap(m map[string]interface{}, key string) map[string]interface{} {
	if v, ok := m[key].(map[string]interface{}); ok {
		return v
	}
	return map[string]interface{}{}
}

// normalizeEncoding maps n8n/iconv encoding names onto the ones m9m
// implements. ok is false for an encoding m9m does not support.
func normalizeEncoding(enc string) (string, bool) {
	e := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(enc), "_", "-"))
	switch e {
	case "", "utf8", "utf-8":
		return "utf8", true
	case "ascii", "us-ascii":
		return "ascii", true
	case "latin1", "binary", "iso-8859-1", "iso8859-1", "windows-1252", "cp1252":
		return "latin1", true
	case "utf16le", "utf-16le", "ucs2", "ucs-2", "utf16", "utf-16":
		return "utf16le", true
	}
	return e, false
}

// encodeText converts s to bytes in enc, optionally with a byte order mark.
func encodeText(s, enc string, addBOM bool) ([]byte, error) {
	e, ok := normalizeEncoding(enc)
	if !ok {
		return nil, fmt.Errorf("encoding %q is not supported by m9m yet (supported: utf8, ascii, latin1, utf16le)", enc)
	}
	var out []byte
	switch e {
	case "utf8":
		if addBOM {
			out = append(out, 0xEF, 0xBB, 0xBF)
		}
		out = append(out, s...)
	case "ascii", "latin1":
		max := rune(0xFF)
		if e == "ascii" {
			max = 0x7F
		}
		for _, r := range s {
			if r > max {
				r = '?'
			}
			out = append(out, byte(r))
		}
	case "utf16le":
		if addBOM {
			out = append(out, 0xFF, 0xFE)
		}
		for _, u := range utf16.Encode([]rune(s)) {
			out = append(out, byte(u), byte(u>>8))
		}
	}
	return out, nil
}

// decodeText converts data in enc to a string, stripping a byte order mark
// when stripBOM is set.
func decodeText(data []byte, enc string, stripBOM bool) (string, error) {
	e, ok := normalizeEncoding(enc)
	if !ok {
		return "", fmt.Errorf("encoding %q is not supported by m9m yet (supported: utf8, ascii, latin1, utf16le)", enc)
	}
	switch e {
	case "utf8":
		if stripBOM {
			data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
		}
		if !utf8.Valid(data) {
			return string(bytes.ToValidUTF8(data, []byte("\uFFFD"))), nil
		}
		return string(data), nil
	case "ascii", "latin1":
		rs := make([]rune, len(data))
		for i, b := range data {
			if e == "ascii" {
				b &= 0x7F
			}
			rs[i] = rune(b)
		}
		return string(rs), nil
	case "utf16le":
		if stripBOM && len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
			data = data[2:]
		}
		u := make([]uint16, len(data)/2)
		for i := range u {
			u[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
		}
		s := string(utf16.Decode(u))
		if stripBOM {
			s = strings.TrimPrefix(s, "\uFEFF")
		}
		return s, nil
	}
	return string(data), nil
}

// sortedKeys returns the keys of m in sorted order. Go maps carry no
// insertion order, so m9m orders an item's keys alphabetically.
func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// unionKeys returns the union of the items' keys in first-seen order (each
// item's own keys sorted).
func unionKeys(items []model.DataItem) []string {
	seen := map[string]bool{}
	var keys []string
	for _, it := range items {
		for _, k := range sortedKeys(it.JSON) {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	return keys
}

// cellText renders a JSON value as spreadsheet text: numbers in general
// format, booleans as TRUE/FALSE (as SheetJS writes them), objects and
// arrays as JSON, and null as empty.
func cellText(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "TRUE"
		}
		return "FALSE"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case json.Number:
		return x.String()
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// copyJSON returns a deep copy of a JSON object via a marshal round trip.
func copyJSON(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return map[string]interface{}{}
	}
	b, err := json.Marshal(m)
	if err != nil {
		out := make(map[string]interface{}, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out
	}
	var out map[string]interface{}
	if json.Unmarshal(b, &out) != nil || out == nil {
		out = map[string]interface{}{}
	}
	return out
}

// copyBinary returns a shallow copy of a binary map (BinaryData is a value
// type, so this does not alias).
func copyBinary(b map[string]model.BinaryData) map[string]model.BinaryData {
	if b == nil {
		return nil
	}
	out := make(map[string]model.BinaryData, len(b))
	for k, v := range b {
		out[k] = v
	}
	return out
}

// setPath sets value at a dot-separated path in m, as lodash set does for
// n8n's destinationKey.
func setPath(m map[string]interface{}, path string, value interface{}) {
	parts := strings.Split(path, ".")
	cur := m
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]interface{})
		if !ok {
			next = map[string]interface{}{}
			cur[p] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = value
}

// getPath reads a dot-separated path from m.
func getPath(m map[string]interface{}, path string) (interface{}, bool) {
	if v, ok := m[path]; ok {
		return v, true
	}
	var cur interface{} = m
	for _, p := range strings.Split(path, ".") {
		mm, ok := cur.(map[string]interface{})
		if !ok {
			return nil, false
		}
		cur, ok = mm[p]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// ResolvesOwnExpressions tells the engine to pass raw parameters: the file
// nodes resolve n8n expressions per item themselves.
func (n *ReadWriteFileNode) ResolvesOwnExpressions() bool { return true }

// ResolvesOwnExpressions tells the engine to pass raw parameters.
func (n *ConvertToFileNode) ResolvesOwnExpressions() bool { return true }

// ResolvesOwnExpressions tells the engine to pass raw parameters.
func (n *ExtractFromFileNode) ResolvesOwnExpressions() bool { return true }
