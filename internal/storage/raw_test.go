package storage

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testRawStorage checks the key-value operations the user store relies on.
func testRawStorage(t *testing.T, s WorkflowStorage, prefix string) {
	t.Helper()

	k := func(name string) string { return prefix + name }

	require.NoError(t, s.SaveRaw(k("user:1"), []byte("one")))
	require.NoError(t, s.SaveRaw(k("user:2"), []byte("two")))
	require.NoError(t, s.SaveRaw(k("user_email:a"), []byte("1")))
	require.NoError(t, s.SaveRaw(k("user:1"), []byte("uno")), "saving again overwrites")

	got, err := s.GetRaw(k("user:1"))
	require.NoError(t, err)
	assert.Equal(t, "uno", string(got))

	keys, err := s.ListKeys(k("user:"))
	require.NoError(t, err)
	sort.Strings(keys)
	assert.Equal(t, []string{k("user:1"), k("user:2")}, keys)

	require.NoError(t, s.DeleteRaw(k("user:2")))
	_, err = s.GetRaw(k("user:2"))
	assert.Error(t, err)

	for _, key := range []string{k("user:1"), k("user_email:a")} {
		require.NoError(t, s.DeleteRaw(key))
	}
}

func TestSQLiteStorage_Raw(t *testing.T) {
	s, err := NewSQLiteStorage(filepath.Join(t.TempDir(), "raw.db"))
	require.NoError(t, err)
	defer s.Close()

	testRawStorage(t, s, "")
}

// TestPostgresStorage_Raw runs when the CI PostgreSQL service is configured.
func TestPostgresStorage_Raw(t *testing.T) {
	host := os.Getenv("M9M_DB_POSTGRES_HOST")
	if host == "" {
		t.Skip("M9M_DB_POSTGRES_HOST not set")
	}
	port := os.Getenv("M9M_DB_POSTGRES_PORT")
	if port == "" {
		port = "5432"
	}
	dsn := (&url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(os.Getenv("M9M_DB_POSTGRES_USER"), os.Getenv("M9M_DB_POSTGRES_PASSWORD")),
		Host:     host + ":" + port,
		Path:     os.Getenv("M9M_DB_POSTGRES_DATABASE"),
		RawQuery: "sslmode=disable",
	}).String()

	s, err := NewPostgresStorage(dsn)
	require.NoError(t, err)
	defer s.Close()

	testRawStorage(t, s, fmt.Sprintf("rawtest-%d-", os.Getpid()))
}
