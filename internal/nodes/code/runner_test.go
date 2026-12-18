package code

import (
	"context"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func needPython(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
}

func people() []model.DataItem {
	return []model.DataItem{
		{JSON: map[string]interface{}{"name": "Ada", "age": float64(36)}},
		{JSON: map[string]interface{}{"name": "Bob", "age": float64(25)}},
	}
}

func TestRunPython_AllItems(t *testing.T) {
	needPython(t)
	tests := []struct {
		name string
		code string
		want []map[string]interface{}
	}{
		{
			name: "input all with attribute access",
			code: "out = []\nfor item in _input.all():\n    out.append({'json': {'upper': item.json.name.upper()}})\nreturn out",
			want: []map[string]interface{}{{"upper": "ADA"}, {"upper": "BOB"}},
		},
		{
			name: "subscript access and plain dicts",
			code: "return [{'n': it['json']['name']} for it in _input.all()]",
			want: []map[string]interface{}{{"n": "Ada"}, {"n": "Bob"}},
		},
		{
			name: "input first and last",
			code: "return [{'first': _input.first().json.name, 'last': _input.last().json.name}]",
			want: []map[string]interface{}{{"first": "Ada", "last": "Bob"}},
		},
		{
			name: "single dict becomes one item",
			code: "return {'count': len(_input.all())}",
			want: []map[string]interface{}{{"count": float64(2)}},
		},
		{
			name: "legacy items and _items",
			code: "return [{'a': len(items), 'b': len(_items)}]",
			want: []map[string]interface{}{{"a": float64(2), "b": float64(2)}},
		},
		{
			name: "mutating and returning input items",
			code: "for item in _input.all():\n    item.json.adult = item.json.age >= 30\nreturn _input.all()",
			want: []map[string]interface{}{
				{"name": "Ada", "age": float64(36), "adult": true},
				{"name": "Bob", "age": float64(25), "adult": false},
			},
		},
		{
			name: "dollar names are accepted",
			code: "return [{'n': $input.first().json.name}]",
			want: []map[string]interface{}{{"n": "Ada"}},
		},
		{
			name: "_now and _today are datetimes",
			code: "return {'ok': _today <= _now, 'now': _now}",
		},
		{
			name: "None gives no items",
			code: "x = 1\nreturn None",
			want: []map[string]interface{}{},
		},
		{
			name: "empty list gives no items",
			code: "return []",
			want: []map[string]interface{}{},
		},
		{
			name: "print goes to stderr, not the result",
			code: "print('hello')\nreturn [{'x': 1}]",
			want: []map[string]interface{}{{"x": float64(1)}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := RunPython(context.Background(), tt.code, ModeAllItems, people())
			require.NoError(t, err)
			if tt.want == nil {
				require.Len(t, out, 1)
				assert.Equal(t, true, out[0].JSON["ok"])
				assert.IsType(t, "", out[0].JSON["now"])
				return
			}
			got := make([]map[string]interface{}, len(out))
			for i, it := range out {
				got[i] = it.JSON
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRunPython_EachItem(t *testing.T) {
	needPython(t)
	in := people()
	in[1].Binary = map[string]model.BinaryData{"data": {Data: "aGk=", MimeType: "text/plain"}}

	out, err := RunPython(context.Background(), "_json.double = _json.age * 2\nreturn {'json': _json}", ModeEachItem, in)
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, float64(72), out[0].JSON["double"])
	assert.Equal(t, "Ada", out[0].JSON["name"])
	assert.Equal(t, map[string]interface{}{"item": 0}, out[0].PairedItem)
	assert.Equal(t, map[string]interface{}{"item": 1}, out[1].PairedItem)
	assert.Equal(t, "aGk=", out[1].Binary["data"].Data, "binary is kept from the input item")

	out, err = RunPython(context.Background(), "return {'n': _input.item.json.name, 'same': item is _input.item}", ModeEachItem, people())
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, map[string]interface{}{"n": "Bob", "same": true}, out[1].JSON)

	out, err = RunPython(context.Background(), "if _json.age < 30:\n    return None\nreturn _json", ModeEachItem, people())
	require.NoError(t, err)
	require.Len(t, out, 1, "None drops the item")
	assert.Equal(t, "Ada", out[0].JSON["name"])

	_, err = RunPython(context.Background(), "return [_json, _json]", ModeEachItem, people())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "doesn't return a single object")
}

func TestRunPython_Errors(t *testing.T) {
	needPython(t)
	tests := []struct {
		name, mode, code string
		contains         []string
	}{
		{
			name:     "traceback",
			code:     "print('debug line')\nx = 1\ny = x / 0\nreturn []",
			contains: []string{"ZeroDivisionError: division by zero", "Traceback", "line 3", "y = x / 0", "debug line"},
		},
		{
			name:     "syntax error",
			code:     "return [{'a': 1}",
			contains: []string{"SyntaxError"},
		},
		{
			name:     "missing attribute",
			code:     "return [{'a': _input.first().json.nope}]",
			contains: []string{"AttributeError", "nope"},
		},
		{
			name:     "item in all-items mode",
			code:     "return [_input.item]",
			contains: []string{"only available in 'Run Once for Each Item' mode"},
		},
		{
			name:     "error in each-item mode names the item",
			mode:     ModeEachItem,
			code:     "if _json.name == 'Bob':\n    raise ValueError('bad bob')\nreturn _json",
			contains: []string{"ValueError: bad bob", "[item 1]"},
		},
		{
			name:     "not serialisable",
			code:     "return [{'x': object()}]",
			contains: []string{"not JSON-serialisable"},
		},
		{
			name:     "not a list of dicts",
			code:     "return [1, 2]",
			contains: []string{"doesn't return items properly"},
		},
		{
			name:     "scalar result",
			code:     "return 42",
			contains: []string{"doesn't return items properly"},
		},
		{
			name:     "json not a dict",
			code:     "return [{'json': 5}]",
			contains: []string{"'json' property isn't a dict"},
		},
		{
			name:     "sys.exit",
			code:     "import sys\nsys.exit(3)",
			contains: []string{"SystemExit"},
		},
		{
			name:     "no environment leak",
			code:     "import os\nreturn [{'k': os.environ['M9M_SECRET_TEST']}]",
			contains: []string{"KeyError"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("M9M_SECRET_TEST", "s3cret")
			mode := tt.mode
			if mode == "" {
				mode = ModeAllItems
			}
			_, err := RunPython(context.Background(), tt.code, mode, people())
			require.Error(t, err)
			for _, c := range tt.contains {
				assert.Contains(t, err.Error(), c)
			}
		})
	}
}

func TestRunPython_Timeout(t *testing.T) {
	needPython(t)
	t.Setenv(EnvPythonTimeout, "1")
	start := time.Now()
	_, err := RunPython(context.Background(), "while True:\n    pass", ModeAllItems, people())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out after 1s")
	assert.Less(t, time.Since(start), 10*time.Second)

	t.Setenv(EnvPythonTimeout, "500ms")
	_, err = RunPython(context.Background(), "import time\ntime.sleep(5)", ModeAllItems, people())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out after 500ms")
}

func TestRunPython_ContextCancel(t *testing.T) {
	needPython(t)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := RunPython(ctx, "while True:\n    pass", ModeAllItems, people())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cancelled")
}

func TestRunPython_OutputCap(t *testing.T) {
	needPython(t)
	t.Setenv(EnvPythonMaxOutputMB, "1")
	_, err := RunPython(context.Background(), "return [{'x': 'a' * (2 * 1024 * 1024)}]", ModeAllItems, people())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds the 1 MiB limit")

	out, err := RunPython(context.Background(), "return [{'x': 'a' * 1000}]", ModeAllItems, people())
	require.NoError(t, err)
	assert.Len(t, out[0].JSON["x"], 1000)
}

func TestRunPython_MemoryLimit(t *testing.T) {
	needPython(t)
	if runtime.GOOS != "linux" {
		t.Skip("RLIMIT_AS is applied on Linux only")
	}
	t.Setenv(EnvPythonMaxMemoryMB, "128")
	_, err := RunPython(context.Background(), "x = bytearray(512 * 1024 * 1024)\nreturn []", ModeAllItems, people())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "MemoryError")
}

func TestRunPython_PythonMissing(t *testing.T) {
	old := pythonExecutable
	pythonExecutable = "python3-m9m-does-not-exist"
	defer func() { pythonExecutable = old }()
	_, err := RunPython(context.Background(), "return []", ModeAllItems, people())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "python3 not found on PATH")
}

func TestRunPython_BadMode(t *testing.T) {
	_, err := RunPython(context.Background(), "return []", "sometimes", people())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported mode")
}

func TestEnvDuration(t *testing.T) {
	t.Setenv("M9M_TEST_DUR", "10s")
	assert.Equal(t, 10*time.Second, envDuration("M9M_TEST_DUR", time.Minute))
	t.Setenv("M9M_TEST_DUR", "2.5")
	assert.Equal(t, 2500*time.Millisecond, envDuration("M9M_TEST_DUR", time.Minute))
	t.Setenv("M9M_TEST_DUR", "nonsense")
	assert.Equal(t, time.Minute, envDuration("M9M_TEST_DUR", time.Minute))
}
