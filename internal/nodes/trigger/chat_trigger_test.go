package trigger

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func TestChatTriggerWebhookBody(t *testing.T) {
	in := []model.DataItem{{JSON: map[string]interface{}{
		"headers": map[string]interface{}{},
		"body":    map[string]interface{}{"sessionId": "s-1", "action": "sendMessage", "chatInput": "hello"},
		"method":  "POST",
	}}}
	out, err := NewChatTriggerNode().Execute(in, map[string]interface{}{"public": true})
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, map[string]interface{}{"sessionId": "s-1", "action": "sendMessage", "chatInput": "hello"}, out[0].JSON)
}

func TestChatTriggerFlatAliases(t *testing.T) {
	out, err := NewChatTriggerNode().Execute([]model.DataItem{
		{JSON: map[string]interface{}{"message": "hi", "sessionId": "abc"}},
		{JSON: map[string]interface{}{"text": "yo"}},
	}, nil)
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, map[string]interface{}{"sessionId": "abc", "action": "sendMessage", "chatInput": "hi"}, out[0].JSON)
	assert.Equal(t, "yo", out[1].JSON["chatInput"])
	assert.NotEmpty(t, out[1].JSON["sessionId"])
}

func TestChatTriggerNoInput(t *testing.T) {
	out, err := NewChatTriggerNode().Execute(nil, nil)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "", out[0].JSON["chatInput"])
	assert.Equal(t, "sendMessage", out[0].JSON["action"])
	assert.Len(t, out[0].JSON["sessionId"], 36)
}
