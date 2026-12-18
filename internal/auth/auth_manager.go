package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/neul-labs/m9m/internal/ids"
)

// ErrRegistrationClosed is returned by RegisterFirstUser once any user exists.
// From then on accounts are created by an administrator or by invitation.
var ErrRegistrationClosed = errors.New("registration is closed: ask an administrator for an account")

// ErrForbidden is returned when the acting user lacks the required role.
var ErrForbidden = errors.New("insufficient permissions")

// AuthManager handles authentication and user management
type AuthManager struct {
	userStorage    UserStorage
	jwtManager     *JWTManager
	passwordHasher *PasswordHasher
	tokenDuration  time.Duration

	// createMu serializes account creation so that the "first user becomes
	// admin" check and the save happen atomically.
	createMu sync.Mutex
}

// NewAuthManager creates a new authentication manager
func NewAuthManager(userStorage UserStorage, jwtSecretKey string, tokenDuration time.Duration) *AuthManager {
	return &AuthManager{
		userStorage:    userStorage,
		jwtManager:     NewJWTManager(jwtSecretKey, tokenDuration, "m9m"),
		passwordHasher: NewPasswordHasher(),
		tokenDuration:  tokenDuration,
	}
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// SetupRequired reports whether no user exists yet, so the first account can
// still be created through open registration.
func (m *AuthManager) SetupRequired() (bool, error) {
	users, err := m.userStorage.ListUsers()
	if err != nil {
		return false, fmt.Errorf("failed to list users: %w", err)
	}
	return len(users) == 0, nil
}

// Login authenticates a user and returns a JWT token
func (m *AuthManager) Login(credentials *UserCredentials) (string, *User, error) {
	// Validate credentials
	if credentials.Email == "" || credentials.Password == "" {
		return "", nil, errors.New("email and password are required")
	}

	// Get user by email
	user, err := m.userStorage.GetUserByEmail(normalizeEmail(credentials.Email))
	if err != nil {
		log.Printf("Login failed: unknown email")
		return "", nil, errors.New("invalid email or password")
	}

	// Verify password before revealing anything about the account
	if err := m.passwordHasher.VerifyPassword(credentials.Password, user.Password); err != nil {
		log.Printf("Login failed for user %s: invalid password", user.ID)
		return "", nil, errors.New("invalid email or password")
	}

	// Check if user is active
	if !user.Active {
		return "", nil, errors.New("user account is deactivated")
	}

	token, err := m.issueToken(user)
	if err != nil {
		return "", nil, err
	}

	log.Printf("User logged in: %s", user.ID)

	return token, user.Sanitize(), nil
}

// issueToken signs a JWT for user and records the session that makes it valid.
func (m *AuthManager) issueToken(user *User) (string, error) {
	token, err := m.jwtManager.GenerateToken(user)
	if err != nil {
		return "", fmt.Errorf("failed to generate token: %w", err)
	}

	now := time.Now()
	session := &Session{
		ID:        ids.New("sess"),
		UserID:    user.ID,
		Token:     token,
		ExpiresAt: now.Add(m.tokenDuration),
		CreatedAt: now,
		LastUsed:  now,
	}
	if err := m.userStorage.SaveSession(session); err != nil {
		return "", fmt.Errorf("failed to save session: %w", err)
	}

	return token, nil
}

// Register creates a new user account. The first account becomes an admin and
// later accounts become members. It does not check who is asking: HTTP
// handlers use RegisterFirstUser or CreateUser instead.
func (m *AuthManager) Register(registration *UserRegistration) (*User, error) {
	return m.createUser(registration, "", false)
}

// RegisterFirstUser creates the first account, as an admin. It returns
// ErrRegistrationClosed once any user exists.
func (m *AuthManager) RegisterFirstUser(registration *UserRegistration) (*User, error) {
	return m.createUser(registration, string(RoleAdmin), true)
}

// RegisterFirstUserAndLogin creates the first account and returns a token for it.
func (m *AuthManager) RegisterFirstUserAndLogin(registration *UserRegistration) (string, *User, error) {
	user, err := m.RegisterFirstUser(registration)
	if err != nil {
		return "", nil, err
	}
	stored, err := m.userStorage.GetUser(user.ID)
	if err != nil {
		return "", nil, fmt.Errorf("failed to load new user: %w", err)
	}
	token, err := m.issueToken(stored)
	if err != nil {
		return "", nil, err
	}
	return token, user, nil
}

// CreateUser creates an account with the given role on behalf of an admin.
// An empty role means member.
func (m *AuthManager) CreateUser(registration *UserRegistration, role string, actingUserID string) (*User, error) {
	if err := m.requireAdmin(actingUserID); err != nil {
		return nil, err
	}
	if role == "" {
		role = string(RoleMember)
	}
	if !UserRole(role).IsValid() {
		return nil, fmt.Errorf("invalid role: %s", role)
	}
	return m.createUser(registration, role, false)
}

// createUser validates and saves a new account. With role "" the first user
// becomes admin and later users members. With firstOnly it fails once any user
// exists.
func (m *AuthManager) createUser(registration *UserRegistration, role string, firstOnly bool) (*User, error) {
	email := normalizeEmail(registration.Email)

	if err := ValidateEmail(email); err != nil {
		return nil, fmt.Errorf("invalid email: %w", err)
	}
	if err := ValidatePassword(registration.Password); err != nil {
		return nil, fmt.Errorf("invalid password: %w", err)
	}

	// Hash outside the lock: bcrypt is deliberately slow.
	hashedPassword, err := m.passwordHasher.HashPassword(registration.Password)
	if err != nil {
		return nil, fmt.Errorf("failed to hash password: %w", err)
	}

	m.createMu.Lock()
	defer m.createMu.Unlock()

	users, err := m.userStorage.ListUsers()
	if err != nil {
		return nil, fmt.Errorf("failed to list users: %w", err)
	}
	if firstOnly && len(users) > 0 {
		return nil, ErrRegistrationClosed
	}

	if _, err := m.userStorage.GetUserByEmail(email); err == nil {
		return nil, fmt.Errorf("user with email %s already exists", email)
	}

	if role == "" {
		role = string(RoleMember)
		if len(users) == 0 {
			role = string(RoleAdmin)
		}
	}

	now := time.Now()
	user := &User{
		ID:        ids.New("user"),
		Email:     email,
		Password:  hashedPassword,
		FirstName: registration.FirstName,
		LastName:  registration.LastName,
		Role:      role,
		Active:    true,
		CreatedAt: now,
		UpdatedAt: now,
	}

	if err := m.userStorage.SaveUser(user); err != nil {
		return nil, fmt.Errorf("failed to save user: %w", err)
	}

	log.Printf("User created: %s - role: %s", user.ID, user.Role)

	return user.Sanitize(), nil
}

// requireAdmin returns ErrForbidden unless userID is an active admin.
func (m *AuthManager) requireAdmin(userID string) error {
	user, err := m.userStorage.GetUser(userID)
	if err != nil || !user.Active || user.Role != string(RoleAdmin) {
		return ErrForbidden
	}
	return nil
}

// ValidateToken validates a JWT token and returns the claims. The token must
// belong to a live session (not logged out) of an active user.
func (m *AuthManager) ValidateToken(tokenString string) (*JWTClaims, error) {
	claims, err := m.jwtManager.ValidateToken(tokenString)
	if err != nil {
		return nil, err
	}

	if _, err := m.userStorage.GetSession(tokenString); err != nil {
		return nil, errors.New("session expired or logged out")
	}

	// Verify user still exists and is active
	user, err := m.userStorage.GetUser(claims.UserID)
	if err != nil {
		return nil, errors.New("user not found")
	}

	if !user.Active {
		return nil, errors.New("user account is deactivated")
	}

	return claims, nil
}

// Logout invalidates a user session
func (m *AuthManager) Logout(token string) error {
	return m.userStorage.DeleteSession(token)
}

// GetCurrentUser returns the current user from a token
func (m *AuthManager) GetCurrentUser(token string) (*User, error) {
	claims, err := m.ValidateToken(token)
	if err != nil {
		return nil, err
	}

	user, err := m.userStorage.GetUser(claims.UserID)
	if err != nil {
		return nil, err
	}

	return user.Sanitize(), nil
}

// GetUser returns a sanitized user by ID.
func (m *AuthManager) GetUser(id string) (*User, error) {
	user, err := m.userStorage.GetUser(id)
	if err != nil {
		return nil, err
	}
	return user.Sanitize(), nil
}

// ListUsers returns all users, sanitized, on behalf of an admin.
func (m *AuthManager) ListUsers(actingUserID string) ([]*User, error) {
	if err := m.requireAdmin(actingUserID); err != nil {
		return nil, err
	}
	users, err := m.userStorage.ListUsers()
	if err != nil {
		return nil, err
	}
	sanitized := make([]*User, len(users))
	for i, u := range users {
		sanitized[i] = u.Sanitize()
	}
	return sanitized, nil
}

// UpdateUser updates user information
func (m *AuthManager) UpdateUser(userID string, update *UserUpdate, actingUserID string) error {
	// Get acting user to check permissions
	actingUser, err := m.userStorage.GetUser(actingUserID)
	if err != nil {
		return errors.New("unauthorized")
	}

	// Check permissions
	if userID != actingUserID && actingUser.Role != string(RoleAdmin) {
		return errors.New("insufficient permissions")
	}

	// Only admins can change roles or activate and deactivate accounts
	if update.Role != nil && actingUser.Role != string(RoleAdmin) {
		return errors.New("only administrators can change user roles")
	}
	if update.Active != nil && actingUser.Role != string(RoleAdmin) {
		return errors.New("only administrators can activate or deactivate users")
	}
	if update.Role != nil && !UserRole(*update.Role).IsValid() {
		return fmt.Errorf("invalid role: %s", *update.Role)
	}

	if update.Email != nil {
		email := normalizeEmail(*update.Email)
		if err := ValidateEmail(email); err != nil {
			return fmt.Errorf("invalid email: %w", err)
		}
		if existing, err := m.userStorage.GetUserByEmail(email); err == nil && existing.ID != userID {
			return fmt.Errorf("user with email %s already exists", email)
		}
		update.Email = &email
	}

	// If changing password, hash it
	if update.Password != nil {
		if err := ValidatePassword(*update.Password); err != nil {
			return fmt.Errorf("invalid password: %w", err)
		}

		hashedPassword, err := m.passwordHasher.HashPassword(*update.Password)
		if err != nil {
			return fmt.Errorf("failed to hash password: %w", err)
		}
		update.Password = &hashedPassword
	}

	return m.userStorage.UpdateUser(userID, update)
}

// ChangePassword sets a new password after checking the current one, and ends
// the user's other sessions.
func (m *AuthManager) ChangePassword(userID, currentPassword, newPassword string) error {
	user, err := m.userStorage.GetUser(userID)
	if err != nil {
		return errors.New("unauthorized")
	}
	if err := m.passwordHasher.VerifyPassword(currentPassword, user.Password); err != nil {
		return errors.New("current password is incorrect")
	}
	if err := ValidatePassword(newPassword); err != nil {
		return fmt.Errorf("invalid password: %w", err)
	}
	hashed, err := m.passwordHasher.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}
	if err := m.userStorage.UpdateUser(userID, &UserUpdate{Password: &hashed}); err != nil {
		return err
	}
	if err := m.userStorage.DeleteUserSessions(userID); err != nil {
		log.Printf("Warning: failed to end sessions after password change: %v", err)
	}
	return nil
}

// DeleteUser deletes a user account
func (m *AuthManager) DeleteUser(userID string, actingUserID string) error {
	// Only admins can delete users
	actingUser, err := m.userStorage.GetUser(actingUserID)
	if err != nil {
		return errors.New("unauthorized")
	}

	if actingUser.Role != string(RoleAdmin) {
		return errors.New("only administrators can delete users")
	}

	// Cannot delete self
	if userID == actingUserID {
		return errors.New("cannot delete your own account")
	}

	// Delete user sessions
	if err := m.userStorage.DeleteUserSessions(userID); err != nil {
		log.Printf("Warning: failed to delete user sessions: %v", err)
	}

	return m.userStorage.DeleteUser(userID)
}

// hashAPIKey returns the stored form of an API key. API keys are 256 random
// bits, so a fast hash is enough and keeps per-request checks cheap.
func hashAPIKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// CreateAPIKey creates a new API key for a user
func (m *AuthManager) CreateAPIKey(userID, name string, expiresAt *time.Time) (*APIKey, string, error) {
	// Generate API key
	key, prefix, err := GenerateAPIKey()
	if err != nil {
		return nil, "", fmt.Errorf("failed to generate API key: %w", err)
	}

	now := time.Now()
	apiKey := &APIKey{
		ID:        ids.New("apik"),
		UserID:    userID,
		Name:      name,
		Key:       hashAPIKey(key),
		Prefix:    prefix,
		ExpiresAt: expiresAt,
		Active:    true,
		CreatedAt: now,
		UpdatedAt: now,
	}

	if err := m.userStorage.SaveAPIKey(apiKey); err != nil {
		return nil, "", fmt.Errorf("failed to save API key: %w", err)
	}

	log.Printf("API key created for user %s: %s (%s)", userID, name, prefix)

	// Return the plain key (only shown once)
	return apiKey, key, nil
}

// ListAPIKeys returns the user's API keys without their hashes.
func (m *AuthManager) ListAPIKeys(userID string) ([]*APIKey, error) {
	keys, err := m.userStorage.ListUserAPIKeys(userID)
	if err != nil {
		return nil, err
	}
	out := make([]*APIKey, 0, len(keys))
	for _, k := range keys {
		out = append(out, k.Sanitize())
	}
	return out, nil
}

// DeleteAPIKey deletes one of the acting user's API keys.
func (m *AuthManager) DeleteAPIKey(keyID, actingUserID string) error {
	keys, err := m.userStorage.ListUserAPIKeys(actingUserID)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if k.ID == keyID {
			return m.userStorage.DeleteAPIKey(keyID)
		}
	}
	return fmt.Errorf("API key not found: %s", keyID)
}

// ValidateAPIKey validates an API key and returns the user
func (m *AuthManager) ValidateAPIKey(key string) (*User, error) {
	// Get API key by prefix (first 8 chars)
	if len(key) < 8 {
		return nil, errors.New("invalid API key format")
	}

	apiKey, err := m.userStorage.GetAPIKeyByPrefix(key[:8])
	if err != nil {
		return nil, errors.New("invalid API key")
	}

	// Verify key
	if subtle.ConstantTimeCompare([]byte(hashAPIKey(key)), []byte(apiKey.Key)) != 1 {
		return nil, errors.New("invalid API key")
	}

	// Check if active
	if !apiKey.Active {
		return nil, errors.New("API key is inactive")
	}

	// Check expiration
	if apiKey.ExpiresAt != nil && time.Now().After(*apiKey.ExpiresAt) {
		return nil, errors.New("API key expired")
	}

	// Get user
	user, err := m.userStorage.GetUser(apiKey.UserID)
	if err != nil {
		return nil, errors.New("user not found")
	}

	if !user.Active {
		return nil, errors.New("user account is deactivated")
	}

	// Update last used timestamp
	now := time.Now()
	apiKey.LastUsed = &now
	if err := m.userStorage.SaveAPIKey(apiKey); err != nil {
		log.Printf("Warning: failed to update API key last used: %v", err)
	}

	return user.Sanitize(), nil
}

// InviteUser creates an invitation token for a new user. Only admins can invite.
func (m *AuthManager) InviteUser(email, role, invitedBy string) (*InviteToken, error) {
	if err := m.requireAdmin(invitedBy); err != nil {
		return nil, err
	}

	email = normalizeEmail(email)

	// Validate email
	if err := ValidateEmail(email); err != nil {
		return nil, fmt.Errorf("invalid email: %w", err)
	}

	// Validate role
	if !UserRole(role).IsValid() {
		return nil, fmt.Errorf("invalid role: %s", role)
	}

	// Check if user already exists
	if _, err := m.userStorage.GetUserByEmail(email); err == nil {
		return nil, fmt.Errorf("user with email %s already exists", email)
	}

	// Generate token
	token, err := GenerateRandomToken(32)
	if err != nil {
		return nil, fmt.Errorf("failed to generate invite token: %w", err)
	}

	invite := &InviteToken{
		ID:        ids.New("inv"),
		Email:     email,
		Token:     token,
		Role:      role,
		InvitedBy: invitedBy,
		ExpiresAt: time.Now().Add(7 * 24 * time.Hour), // 7 days
		CreatedAt: time.Now(),
	}

	if err := m.userStorage.SaveInviteToken(invite); err != nil {
		return nil, fmt.Errorf("failed to save invite token: %w", err)
	}

	log.Printf("User invited (role: %s, by: %s)", role, invitedBy)

	return invite, nil
}

// AcceptInvite accepts an invitation and creates a user account
func (m *AuthManager) AcceptInvite(token, password string) (*User, error) {
	invalid := errors.New("invalid or expired invitation")

	invite, err := m.userStorage.GetInviteToken(token)
	if err != nil {
		return nil, invalid
	}
	if invite.UsedAt != nil || time.Now().After(invite.ExpiresAt) {
		return nil, invalid
	}
	if !UserRole(invite.Role).IsValid() {
		return nil, invalid
	}

	user, err := m.createUser(&UserRegistration{Email: invite.Email, Password: password}, invite.Role, false)
	if err != nil {
		return nil, err
	}

	// Mark invite as used
	now := time.Now()
	invite.UsedAt = &now
	if err := m.userStorage.SaveInviteToken(invite); err != nil {
		log.Printf("Warning: failed to update invite token: %v", err)
	}

	return user, nil
}
