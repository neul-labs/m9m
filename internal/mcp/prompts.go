package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// PromptDef is a prompt template served through prompts/list and
// prompts/get. Template placeholders look like {{name}} and are replaced by
// the matching argument.
type PromptDef struct {
	Prompt
	Template string
}

// RegisterPrompt adds a prompt.
func (s *Server) RegisterPrompt(p PromptDef) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prompts[p.Name] = p
}

func (s *Server) handleListPrompts(ctx context.Context, req *Request) *Response {
	s.mu.RLock()
	prompts := make([]Prompt, 0, len(s.prompts))
	for _, p := range s.prompts {
		prompts = append(prompts, p.Prompt)
	}
	s.mu.RUnlock()
	sort.Slice(prompts, func(i, j int) bool { return prompts[i].Name < prompts[j].Name })
	return &Response{JSONRPC: JSONRPCVersion, ID: req.ID, Result: ListPromptsResult{Prompts: prompts}}
}

func (s *Server) handleGetPrompt(ctx context.Context, req *Request) *Response {
	var params GetPromptParams
	if req.Params != nil {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return &Response{JSONRPC: JSONRPCVersion, ID: req.ID, Error: InvalidParamsError(err.Error())}
		}
	}
	s.mu.RLock()
	p, ok := s.prompts[params.Name]
	s.mu.RUnlock()
	if !ok {
		return &Response{JSONRPC: JSONRPCVersion, ID: req.ID, Error: InvalidParamsError(fmt.Sprintf("unknown prompt: %s", params.Name))}
	}
	text := p.Template
	for _, a := range p.Arguments {
		v, given := params.Arguments[a.Name]
		if !given && a.Required {
			return &Response{JSONRPC: JSONRPCVersion, ID: req.ID, Error: InvalidParamsError(fmt.Sprintf("missing required argument: %s", a.Name))}
		}
		text = strings.ReplaceAll(text, "{{"+a.Name+"}}", v)
	}
	return &Response{JSONRPC: JSONRPCVersion, ID: req.ID, Result: GetPromptResult{
		Description: p.Description,
		Messages:    []PromptMessage{{Role: "user", Content: TextContent(text)}},
	}}
}
