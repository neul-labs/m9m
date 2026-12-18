/*
Package code runs user code for m9m's Code nodes.

RunPython is the one Python runner, used by n8n's Code node
(n8n-nodes-base.code with language "python") and by m9m's legacy
n8n-nodes-base.pythonCode node.
*/
package code

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/model"
)

// Code node modes, as n8n names them.
const (
	ModeAllItems = "runOnceForAllItems"
	ModeEachItem = "runOnceForEachItem"
)

// Environment variables that tune the Python runner.
const (
	// EnvPythonTimeout is the wall-clock limit per run: a Go duration
	// ("10s", "2m") or a number of seconds. Default 30s.
	EnvPythonTimeout = "M9M_CODE_PYTHON_TIMEOUT"
	// EnvPythonMaxMemoryMB is the address-space limit (RLIMIT_AS, Linux
	// only) in MiB. Default 512; 0 disables it.
	EnvPythonMaxMemoryMB = "M9M_CODE_PYTHON_MAX_MEMORY_MB"
	// EnvPythonMaxOutputMB caps the size of the result the code returns, in
	// MiB. Default 16.
	EnvPythonMaxOutputMB = "M9M_CODE_PYTHON_MAX_OUTPUT_MB"
)

const (
	defaultPythonTimeout     = 30 * time.Second
	defaultPythonMaxMemoryMB = 512
	defaultPythonMaxOutputMB = 16
	stderrTailBytes          = 8 * 1024
)

// pythonExecutable is the interpreter RunPython looks up on PATH.
var pythonExecutable = "python3"

// RunPython runs n8n-style Python Code node code over items and returns the
// items it produces.
//
// mode is ModeAllItems (the default when empty) or ModeEachItem. The code is
// a function body: in all-items mode it returns a list of items (or one
// dict, or None for no items); in each-item mode it runs once per input item
// and returns one item, or None to drop it. An item is {"json": {...},
// "binary"?: {...}, "pairedItem"?: ...} or a plain dict, which becomes the
// json.
//
// The code runs in a "python3 -I" subprocess with a minimal environment, a
// timeout (ctx and M9M_CODE_PYTHON_TIMEOUT), and on Linux memory and CPU
// rlimits.
func RunPython(ctx context.Context, code, mode string, items []model.DataItem) ([]model.DataItem, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	switch mode {
	case "":
		mode = ModeAllItems
	case ModeAllItems, ModeEachItem:
	default:
		return nil, fmt.Errorf("unsupported mode: %s", mode)
	}
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("python code is empty")
	}

	python, err := exec.LookPath(pythonExecutable)
	if err != nil {
		return nil, fmt.Errorf("python3 not found on PATH: %w", err)
	}

	timeout := envDuration(EnvPythonTimeout, defaultPythonTimeout)
	maxMemMB := envInt(EnvPythonMaxMemoryMB, defaultPythonMaxMemoryMB)
	maxOutMB := envInt(EnvPythonMaxOutputMB, defaultPythonMaxOutputMB)
	if maxOutMB <= 0 {
		maxOutMB = defaultPythonMaxOutputMB
	}

	envelope, err := buildEnvelope(code, mode, items, timeout, maxMemMB)
	if err != nil {
		return nil, err
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, python, "-I", "-X", "utf8", "-c", pythonRunnerSource)
	cmd.Env = pythonEnv()
	cmd.Stdin = bytes.NewReader(envelope)
	stdout := &capWriter{limit: maxOutMB << 20, onOverflow: cancel}
	stderr := &tailWriter{max: stderrTailBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second

	runErr := cmd.Run()

	switch {
	case stdout.overflow:
		return nil, withStderr(fmt.Errorf("python code output exceeds the %d MiB limit (%s)", maxOutMB, EnvPythonMaxOutputMB), stderr)
	case errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
		return nil, withStderr(fmt.Errorf("python code timed out after %s (%s)", timeout, EnvPythonTimeout), stderr)
	case ctx.Err() != nil:
		return nil, fmt.Errorf("python code cancelled: %w", ctx.Err())
	}

	var reply struct {
		OK        bool              `json:"ok"`
		Error     string            `json:"error"`
		Traceback string            `json:"traceback"`
		Item      *int              `json:"item"`
		Result    json.RawMessage   `json:"result"`
		Results   []json.RawMessage `json:"results"`
	}
	if stdout.buf.Len() == 0 {
		if runErr != nil {
			return nil, withStderr(fmt.Errorf("python exited without a result: %v", runErr), stderr)
		}
		return nil, withStderr(errors.New("python exited without a result"), stderr)
	}
	if err := json.Unmarshal(stdout.buf.Bytes(), &reply); err != nil {
		return nil, withStderr(fmt.Errorf("invalid reply from python runner: %v", err), stderr)
	}
	if !reply.OK {
		msg := reply.Error
		if reply.Item != nil {
			msg = fmt.Sprintf("%s [item %d]", msg, *reply.Item)
		}
		if tb := strings.TrimSpace(reply.Traceback); tb != "" {
			msg += "\n" + tb
		}
		return nil, withStderr(errors.New(msg), stderr)
	}

	if mode == ModeEachItem {
		return eachItemResults(reply.Results, items)
	}
	return allItemsResult(reply.Result)
}

type envelopeItem struct {
	JSON   map[string]interface{}      `json:"json"`
	Binary map[string]model.BinaryData `json:"binary,omitempty"`
}

func buildEnvelope(code, mode string, items []model.DataItem, timeout time.Duration, maxMemMB int) ([]byte, error) {
	in := make([]envelopeItem, len(items))
	for i, it := range items {
		j := it.JSON
		if j == nil {
			j = map[string]interface{}{}
		}
		in[i] = envelopeItem{JSON: j, Binary: it.Binary}
	}
	cpu := int(math.Ceil(timeout.Seconds())) + 1
	data, err := json.Marshal(map[string]interface{}{
		"code":           code,
		"mode":           mode,
		"items":          in,
		"maxMemoryBytes": int64(maxMemMB) << 20,
		"cpuSeconds":     cpu,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot pass input items to python as JSON: %w", err)
	}
	return data, nil
}

// allItemsResult converts what all-items code returned.
func allItemsResult(raw json.RawMessage) ([]model.DataItem, error) {
	v, err := decodeValue(raw)
	if err != nil {
		return nil, err
	}
	switch x := v.(type) {
	case nil:
		return []model.DataItem{}, nil
	case map[string]interface{}:
		it, err := toItem(x)
		if err != nil {
			return nil, err
		}
		return []model.DataItem{it}, nil
	case []interface{}:
		out := make([]model.DataItem, 0, len(x))
		for i, e := range x {
			m, ok := e.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("Code doesn't return items properly: item %d is a %s, not a dict; return a list of dicts, e.g. [{\"json\": {...}}]", i, typeName(e))
			}
			it, err := toItem(m)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			out = append(out, it)
		}
		return out, nil
	}
	return nil, fmt.Errorf("Code doesn't return items properly: got a %s; return a list of dicts, e.g. [{\"json\": {...}}]", typeName(v))
}

// eachItemResults converts what each-item code returned, one value per
// input item; pairedItem and binary default to the input item's.
func eachItemResults(raws []json.RawMessage, items []model.DataItem) ([]model.DataItem, error) {
	out := make([]model.DataItem, 0, len(raws))
	for i, raw := range raws {
		v, err := decodeValue(raw)
		if err != nil {
			return nil, err
		}
		var it model.DataItem
		switch x := v.(type) {
		case nil:
			continue
		case map[string]interface{}:
			if it, err = toItem(x); err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
		case []interface{}:
			return nil, fmt.Errorf("Code doesn't return a single object [item %d]: a list was returned; to output several items use 'Run Once for All Items' mode", i)
		default:
			return nil, fmt.Errorf("Code doesn't return an object [item %d]: got a %s; return a dict, e.g. {\"json\": {...}}", i, typeName(v))
		}
		if it.Binary == nil && i < len(items) && items[i].Binary != nil {
			it.Binary = items[i].Binary
		}
		if it.PairedItem == nil {
			it.PairedItem = map[string]interface{}{"item": i}
		}
		out = append(out, it)
	}
	return out, nil
}

func decodeValue(raw json.RawMessage) (interface{}, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("invalid result from python code: %w", err)
	}
	return v, nil
}

// toItem converts one returned dict to an item as n8n does: a dict with a
// "json" key is an item, anything else is the item's json.
func toItem(m map[string]interface{}) (model.DataItem, error) {
	rawJSON, hasJSON := m["json"]
	if !hasJSON {
		return model.DataItem{JSON: m}, nil
	}
	j, ok := rawJSON.(map[string]interface{})
	if !ok {
		return model.DataItem{}, fmt.Errorf("a 'json' property isn't a dict (got a %s)", typeName(rawJSON))
	}
	it := model.DataItem{JSON: j}
	if p, ok := m["pairedItem"]; ok && p != nil {
		it.PairedItem = p
	}
	if b, ok := m["binary"]; ok && b != nil {
		data, err := json.Marshal(b)
		if err != nil {
			return model.DataItem{}, fmt.Errorf("invalid 'binary' property: %w", err)
		}
		var bin map[string]model.BinaryData
		if err := json.Unmarshal(data, &bin); err != nil {
			return model.DataItem{}, fmt.Errorf("invalid 'binary' property: %w", err)
		}
		it.Binary = bin
	}
	return it, nil
}

func typeName(v interface{}) string {
	switch v.(type) {
	case nil:
		return "None"
	case bool:
		return "bool"
	case float64:
		return "number"
	case string:
		return "str"
	case []interface{}:
		return "list"
	case map[string]interface{}:
		return "dict"
	}
	return fmt.Sprintf("%T", v)
}

// pythonEnv is the subprocess environment: enough to run python3, without
// m9m's own variables (credentials, API keys).
func pythonEnv() []string {
	keys := []string{"PATH", "HOME", "TMPDIR", "TZ", "LANG", "LC_ALL"}
	if runtime.GOOS == "windows" {
		keys = append(keys, "SYSTEMROOT", "TEMP", "TMP")
	}
	var env []string
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func envDuration(key string, def time.Duration) time.Duration {
	s := strings.TrimSpace(os.Getenv(key))
	if s == "" {
		return def
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && f > 0 {
		return time.Duration(f * float64(time.Second))
	}
	return def
}

func envInt(key string, def int) int {
	s := strings.TrimSpace(os.Getenv(key))
	if s == "" {
		return def
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 {
		return n
	}
	return def
}

func withStderr(err error, stderr *tailWriter) error {
	tail := strings.TrimSpace(stderr.String())
	if tail == "" {
		return err
	}
	return fmt.Errorf("%w\nstderr:\n%s", err, tail)
}

// capWriter buffers up to limit bytes; past that it records the overflow,
// calls onOverflow (to kill the process) and discards the rest.
type capWriter struct {
	buf        bytes.Buffer
	limit      int
	overflow   bool
	onOverflow func()
}

func (w *capWriter) Write(p []byte) (int, error) {
	if w.overflow {
		return len(p), nil
	}
	if w.buf.Len()+len(p) > w.limit {
		w.overflow = true
		w.buf.Reset()
		if w.onOverflow != nil {
			w.onOverflow()
		}
		return len(p), nil
	}
	return w.buf.Write(p)
}

// tailWriter keeps the last max bytes written to it.
type tailWriter struct {
	buf       []byte
	max       int
	truncated bool
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	if len(w.buf) > w.max {
		w.buf = append(w.buf[:0], w.buf[len(w.buf)-w.max:]...)
		w.truncated = true
	}
	return len(p), nil
}

func (w *tailWriter) String() string {
	if w.truncated {
		return "..." + string(w.buf)
	}
	return string(w.buf)
}
