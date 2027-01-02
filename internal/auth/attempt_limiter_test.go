package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAttemptLimiter_BurstThenRefill(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	l := newAttemptLimiter(3, 10*time.Second)
	l.now = func() time.Time { return clock }

	for i := 0; i < 3; i++ {
		ok, _ := l.allow("10.0.0.1")
		require.True(t, ok, "attempt %d", i+1)
	}
	ok, wait := l.allow("10.0.0.1")
	assert.False(t, ok, "the 4th attempt in the burst is refused")
	assert.Equal(t, 10*time.Second, wait)

	// Other clients have their own budget.
	ok, _ = l.allow("10.0.0.2")
	assert.True(t, ok)

	// One interval later, exactly one more attempt is allowed.
	clock = clock.Add(10 * time.Second)
	ok, _ = l.allow("10.0.0.1")
	assert.True(t, ok)
	ok, _ = l.allow("10.0.0.1")
	assert.False(t, ok)
}

func TestAttemptLimiter_DropsIdleClients(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	l := newAttemptLimiter(2, time.Second)
	l.now = func() time.Time { return clock }

	l.allow("10.0.0.1")
	require.Len(t, l.buckets, 1)

	clock = clock.Add(2 * time.Minute)
	l.allow("10.0.0.2")
	assert.Len(t, l.buckets, 1, "the refilled bucket is dropped")
	_, stale := l.buckets["10.0.0.1"]
	assert.False(t, stale)
}

func newLimitedRouter(t *testing.T, burst int) *mux.Router {
	t.Helper()
	am, _ := setupAuthManager()
	h := NewAuthHandler(am)
	h.SetAttemptLimit(burst, time.Minute)
	router := mux.NewRouter()
	h.RegisterRoutes(router)
	return router
}

func post(router http.Handler, path, remote, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestAuthHandler_LimitsCredentialAttempts(t *testing.T) {
	router := newLimitedRouter(t, 3)
	bad := `{"email":"nobody@example.com","password":"Wr0ng!Password"}`

	for i := 0; i < 3; i++ {
		rec := post(router, PathLogin, "192.0.2.10:40000", bad)
		assert.Equal(t, http.StatusUnauthorized, rec.Code, "attempt %d", i+1)
	}
	rec := post(router, PathLogin, "192.0.2.10:40001", bad)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code, "a new source port is the same client")
	assert.NotEmpty(t, rec.Header().Get("Retry-After"))

	// The budget is shared by the other public credential endpoints.
	rec = post(router, PathRegister, "192.0.2.10:40002", `{}`)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	rec = post(router, PathAcceptInvite, "192.0.2.10:40003", `{}`)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	// A forwarded-for header does not buy a fresh budget.
	req := httptest.NewRequest(http.MethodPost, PathLogin, strings.NewReader(bad))
	req.RemoteAddr = "192.0.2.10:40004"
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	// Another client is unaffected.
	rec = post(router, PathLogin, "192.0.2.11:40000", bad)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestAuthHandler_AttemptLimitCanBeTurnedOff(t *testing.T) {
	router := newLimitedRouter(t, 0)
	bad := `{"email":"nobody@example.com","password":"Wr0ng!Password"}`
	for i := 0; i < 20; i++ {
		rec := post(router, PathLogin, "192.0.2.10:40000", bad)
		require.Equal(t, http.StatusUnauthorized, rec.Code, "attempt %d", i+1)
	}
}
