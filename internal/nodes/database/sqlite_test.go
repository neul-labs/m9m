package database

import (
	"strings"
	"testing"
	
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

func TestSQLiteNodeCreation(t *testing.T) {
	node := NewSQLiteNode()
	if node == nil {
		t.Fatal("Expected node to be created, got nil")
	}
	
	desc := node.Description()
	if desc.Name != "SQLite" {
		t.Errorf("Expected name 'SQLite', got '%s'", desc.Name)
	}
}

func TestSQLiteNodeValidateParameters(t *testing.T) {
	node := NewSQLiteNode()
	
	// Test with nil params
	err := node.ValidateParameters(nil)
	if err == nil {
		t.Error("Expected error with nil params, got nil")
	}
	
	// Test with missing filename
	params := map[string]interface{}{}
	err = node.ValidateParameters(params)
	if err == nil {
		t.Error("Expected error with missing filename, got nil")
	}
	
	// Test with filename but missing operation
	filenameParams := map[string]interface{}{
		"filename": "test.db",
	}
	err = node.ValidateParameters(filenameParams)
	if err == nil {
		t.Error("Expected error with missing operation, got nil")
	}
	
	// Test with invalid operation
	invalidOperationParams := map[string]interface{}{
		"filename":  "test.db",
		"operation": "invalidOperation",
	}
	err = node.ValidateParameters(invalidOperationParams)
	if err == nil {
		t.Error("Expected error with invalid operation, got nil")
	}
	
	// Test with executeQuery operation but missing query
	missingQueryParams := map[string]interface{}{
		"filename":  "test.db",
		"operation": "executeQuery",
	}
	err = node.ValidateParameters(missingQueryParams)
	if err == nil {
		t.Error("Expected error with missing query for executeQuery operation, got nil")
	}
	
	// Test with valid executeQuery parameters
	validParams := map[string]interface{}{
		"filename":  "test.db",
		"operation": "executeQuery",
		"query":     "SELECT * FROM users",
	}
	err = node.ValidateParameters(validParams)
	if err != nil {
		t.Errorf("Expected no error with valid parameters, got %v", err)
	}
}

func TestSQLiteNodeExecuteWithEmptyInput(t *testing.T) {
	node := NewSQLiteNode()
	
	inputData := []model.DataItem{}
	nodeParams := map[string]interface{}{
		"filename":  ":memory:",
		"operation": "executeQuery",
		"query":     "SELECT * FROM users",
	}
	
	result, err := node.Execute(inputData, nodeParams)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	
	if len(result) != 0 {
		t.Errorf("Expected empty result, got %d items", len(result))
	}
}

func TestSQLiteNodeImplementsNodeExecutor(t *testing.T) {
	var _ base.NodeExecutor = (*SQLiteNode)(nil)
}

func TestSQLiteNodeOperation(t *testing.T) {
	inputData := []model.DataItem{{JSON: map[string]interface{}{"name": "test"}}}

	for name, operation := range map[string]interface{}{"missing": nil, "empty": "", "executeQuery": "executeQuery"} {
		t.Run(name, func(t *testing.T) {
			params := map[string]interface{}{"filename": ":memory:", "query": "SELECT 1 AS one"}
			if operation != nil {
				params["operation"] = operation
			}

			node := NewSQLiteNode()
			if err := node.ValidateParameters(params); err != nil {
				t.Fatalf("Unexpected validation error: %v", err)
			}
			result, err := node.Execute(inputData, params)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			rows, ok := result[0].JSON["rows"].([]map[string]interface{})
			if !ok || len(rows) != 1 || rows[0]["one"] != int64(1) {
				t.Errorf("Expected the query result, got %v", result[0].JSON)
			}
		})
	}

	for _, operation := range []string{"insert", "update", "delete", "upsert"} {
		t.Run(operation, func(t *testing.T) {
			params := map[string]interface{}{"filename": ":memory:", "query": "SELECT 1", "operation": operation}
			want := `operation "` + operation + `" is not supported yet by the SQLite node`

			node := NewSQLiteNode()
			if err := node.ValidateParameters(params); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Expected validation error containing %q, got %v", want, err)
			}
			if _, err := node.Execute(inputData, params); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Expected error containing %q, got %v", want, err)
			}
		})
	}
}
