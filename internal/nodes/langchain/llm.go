package langchain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/connections"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/pkg/observability"
)

// Message is one chat message in a provider-neutral form.
type Message struct {
	Role       string // system, user, assistant, tool
	Content    string
	ToolCalls  []ToolCall // assistant messages that call tools
	ToolCallID string     // tool messages: the call answered
	ToolName   string     // tool messages: the tool that answered
}

// ToolCall is a model's request to run a tool.
type ToolCall struct {
	ID        string
	Name      string
	Arguments map[string]interface{}
}

// ToolSpec describes a tool to the model.
type ToolSpec struct {
	Name        string
	Description string
	Schema      map[string]interface{}
}

// ChatResult is a model reply: text, tool calls, or both.
type ChatResult struct {
	Content   string
	ToolCalls []ToolCall
}

// ChatModel is a chat model a root node can call.
type ChatModel interface {
	Chat(ctx context.Context, messages []Message, tools []ToolSpec) (ChatResult, error)
}

var httpClient = &http.Client{Timeout: 5 * time.Minute}

// modelName reads n8n's model parameter, a string or a resource locator
// ({"__rl": true, "value": "gpt-4o-mini", "mode": "list"}).
func modelName(params map[string]interface{}, key, def string) string {
	switch v := params[key].(type) {
	case string:
		if v != "" {
			return v
		}
	case map[string]interface{}:
		if s, ok := v["value"].(string); ok && s != "" {
			return s
		}
	}
	return def
}

func options(params map[string]interface{}) map[string]interface{} {
	if o, ok := params["options"].(map[string]interface{}); ok {
		return o
	}
	return map[string]interface{}{}
}

func number(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// openAICompatible are the chat model sub-nodes that speak the OpenAI
// chat-completions API: credential type, base-URL credential field,
// default base URL, default model.
var openAICompatible = map[string]struct {
	cred, urlField, defURL, defModel, provider string
	needsKey                                   bool
}{
	"lmChatOpenAi":       {"openAiApi", "url", "https://api.openai.com/v1", "gpt-4o-mini", "openai", true},
	"lmOpenAi":           {"openAiApi", "url", "https://api.openai.com/v1", "gpt-4o-mini", "openai", true},
	"lmChatOllama":       {"ollamaApi", "baseUrl", "http://localhost:11434", "llama3.2", "ollama", false},
	"lmChatGroq":         {"groqApi", "url", "https://api.groq.com/openai/v1", "llama-3.3-70b-versatile", "groq", true},
	"lmChatDeepSeek":     {"deepSeekApi", "url", "https://api.deepseek.com", "deepseek-chat", "deepseek", true},
	"lmChatOpenRouter":   {"openRouterApi", "url", "https://openrouter.ai/api/v1", "openai/gpt-4o-mini", "openrouter", true},
	"lmChatXAiGrok":      {"xAiApi", "url", "https://api.x.ai/v1", "grok-2-1212", "xai", true},
	"lmChatMistralCloud": {"mistralCloudApi", "url", "https://api.mistral.ai/v1", "mistral-small-latest", "mistral", true},
}

// newChatModel builds the chat model for a sub-node whose parameters are
// already resolved (credentials injected as "<credType>_<field>").
func newChatModel(sub connections.SubNode, params map[string]interface{}) (ChatModel, error) {
	short := shortType(sub.Node.Type)
	opts := options(params)
	if short == "lmChatAnthropic" {
		cred := base.Credential(params, "anthropicApi")
		key := firstNonEmpty(cred["apiKey"], os.Getenv("ANTHROPIC_API_KEY"))
		baseURL := firstNonEmpty(cred["url"], cred["baseUrl"], os.Getenv("ANTHROPIC_BASE_URL"), "https://api.anthropic.com")
		m := &anthropicModel{
			baseURL: strings.TrimRight(baseURL, "/"),
			apiKey:  key,
			model:   modelName(params, "model", "claude-sonnet-4-5"),
		}
		if v, ok := number(opts["maxTokensToSample"]); ok {
			m.maxTokens = int(v)
		}
		if v, ok := number(opts["temperature"]); ok {
			m.temperature = &v
		}
		if v, ok := number(opts["topP"]); ok {
			m.topP = &v
		}
		if v, ok := number(opts["topK"]); ok {
			m.topK = &v
		}
		if m.apiKey == "" {
			return nil, fmt.Errorf("%s: no Anthropic API key (set the anthropicApi credential or ANTHROPIC_API_KEY)", sub.Node.Name)
		}
		return m, nil
	}
	spec, ok := openAICompatible[short]
	if !ok {
		return nil, fmt.Errorf("%s: chat model %s is not supported by m9m yet", sub.Node.Name, sub.Node.Type)
	}
	cred := base.Credential(params, spec.cred)
	envURL, envKey := "", ""
	if spec.cred == "openAiApi" {
		envURL, envKey = os.Getenv("OPENAI_BASE_URL"), os.Getenv("OPENAI_API_KEY")
	}
	if short == "lmChatOllama" {
		envURL = os.Getenv("OLLAMA_HOST")
	}
	baseURL := firstNonEmpty(stringOpt(opts, "baseURL"), cred[spec.urlField], cred["url"], cred["baseUrl"], envURL, spec.defURL)
	baseURL = strings.TrimRight(baseURL, "/")
	if short == "lmChatOllama" && !strings.HasSuffix(baseURL, "/v1") {
		baseURL += "/v1"
	}
	m := &openAIModel{
		provider: spec.provider,
		baseURL:  baseURL,
		apiKey:   firstNonEmpty(cred["apiKey"], envKey),
		org:      cred["organizationId"],
		model:    modelName(params, "model", spec.defModel),
	}
	if v, ok := number(opts["temperature"]); ok {
		m.temperature = &v
	}
	if v, ok := number(opts["maxTokens"]); ok && v > 0 {
		m.maxTokens = int(v)
	}
	if v, ok := number(opts["topP"]); ok {
		m.topP = &v
	}
	if rf, ok := opts["responseFormat"].(string); ok && rf == "json_object" {
		m.jsonMode = true
	}
	if spec.needsKey && m.apiKey == "" {
		return nil, fmt.Errorf("%s: no API key (set the %s credential%s)", sub.Node.Name, spec.cred, map[bool]string{true: " or OPENAI_API_KEY", false: ""}[spec.cred == "openAiApi"])
	}
	return m, nil
}

func stringOpt(m map[string]interface{}, k string) string {
	s, _ := m[k].(string)
	return s
}

func postJSON(ctx context.Context, url string, headers map[string]string, payload interface{}) (map[string]interface{}, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 500 {
			msg = msg[:500]
		}
		return nil, fmt.Errorf("%s returned status %d: %s", url, resp.StatusCode, msg)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decoding response from %s: %w", url, err)
	}
	return out, nil
}

func jsonInt(v interface{}) int64 {
	if f, ok := number(v); ok {
		return int64(f)
	}
	return -1
}

// openAIModel calls an OpenAI-compatible chat-completions endpoint.
type openAIModel struct {
	provider, baseURL, apiKey, org, model string
	temperature, topP                     *float64
	maxTokens                             int
	jsonMode                              bool
}

func (m *openAIModel) Chat(ctx context.Context, messages []Message, tools []ToolSpec) (res ChatResult, err error) {
	ctx, span := observability.StartChat(ctx, m.provider, m.model)
	defer func() { observability.EndSpan(span, err) }()

	msgs := make([]map[string]interface{}, 0, len(messages))
	for _, msg := range messages {
		switch msg.Role {
		case "tool":
			msgs = append(msgs, map[string]interface{}{"role": "tool", "tool_call_id": msg.ToolCallID, "content": msg.Content})
		case "assistant":
			o := map[string]interface{}{"role": "assistant", "content": msg.Content}
			if len(msg.ToolCalls) > 0 {
				calls := make([]map[string]interface{}, len(msg.ToolCalls))
				for i, c := range msg.ToolCalls {
					args, _ := json.Marshal(c.Arguments)
					calls[i] = map[string]interface{}{"id": c.ID, "type": "function", "function": map[string]interface{}{"name": c.Name, "arguments": string(args)}}
				}
				o["tool_calls"] = calls
				if msg.Content == "" {
					o["content"] = nil
				}
			}
			msgs = append(msgs, o)
		default:
			msgs = append(msgs, map[string]interface{}{"role": msg.Role, "content": msg.Content})
		}
	}
	payload := map[string]interface{}{"model": m.model, "messages": msgs}
	if m.temperature != nil {
		payload["temperature"] = *m.temperature
	}
	if m.topP != nil {
		payload["top_p"] = *m.topP
	}
	if m.maxTokens > 0 {
		payload["max_tokens"] = m.maxTokens
	}
	if m.jsonMode {
		payload["response_format"] = map[string]interface{}{"type": "json_object"}
	}
	if len(tools) > 0 {
		ts := make([]map[string]interface{}, len(tools))
		for i, t := range tools {
			ts[i] = map[string]interface{}{"type": "function", "function": map[string]interface{}{"name": t.Name, "description": t.Description, "parameters": t.Schema}}
		}
		payload["tools"] = ts
	}
	headers := map[string]string{"OpenAI-Organization": m.org}
	if m.apiKey != "" {
		headers["Authorization"] = "Bearer " + m.apiKey
	}
	out, err := postJSON(ctx, m.baseURL+"/chat/completions", headers, payload)
	if err != nil {
		return res, err
	}
	usage, _ := out["usage"].(map[string]interface{})
	cached := int64(-1)
	if d, ok := usage["prompt_tokens_details"].(map[string]interface{}); ok {
		cached = jsonInt(d["cached_tokens"])
	}
	respModel, _ := out["model"].(string)
	observability.RecordChatResponse(span, observability.ChatUsage{
		ResponseModel:        respModel,
		InputTokens:          jsonInt(usage["prompt_tokens"]),
		OutputTokens:         jsonInt(usage["completion_tokens"]),
		CacheReadInputTokens: cached,
	})
	choices, _ := out["choices"].([]interface{})
	if len(choices) == 0 {
		return res, fmt.Errorf("%s: no choices in response", m.provider)
	}
	choice, _ := choices[0].(map[string]interface{})
	message, _ := choice["message"].(map[string]interface{})
	res.Content, _ = message["content"].(string)
	calls, _ := message["tool_calls"].([]interface{})
	for _, c := range calls {
		cm, _ := c.(map[string]interface{})
		fn, _ := cm["function"].(map[string]interface{})
		call := ToolCall{Arguments: map[string]interface{}{}}
		call.ID, _ = cm["id"].(string)
		call.Name, _ = fn["name"].(string)
		if s, ok := fn["arguments"].(string); ok && s != "" {
			if err := json.Unmarshal([]byte(s), &call.Arguments); err != nil {
				call.Arguments = map[string]interface{}{"input": s}
			}
		}
		res.ToolCalls = append(res.ToolCalls, call)
	}
	if len(res.ToolCalls) == 0 {
		observability.RecordChatContent(span, lastUserContent(messages), res.Content)
	}
	return res, nil
}

func lastUserContent(messages []Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			return messages[i].Content
		}
	}
	return ""
}

// anthropicModel calls the Anthropic Messages API.
type anthropicModel struct {
	baseURL, apiKey, model  string
	maxTokens               int
	temperature, topP, topK *float64
}

func (m *anthropicModel) Chat(ctx context.Context, messages []Message, tools []ToolSpec) (res ChatResult, err error) {
	ctx, span := observability.StartChat(ctx, "anthropic", m.model)
	defer func() { observability.EndSpan(span, err) }()

	var system []string
	var msgs []map[string]interface{}
	appendBlocks := func(role string, blocks ...map[string]interface{}) {
		// Consecutive same-role messages merge, as the API requires
		// alternating turns (several tool results share one user turn).
		if n := len(msgs); n > 0 && msgs[n-1]["role"] == role {
			prev := msgs[n-1]["content"].([]map[string]interface{})
			msgs[n-1]["content"] = append(prev, blocks...)
			return
		}
		msgs = append(msgs, map[string]interface{}{"role": role, "content": blocks})
	}
	for _, msg := range messages {
		switch msg.Role {
		case "system":
			system = append(system, msg.Content)
		case "tool":
			appendBlocks("user", map[string]interface{}{"type": "tool_result", "tool_use_id": msg.ToolCallID, "content": msg.Content})
		case "assistant":
			var blocks []map[string]interface{}
			if msg.Content != "" {
				blocks = append(blocks, map[string]interface{}{"type": "text", "text": msg.Content})
			}
			for _, c := range msg.ToolCalls {
				blocks = append(blocks, map[string]interface{}{"type": "tool_use", "id": c.ID, "name": c.Name, "input": c.Arguments})
			}
			appendBlocks("assistant", blocks...)
		default:
			appendBlocks("user", map[string]interface{}{"type": "text", "text": msg.Content})
		}
	}
	maxTokens := m.maxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	payload := map[string]interface{}{"model": m.model, "max_tokens": maxTokens, "messages": msgs}
	if len(system) > 0 {
		payload["system"] = strings.Join(system, "\n\n")
	}
	if m.temperature != nil {
		payload["temperature"] = *m.temperature
	}
	if m.topP != nil {
		payload["top_p"] = *m.topP
	}
	if m.topK != nil {
		payload["top_k"] = int(*m.topK)
	}
	if len(tools) > 0 {
		ts := make([]map[string]interface{}, len(tools))
		for i, t := range tools {
			ts[i] = map[string]interface{}{"name": t.Name, "description": t.Description, "input_schema": t.Schema}
		}
		payload["tools"] = ts
	}
	out, err := postJSON(ctx, m.baseURL+"/v1/messages", map[string]string{"x-api-key": m.apiKey, "anthropic-version": "2023-06-01"}, payload)
	if err != nil {
		return res, err
	}
	usage, _ := out["usage"].(map[string]interface{})
	respModel, _ := out["model"].(string)
	observability.RecordChatResponse(span, observability.ChatUsage{
		ResponseModel:        respModel,
		InputTokens:          jsonInt(usage["input_tokens"]),
		OutputTokens:         jsonInt(usage["output_tokens"]),
		CacheReadInputTokens: jsonInt(usage["cache_read_input_tokens"]),
	})
	content, _ := out["content"].([]interface{})
	var text []string
	for _, b := range content {
		bm, _ := b.(map[string]interface{})
		switch bm["type"] {
		case "text":
			if s, ok := bm["text"].(string); ok {
				text = append(text, s)
			}
		case "tool_use":
			call := ToolCall{Arguments: map[string]interface{}{}}
			call.ID, _ = bm["id"].(string)
			call.Name, _ = bm["name"].(string)
			if in, ok := bm["input"].(map[string]interface{}); ok {
				call.Arguments = in
			}
			res.ToolCalls = append(res.ToolCalls, call)
		}
	}
	res.Content = strings.Join(text, "")
	if len(res.ToolCalls) == 0 {
		observability.RecordChatContent(span, lastUserContent(messages), res.Content)
	}
	return res, nil
}
