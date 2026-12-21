package webhooks

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/storage"
)

// Canonical webhook auth types.
const (
	AuthTypeNone   = "none"
	AuthTypeBasic  = "basic"
	AuthTypeAPIKey = "apiKey"
	AuthTypeHeader = "header"
)

// n8n credential types used by the Webhook node's "authentication" option.
const (
	n8nBasicAuthCredential  = "httpBasicAuth"  // #nosec G101 -- a credential type name, not a secret
	n8nHeaderAuthCredential = "httpHeaderAuth" // #nosec G101 -- a credential type name, not a secret
)

// AuthData keys that point a webhook at a stored credential instead of
// holding the expected values inline.
const (
	authDataCredentialID   = "credentialId"   // #nosec G101 -- a map key, not a secret
	authDataCredentialType = "credentialType" // #nosec G101 -- a map key, not a secret
)

// CredentialLookup returns a stored credential by ID. storage.WorkflowStorage
// satisfies it, so webhooks resolve credentials from the same store as the
// credentials API.
type CredentialLookup interface {
	GetCredential(id string) (*storage.Credential, error)
}

// errAuthRejected is returned when a request does not carry the expected
// credentials.
var errAuthRejected = errors.New("invalid credentials")

// AuthConfigError reports a webhook whose authentication is enabled but not
// usable (no expected credential, an unresolvable credential reference, or an
// unknown auth type). Such webhooks reject every request.
type AuthConfigError struct {
	WebhookID string
	Reason    string
}

func (e *AuthConfigError) Error() string {
	return fmt.Sprintf("webhook %s authentication is misconfigured, rejecting all requests: %s", e.WebhookID, e.Reason)
}

// canonicalAuthType maps n8n's Webhook node authentication names onto the
// names m9m uses. Unknown values are returned unchanged.
func canonicalAuthType(authType string) string {
	switch authType {
	case "", AuthTypeNone:
		return AuthTypeNone
	case AuthTypeBasic, "basicAuth":
		return AuthTypeBasic
	case AuthTypeHeader, "headerAuth":
		return AuthTypeHeader
	default:
		return authType
	}
}

// credentialTypeForAuth returns the n8n credential type a Webhook node uses
// for the given (canonical) auth type, or "" if it uses none.
func credentialTypeForAuth(authType string) string {
	switch authType {
	case AuthTypeBasic:
		return n8nBasicAuthCredential
	case AuthTypeHeader:
		return n8nHeaderAuthCredential
	default:
		return ""
	}
}

// secureEqual compares a presented secret with the expected one in constant
// time. Both values are hashed first so that the comparison time does not
// depend on either length. An empty expected value never matches.
func secureEqual(presented, expected string) bool {
	if expected == "" {
		return false
	}
	p := sha256.Sum256([]byte(presented))
	e := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(p[:], e[:]) == 1
}

// authRequirement is the resolved set of values a request must present.
type authRequirement struct {
	authType   string
	username   string
	password   string
	apiKey     string
	headerName string
	headerVal  string
}

// resolveAuthRequirement works out what a request to webhook must present.
// It fails closed: any missing or empty expected value is an AuthConfigError.
func resolveAuthRequirement(webhook *Webhook, creds CredentialLookup) (*authRequirement, error) {
	authType := canonicalAuthType(webhook.AuthType)
	req := &authRequirement{authType: authType}
	if authType == AuthTypeNone {
		return req, nil
	}

	cfgErr := func(format string, args ...interface{}) error {
		reason := fmt.Sprintf(format, args...)
		if webhook.AuthError != "" {
			reason += " (at registration: " + webhook.AuthError + ")"
		}
		return &AuthConfigError{WebhookID: webhook.ID, Reason: reason}
	}

	data := webhook.AuthData
	if id := getAuthData(data, authDataCredentialID, ""); id != "" {
		resolved, err := resolveCredentialAuthData(authType, id, getAuthData(data, authDataCredentialType, ""), creds)
		if err != nil {
			return nil, cfgErr("%v", err)
		}
		data = resolved
	}

	switch authType {
	case AuthTypeBasic:
		req.username = getAuthData(data, "username", "")
		req.password = getAuthData(data, "password", "")
		if req.username == "" || req.password == "" {
			return nil, cfgErr("basic auth needs a non-empty username and password")
		}
	case AuthTypeAPIKey:
		req.apiKey = getAuthData(data, "apiKey", "")
		if req.apiKey == "" {
			return nil, cfgErr("apiKey auth needs a non-empty apiKey")
		}
	case AuthTypeHeader:
		req.headerName = getAuthData(data, "headerName", "Authorization")
		req.headerVal = getAuthData(data, "headerValue", "")
		if req.headerName == "" || req.headerVal == "" {
			return nil, cfgErr("header auth needs a non-empty headerName and headerValue")
		}
	default:
		return nil, cfgErr("unsupported auth type %q", webhook.AuthType)
	}
	return req, nil
}

// resolveCredentialAuthData loads a stored n8n-style credential and maps its
// fields onto webhook AuthData keys.
func resolveCredentialAuthData(authType, id, wantType string, creds CredentialLookup) (map[string]interface{}, error) {
	if creds == nil {
		return nil, fmt.Errorf("credential %q is referenced but no credential store is configured", id)
	}
	cred, err := creds.GetCredential(id)
	if err != nil || cred == nil {
		return nil, fmt.Errorf("credential %q could not be loaded", id)
	}
	if wantType == "" {
		wantType = credentialTypeForAuth(authType)
	}
	if wantType != "" && cred.Type != "" && cred.Type != wantType {
		return nil, fmt.Errorf("credential %q has type %q, expected %q", id, cred.Type, wantType)
	}

	field := func(name string) string {
		if s, ok := cred.Data[name].(string); ok {
			return s
		}
		return ""
	}

	switch authType {
	case AuthTypeBasic:
		// n8n httpBasicAuth: {user, password}
		return map[string]interface{}{"username": field("user"), "password": field("password")}, nil
	case AuthTypeHeader:
		// n8n httpHeaderAuth: {name, value}
		return map[string]interface{}{"headerName": field("name"), "headerValue": field("value")}, nil
	case AuthTypeAPIKey:
		return map[string]interface{}{"apiKey": field("apiKey")}, nil
	default:
		return nil, fmt.Errorf("auth type %q cannot use a stored credential", authType)
	}
}

// checkRequest verifies that r presents the values in req.
func (req *authRequirement) checkRequest(r *http.Request) error {
	switch req.authType {
	case AuthTypeNone:
		return nil

	case AuthTypeBasic:
		username, password, ok := r.BasicAuth()
		if !ok {
			return fmt.Errorf("basic auth required")
		}
		// Evaluate both comparisons so timing does not reveal which failed.
		userOK := secureEqual(username, req.username)
		passOK := secureEqual(password, req.password)
		if !userOK || !passOK {
			return errAuthRejected
		}
		return nil

	case AuthTypeAPIKey:
		// SECURITY: Only accept the API key from a header, never from query
		// parameters, which end up in logs, browser history and caches.
		apiKey := r.Header.Get("X-API-Key")
		if apiKey == "" {
			return fmt.Errorf("API key required in X-API-Key header")
		}
		if !secureEqual(apiKey, req.apiKey) {
			return errAuthRejected
		}
		return nil

	case AuthTypeHeader:
		if !secureEqual(r.Header.Get(req.headerName), req.headerVal) {
			return errAuthRejected
		}
		return nil
	}
	// Unreachable: resolveAuthRequirement rejects unknown types.
	return errAuthRejected
}

// authFromNode builds the AuthType/AuthData of a webhook created from an n8n
// Webhook node. Credentials are referenced, not copied: the handler loads
// them on each request. If the node's credential cannot be resolved now, the
// returned error explains why; the webhook still rejects every request.
func authFromNode(node *model.Node, creds CredentialLookup) (string, map[string]interface{}, error) {
	nodeAuth := getStringParam(node.Parameters, "authentication", AuthTypeNone)
	authType := canonicalAuthType(nodeAuth)
	if authType == AuthTypeNone {
		return AuthTypeNone, nil, nil
	}

	credType := credentialTypeForAuth(authType)
	if credType == "" {
		return authType, nil, fmt.Errorf("authentication %q is not supported for workflow webhooks", nodeAuth)
	}

	ref, ok := node.Credentials[credType]
	if !ok || ref.ID == "" {
		return authType, nil, fmt.Errorf("node %q uses %s authentication but has no %s credential with an id", node.Name, nodeAuth, credType)
	}

	authData := map[string]interface{}{
		authDataCredentialID:   ref.ID,
		authDataCredentialType: credType,
	}
	if _, err := resolveCredentialAuthData(authType, ref.ID, credType, creds); err != nil {
		return authType, authData, err
	}
	probe := &Webhook{AuthType: authType, AuthData: authData}
	if _, err := resolveAuthRequirement(probe, creds); err != nil {
		var cfg *AuthConfigError
		if errors.As(err, &cfg) {
			return authType, authData, fmt.Errorf("credential %q: %s", ref.ID, cfg.Reason)
		}
		return authType, authData, err
	}
	return authType, authData, nil
}

// isAuthConfigError reports whether err is an AuthConfigError.
func isAuthConfigError(err error) bool {
	var cfg *AuthConfigError
	return errors.As(err, &cfg)
}
