package http

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

func TestHTTPRequestNodeCreation(t *testing.T) {
	node := NewHTTPRequestNode()
	if node == nil {
		t.Fatal("Expected node to be created, got nil")
	}
	
	desc := node.Description()
	if desc.Name != "HTTP Request" {
		t.Errorf("Expected name 'HTTP Request', got '%s'", desc.Name)
	}
}

func TestHTTPRequestNodeValidateParameters(t *testing.T) {
	node := NewHTTPRequestNode()
	
	// Test with nil params
	err := node.ValidateParameters(nil)
	if err == nil {
		t.Error("Expected error with nil params, got nil")
	}
	
	// Test with empty params
	err = node.ValidateParameters(make(map[string]interface{}))
	if err == nil {
		t.Error("Expected error with empty params, got nil")
	}
	
	// Test with valid params
	params := map[string]interface{}{
		"url":    "https://api.example.com",
		"method": "GET",
	}
	
	err = node.ValidateParameters(params)
	if err != nil {
		t.Errorf("Expected no error with valid params, got %v", err)
	}
	
	// Test with invalid method
	invalidParams := map[string]interface{}{
		"url":    "https://api.example.com",
		"method": "INVALID",
	}
	
	err = node.ValidateParameters(invalidParams)
	if err == nil {
		t.Error("Expected error with invalid method, got nil")
	}
}

func TestHTTPRequestNodeExecuteWithMissingURL(t *testing.T) {
	node := NewHTTPRequestNode()
	
	inputData := []model.DataItem{
		{
			JSON: map[string]interface{}{
				"method": "GET",
			},
		},
	}
	
	nodeParams := map[string]interface{}{
		"method": "GET",
	}
	
	_, err := node.Execute(inputData, nodeParams)
	if err == nil {
		t.Error("Expected error with missing URL, got nil")
	}
}

func TestHTTPRequestNodeExecuteWithValidRequest(t *testing.T) {
	// Create a test server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "success",
			"data":    "test",
		})
	}))
	defer server.Close()
	
	node := NewHTTPRequestNode()
	
	inputData := []model.DataItem{
		{
			JSON: map[string]interface{}{},
		},
	}
	
	nodeParams := map[string]interface{}{
		"url":    server.URL,
		"method": "GET",
		// SECURITY: Allow internal requests for testing only
		"allowInternalRequests": true,
	}

	result, err := node.Execute(inputData, nodeParams)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if len(result) != 1 {
		t.Fatalf("Expected 1 result item, got %d", len(result))
	}

	responseData := result[0]

	// Check status code
	statusCode, ok := responseData.JSON["statusCode"]
	if !ok {
		t.Fatal("Expected statusCode to be present")
	}
	
	// Convert to int for comparison
	var statusCodeInt int
	switch v := statusCode.(type) {
	case float64:
		statusCodeInt = int(v)
	case int:
		statusCodeInt = v
	default:
		t.Fatalf("Unexpected status code type: %T", statusCode)
	}
	
	if statusCodeInt != http.StatusOK {
		t.Errorf("Expected status code %d, got %d", http.StatusOK, statusCodeInt)
	}
	
	// Check that JSON response is parsed
	jsonData, ok := responseData.JSON["json"].(map[string]interface{})
	if !ok {
		t.Fatal("Expected JSON response to be parsed")
	}
	
	message, ok := jsonData["message"].(string)
	if !ok || message != "success" {
		t.Errorf("Expected message 'success', got '%v'", message)
	}
}

func TestHTTPRequestNodeExecutePostRequest(t *testing.T) {
	// Create a test server
	var receivedBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("Expected POST request, got %s", r.Method)
		}
		
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("Failed to read request body: %v", err)
		}
		receivedBody = string(body)
		
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"received": string(body),
		})
	}))
	defer server.Close()
	
	node := NewHTTPRequestNode()
	
	inputData := []model.DataItem{
		{
			JSON: map[string]interface{}{},
		},
	}
	
	nodeParams := map[string]interface{}{
		"url":    server.URL,
		"method": "POST",
		"body": map[string]interface{}{
			"name": "test",
			"age":  30,
		},
		// SECURITY: Allow internal requests for testing only
		"allowInternalRequests": true,
	}
	
	result, err := node.Execute(inputData, nodeParams)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	
	if len(result) != 1 {
		t.Fatalf("Expected 1 result item, got %d", len(result))
	}
	
	// Check that we received the body
	if receivedBody == "" {
		t.Error("Expected to receive body data")
	}
	
	responseData := result[0]
	
	// Check status code
	statusCode, ok := responseData.JSON["statusCode"]
	if !ok {
		t.Fatal("Expected statusCode to be present")
	}
	
	// Convert to int for comparison
	var statusCodeInt int
	switch v := statusCode.(type) {
	case float64:
		statusCodeInt = int(v)
	case int:
		statusCodeInt = v
	default:
		t.Fatalf("Unexpected status code type: %T", statusCode)
	}
	
	if statusCodeInt != http.StatusCreated {
		t.Errorf("Expected status code %d, got %d", http.StatusCreated, statusCodeInt)
	}
}

func TestHTTPRequestNodeSendsBodyForMethod(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		wantMethod string
		wantBody   string
	}{
		{name: "lowercase post", method: "post", wantMethod: "POST", wantBody: `{"name":"test"}`},
		{name: "mixed case Patch", method: "Patch", wantMethod: "PATCH", wantBody: `{"name":"test"}`},
		{name: "lowercase from an expression", method: "={{ $json.method }}", wantMethod: "PUT", wantBody: `{"name":"test"}`},
		{name: "delete", method: "DELETE", wantMethod: "DELETE", wantBody: `{"name":"test"}`},
		{name: "get sends no body", method: "get", wantMethod: "GET", wantBody: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMethod, gotBody string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("Failed to read request body: %v", err)
				}
				gotMethod, gotBody = r.Method, string(body)
			}))
			defer server.Close()

			inputData := []model.DataItem{{JSON: map[string]interface{}{"method": "put"}}}
			_, err := NewHTTPRequestNode().Execute(inputData, map[string]interface{}{
				"url":    server.URL,
				"method": tt.method,
				"body":   map[string]interface{}{"name": "test"},
				// SECURITY: Allow internal requests for testing only
				"allowInternalRequests": true,
			})
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if gotMethod != tt.wantMethod {
				t.Errorf("Expected method %s, got %s", tt.wantMethod, gotMethod)
			}
			if gotBody != tt.wantBody {
				t.Errorf("Expected body %q, got %q", tt.wantBody, gotBody)
			}
		})
	}
}

func TestHTTPRequestNodeImplementsNodeExecutor(t *testing.T) {
	var _ base.NodeExecutor = (*HTTPRequestNode)(nil)
}

func TestHTTPRequestNodeResponseStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			http.Error(w, "no such user", http.StatusNotFound)
		case "/broken":
			w.WriteHeader(http.StatusInternalServerError)
		case "/long":
			w.WriteHeader(http.StatusBadGateway)
			if _, err := io.WriteString(w, strings.Repeat("é", 150)+"END"); err != nil {
				t.Errorf("write long body: %v", err)
			}
		case "/moved":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/unchanged":
			w.WriteHeader(http.StatusNotModified)
		default:
			if _, err := io.WriteString(w, "fine"); err != nil {
				t.Errorf("write body: %v", err)
			}
		}
	}))
	defer server.Close()

	neverError := func(value interface{}) map[string]interface{} {
		return map[string]interface{}{
			"response": map[string]interface{}{
				"response": map[string]interface{}{"neverError": value},
			},
		}
	}

	tests := []struct {
		name       string
		path       string
		options    map[string]interface{}
		wantStatus int      // status of the output item, 0 when an error is expected
		wantError  []string // parts of the error message
	}{
		{"200 succeeds", "/ok", nil, 200, nil},
		{"followed redirect succeeds", "/moved", nil, 200, nil},
		{"304 succeeds", "/unchanged", nil, 304, nil},
		{"404 fails", "/missing", nil, 0, []string{"404", "no such user"}},
		{"500 without a body fails", "/broken", nil, 0, []string{"500"}},
		{"long body is cut", "/long", nil, 0, []string{"502", strings.Repeat("é", 100) + "..."}},
		{"404 fails with neverError off", "/missing", neverError(false), 0, []string{"404"}},
		{"404 passes with neverError", "/missing", neverError(true), 404, nil},
		{"404 passes with neverError from an expression", "/missing", neverError("={{ $json.ignore }}"), 404, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]interface{}{
				"url":                   server.URL + tt.path,
				"allowInternalRequests": true,
			}
			if tt.options != nil {
				params["options"] = tt.options
			}
			input := []model.DataItem{{JSON: map[string]interface{}{"ignore": true}}}

			result, err := NewHTTPRequestNode().Execute(input, params)
			if tt.wantError != nil {
				if err == nil {
					t.Fatalf("Expected an error, got %v", result)
				}
				for _, part := range tt.wantError {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("Expected error to contain %q, got %q", part, err.Error())
					}
				}
				if strings.Contains(err.Error(), "END") {
					t.Errorf("Expected the body to be cut, got %q", err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("Expected no error, got %v", err)
			}
			if got := result[0].JSON["statusCode"]; got != tt.wantStatus {
				t.Errorf("Expected statusCode %d, got %v", tt.wantStatus, got)
			}
		})
	}
}
