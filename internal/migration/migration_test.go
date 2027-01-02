package migration

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../examples/migration/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestExportThroughEngine(t *testing.T) {
	var cases []Case
	if err := Decode(fixture(t, "cases"), &cases); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"n8n", "zapier"} {
		t.Run(source, func(t *testing.T) {
			r, err := Analyze(fixture(t, source))
			if err != nil || len(r) != 1 || r[0].Status != "ready_to_test" {
				t.Fatalf("%v %+v", err, r)
			}
			p := r[0].Package
			if p.Workflow.Active || p.Source != source {
				t.Fatal("unexpected metadata")
			}
			if source == "n8n" && p.Workflow.Nodes[1].TypeVersion != 3.4 {
				t.Fatal("lost fractional version")
			}
			data, _ := json.Marshal(p)
			if bytes.Contains(data, []byte("example.invalid")) {
				t.Fatal("leaked destination")
			}
			var loaded Package
			if err := Decode(data, &loaded); err != nil {
				t.Fatal(err)
			}
			check, err := loaded.Verify(cases)
			if err != nil || check.Status != "verified" {
				t.Fatalf("%v %+v", err, check)
			}
			bad, err := loaded.Verify([]Case{{Input: cases[0].Input, Expected: object{}}})
			if err != nil || bad.Status != "mismatch" || bad.Failed[0] != 1 || bad.ID != check.ID {
				t.Fatalf("%v %+v", err, bad)
			}
			loaded.Workflow.Nodes[1].Type = "n8n-nodes-base.executeCommand"
			if _, err := loaded.Verify(cases); err == nil {
				t.Fatal("accepted foreign executor")
			}
		})
	}
}

func TestBlockedBulk(t *testing.T) {
	valid := fixture(t, "n8n")
	for _, change := range [][2]string{
		{"manualTrigger", "custom"},
		{`"index":0`, `"index":1`},
		{`"parameters":{}`, `"credentials":{"abc":{"id":"1","name":"api"}}`},
		{`$json.name`, `$env.SECRET`},
		{`"Lead","type":"main"`, `"Begin","type":"main"`},
		{`"typeVersion":3.4`, `"disabled":true`},
	} {
		bad := bytes.Replace(valid, []byte(change[0]), []byte(change[1]), 1)
		r, err := Analyze([]byte("[" + string(valid) + "," + string(bad) + "]"))
		if err != nil || len(r) != 2 || r[0].Package == nil || r[1].Package != nil || len(r[1].Issues) == 0 {
			t.Fatalf("%v: %v %+v", change, err, r)
		}
	}
}

func TestMalformed(t *testing.T) {
	for _, raw := range []string{"null", "[]", "{\"zaps\":[]}", "{", "1"} {
		if _, err := Analyze([]byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{`{"nodes":{"1":{"parent_id":1}}}`, `{"nodes":{"2":null}}`, `{"nodes":[null]}`, `{}`} {
		r, err := Analyze([]byte(raw))
		if err != nil || r[0].Package != nil {
			t.Fatal(raw)
		}
	}
}

func TestSlackRebinding(t *testing.T) {
	export := []byte(`{"name":"Notifications","nodes":[
		{"name":"Start","type":"n8n-nodes-base.manualTrigger"},
		{"name":"Send","type":"n8n-nodes-base.slack","credentials":{"slackApi":{"name":"old-account","id":"secret-id"}},"parameters":{"channelId":{"value":"old-channel"},"text":"={{ $json.message }}"}}],
		"connections":{"Start":{"main":[[{"node":"Send","type":"main","index":0}]]}}}`)
	r, err := Analyze(export)
	if err != nil || r[0].Package == nil || r[0].Package.Delivery != "slack" {
		t.Fatalf("%+v %v", r, err)
	}
	b, _ := json.Marshal(r)
	if bytes.Contains(b, []byte("old-")) || bytes.Contains(b, []byte("secret-id")) {
		t.Fatal("source account or channel leaked")
	}
	out, err := r[0].Package.Run(object{"message": "Hello"})
	if err != nil || out["text"] != "Hello" {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestCLIRejectsMismatch(t *testing.T) {
	p, err := Analyze(fixture(t, "zapier"))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(p[0].Package)
	cmd := Command()
	buf := new(bytes.Buffer)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetIn(bytes.NewReader(raw))
	cmd.SetArgs([]string{"verify", "-", "--cases", "../../examples/migration/cases.json"})
	if err := cmd.Execute(); err != nil || !bytes.Contains(buf.Bytes(), []byte(`"verified"`)) {
		t.Fatalf("%v %s", err, buf)
	}
	buf.Reset()
	cmd.SetIn(bytes.NewReader(bytes.ReplaceAll(raw, []byte("referral"), []byte("other"))))
	if err := cmd.Execute(); err == nil || !bytes.Contains(buf.Bytes(), []byte(`"mismatch"`)) {
		t.Fatalf("%v %s", err, buf)
	}
}

func TestAccountBridgeUsesReviewedPlatform(t *testing.T) {
	t.Setenv("M9M_PLATFORM_TOKEN", "operator")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/accounts" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer operator" {
			t.Error("unexpected account request")
		}
		_, _ = w.Write([]byte(`{"accounts":[]}`))
	}))
	defer s.Close()
	t.Setenv("M9M_PLATFORM_URL", s.URL)
	result, err := (Request{Action: "accounts", Input: object{"op": "list"}}).execute()
	if err != nil || result.(object)["origin"] != s.URL {
		t.Fatal("expected the reviewed origin", err)
	}
	save := Request{Action: "accounts", Input: object{"op": "save", "origin": "https://other.invalid", "secret": "synthetic"}}
	if _, err := save.execute(); err == nil {
		t.Fatal("expected a changed Platform to require another review")
	}
	save.Input["origin"] = s.URL
	if _, err := save.execute(); err != nil {
		t.Fatal(err)
	}
}

func TestPlatformOrigin(t *testing.T) {
	t.Setenv("M9M_PLATFORM_TOKEN", "test")
	for _, origin := range []string{"http://example.invalid", "https://example.invalid/path", "https://user@example.invalid", "https://example.invalid?key=x", "https://example.invalid#x"} {
		t.Setenv("M9M_PLATFORM_URL", origin)
		if _, err := (Request{Action: "status", Slot: "leads"}).execute(); err == nil {
			t.Fatal(origin)
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/deployments/leads/status" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer s.Close()
	t.Setenv("M9M_PLATFORM_URL", s.URL)
	for _, slot := range []string{"../other", "leads", "//other"} {
		if _, err := (Request{Action: "status", Slot: slot}).execute(); err == nil {
			t.Fatal("unexpected success")
		}
	}
}
