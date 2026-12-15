package transport

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/neul-labs/m9m/internal/mcp"
)

func readAll(t *testing.T, input string) ([]string, error) {
	t.Helper()
	tr := NewStdioTransport(strings.NewReader(input), io.Discard)
	var methods []string
	for {
		req, err := tr.ReadRequest()
		if err != nil {
			return methods, err
		}
		methods = append(methods, req.Method)
	}
}

func TestReadRequest(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  []string
	}{
		{"empty input", "", nil},
		{"one request", `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n", []string{"ping"}},
		{"last request without newline", `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, []string{"ping", "tools/list"}},
		{"blank lines", "\n" + `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\r\n\n  \n", []string{"ping"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			methods, err := readAll(t, tc.input)
			if !errors.Is(err, io.EOF) {
				t.Fatalf("want io.EOF after the requests, got %v", err)
			}
			if fmt.Sprint(methods) != fmt.Sprint(tc.want) {
				t.Fatalf("want %v, got %v", tc.want, methods)
			}
		})
	}
}

func TestReadRequestRoundTrip(t *testing.T) {
	tr := NewStdioTransport(strings.NewReader(`{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"echo"}}`+"\n"), io.Discard)
	req, err := tr.ReadRequest()
	if err != nil {
		t.Fatal(err)
	}
	if req.JSONRPC != "2.0" || req.ID != "a" || req.Method != "tools/call" || string(req.Params) != `{"name":"echo"}` {
		t.Fatalf("unexpected request: %+v", req)
	}
}

func TestReadRequestMalformedJSON(t *testing.T) {
	tr := NewStdioTransport(strings.NewReader("{not json\n"+`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), io.Discard)
	if _, err := tr.ReadRequest(); err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("want a parse error, got %v", err)
	}
	// The bad line is consumed, so the server can carry on with the next one.
	req, err := tr.ReadRequest()
	if err != nil || req.Method != "ping" {
		t.Fatalf("want the next request, got %+v, %v", req, err)
	}
}

func TestWritesEmitOneLineEach(t *testing.T) {
	var out bytes.Buffer
	tr := NewStdioTransport(strings.NewReader(""), &out)
	if err := tr.WriteResponse(&mcp.Response{JSONRPC: "2.0", ID: 1, Result: map[string]string{"text": "a\nb"}}); err != nil {
		t.Fatal(err)
	}
	if err := tr.WriteNotification(&mcp.Notification{JSONRPC: "2.0", Method: "notifications/message"}); err != nil {
		t.Fatal(err)
	}

	want := `{"jsonrpc":"2.0","id":1,"result":{"text":"a\nb"}}` + "\n" + `{"jsonrpc":"2.0","method":"notifications/message"}` + "\n"
	if out.String() != want {
		t.Fatalf("want %q, got %q", want, out.String())
	}
}

func TestConcurrentWritesStayWholeLines(t *testing.T) {
	pr, pw := io.Pipe()
	tr := NewStdioTransport(strings.NewReader(""), pw)
	const writers, perWriter = 8, 50

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				payload := strings.Repeat(fmt.Sprint(w), 200)
				if err := tr.WriteResponse(&mcp.Response{JSONRPC: "2.0", ID: i, Result: payload}); err != nil {
					t.Error(err)
				}
			}
		}(w)
	}
	go func() {
		wg.Wait()
		pw.Close()
	}()

	lines := 0
	scanner := bufio.NewScanner(pr)
	for scanner.Scan() {
		var resp mcp.Response
		if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
			t.Fatalf("line %d is not one JSON response: %v: %q", lines, err, scanner.Text())
		}
		lines++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if lines != writers*perWriter {
		t.Fatalf("want %d lines, got %d", writers*perWriter, lines)
	}
}
