package migration

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBothPathsRequired(t *testing.T) {
	for _, name := range []string{"filtered", "conditional"} {
		t.Run(name, func(t *testing.T) {
			r, err := Analyze(fixture(t, name))
			if err != nil || len(r) != 1 || r[0].Package == nil {
				t.Fatalf("%v %+v", err, r)
			}
			var cases []Case
			if err := Decode(fixture(t, name+"-cases"), &cases); err != nil {
				t.Fatal(err)
			}
			check, err := r[0].Package.Verify(cases[:1])
			if err != nil || check.Status != "incomplete" {
				t.Fatalf("%v %+v", err, check)
			}
			check, err = r[0].Package.Verify(cases)
			if err != nil || check.Status != "verified" || len(check.Paths) != 2 || check.Paths[1] == check.Paths[0] {
				t.Fatalf("%v %+v", err, check)
			}
			if _, err := r[0].Package.Run(object{}); err == nil {
				t.Fatal("missing trigger data accepted")
			}
		})
	}
}

func TestSourcePagination(t *testing.T) {
	a, b := fixture(t, "n8n"), fixture(t, "conditional")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/workflows" || r.Header.Get("X-N8N-API-KEY") != "read-only" {
			t.Error("wrong source request")
		}
		page := object{"data": []json.RawMessage{a}, "nextCursor": "a+b&x=2"}
		if r.URL.Query().Get("cursor") != "" {
			if r.URL.Query().Get("cursor") != "a+b&x=2" {
				t.Error("bad cursor")
			}
			page = object{"data": []json.RawMessage{b}}
		}
		if err := json.NewEncoder(w).Encode(page); err != nil {
			t.Error(err)
		}
	}))
	defer s.Close()
	t.Setenv("M9M_N8N_URL", s.URL)
	t.Setenv("M9M_N8N_API_KEY", "read-only")
	r, err := discover()
	if err != nil || len(r) != 2 || r[1].SourceID != "example-qualify" {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestDiscoveryRejectsPartialInventory(t *testing.T) {
	for _, mode := range []string{"redirect", "repeated cursor", "invalid page"} {
		t.Run(mode, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/workflows" {
					t.Error("followed a redirect")
					return
				}
				switch mode {
				case "redirect":
					http.Redirect(w, r, "/different", http.StatusFound)
				case "repeated cursor":
					if err := json.NewEncoder(w).Encode(object{"data": []any{}, "nextCursor": "same"}); err != nil {
						t.Error(err)
					}
				default:
					w.WriteHeader(http.StatusOK)
				}
			}))
			defer s.Close()
			t.Setenv("M9M_N8N_URL", s.URL)
			t.Setenv("M9M_N8N_API_KEY", "read-only")
			if rows, err := discover(); err == nil || rows != nil {
				t.Fatal("accepted an incomplete inventory")
			}
		})
	}
}

func TestBlockedExpressions(t *testing.T) {
	for _, value := range []string{"={{ $env.HOME }}", "=prefix {{ $json.name.toUpperCase() }}", "=foo {{ $json.x }} {{", "=foo {{ $json.x }} }}"} {
		if _, ok := field(value, ""); ok {
			t.Fatal(value)
		}
	}
	raw := bytes.ReplaceAll(fixture(t, "conditional"), []byte(`"node":"Nurture"`), []byte(`"node":"Sales"`))
	r, err := Analyze(raw)
	if err != nil || r[0].Package != nil {
		t.Fatal("merge accepted")
	}
}

func TestInlineChild(t *testing.T) {
	parent := []byte(`{"name":"Parent","nodes":[
		{"name":"Start","type":"n8n-nodes-base.manualTrigger"},
		{"name":"Call","type":"n8n-nodes-base.executeWorkflow","parameters":{"workflowId":{"value":"child"}}}
	],"connections":{"Start":{"main":[[{"node":"Call","type":"main","index":0}]]}}}`)
	child := bytes.Replace(fixture(t, "n8n"), []byte("manualTrigger"), []byte("executeWorkflowTrigger"), 1)
	child = bytes.Replace(child, []byte(`"active": true`), []byte(`"id":"child"`), 1)
	for _, tc := range []struct {
		items []json.RawMessage
		ok    bool
	}{
		{[]json.RawMessage{parent}, false}, {[]json.RawMessage{parent, child}, true}, {[]json.RawMessage{parent, child, child}, false},
	} {
		raw, _ := json.Marshal(tc.items)
		r, err := Analyze(raw)
		if err != nil || (r[0].Package != nil) != tc.ok {
			t.Fatalf("%v %+v", err, r)
		}
		if tc.ok {
			out, err := r[0].Package.Run(object{"name": "Jo"})
			if err != nil || out["contact"] != "Jo" {
				t.Fatalf("%v %+v", err, out)
			}
		}
	}
}

func TestIntervalSheets(t *testing.T) {
	raw := []byte(`{"name":"Tracker","nodes":[
		{"name":"Timer","type":"n8n-nodes-base.scheduleTrigger","parameters":{"rule":{"interval":[{"field":"minutes","minutesInterval":5}]}}},
		{"name":"Append","type":"n8n-nodes-base.googleSheets","credentials":{"googleSheetsOAuth2Api":{"id":"old-id"}},"parameters":{"operation":"append","columns":{"mappingMode":"defineBelow","value":{"time":"={{ $json.timestamp }}"}}}}
	],"connections":{"Timer":{"main":[[{"node":"Append","type":"main","index":0}]]}}}`)
	r, err := Analyze(raw)
	if err != nil || r[0].Package == nil || r[0].Package.IntervalMinutes != 5 || r[0].Package.Delivery != "sheets" {
		t.Fatalf("%v %+v", err, r)
	}
	b, _ := json.Marshal(r)
	if bytes.Contains(b, []byte("old-id")) {
		t.Fatal("source identity leaked")
	}
}
