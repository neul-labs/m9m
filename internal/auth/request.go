package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// contextKey is a custom type for context keys to avoid collisions.
type contextKey string

const userContextKey contextKey = "user"

// Authentication methods reported by AuthenticateRequest.
const (
	MethodJWT    = "jwt"
	MethodAPIKey = "api_key"
)

// ErrNoCredentials means the request carried no token or API key.
var ErrNoCredentials = errors.New("no authentication provided")

// ContextWithUser returns a copy of ctx that carries the authenticated user.
func ContextWithUser(ctx context.Context, user *User) context.Context {
	return context.WithValue(ctx, userContextKey, user)
}

// UserFromContext returns the authenticated user stored in ctx, or nil.
func UserFromContext(ctx context.Context) *User {
	user, _ := ctx.Value(userContextKey).(*User)
	return user
}

// AuthenticateRequest identifies the user behind a request. It accepts:
//
//   - Authorization: Bearer <JWT or API key>
//   - Authorization: Api-Key <API key>
//   - X-API-Key: <API key>
//   - ?token=<JWT>, only when allowQueryToken is true (browsers cannot set
//     headers on WebSocket connections)
//
// It returns the sanitized user and the method that succeeded.
func (m *AuthManager) AuthenticateRequest(r *http.Request, allowQueryToken bool) (*User, string, error) {
	var bearer, apiKey string

	if header := r.Header.Get("Authorization"); header != "" {
		scheme, value, _ := strings.Cut(header, " ")
		value = strings.TrimSpace(value)
		switch strings.ToLower(scheme) {
		case "bearer":
			bearer = value
		case "api-key":
			apiKey = value
		}
	}
	if key := strings.TrimSpace(r.Header.Get("X-API-Key")); key != "" {
		apiKey = key
	}
	if bearer == "" && apiKey == "" && allowQueryToken {
		// Session tokens only: API keys are long-lived and must not end up
		// in URLs and access logs.
		token := r.URL.Query().Get("token")
		if token == "" {
			return nil, "", ErrNoCredentials
		}
		user, err := m.GetCurrentUser(token)
		if err != nil {
			return nil, "", errors.New("invalid or expired credentials")
		}
		return user, MethodJWT, nil
	}

	if bearer == "" && apiKey == "" {
		return nil, "", ErrNoCredentials
	}

	if bearer != "" {
		if user, err := m.GetCurrentUser(bearer); err == nil {
			return user, MethodJWT, nil
		}
		// A bearer value that is not a valid JWT may be an API key.
		if apiKey == "" {
			apiKey = bearer
		}
	}

	user, err := m.ValidateAPIKey(apiKey)
	if err != nil {
		return nil, "", errors.New("invalid or expired credentials")
	}
	return user, MethodAPIKey, nil
}
