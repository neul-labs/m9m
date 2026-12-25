package http

import (
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func TestHTTPRequestNodeTimeoutOption(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(100 * time.Millisecond):
		case <-r.Context().Done():
		}
	}))
	defer server.Close()

	run := func(timeout interface{}) error {
		_, err := NewHTTPRequestNode().Execute(
			[]model.DataItem{{JSON: map[string]interface{}{}}},
			map[string]interface{}{
				"url":                   server.URL,
				"allowInternalRequests": true,
				"options":               map[string]interface{}{"timeout": timeout},
			},
		)
		return err
	}

	assert.ErrorContains(t, run(float64(20)), "deadline exceeded")
	assert.NoError(t, run(float64(5000)))
	assert.ErrorContains(t, run("soon"), "options.timeout must be a number of milliseconds")
}

func TestRequestTimeout(t *testing.T) {
	tests := []struct {
		name    string
		options interface{}
		want    time.Duration
	}{
		{"no options", nil, defaultRequestTimeout},
		{"no timeout", map[string]interface{}{}, defaultRequestTimeout},
		{"longer than the default", map[string]interface{}{"timeout": float64(120000)}, 2 * time.Minute},
		{"integer", map[string]interface{}{"timeout": 50}, 50 * time.Millisecond},
		{"result of an expression", map[string]interface{}{"timeout": int64(50)}, 50 * time.Millisecond},
		{"text", map[string]interface{}{"timeout": "250"}, 250 * time.Millisecond},
		{"zero", map[string]interface{}{"timeout": float64(0)}, defaultRequestTimeout},
		{"negative", map[string]interface{}{"timeout": float64(-1)}, defaultRequestTimeout},
		{"larger than a duration", map[string]interface{}{"timeout": 1e18}, math.MaxInt64},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := requestTimeout(map[string]interface{}{"options": tt.options})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	// A shorter limit on the client would cut a long timeout short.
	assert.Zero(t, NewHTTPRequestNode().client.Timeout)
}
