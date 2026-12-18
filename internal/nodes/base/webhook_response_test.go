package base

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWebhookResponder(t *testing.T) {
	assert.Nil(t, WebhookResponderFrom(context.Background()))
	r := &WebhookResponder{}
	_, ok := r.Get()
	assert.False(t, ok)
	ctx := WithWebhookResponder(context.Background(), r)
	WebhookResponderFrom(ctx).Set(WebhookResponse{StatusCode: 201, Body: []byte("hi")})
	got, ok := r.Get()
	assert.True(t, ok)
	assert.Equal(t, 201, got.StatusCode)
	assert.Equal(t, "hi", string(got.Body))
}

func TestCredential(t *testing.T) {
	p := map[string]interface{}{"telegramApi_accessToken": "t1"}
	assert.Equal(t, "t1", Credential(p, "telegramApi")["accessToken"])
	p = map[string]interface{}{"credentials": map[string]interface{}{"telegramApi": map[string]interface{}{"accessToken": "t2"}}}
	assert.Equal(t, "t2", Credential(p, "telegramApi")["accessToken"])
	p = map[string]interface{}{"credentials": map[string]interface{}{"accessToken": "t3"}}
	assert.Equal(t, "t3", Credential(p, "telegramApi")["accessToken"])
	assert.Nil(t, Credential(map[string]interface{}{}, "x"))
	assert.Equal(t, "http://a", ServiceBaseURL(map[string]string{"baseUrl": "http://a/"}, "", "http://d"))
	assert.Equal(t, "http://d", ServiceBaseURL(nil, "M9M_TEST_UNSET_BASE_URL", "http://d"))
}
