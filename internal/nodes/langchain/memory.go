package langchain

import (
	"fmt"
	"sync"

	"github.com/neul-labs/m9m/internal/connections"
)

// Memory keeps chat history for a root node.
type Memory interface {
	Load() []Message
	Save(user, assistant string)
}

// windowStore is the process-wide store behind memoryBufferWindow, keyed
// by workflow and session, as n8n's in-memory "Window Buffer Memory" is.
var windowStore = struct {
	sync.Mutex
	sessions map[string][]Message
}{sessions: map[string][]Message{}}

// ResetMemory clears all window-buffer chat histories.
func ResetMemory() {
	windowStore.Lock()
	windowStore.sessions = map[string][]Message{}
	windowStore.Unlock()
}

type windowMemory struct {
	key    string
	window int // exchanges (user+assistant pairs) to keep
}

func (m *windowMemory) Load() []Message {
	windowStore.Lock()
	defer windowStore.Unlock()
	h := windowStore.sessions[m.key]
	if limit := 2 * m.window; len(h) > limit {
		h = h[len(h)-limit:]
	}
	return append([]Message(nil), h...)
}

func (m *windowMemory) Save(user, assistant string) {
	windowStore.Lock()
	defer windowStore.Unlock()
	h := append(windowStore.sessions[m.key], Message{Role: "user", Content: user}, Message{Role: "assistant", Content: assistant})
	// Keep a bounded tail so long-lived sessions do not grow forever.
	if max := 2 * (m.window + 50); len(h) > max {
		h = h[len(h)-max:]
	}
	windowStore.sessions[m.key] = h
}

// memory returns the root's connected memory, or nil.
func (r *rootContext) memory() (Memory, error) {
	mems := r.ofType("ai_memory")
	if len(mems) == 0 {
		return nil, nil
	}
	sub := mems[0]
	switch shortType(sub.Node.Type) {
	case "memoryBufferWindow":
	default:
		return nil, fmt.Errorf("%s: memory %s is not supported by m9m yet (use Window Buffer Memory)", sub.Node.Name, sub.Node.Type)
	}
	p, err := r.params(sub)
	if err != nil {
		return nil, err
	}
	session := sessionKey(sub, p, r)
	if session == "" {
		return nil, fmt.Errorf("%s: no session ID (expected $json.sessionId from a Chat Trigger, or set a custom key)", sub.Node.Name)
	}
	window := 5
	if v, ok := number(p["contextWindowLength"]); ok && v > 0 {
		window = int(v)
	}
	return &windowMemory{key: r.workflowID() + "\x00" + session, window: window}, nil
}

// sessionKey follows memoryBufferWindow's versions: sessionIdType
// "fromInput" (v1.2+, default) reads $json.sessionId; "customKey" (and v1.0/1.1)
// uses the sessionKey parameter.
func sessionKey(sub connections.SubNode, p map[string]interface{}, r *rootContext) string {
	typ := str(p, "sessionIdType", "")
	if typ == "" && sub.Node.TypeVersion < 1.2 {
		typ = "customKey"
	}
	if typ == "customKey" {
		if k := str(p, "sessionKey", ""); k != "" {
			return k
		}
		if sub.Node.TypeVersion < 1.2 {
			return "chat_history"
		}
	}
	if r.index < len(r.items) {
		if s, ok := r.items[r.index].JSON["sessionId"].(string); ok {
			return s
		}
	}
	return ""
}
