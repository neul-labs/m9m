package langchain

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// FakeLLM is an httptest server speaking the OpenAI chat-completions and
// Anthropic messages shapes. Each handler gets the decoded request and
// returns the response body. No real provider is ever called.
type FakeLLM struct {
	*httptest.Server
	mu        sync.Mutex
	OpenAI    []map[string]interface{}
	Anthropic []map[string]interface{}
	headers   []http.Header
}

func NewFakeLLM(t *testing.T, onOpenAI, onAnthropic func(req map[string]interface{}) map[string]interface{}) *FakeLLM {
	t.Helper()
	f := &FakeLLM{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.headers = append(f.headers, r.Header.Clone())
		var resp map[string]interface{}
		switch r.URL.Path {
		case "/v1/chat/completions":
			f.OpenAI = append(f.OpenAI, req)
			f.mu.Unlock()
			if onOpenAI == nil {
				http.Error(w, "no openai handler", 500)
				return
			}
			resp = onOpenAI(req)
		case "/v1/messages":
			f.Anthropic = append(f.Anthropic, req)
			f.mu.Unlock()
			if r.Header.Get("x-api-key") == "" || r.Header.Get("anthropic-version") == "" {
				http.Error(w, "missing anthropic headers", 401)
				return
			}
			if onAnthropic == nil {
				http.Error(w, "no anthropic handler", 500)
				return
			}
			resp = onAnthropic(req)
		default:
			f.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(f.Close)
	return f
}

func OpenAIText(text string) map[string]interface{} {
	return map[string]interface{}{
		"id": "chatcmpl-1", "object": "chat.completion", "model": "gpt-4o-mini-2024-07-18",
		"choices": []interface{}{map[string]interface{}{"index": 0, "finish_reason": "stop", "message": map[string]interface{}{"role": "assistant", "content": text}}},
		"usage":   map[string]interface{}{"prompt_tokens": 50, "completion_tokens": 10, "total_tokens": 60, "prompt_tokens_details": map[string]interface{}{"cached_tokens": 32}},
	}
}

func OpenAIToolCalls(calls ...[3]string) map[string]interface{} {
	tc := make([]interface{}, len(calls))
	for i, c := range calls {
		tc[i] = map[string]interface{}{"id": c[0], "type": "function", "function": map[string]interface{}{"name": c[1], "arguments": c[2]}}
	}
	return map[string]interface{}{
		"id": "chatcmpl-2", "object": "chat.completion", "model": "gpt-4o-mini-2024-07-18",
		"choices": []interface{}{map[string]interface{}{"index": 0, "finish_reason": "tool_calls", "message": map[string]interface{}{"role": "assistant", "content": nil, "tool_calls": tc}}},
		"usage":   map[string]interface{}{"prompt_tokens": 40, "completion_tokens": 12},
	}
}

func AnthropicText(text string) map[string]interface{} {
	return map[string]interface{}{
		"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-3-5-haiku-20241022", "stop_reason": "end_turn",
		"content": []interface{}{map[string]interface{}{"type": "text", "text": text}},
		"usage":   map[string]interface{}{"input_tokens": 20, "output_tokens": 15, "cache_read_input_tokens": 7},
	}
}

func AnthropicToolUse(id, name string, input map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"id": "msg_2", "type": "message", "role": "assistant", "model": "claude-3-5-haiku-20241022", "stop_reason": "tool_use",
		"content": []interface{}{
			map[string]interface{}{"type": "text", "text": "Let me calculate."},
			map[string]interface{}{"type": "tool_use", "id": id, "name": name, "input": input},
		},
		"usage": map[string]interface{}{"input_tokens": 30, "output_tokens": 20},
	}
}

// MessagesOf returns the request's messages.
func MessagesOf(req map[string]interface{}) []map[string]interface{} {
	raw, _ := req["messages"].([]interface{})
	out := make([]map[string]interface{}, len(raw))
	for i, m := range raw {
		out[i], _ = m.(map[string]interface{})
	}
	return out
}
