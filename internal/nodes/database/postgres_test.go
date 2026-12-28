package database

import (
	"strings"
	"testing"
	
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

func TestPostgresNodeCreation(t *testing.T) {
	node := NewPostgresNode()
	if node == nil {
		t.Fatal("Expected node to be created, got nil")
	}
	
	desc := node.Description()
	if desc.Name != "PostgreSQL" {
		t.Errorf("Expected name 'PostgreSQL', got '%s'", desc.Name)
	}
}

func TestPostgresNodeValidateParameters(t *testing.T) {
	node := NewPostgresNode()
	
	// Test with nil params
	err := node.ValidateParameters(nil)
	if err == nil {
		t.Error("Expected error with nil params, got nil")
	}
	
	// Test with missing connection parameters
	params := map[string]interface{}{}
	err = node.ValidateParameters(params)
	if err == nil {
		t.Error("Expected error with missing connection parameters, got nil")
	}
	
	// Test with connection URL
	connectionParams := map[string]interface{}{
		"connectionUrl": "postgres://user:pass@localhost:5432/db",
		"operation":     "executeQuery",
		"query":         "SELECT * FROM users",
	}
	err = node.ValidateParameters(connectionParams)
	if err != nil {
		t.Errorf("Expected no error with connection URL, got %v", err)
	}
	
	// Test with individual connection parameters
	individualParams := map[string]interface{}{
		"host":      "localhost",
		"database":  "testdb",
		"user":      "testuser",
		"operation": "executeQuery",
		"query":     "SELECT * FROM users",
	}
	err = node.ValidateParameters(individualParams)
	if err != nil {
		t.Errorf("Expected no error with individual parameters, got %v", err)
	}
	
	// Test with missing operation
	missingOperationParams := map[string]interface{}{
		"connectionUrl": "postgres://user:pass@localhost:5432/db",
	}
	err = node.ValidateParameters(missingOperationParams)
	if err == nil {
		t.Error("Expected error with missing operation, got nil")
	}
	
	// Test with invalid operation
	invalidOperationParams := map[string]interface{}{
		"connectionUrl": "postgres://user:pass@localhost:5432/db",
		"operation":     "invalidOperation",
	}
	err = node.ValidateParameters(invalidOperationParams)
	if err == nil {
		t.Error("Expected error with invalid operation, got nil")
	}
	
	// Test with executeQuery operation but missing query
	missingQueryParams := map[string]interface{}{
		"connectionUrl": "postgres://user:pass@localhost:5432/db",
		"operation":     "executeQuery",
	}
	err = node.ValidateParameters(missingQueryParams)
	if err == nil {
		t.Error("Expected error with missing query for executeQuery operation, got nil")
	}
	
	// Test with valid executeQuery parameters
	validParams := map[string]interface{}{
		"connectionUrl": "postgres://user:pass@localhost:5432/db",
		"operation":     "executeQuery",
		"query":         "SELECT * FROM users",
	}
	err = node.ValidateParameters(validParams)
	if err != nil {
		t.Errorf("Expected no error with valid parameters, got %v", err)
	}
}

func TestPostgresNodeExecuteWithEmptyInput(t *testing.T) {
	node := NewPostgresNode()
	
	inputData := []model.DataItem{}
	nodeParams := map[string]interface{}{
		"connectionUrl": "postgres://user:pass@localhost:5432/db",
		"operation":     "executeQuery",
		"query":         "SELECT * FROM users",
	}
	
	result, err := node.Execute(inputData, nodeParams)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	
	if len(result) != 0 {
		t.Errorf("Expected empty result, got %d items", len(result))
	}
}

func TestPostgresNodeImplementsNodeExecutor(t *testing.T) {
	var _ base.NodeExecutor = (*PostgresNode)(nil)
}

func TestPostgresNodeOperation(t *testing.T) {
	inputData := []model.DataItem{{JSON: map[string]interface{}{"name": "test"}}}

	// Port 1 refuses connections, so the error tells whether the node got as far
	// as connecting.
	tests := []struct {
		name      string
		operation interface{}
		wantError string
	}{
		{name: "missing", operation: nil, wantError: "failed to ping database"},
		{name: "empty", operation: "", wantError: "failed to ping database"},
		{name: "executeQuery", operation: "executeQuery", wantError: "failed to ping database"},
		{name: "insert", operation: "insert", wantError: `operation "insert" is not supported yet by the Postgres node`},
		{name: "upsert", operation: "upsert", wantError: `operation "upsert" is not supported yet by the Postgres node`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]interface{}{
				"connectionUrl": "postgres://user:pass@127.0.0.1:1/db?sslmode=disable",
				"query":         "SELECT 1",
			}
			if tt.operation != nil {
				params["operation"] = tt.operation
			}

			_, err := NewPostgresNode().Execute(inputData, params)
			if err == nil {
				t.Fatal("Expected an error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Errorf("Expected error containing %q, got %q", tt.wantError, err.Error())
			}
		})
	}
}
