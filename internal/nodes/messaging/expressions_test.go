package messaging

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

// recordingServer collects the JSON bodies posted to it.
func recordingServer(t *testing.T) (*httptest.Server, func() []map[string]interface{}) {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []map[string]interface{} {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]interface{}(nil), bodies...)
	}
}

var orderItems = []model.DataItem{
	{JSON: map[string]interface{}{"id": "A-1", "user": "ana"}},
	{JSON: map[string]interface{}{"id": "B-2", "user": "bo"}},
}

func TestSlack_EvaluatesExpressionsPerItem(t *testing.T) {
	srv, bodies := recordingServer(t)
	out, err := NewSlackNode().Execute(orderItems, map[string]interface{}{
		"webhookUrl": srv.URL,
		"text":       "=New order {{ $json.id }}",
		"username":   "={{ $json.user }}",
	})
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "New order A-1", out[0].JSON["text"])
	assert.Equal(t, "New order B-2", out[1].JSON["text"])

	got := bodies()
	require.Len(t, got, 2)
	assert.Equal(t, "New order A-1", got[0]["text"])
	assert.Equal(t, "ana", got[0]["username"])
	assert.Equal(t, "New order B-2", got[1]["text"])
	assert.Equal(t, "bo", got[1]["username"])
}

func TestDiscord_EvaluatesExpressionsPerItem(t *testing.T) {
	srv, bodies := recordingServer(t)
	out, err := NewDiscordNode().Execute(orderItems, map[string]interface{}{
		"webhookUrl": srv.URL,
		"content":    "={{ $json.user }} placed {{ $json.id }}",
	})
	require.NoError(t, err)
	require.Len(t, out, 2)

	got := bodies()
	require.Len(t, got, 2)
	assert.Equal(t, "ana placed A-1", got[0]["content"])
	assert.Equal(t, "bo placed B-2", got[1]["content"])
}

func TestSlack_LiteralTextUnchanged(t *testing.T) {
	srv, bodies := recordingServer(t)
	_, err := NewSlackNode().Execute(orderItems[:1], map[string]interface{}{
		"webhookUrl": srv.URL,
		"text":       "plain text",
	})
	require.NoError(t, err)
	assert.Equal(t, "plain text", bodies()[0]["text"])
}
