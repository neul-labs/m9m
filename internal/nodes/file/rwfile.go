package file

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// ReadWriteFileNode implements n8n-nodes-base.readWriteFile ("Read/Write
// Files from Disk", typeVersion 1).
//
// File access follows n8n's rules: when N8N_RESTRICT_FILE_ACCESS_TO is set
// (";"-separated directories) only paths under those directories are
// allowed. m9m's own data directory (M9M_DATA_DIR, default ~/.m9m) is always
// blocked, as n8n blocks ~/.n8n, unless N8N_BLOCK_FILE_ACCESS_TO_N8N_FILES is
// "false". Paths with ".." segments are refused, and files are capped at
// M9M_FILE_MAX_SIZE_MB (default 100 MiB).
type ReadWriteFileNode struct {
	*base.BaseNode
}

// NewReadWriteFileNode creates the Read/Write Files from Disk node.
func NewReadWriteFileNode() *ReadWriteFileNode {
	return &ReadWriteFileNode{BaseNode: base.NewBaseNode(base.NodeDescription{
		Name:        "Read/Write Files from Disk",
		Description: "Read or write files from the computer that runs m9m",
		Category:    "core",
	})}
}

const rwNodeName = "Read/Write Files from Disk"

// Execute runs the read or write operation once per input item.
func (n *ReadWriteFileNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	items := inputData
	if len(items) == 0 {
		items = []model.DataItem{{JSON: map[string]interface{}{}}}
	}
	op := paramString(nodeParams, "operation", "read")
	if op != "read" && op != "write" {
		return nil, fmt.Errorf("readWriteFile: unknown operation %q", op)
	}
	var out []model.DataItem
	for i := range items {
		params, err := base.ResolveItemParams(nodeParams, rwNodeName, items, i)
		if err != nil {
			return nil, fmt.Errorf("readWriteFile: %w [item %d]", err, i)
		}
		if op == "read" {
			res, err := rwRead(params, i)
			if err != nil {
				return nil, err
			}
			out = append(out, res...)
		} else {
			res, err := rwWrite(items[i], params, i)
			if err != nil {
				return nil, err
			}
			out = append(out, res)
		}
	}
	return out, nil
}

func rwRead(params map[string]interface{}, itemIndex int) ([]model.DataItem, error) {
	selector := strings.TrimSpace(paramString(params, "fileSelector", ""))
	if selector == "" {
		return nil, fmt.Errorf("readWriteFile: fileSelector is required [item %d]", itemIndex)
	}
	opts := paramMap(params, "options")
	prop := paramString(opts, "dataPropertyName", "data")
	if prop == "" {
		prop = "data"
	}

	files, err := globFiles(selector)
	if err != nil {
		return nil, fmt.Errorf("readWriteFile: %w [item %d]", err, itemIndex)
	}
	var out []model.DataItem
	for _, f := range files {
		if err := checkFileAccess(f); err != nil {
			return nil, fmt.Errorf("readWriteFile: %w: %s [item %d]", err, f, itemIndex)
		}
		info, err := os.Stat(f)
		if err != nil {
			return nil, fmt.Errorf("readWriteFile: %w [item %d]", err, itemIndex)
		}
		if limit := maxFileSize(); info.Size() > limit {
			return nil, fmt.Errorf("readWriteFile: file %s is %d bytes, over the %d byte limit (M9M_FILE_MAX_SIZE_MB) [item %d]", f, info.Size(), limit, itemIndex)
		}
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("readWriteFile: %w [item %d]", err, itemIndex)
		}
		bin := newBinary(data, f, paramString(opts, "mimeType", ""))
		bin.Directory = filepath.Dir(f)
		if fn := paramString(opts, "fileName", ""); fn != "" {
			bin.FileName = fn
		}
		if ext := paramString(opts, "fileExtension", ""); ext != "" {
			bin.FileExtension = ext
		}
		js := map[string]interface{}{
			"mimeType":      bin.MimeType,
			"fileName":      bin.FileName,
			"directory":     bin.Directory,
			"fileExtension": bin.FileExtension,
			"fileSize":      bin.FileSize,
		}
		if ft := fileTypeFromMimeType(bin.MimeType); ft != "" {
			js["fileType"] = ft
		}
		out = append(out, model.DataItem{
			JSON:       js,
			Binary:     map[string]model.BinaryData{prop: bin},
			PairedItem: map[string]interface{}{"item": itemIndex},
		})
	}
	return out, nil
}

func rwWrite(item model.DataItem, params map[string]interface{}, itemIndex int) (model.DataItem, error) {
	fileName := strings.TrimSpace(paramString(params, "fileName", ""))
	if fileName == "" {
		return model.DataItem{}, fmt.Errorf("readWriteFile: fileName is required [item %d]", itemIndex)
	}
	prop := paramString(params, "dataPropertyName", "data")
	if prop == "" {
		prop = "data"
	}
	opts := paramMap(params, "options")

	abs, err := cleanPath(fileName)
	if err != nil {
		return model.DataItem{}, fmt.Errorf("readWriteFile: %w [item %d]", err, itemIndex)
	}
	if err := checkFileAccess(abs); err != nil {
		return model.DataItem{}, fmt.Errorf("readWriteFile: %w: %s [item %d]", err, fileName, itemIndex)
	}
	data, _, err := binaryBytes(item, prop, itemIndex)
	if err != nil {
		return model.DataItem{}, fmt.Errorf("readWriteFile: %w", err)
	}
	if limit := maxFileSize(); int64(len(data)) > limit {
		return model.DataItem{}, fmt.Errorf("readWriteFile: data is %d bytes, over the %d byte limit (M9M_FILE_MAX_SIZE_MB) [item %d]", len(data), limit, itemIndex)
	}
	flag := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if paramBool(opts, "append", false) {
		flag = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(abs, flag, 0o644)
	if err != nil {
		return model.DataItem{}, fmt.Errorf("readWriteFile: %w [item %d]", err, itemIndex)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return model.DataItem{}, fmt.Errorf("readWriteFile: %w [item %d]", err, itemIndex)
	}
	if err := f.Close(); err != nil {
		return model.DataItem{}, fmt.Errorf("readWriteFile: %w [item %d]", err, itemIndex)
	}

	js := copyJSON(item.JSON)
	js["fileName"] = fileName
	return model.DataItem{
		JSON:       js,
		Binary:     copyBinary(item.Binary),
		PairedItem: map[string]interface{}{"item": itemIndex},
	}, nil
}

// maxFileSize returns the size cap in bytes (M9M_FILE_MAX_SIZE_MB, default
// 100 MiB).
func maxFileSize() int64 {
	if v := strings.TrimSpace(os.Getenv("M9M_FILE_MAX_SIZE_MB")); v != "" {
		if mb, err := strconv.ParseFloat(v, 64); err == nil && mb > 0 {
			return int64(mb * 1024 * 1024)
		}
	}
	return 100 * 1024 * 1024
}

// cleanPath refuses ".." segments and returns the absolute, cleaned path.
func cleanPath(p string) (string, error) {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == os.PathSeparator }) {
		if seg == ".." {
			return "", errors.New("path traversal ('..') is not allowed")
		}
	}
	abs, err := filepath.Abs(filepath.Clean(p))
	if err != nil {
		return "", err
	}
	return abs, nil
}

// realPath resolves symlinks in p, or in its nearest existing parent when p
// does not exist yet.
func realPath(p string) string {
	rest := ""
	cur := p
	for {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			if rest == "" {
				return r
			}
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

func within(p, dir string) bool {
	if p == dir {
		return true
	}
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// dataDir is m9m's own data directory, the equivalent of n8n's ~/.n8n.
func dataDir() string {
	if d := strings.TrimSpace(os.Getenv("M9M_DATA_DIR")); d != "" {
		if abs, err := filepath.Abs(d); err == nil {
			return abs
		}
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".m9m")
}

// checkFileAccess applies n8n's file access rules to an absolute path.
func checkFileAccess(abs string) error {
	candidates := []string{abs}
	if r := realPath(abs); r != abs {
		candidates = append(candidates, r)
	}
	if restrict := strings.TrimSpace(os.Getenv("N8N_RESTRICT_FILE_ACCESS_TO")); restrict != "" {
		var allowed []string
		for _, d := range strings.Split(restrict, ";") {
			d = strings.TrimSpace(d)
			if d == "" {
				continue
			}
			if a, err := filepath.Abs(d); err == nil {
				allowed = append(allowed, a, realPath(a))
			}
		}
		for _, c := range candidates {
			ok := false
			for _, d := range allowed {
				if within(c, d) {
					ok = true
					break
				}
			}
			if !ok {
				return fmt.Errorf("access to the file is not allowed. Allowed paths: %s", strings.Join(strings.Split(restrict, ";"), ", "))
			}
		}
	}
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("N8N_BLOCK_FILE_ACCESS_TO_N8N_FILES")), "false") {
		if dd := dataDir(); dd != "" {
			for _, c := range candidates {
				if within(c, dd) || within(c, realPath(dd)) {
					return errors.New("access to the file is not allowed (m9m data directory)")
				}
			}
		}
	}
	return nil
}

// globFiles returns the regular files matching an n8n fileSelector glob
// (fast-glob semantics: "*", "?", "[...]", "{a,b}" and "**"; hidden entries
// only match a pattern segment that starts with "."), sorted.
func globFiles(selector string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, pat := range expandBraces(selector) {
		files, err := globOne(pat)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

func hasMeta(s string) bool { return strings.ContainsAny(s, "*?[") }

func globOne(pattern string) ([]string, error) {
	abs, err := cleanPath(pattern)
	if err != nil {
		return nil, err
	}
	if !hasMeta(abs) {
		info, err := os.Stat(abs)
		if err != nil || !info.Mode().IsRegular() {
			return nil, nil
		}
		return []string{abs}, nil
	}
	segs := strings.Split(filepath.ToSlash(abs), "/")
	baseSegs := []string{}
	for len(segs) > 0 && !hasMeta(segs[0]) {
		baseSegs = append(baseSegs, segs[0])
		segs = segs[1:]
	}
	root := filepath.FromSlash(strings.Join(baseSegs, "/"))
	if root == "" {
		root = "/"
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, nil
	}
	var out []string
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil
		}
		if p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if d.IsDir() {
			if !prefixCanMatch(segs, parts) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			if d.Type()&fs.ModeSymlink == 0 {
				return nil
			}
			if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
				return nil
			}
		}
		if matchSegments(segs, parts) {
			out = append(out, p)
		}
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	return out, nil
}

func segMatch(pat, part string) bool {
	if strings.HasPrefix(part, ".") && !strings.HasPrefix(pat, ".") {
		return false
	}
	ok, err := path.Match(pat, part)
	return err == nil && ok
}

func matchSegments(pat, parts []string) bool {
	if len(pat) == 0 {
		return len(parts) == 0
	}
	if pat[0] == "**" {
		if matchSegments(pat[1:], parts) {
			return true
		}
		return len(parts) > 0 && !strings.HasPrefix(parts[0], ".") && matchSegments(pat, parts[1:])
	}
	return len(parts) > 0 && segMatch(pat[0], parts[0]) && matchSegments(pat[1:], parts[1:])
}

// prefixCanMatch reports whether a directory whose relative path is parts
// can contain a match for pat.
func prefixCanMatch(pat, parts []string) bool {
	if len(parts) == 0 {
		return true
	}
	if len(pat) == 0 {
		return false
	}
	if pat[0] == "**" {
		if prefixCanMatch(pat[1:], parts) {
			return true
		}
		return !strings.HasPrefix(parts[0], ".") && prefixCanMatch(pat, parts[1:])
	}
	return segMatch(pat[0], parts[0]) && prefixCanMatch(pat[1:], parts[1:])
}

// expandBraces expands the first {a,b,...} group recursively.
func expandBraces(p string) []string {
	start := strings.Index(p, "{")
	if start < 0 {
		return []string{p}
	}
	depth := 0
	end := -1
	for i := start; i < len(p); i++ {
		switch p[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return []string{p}
	}
	var alts []string
	depth = 0
	last := start + 1
	for i := start + 1; i < end; i++ {
		switch p[i] {
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				alts = append(alts, p[last:i])
				last = i + 1
			}
		}
	}
	alts = append(alts, p[last:end])
	if len(alts) == 1 {
		return []string{p}
	}
	var out []string
	for _, a := range alts {
		out = append(out, expandBraces(p[:start]+a+p[end+1:])...)
	}
	return out
}
