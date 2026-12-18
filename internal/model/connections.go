package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ConnectionTypeMain is the connection type that carries items.
const ConnectionTypeMain = "main"

// n8n's LangChain connection types. A sub-node (chat model, memory, tool,
// ...) points at its root node along one of these.
const (
	ConnectionTypeAILanguageModel = "ai_languageModel"
	ConnectionTypeAIMemory        = "ai_memory"
	ConnectionTypeAITool          = "ai_tool"
	ConnectionTypeAIOutputParser  = "ai_outputParser"
	ConnectionTypeAIEmbedding     = "ai_embedding"
	ConnectionTypeAIDocument      = "ai_document"
	ConnectionTypeAITextSplitter  = "ai_textSplitter"
	ConnectionTypeAIVectorStore   = "ai_vectorStore"
	ConnectionTypeAIRetriever     = "ai_retriever"
	ConnectionTypeAIChain         = "ai_chain"
	ConnectionTypeAIAgent         = "ai_agent"
)

// IsAIConnectionType reports whether t is one of n8n's sub-node connection
// types (anything prefixed "ai_").
func IsAIConnectionType(t string) bool {
	return strings.HasPrefix(t, "ai_")
}

// ByType returns the connections of type t ("main", "ai_tool", ...).
func (c Connections) ByType(t string) [][]Connection {
	if t == ConnectionTypeMain {
		return c.Main
	}
	return c.Other[t]
}

// Types returns the connection types present, "main" first, the rest sorted.
func (c Connections) Types() []string {
	var out []string
	if c.Main != nil {
		out = append(out, ConnectionTypeMain)
	}
	others := make([]string, 0, len(c.Other))
	for t := range c.Other {
		others = append(others, t)
	}
	sort.Strings(others)
	return append(out, others...)
}

// HasNonMain reports whether any non-main connection leaves this node.
func (c Connections) HasNonMain() bool {
	for _, outputs := range c.Other {
		for _, list := range outputs {
			if len(list) > 0 {
				return true
			}
		}
	}
	return false
}

// HasMain reports whether any main connection leaves this node.
func (c Connections) HasMain() bool {
	for _, list := range c.Main {
		if len(list) > 0 {
			return true
		}
	}
	return false
}

// MarshalJSON writes {"main": [...], "<type>": [...]} with "main" first and
// the other types sorted, so exports are stable.
func (c Connections) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	first := true
	write := func(key string, v [][]Connection) error {
		if !first {
			buf.WriteByte(',')
		}
		first = false
		k, err := json.Marshal(key)
		if err != nil {
			return err
		}
		buf.Write(k)
		buf.WriteByte(':')
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf.Write(b)
		return nil
	}
	if c.Main != nil {
		if err := write(ConnectionTypeMain, c.Main); err != nil {
			return nil, err
		}
	}
	keys := make([]string, 0, len(c.Other))
	for k := range c.Other {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := write(k, c.Other[k]); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// UnmarshalJSON reads every connection type: "main" into Main and the rest
// into Other.
func (c *Connections) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	out := Connections{}
	for k, v := range raw {
		var lists [][]Connection
		if err := json.Unmarshal(v, &lists); err != nil {
			return fmt.Errorf("connections %q: %w", k, err)
		}
		if k == ConnectionTypeMain {
			out.Main = lists
			continue
		}
		if out.Other == nil {
			out.Other = map[string][][]Connection{}
		}
		out.Other[k] = lists
	}
	*c = out
	return nil
}

// IsSubNode reports whether the named node is a LangChain-style sub-node:
// it has outgoing non-main connections and no outgoing main ones. Sub-nodes
// do not run in the main flow; their root node uses them.
func (w *Workflow) IsSubNode(name string) bool {
	if w == nil || w.Connections == nil {
		return false
	}
	c, ok := w.Connections[name]
	if !ok {
		return false
	}
	return c.HasNonMain() && !c.HasMain()
}
