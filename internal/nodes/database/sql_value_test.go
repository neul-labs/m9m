package database

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func TestNormalizeSQLValue(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name  string
		value interface{}
		want  interface{}
	}{
		{"text", []byte("Alice"), "Alice"},
		{"text with other letters", []byte("Zoë"), "Zoë"},
		{"empty text", []byte{}, ""},
		{"exact number", []byte("12345678901234567.89"), "12345678901234567.89"},
		{"binary", []byte{0xff, 0xd8, 0x00}, []byte{0xff, 0xd8, 0x00}},
		{"integer", int64(42), int64(42)},
		{"time", now, now},
		{"null", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, normalizeSQLValue(tt.value))
		})
	}
}

// SQLite returns a BLOB as []byte, like MySQL and PostgreSQL do for text and numbers.
func TestQueryRowsAreReadableJSON(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	defer db.Close()

	params := map[string]interface{}{
		"query": "SELECT CAST('Alice' AS BLOB) AS name, CAST('9.90' AS BLOB) AS price, 3 AS amount, NULL AS note",
	}
	queries := map[string]func(*sql.DB, map[string]interface{}, model.DataItem) (model.DataItem, error){
		"MySQL":    NewMySQLNode().executeQuery,
		"Postgres": NewPostgresNode().executeQuery,
	}
	for name, query := range queries {
		t.Run(name, func(t *testing.T) {
			item, err := query(db, params, model.DataItem{})
			require.NoError(t, err)
			got, err := json.Marshal(item.JSON["rows"])
			require.NoError(t, err)
			assert.JSONEq(t, `[{"name": "Alice", "price": "9.90", "amount": 3, "note": null}]`, string(got))
		})
	}
}
