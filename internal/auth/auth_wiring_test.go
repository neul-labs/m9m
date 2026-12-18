package auth

import (
	"errors"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/storage"
)

const testSecret = "test-secret-key-for-jwt-at-least-32-chars"

func newSQLiteAuthManager(t *testing.T, path string) (*AuthManager, storage.WorkflowStorage) {
	t.Helper()
	store, err := storage.NewSQLiteStorage(path)
	require.NoError(t, err)
	return NewAuthManager(NewPersistentUserStorage(store), testSecret, time.Hour), store
}

func TestPersistentStorage_SurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m9m.db")

	am, store := newSQLiteAuthManager(t, path)
	_, err := am.RegisterFirstUser(&UserRegistration{Email: "admin@example.com", Password: validPassword})
	require.NoError(t, err)
	token, _, err := am.Login(&UserCredentials{Email: "admin@example.com", Password: validPassword})
	require.NoError(t, err)
	user, err := am.GetCurrentUser(token)
	require.NoError(t, err)
	_, plainKey, err := am.CreateAPIKey(user.ID, "ci", nil)
	require.NoError(t, err)
	require.NoError(t, store.Close())

	// Same database and secret: users, sessions and keys carry over.
	am, store = newSQLiteAuthManager(t, path)
	defer store.Close()

	_, _, err = am.Login(&UserCredentials{Email: "admin@example.com", Password: validPassword})
	require.NoError(t, err, "the password hash must be persisted")

	got, err := am.GetCurrentUser(token)
	require.NoError(t, err, "tokens survive a restart")
	assert.Equal(t, user.ID, got.ID)
	assert.Empty(t, got.Password)

	keyUser, err := am.ValidateAPIKey(plainKey)
	require.NoError(t, err, "API keys survive a restart")
	assert.Equal(t, user.ID, keyUser.ID)
	assert.Empty(t, keyUser.Password, "ValidateAPIKey returns a sanitized user")

	_, err = am.RegisterFirstUser(&UserRegistration{Email: "late@example.com", Password: validPassword})
	assert.ErrorIs(t, err, ErrRegistrationClosed)
}

func TestPersistentStorage_APIKeys(t *testing.T) {
	am, store := newSQLiteAuthManager(t, filepath.Join(t.TempDir(), "m9m.db"))
	defer store.Close()

	alice, err := am.Register(&UserRegistration{Email: "alice@example.com", Password: validPassword})
	require.NoError(t, err)
	bob, err := am.Register(&UserRegistration{Email: "bob@example.com", Password: validPassword})
	require.NoError(t, err)

	key, plain, err := am.CreateAPIKey(alice.ID, "alice-key", nil)
	require.NoError(t, err)
	assert.NotEqual(t, plain, key.Key, "only the hash is stored")

	keys, err := am.ListAPIKeys(alice.ID)
	require.NoError(t, err)
	require.Len(t, keys, 1)
	assert.Empty(t, keys[0].Key, "listed keys carry no hash")

	keys, err = am.ListAPIKeys(bob.ID)
	require.NoError(t, err)
	assert.Empty(t, keys)

	assert.Error(t, am.DeleteAPIKey(key.ID, bob.ID), "users cannot delete other users' keys")
	_, err = am.ValidateAPIKey(plain)
	require.NoError(t, err)

	require.NoError(t, am.DeleteAPIKey(key.ID, alice.ID))
	_, err = am.ValidateAPIKey(plain)
	assert.Error(t, err)

	past := time.Now().Add(-time.Minute)
	_, expired, err := am.CreateAPIKey(alice.ID, "old", &past)
	require.NoError(t, err)
	_, err = am.ValidateAPIKey(expired)
	assert.Error(t, err)
}

func TestRegisterFirstUser_OnlyOnce(t *testing.T) {
	manager, _ := setupAuthManager()

	setup, err := manager.SetupRequired()
	require.NoError(t, err)
	assert.True(t, setup)

	user, err := manager.RegisterFirstUser(&UserRegistration{Email: "first@example.com", Password: validPassword})
	require.NoError(t, err)
	assert.Equal(t, string(RoleAdmin), user.Role)

	setup, err = manager.SetupRequired()
	require.NoError(t, err)
	assert.False(t, setup)

	_, err = manager.RegisterFirstUser(&UserRegistration{Email: "second@example.com", Password: validPassword})
	assert.ErrorIs(t, err, ErrRegistrationClosed)
}

func TestRegisterFirstUser_Concurrent(t *testing.T) {
	manager, _ := setupAuthManager()

	const n = 4
	var wg sync.WaitGroup
	results := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = manager.RegisterFirstUser(&UserRegistration{
				Email:    string(rune('a'+i)) + "@example.com",
				Password: validPassword,
			})
		}(i)
	}
	wg.Wait()

	succeeded := 0
	for _, err := range results {
		if err == nil {
			succeeded++
		} else {
			assert.ErrorIs(t, err, ErrRegistrationClosed)
		}
	}
	assert.Equal(t, 1, succeeded, "exactly one first user")
}

func TestCreateUser_AdminOnly(t *testing.T) {
	manager, _ := setupAuthManager()
	admin := registerTestUser(t, manager, "admin@example.com")
	member := registerTestUser(t, manager, "member@example.com")

	_, err := manager.CreateUser(&UserRegistration{Email: "new@example.com", Password: validPassword}, "", member.ID)
	assert.ErrorIs(t, err, ErrForbidden)

	created, err := manager.CreateUser(&UserRegistration{Email: "viewer@example.com", Password: validPassword}, string(RoleViewer), admin.ID)
	require.NoError(t, err)
	assert.Equal(t, string(RoleViewer), created.Role)

	_, err = manager.CreateUser(&UserRegistration{Email: "bad@example.com", Password: validPassword}, "root", admin.ID)
	assert.Error(t, err)
}

func TestInvites(t *testing.T) {
	manager, userStorage := setupAuthManager()
	admin := registerTestUser(t, manager, "admin@example.com")
	member := registerTestUser(t, manager, "member@example.com")

	_, err := manager.InviteUser("x@example.com", string(RoleAdmin), member.ID)
	assert.ErrorIs(t, err, ErrForbidden, "members cannot invite")

	invite, err := manager.InviteUser("new@example.com", string(RoleViewer), admin.ID)
	require.NoError(t, err)
	user, err := manager.AcceptInvite(invite.Token, validPassword)
	require.NoError(t, err)
	assert.Equal(t, string(RoleViewer), user.Role)

	_, err = manager.AcceptInvite(invite.Token, validPassword)
	assert.Error(t, err, "invites are single-use")

	expired, err := manager.InviteUser("late@example.com", string(RoleMember), admin.ID)
	require.NoError(t, err)
	expired.ExpiresAt = time.Now().Add(-time.Minute)
	require.NoError(t, userStorage.SaveInviteToken(expired))
	_, err = manager.AcceptInvite(expired.Token, validPassword)
	assert.Error(t, err)
}

func TestInvites_PersistentStorageChecksExpiryAndUse(t *testing.T) {
	am, store := newSQLiteAuthManager(t, filepath.Join(t.TempDir(), "m9m.db"))
	defer store.Close()
	admin, err := am.RegisterFirstUser(&UserRegistration{Email: "admin@example.com", Password: validPassword})
	require.NoError(t, err)

	invite, err := am.InviteUser("new@example.com", string(RoleMember), admin.ID)
	require.NoError(t, err)
	_, err = am.AcceptInvite(invite.Token, validPassword)
	require.NoError(t, err)
	_, err = am.AcceptInvite(invite.Token, validPassword)
	assert.Error(t, err)

	expired, err := am.InviteUser("late@example.com", string(RoleMember), admin.ID)
	require.NoError(t, err)
	expired.ExpiresAt = time.Now().Add(-time.Minute)
	require.NoError(t, am.userStorage.SaveInviteToken(expired))
	_, err = am.AcceptInvite(expired.Token, validPassword)
	assert.Error(t, err)
}

func TestChangePassword(t *testing.T) {
	manager, _ := setupAuthManager()
	user := registerTestUser(t, manager, "user@example.com")
	token, _, err := manager.Login(&UserCredentials{Email: "user@example.com", Password: validPassword})
	require.NoError(t, err)

	const newPassword = "N3w!Passw0rd"
	assert.Error(t, manager.ChangePassword(user.ID, "Wr0ng!Pass", newPassword))
	assert.Error(t, manager.ChangePassword(user.ID, validPassword, "weak"))

	require.NoError(t, manager.ChangePassword(user.ID, validPassword, newPassword))
	_, err = manager.GetCurrentUser(token)
	assert.Error(t, err, "changing the password ends existing sessions")

	_, _, err = manager.Login(&UserCredentials{Email: "user@example.com", Password: validPassword})
	assert.Error(t, err)
	_, _, err = manager.Login(&UserCredentials{Email: "user@example.com", Password: newPassword})
	assert.NoError(t, err)
}

func TestUpdateUser_OnlyAdminsChangeActive(t *testing.T) {
	manager, _ := setupAuthManager()
	admin := registerTestUser(t, manager, "admin@example.com")
	member := registerTestUser(t, manager, "member@example.com")

	inactive := false
	assert.Error(t, manager.UpdateUser(member.ID, &UserUpdate{Active: &inactive}, member.ID))
	assert.NoError(t, manager.UpdateUser(member.ID, &UserUpdate{Active: &inactive}, admin.ID))

	taken := "admin@example.com"
	assert.Error(t, manager.UpdateUser(member.ID, &UserUpdate{Email: &taken}, admin.ID), "emails stay unique")
}

func TestLogout_InvalidatesToken(t *testing.T) {
	manager, _ := setupAuthManager()
	registerTestUser(t, manager, "user@example.com")
	token, _, err := manager.Login(&UserCredentials{Email: "user@example.com", Password: validPassword})
	require.NoError(t, err)

	_, err = manager.ValidateToken(token)
	require.NoError(t, err)
	require.NoError(t, manager.Logout(token))
	_, err = manager.ValidateToken(token)
	assert.Error(t, err)
}

func TestAuthenticateRequest(t *testing.T) {
	manager, _ := setupAuthManager()
	user := registerTestUser(t, manager, "user@example.com")
	token, _, err := manager.Login(&UserCredentials{Email: "user@example.com", Password: validPassword})
	require.NoError(t, err)
	_, key, err := manager.CreateAPIKey(user.ID, "k", nil)
	require.NoError(t, err)

	tests := []struct {
		name       string
		url        string
		headers    map[string]string
		allowQuery bool
		method     string
		wantErr    bool
	}{
		{name: "nothing", url: "/", wantErr: true},
		{name: "bearer JWT", url: "/", headers: map[string]string{"Authorization": "Bearer " + token}, method: MethodJWT},
		{name: "lowercase bearer", url: "/", headers: map[string]string{"Authorization": "bearer " + token}, method: MethodJWT},
		{name: "bearer API key", url: "/", headers: map[string]string{"Authorization": "Bearer " + key}, method: MethodAPIKey},
		{name: "Api-Key scheme", url: "/", headers: map[string]string{"Authorization": "Api-Key " + key}, method: MethodAPIKey},
		{name: "X-API-Key", url: "/", headers: map[string]string{"X-API-Key": key}, method: MethodAPIKey},
		{name: "bad bearer", url: "/", headers: map[string]string{"Authorization": "Bearer nope-nope-nope"}, wantErr: true},
		{name: "basic auth ignored", url: "/", headers: map[string]string{"Authorization": "Basic dXNlcjpwYXNz"}, wantErr: true},
		{name: "query token refused by default", url: "/?token=" + token, wantErr: true},
		{name: "query token when allowed", url: "/?token=" + token, allowQuery: true, method: MethodJWT},
		{name: "query API key never accepted", url: "/?token=" + key, allowQuery: true, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", tt.url, nil)
			for k, v := range tt.headers {
				r.Header.Set(k, v)
			}
			got, method, err := manager.AuthenticateRequest(r, tt.allowQuery)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, user.ID, got.ID)
			assert.Equal(t, tt.method, method)
			assert.Empty(t, got.Password)
		})
	}

	_, _, err = manager.AuthenticateRequest(httptest.NewRequest("GET", "/", nil), false)
	assert.True(t, errors.Is(err, ErrNoCredentials))
}
