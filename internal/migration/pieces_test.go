package migration

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestPieceContracts(t *testing.T) {
	actions, triggers := 0, 0
	for id := range pieceRows() {
		p, err := lookupPiece(id)
		if err != nil || pieceID(p.Name) != id || p.Version == "" || len(p.Actions)+len(p.Triggers) == 0 {
			t.Fatal(id, err)
		}
		actions += len(p.Actions)
		triggers += len(p.Triggers)
	}
	if len(pieceRows()) != 780 || actions != 7284 || triggers != 1674 {
		t.Fatal(len(pieceRows()), actions, triggers)
	}
	for _, key := range []string{"ap:unknown:0.1.0:action", "ap:gmail:latest:send_email", "ap:gmail:0.19.13:unknown", "ap:formspark:0.1.7:new-submission"} {
		if _, err := operation(key, false); err == nil {
			t.Fatal("accepted", key)
		}
	}
}

func TestCatalogMigration(t *testing.T) {
	source := `{"displayName":"Gmail","trigger":{"settings":{"pieceName":"@activepieces/piece-webhook","triggerName":"catch_webhook"},"nextAction":{"settings":{"pieceName":"@activepieces/piece-gmail","pieceVersion":"0.19.13","actionName":"send_email","input":{"auth":"old-account","receiver":["demo@example.invalid"],"subject":"{{trigger.title}}","body_type":"text","body":"Hello"}}}}}`
	rows, err := Analyze([]byte(source))
	if err != nil || len(rows) != 1 || rows[0].Package == nil {
		t.Fatalf("%v %+v", err, rows)
	}
	p := rows[0].Package
	data, _ := json.Marshal(p)
	if strings.Contains(string(data), "old-account") || p.Delivery != "ap:gmail:0.19.13:send_email" {
		t.Fatal(string(data))
	}
	got, err := p.Run(object{"title": "demo"})
	if err != nil || got["subject"] != "demo" || got["receiver"].([]any)[0] != "demo@example.invalid" {
		t.Fatal(got, err)
	}
	p.PieceTrigger = "ap:formspark:0.1.7:new-submission"
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	p.IntervalMinutes = 1
	if p.Validate() == nil {
		t.Fatal("accepted schedule with piece trigger")
	}
	p.IntervalMinutes = 0
	fields := obj(p.Workflow.Nodes[1].Parameters["fields"])
	fields["auth"] = object{"literal": "bad"}
	if p.Validate() == nil {
		t.Fatal("accepted account")
	}
	delete(fields, "auth")
	fields["receiver"] = object{"literal": "{}"}
	if _, err := p.Run(object{"title": "demo"}); err == nil {
		t.Fatal("accepted invalid array")
	}
}

// Studio can supply all generated drafts for a single-process replay check.
func TestStudioCatalogCases(t *testing.T) {
	path := os.Getenv("M9M_CATALOG_CASES")
	if path == "" {
		t.Skip("set M9M_CATALOG_CASES to Studio's generated cases")
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	seen := map[string]bool{}
	for scanner.Scan() {
		var req Request
		if err := Decode(scanner.Bytes(), &req); err != nil {
			t.Fatal(err)
		}
		key := req.Package.Delivery + "|" + req.Package.PieceTrigger
		if seen[key] {
			t.Fatal("duplicate", key)
		}
		seen[key] = true
		check, err := req.Package.Verify(req.Cases)
		if err != nil || check.Status != "verified" {
			t.Fatal(key, err, check)
		}
	}
	if scanner.Err() != nil || len(seen) != 8958 {
		t.Fatal(len(seen), scanner.Err())
	}
	t.Logf("Replayed %d Studio drafts", len(seen))
}
