package migration

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGitHubIssueAcrossVendors(t *testing.T) {
	for _, source := range []string{
		`{"name":"Intake","nodes":[{"name":"Start","type":"n8n-nodes-base.manualTrigger"},{"name":"Issue","type":"n8n-nodes-base.github","credentials":{"githubApi":{"id":"old-account"}},"parameters":{"resource":"issue","operation":"create","owner":{"value":"old-owner"},"repository":"old-repo","title":"={{ $json.summary }}","body":"Review"}}],"connections":{"Start":{"main":[[{"node":"Issue","type":"main","index":0}]]}}}`,
		`{"title":"Intake","nodes":{"1":{"selected_api":"WebHookAPI","action":"catch_hook"},"2":{"parent_id":1,"selected_api":"GitHubAPI","action":"create_issue","params":{"repo":"old-repo","title":"{{1__summary}}","body":"Review"}}}}`,
	} {
		rows, err := Analyze([]byte(source))
		if err != nil || len(rows) != 1 || rows[0].Package == nil {
			t.Fatalf("%v %+v", err, rows)
		}
		p := rows[0].Package
		b, _ := json.Marshal(p)
		if p.Delivery != "github.issue.create" || strings.Contains(string(b), "old-") {
			t.Fatal(string(b))
		}
		check, err := p.Verify([]Case{{Input: object{"summary": "Request"}, Expected: object{"title": "Request", "description": "Review"}}})
		if err != nil || check.Status != "verified" {
			t.Fatalf("%v %+v", err, check)
		}
		rows, err = Analyze([]byte(strings.ReplaceAll(source, "old-repo", "{{dynamic}}")))
		if err != nil || rows[0].Package != nil {
			t.Fatal("accepted dynamic destination")
		}
	}
}

func TestConnectorMigration(t *testing.T) {
	for id, spec := range connectors {
		t.Run(id, func(t *testing.T) {
			field := spec.Fields[0]
			input := object{field: "{{trigger.title}}", "auth": "removed-account", spec.Target[0]: "removed-target"}
			if id == "slack.message.send" {
				input["sendAsBot"] = true
			}
			settings := object{"pieceName": "@activepieces/piece-" + spec.Piece, "pieceVersion": spec.Version, "actionName": spec.Action, "input": input}
			flow := object{"displayName": "Intake", "trigger": object{
				"settings":   object{"pieceName": "@activepieces/piece-webhook", "triggerName": "catch_webhook"},
				"nextAction": object{"name": "step_1", "settings": settings},
			}}
			convert := func() *Package {
				b, _ := json.Marshal(flow)
				rows, err := Analyze(b)
				if err != nil || len(rows) != 1 {
					t.Fatalf("analysis: %v", err)
				}
				return rows[0].Package
			}
			p := convert()
			if p == nil || p.Delivery != id || p.Workflow.Active {
				t.Fatalf("unexpected conversion: %+v", p)
			}
			b, _ := json.Marshal(p)
			if strings.Contains(string(b), "removed-") {
				t.Fatal("imported connection details")
			}
			check, err := p.Verify([]Case{{Input: object{"title": "Review"}, Expected: object{field: "Review"}}})
			if err != nil || check.Status != "verified" {
				t.Fatalf("replay: %v %+v", err, check)
			}
			for _, value := range []any{" ", 42, object{"title": "a"}} {
				if _, err := p.Run(object{"title": value}); err == nil {
					t.Fatal("accepted invalid payload")
				}
			}
			params := p.Workflow.Nodes[1].Parameters
			params["keep"] = true
			if p.Validate() == nil {
				t.Fatal("forwarded unrelated fields")
			}
			params["keep"] = false
			obj(params["fields"])["auth"] = object{"literal": "test"}
			if p.Validate() == nil {
				t.Fatal("accepted undeclared field")
			}
			input[spec.Target[0]] = "{{trigger.target}}"
			if convert() != nil {
				t.Fatal("lost dynamic destination")
			}
			delete(input, spec.Target[0])
			settings["pieceVersion"] = "999.0.0"
			if convert() != nil {
				t.Fatal("accepted unreviewed version")
			}
		})
	}
}
