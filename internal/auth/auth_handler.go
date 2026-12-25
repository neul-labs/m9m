package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/mux"
)

// AuthHandler handles authentication HTTP requests
type AuthHandler struct {
	authManager *AuthManager
	// attempts limits sign-in, first-user registration and invite
	// acceptance per client. Nil means no limit.
	attempts *attemptLimiter
}

// NewAuthHandler creates a new authentication handler. Credential attempts
// are limited per client to DefaultAttemptBurst, refilling one every
// DefaultAttemptInterval; see SetAttemptLimit.
func NewAuthHandler(authManager *AuthManager) *AuthHandler {
	return &AuthHandler{
		authManager: authManager,
		attempts:    newAttemptLimiter(DefaultAttemptBurst, DefaultAttemptInterval),
	}
}

// SetAttemptLimit changes the per-client limit on credential attempts: burst
// attempts at once, then one per interval. A burst of 0 or less turns the
// limit off. Call it before RegisterRoutes.
func (h *AuthHandler) SetAttemptLimit(burst int, interval time.Duration) {
	if burst <= 0 {
		h.attempts = nil
		return
	}
	h.attempts = newAttemptLimiter(burst, interval)
}

// Public auth paths. The API middleware lets these through without a token;
// keep the list in step with RegisterRoutes.
const (
	PathStatus       = "/api/v1/auth/status"
	PathLogin        = "/api/v1/auth/login"
	PathRegister     = "/api/v1/auth/register"
	PathAcceptInvite = "/api/v1/auth/invites/accept"
)

// PublicPaths lists the auth endpoints that do not require authentication.
var PublicPaths = []string{PathStatus, PathLogin, PathRegister, PathAcceptInvite}

// RegisterRoutes registers authentication routes
func (h *AuthHandler) RegisterRoutes(router *mux.Router) {
	// Public endpoints (no auth required)
	router.HandleFunc(PathStatus, h.Status).Methods("GET", "OPTIONS")
	// Credential endpoints are limited per client.
	router.HandleFunc(PathLogin, h.attempts.limit(h.Login)).Methods("POST", "OPTIONS")
	router.HandleFunc(PathRegister, h.attempts.limit(h.Register)).Methods("POST", "OPTIONS")
	router.HandleFunc(PathAcceptInvite, h.attempts.limit(h.AcceptInvite)).Methods("POST", "OPTIONS")

	authAPI := router.PathPrefix("/api/v1/auth").Subrouter()

	// Authenticated endpoints
	authAPI.HandleFunc("/logout", h.AuthMiddleware(h.Logout)).Methods("POST", "OPTIONS")
	authAPI.HandleFunc("/me", h.AuthMiddleware(h.GetCurrentUser)).Methods("GET", "OPTIONS")
	authAPI.HandleFunc("/me", h.AuthMiddleware(h.UpdateCurrentUser)).Methods("PATCH", "OPTIONS")
	authAPI.HandleFunc("/change-password", h.AuthMiddleware(h.ChangePassword)).Methods("POST", "OPTIONS")

	api := router.PathPrefix("/api/v1").Subrouter()

	// User management (admin only)
	api.HandleFunc("/users", h.AuthMiddleware(h.ListUsers)).Methods("GET", "OPTIONS")
	api.HandleFunc("/users", h.AuthMiddleware(h.CreateUser)).Methods("POST", "OPTIONS")
	api.HandleFunc("/users/{id}", h.AuthMiddleware(h.GetUser)).Methods("GET", "OPTIONS")
	api.HandleFunc("/users/{id}", h.AuthMiddleware(h.UpdateUser)).Methods("PATCH", "OPTIONS")
	api.HandleFunc("/users/{id}", h.AuthMiddleware(h.DeleteUser)).Methods("DELETE", "OPTIONS")

	// Invitations (admin only)
	api.HandleFunc("/invites", h.AuthMiddleware(h.InviteUser)).Methods("POST", "OPTIONS")

	// API keys
	api.HandleFunc("/api-keys", h.AuthMiddleware(h.ListAPIKeys)).Methods("GET", "OPTIONS")
	api.HandleFunc("/api-keys", h.AuthMiddleware(h.CreateAPIKey)).Methods("POST", "OPTIONS")
	api.HandleFunc("/api-keys/{id}", h.AuthMiddleware(h.DeleteAPIKey)).Methods("DELETE", "OPTIONS")
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]interface{}{
		"error":   true,
		"message": message,
		"code":    status,
	})
}

// forbiddenOr maps ErrForbidden to 403 and anything else to fallback.
func forbiddenOr(w http.ResponseWriter, err error, fallback int) {
	if errors.Is(err, ErrForbidden) {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	writeError(w, fallback, err.Error())
}

// Status reports whether the first account still has to be created.
func (h *AuthHandler) Status(w http.ResponseWriter, r *http.Request) {
	setup, err := h.authManager.SetupRequired()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read user store")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"authEnabled":   true,
		"setupRequired": setup,
	})
}

// Login handles user login
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var credentials UserCredentials
	if err := json.NewDecoder(r.Body).Decode(&credentials); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	token, user, err := h.authManager.Login(&credentials)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"token": token,
		"user":  user,
	})
}

// Register creates the first account, which becomes the admin. Once any user
// exists, registration is closed and this returns 403.
func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	var registration UserRegistration
	if err := json.NewDecoder(r.Body).Decode(&registration); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	token, user, err := h.authManager.RegisterFirstUserAndLogin(&registration)
	if errors.Is(err, ErrRegistrationClosed) {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"token": token,
		"user":  user,
	})
}

// Logout handles user logout
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	token, _ := bearerToken(r)
	if token == "" {
		writeError(w, http.StatusBadRequest, "No session token provided")
		return
	}

	if err := h.authManager.Logout(token); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// GetCurrentUser returns the current authenticated user
func (h *AuthHandler) GetCurrentUser(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, UserFromContext(r.Context()))
}

// UpdateCurrentUser updates the current user's profile. Role, active state and
// password cannot be changed here.
func (h *AuthHandler) UpdateCurrentUser(w http.ResponseWriter, r *http.Request) {
	user := UserFromContext(r.Context())

	var update UserUpdate
	if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if update.Password != nil {
		writeError(w, http.StatusBadRequest, "use /api/v1/auth/change-password to change your password")
		return
	}
	update.Role = nil
	update.Active = nil

	if err := h.authManager.UpdateUser(user.ID, &update, user.ID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	updatedUser, err := h.authManager.GetUser(user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to fetch updated user")
		return
	}

	writeJSON(w, http.StatusOK, updatedUser)
}

// ChangePassword changes the current user's password.
func (h *AuthHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	user := UserFromContext(r.Context())

	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	if err := h.authManager.ChangePassword(user.ID, req.CurrentPassword, req.NewPassword); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// ListUsers lists all users (admin only)
func (h *AuthHandler) ListUsers(w http.ResponseWriter, r *http.Request) {
	user := UserFromContext(r.Context())

	users, err := h.authManager.ListUsers(user.ID)
	if err != nil {
		forbiddenOr(w, err, http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"data":  users,
		"count": len(users),
	})
}

// CreateUser creates a new user (admin only)
func (h *AuthHandler) CreateUser(w http.ResponseWriter, r *http.Request) {
	user := UserFromContext(r.Context())

	var req struct {
		UserRegistration
		Role string `json:"role,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	newUser, err := h.authManager.CreateUser(&req.UserRegistration, req.Role, user.ID)
	if err != nil {
		forbiddenOr(w, err, http.StatusBadRequest)
		return
	}

	writeJSON(w, http.StatusCreated, newUser)
}

// GetUser gets a user by ID (admin, or the user themselves)
func (h *AuthHandler) GetUser(w http.ResponseWriter, r *http.Request) {
	currentUser := UserFromContext(r.Context())
	userID := mux.Vars(r)["id"]

	if currentUser.Role != string(RoleAdmin) && currentUser.ID != userID {
		writeError(w, http.StatusForbidden, ErrForbidden.Error())
		return
	}

	user, err := h.authManager.GetUser(userID)
	if err != nil {
		writeError(w, http.StatusNotFound, "User not found")
		return
	}

	writeJSON(w, http.StatusOK, user)
}

// UpdateUser updates a user (admin, or the user themselves)
func (h *AuthHandler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	currentUser := UserFromContext(r.Context())
	userID := mux.Vars(r)["id"]

	var update UserUpdate
	if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if update.Password != nil && userID == currentUser.ID {
		writeError(w, http.StatusBadRequest, "use /api/v1/auth/change-password to change your password")
		return
	}

	if err := h.authManager.UpdateUser(userID, &update, currentUser.ID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	updatedUser, err := h.authManager.GetUser(userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to fetch updated user")
		return
	}

	writeJSON(w, http.StatusOK, updatedUser)
}

// DeleteUser deletes a user (admin only)
func (h *AuthHandler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	currentUser := UserFromContext(r.Context())
	userID := mux.Vars(r)["id"]

	if err := h.authManager.DeleteUser(userID, currentUser.ID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// InviteUser creates an invitation (admin only)
func (h *AuthHandler) InviteUser(w http.ResponseWriter, r *http.Request) {
	currentUser := UserFromContext(r.Context())

	var req struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	invite, err := h.authManager.InviteUser(req.Email, req.Role, currentUser.ID)
	if err != nil {
		forbiddenOr(w, err, http.StatusBadRequest)
		return
	}

	writeJSON(w, http.StatusCreated, invite)
}

// AcceptInvite accepts an invitation
func (h *AuthHandler) AcceptInvite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	user, err := h.authManager.AcceptInvite(req.Token, req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, user)
}

// CreateAPIKey creates a new API key
func (h *AuthHandler) CreateAPIKey(w http.ResponseWriter, r *http.Request) {
	user := UserFromContext(r.Context())

	var req struct {
		Name      string     `json:"name"`
		ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	apiKey, plainKey, err := h.authManager.CreateAPIKey(user.ID, req.Name, req.ExpiresAt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"apiKey": apiKey.Sanitize(),
		"key":    plainKey, // Only shown once!
	})
}

// ListAPIKeys lists user's API keys
func (h *AuthHandler) ListAPIKeys(w http.ResponseWriter, r *http.Request) {
	user := UserFromContext(r.Context())

	keys, err := h.authManager.ListAPIKeys(user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"data":  keys,
		"count": len(keys),
	})
}

// DeleteAPIKey deletes one of the current user's API keys
func (h *AuthHandler) DeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	user := UserFromContext(r.Context())

	if err := h.authManager.DeleteAPIKey(mux.Vars(r)["id"], user.ID); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// AuthMiddleware requires an authenticated user. It reuses the user set by an
// outer middleware, or authenticates the request itself (JWT or API key).
func (h *AuthHandler) AuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if UserFromContext(r.Context()) != nil {
			next(w, r)
			return
		}

		user, _, err := h.authManager.AuthenticateRequest(r, false)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "Unauthorized: valid authentication required")
			return
		}

		next(w, r.WithContext(ContextWithUser(r.Context(), user)))
	}
}

// bearerToken returns the bearer token from the Authorization header.
func bearerToken(r *http.Request) (string, bool) {
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "bearer") {
		return "", false
	}
	value = strings.TrimSpace(value)
	return value, value != ""
}
