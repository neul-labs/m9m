package base

import (
	"context"
	"sync"
)

// WebhookResponse is the HTTP response a Respond to Webhook node asks the
// webhook handler to send.
type WebhookResponse struct {
	StatusCode int
	Headers    map[string]string
	Body       []byte
}

// WebhookResponder carries the response from a Respond to Webhook node back
// to the webhook HTTP handler that started the execution. It is safe for
// concurrent use. The zero value is ready to use.
type WebhookResponder struct {
	mu   sync.Mutex
	resp WebhookResponse
	set  bool
}

// Set records resp. A later call replaces an earlier one.
func (r *WebhookResponder) Set(resp WebhookResponse) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resp = resp
	r.set = true
}

// Get returns the recorded response and whether one was set.
func (r *WebhookResponder) Get() (WebhookResponse, bool) {
	if r == nil {
		return WebhookResponse{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resp, r.set
}

type webhookResponderKey struct{}

// WithWebhookResponder returns a copy of ctx that carries r.
func WithWebhookResponder(ctx context.Context, r *WebhookResponder) context.Context {
	return context.WithValue(ctx, webhookResponderKey{}, r)
}

// WebhookResponderFrom returns the responder carried by ctx, or nil.
func WebhookResponderFrom(ctx context.Context) *WebhookResponder {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(webhookResponderKey{}).(*WebhookResponder)
	return r
}
