package credentials

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupTestEnv sets up the test environment for credentials tests
// SECURITY: These tests run in dev mode to allow auto-generated encryption keys
func setupTestEnv(t *testing.T) {
	t.Helper()
	os.Setenv("M9M_DEV_MODE", "true")
	t.Cleanup(func() {
		os.Unsetenv("M9M_DEV_MODE")
	})
}

func TestCredentialStoreCreation(t *testing.T) {
	setupTestEnv(t)
	store, err := NewCredentialStore()
	if err != nil {
		t.Fatalf("Failed to create credential store: %v", err)
	}

	if store == nil {
		t.Fatal("Expected credential store to be created, got nil")
	}
}

func TestEncryptionKeyFromFile(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	t.Setenv("N8N_ENCRYPTION_SALT", strings.Repeat("ab", 16))
	path := filepath.Join(t.TempDir(), "encryption_key")

	t.Setenv("N8N_ENCRYPTION_KEY", key)
	fromEnv, err := NewCredentialStore()
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(path, []byte(key+"\n"), 0600))
	t.Setenv("N8N_ENCRYPTION_KEY", "")
	t.Setenv("N8N_ENCRYPTION_KEY_FILE", path)
	fromFile, err := NewCredentialStore()
	require.NoError(t, err)
	assert.Equal(t, fromEnv.encryptionKey, fromFile.encryptionKey)

	require.NoError(t, os.WriteFile(path, []byte("short\n"), 0600))
	_, err = NewCredentialStore()
	require.ErrorContains(t, err, "too short")
}

func TestEncryptionKeyVariables(t *testing.T) {
	const (
		keyA = "0123456789abcdef0123456789abcdef"
		keyB = "fedcba9876543210fedcba9876543210"
	)

	tests := []struct {
		name    string
		m9mKey  string
		n8nKey  string
		wantErr []string
	}{
		{name: "only M9M_ENCRYPTION_KEY", m9mKey: keyA},
		{name: "only N8N_ENCRYPTION_KEY", n8nKey: keyA},
		{name: "both equal", m9mKey: keyA, n8nKey: keyA},
		{name: "both different", m9mKey: keyA, n8nKey: keyB, wantErr: []string{"M9M_ENCRYPTION_KEY", "N8N_ENCRYPTION_KEY", "different"}},
		{name: "short M9M_ENCRYPTION_KEY", m9mKey: "tiny", wantErr: []string{"M9M_ENCRYPTION_KEY is too short"}},
		{name: "short N8N_ENCRYPTION_KEY", n8nKey: "tiny", wantErr: []string{"N8N_ENCRYPTION_KEY is too short"}},
		{name: "weak M9M_ENCRYPTION_KEY", m9mKey: "changeme-changeme-changeme-changeme", wantErr: []string{"M9M_ENCRYPTION_KEY appears to be"}},
		{name: "none in production mode", wantErr: []string{"M9M_ENCRYPTION_KEY"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("M9M_DEV_MODE", "")
			t.Setenv("M9M_DATA_DIR", t.TempDir())
			t.Setenv("N8N_ENCRYPTION_SALT", strings.Repeat("ab", 16))
			t.Setenv("M9M_ENCRYPTION_KEY", tt.m9mKey)
			t.Setenv("N8N_ENCRYPTION_KEY", tt.n8nKey)

			_, err := NewCredentialStore()
			if len(tt.wantErr) == 0 {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			for _, want := range tt.wantErr {
				assert.Contains(t, err.Error(), want)
			}
			for _, secret := range []string{tt.m9mKey, tt.n8nKey} {
				if secret != "" {
					assert.NotContains(t, err.Error(), secret)
				}
			}
		})
	}
}

func TestEncryptionKeySameUnderBothVariables(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	t.Setenv("M9M_DEV_MODE", "")
	t.Setenv("M9M_DATA_DIR", t.TempDir())

	t.Setenv("N8N_ENCRYPTION_KEY", key)
	n8nStore, err := NewCredentialStore()
	require.NoError(t, err)
	encrypted, err := n8nStore.encryptString("my-api-key")
	require.NoError(t, err)

	// Same salt file, only the variable name changes.
	t.Setenv("N8N_ENCRYPTION_KEY", "")
	t.Setenv("M9M_ENCRYPTION_KEY", key)
	m9mStore, err := NewCredentialStore()
	require.NoError(t, err)
	decrypted, err := m9mStore.decryptString(encrypted)
	require.NoError(t, err)
	assert.Equal(t, "my-api-key", decrypted)
}

func TestCredentialStorageAndRetrieval(t *testing.T) {
	setupTestEnv(t)
	store, err := NewCredentialStore()
	if err != nil {
		t.Fatalf("Failed to create credential store: %v", err)
	}

	// Create a test credential
	cred := &Credential{
		ID:   "test-cred-1",
		Name: "Test Credential",
		Type: "apiKey",
		Data: map[string]interface{}{
			"apiKey": "secret-api-key-123",
			"url":    "https://api.example.com",
		},
	}

	// Store the credential
	err = store.StoreCredential(cred)
	if err != nil {
		t.Fatalf("Failed to store credential: %v", err)
	}

	// Retrieve the credential
	retrieved, err := store.GetCredential("test-cred-1")
	if err != nil {
		t.Fatalf("Failed to retrieve credential: %v", err)
	}

	if retrieved.ID != cred.ID {
		t.Errorf("Expected ID %s, got %s", cred.ID, retrieved.ID)
	}

	if retrieved.Name != cred.Name {
		t.Errorf("Expected Name %s, got %s", cred.Name, retrieved.Name)
	}

	// Check that sensitive data is decrypted
	apiKey, ok := retrieved.Data["apiKey"].(string)
	if !ok {
		t.Fatal("Expected apiKey to be a string")
	}

	if apiKey != "secret-api-key-123" {
		t.Errorf("Expected apiKey 'secret-api-key-123', got '%s'", apiKey)
	}
}

func TestCredentialDeletion(t *testing.T) {
	setupTestEnv(t)
	store, err := NewCredentialStore()
	if err != nil {
		t.Fatalf("Failed to create credential store: %v", err)
	}

	// Create and store a test credential
	cred := &Credential{
		ID:   "test-cred-2",
		Name: "Test Credential 2",
		Type: "basicAuth",
		Data: map[string]interface{}{
			"username": "testuser",
			"password": "testpass",
		},
	}

	err = store.StoreCredential(cred)
	if err != nil {
		t.Fatalf("Failed to store credential: %v", err)
	}

	// Verify it exists
	_, err = store.GetCredential("test-cred-2")
	if err != nil {
		t.Fatalf("Failed to retrieve credential before deletion: %v", err)
	}

	// Delete the credential
	err = store.DeleteCredential("test-cred-2")
	if err != nil {
		t.Fatalf("Failed to delete credential: %v", err)
	}

	// Verify it no longer exists
	_, err = store.GetCredential("test-cred-2")
	if err == nil {
		t.Error("Expected error when retrieving deleted credential, got nil")
	}
}

func TestCredentialListing(t *testing.T) {
	setupTestEnv(t)
	store, err := NewCredentialStore()
	if err != nil {
		t.Fatalf("Failed to create credential store: %v", err)
	}

	// Store multiple credentials
	creds := []*Credential{
		{ID: "cred-1", Name: "Credential 1", Type: "apiKey", Data: map[string]interface{}{"key": "value1"}},
		{ID: "cred-2", Name: "Credential 2", Type: "oauth2", Data: map[string]interface{}{"key": "value2"}},
		{ID: "cred-3", Name: "Credential 3", Type: "basicAuth", Data: map[string]interface{}{"key": "value3"}},
	}

	for _, cred := range creds {
		err = store.StoreCredential(cred)
		if err != nil {
			t.Fatalf("Failed to store credential %s: %v", cred.ID, err)
		}
	}

	// List credentials
	ids := store.ListCredentials()
	if len(ids) != 3 {
		t.Errorf("Expected 3 credentials, got %d", len(ids))
	}

	// Verify all IDs are present
	expectedIDs := map[string]bool{
		"cred-1": true,
		"cred-2": true,
		"cred-3": true,
	}

	for _, id := range ids {
		if !expectedIDs[id] {
			t.Errorf("Unexpected credential ID: %s", id)
		}
		delete(expectedIDs, id)
	}

	if len(expectedIDs) != 0 {
		t.Error("Not all expected IDs were found in listing")
	}
}

func TestEnvironmentVariableResolution(t *testing.T) {
	setupTestEnv(t)
	store, err := NewCredentialStore()
	if err != nil {
		t.Fatalf("Failed to create credential store: %v", err)
	}

	// Set an environment variable for testing
	os.Setenv("TEST_API_KEY", "env-api-key-456")
	defer os.Unsetenv("TEST_API_KEY")

	// Test resolving environment variable
	value, err := store.ResolveCredentialValue("${TEST_API_KEY}")
	if err != nil {
		t.Fatalf("Failed to resolve environment variable: %v", err)
	}

	if value != "env-api-key-456" {
		t.Errorf("Expected 'env-api-key-456', got '%s'", value)
	}

	// Test resolving literal value
	literalValue, err := store.ResolveCredentialValue("literal-value")
	if err != nil {
		t.Fatalf("Failed to resolve literal value: %v", err)
	}

	if literalValue != "literal-value" {
		t.Errorf("Expected 'literal-value', got '%s'", literalValue)
	}

	// Test resolving non-string value
	numValue, err := store.ResolveCredentialValue(42)
	if err != nil {
		t.Fatalf("Failed to resolve numeric value: %v", err)
	}

	if numValue != "42" {
		t.Errorf("Expected '42', got '%s'", numValue)
	}
}

func TestEnvironmentVariableResolutionFromFile(t *testing.T) {
	setupTestEnv(t)
	store, err := NewCredentialStore()
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "api_key")
	require.NoError(t, os.WriteFile(path, []byte("file-api-key-789\n"), 0600))
	t.Setenv("TEST_API_KEY_FILE", path)

	value, err := store.ResolveCredentialValue("${TEST_API_KEY}")
	require.NoError(t, err)
	assert.Equal(t, "file-api-key-789", value)
}

func TestCredentialEncryption(t *testing.T) {
	setupTestEnv(t)
	store, err := NewCredentialStore()
	if err != nil {
		t.Fatalf("Failed to create credential store: %v", err)
	}

	// Create a credential with sensitive data
	cred := &Credential{
		ID:   "encrypted-cred",
		Name: "Encrypted Credential",
		Type: "oauth2",
		Data: map[string]interface{}{
			"clientId":     "client-123",
			"clientSecret": "super-secret-client-secret",
			"accessToken":  "access-token-789",
			"refreshToken": "refresh-token-012",
		},
	}

	// Store the credential (should encrypt automatically)
	err = store.StoreCredential(cred)
	if err != nil {
		t.Fatalf("Failed to store credential: %v", err)
	}

	// Retrieve the credential (should decrypt automatically)
	retrieved, err := store.GetCredential("encrypted-cred")
	if err != nil {
		t.Fatalf("Failed to retrieve credential: %v", err)
	}

	// Verify all sensitive data is decrypted correctly
	expectedData := map[string]string{
		"clientId":     "client-123",
		"clientSecret": "super-secret-client-secret",
		"accessToken":  "access-token-789",
		"refreshToken": "refresh-token-012",
	}

	for key, expectedValue := range expectedData {
		actualValue, ok := retrieved.Data[key].(string)
		if !ok {
			t.Errorf("Expected %s to be a string", key)
			continue
		}

		if actualValue != expectedValue {
			t.Errorf("Expected %s '%s', got '%s'", key, expectedValue, actualValue)
		}
	}
}
