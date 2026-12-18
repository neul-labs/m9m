package langchain_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes"
	"github.com/neul-labs/m9m/internal/nodes/langchain"
)

func loadWorkflow(t *testing.T, name string) *model.Workflow {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	wf, err := model.FromJSON(raw)
	if err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	return wf
}

func newEngine() engine.WorkflowEngine {
	eng := engine.NewWorkflowEngine()
	nodes.RegisterAll(eng)
	return eng
}

func run(t *testing.T, eng engine.WorkflowEngine, wf *model.Workflow, input []model.DataItem) []model.DataItem {
	t.Helper()
	res, err := engine.ExecuteWorkflowWithContext(context.Background(), eng, wf, input)
	if err := engine.ResolveExecutionError(res, err); err != nil {
		t.Fatalf("execute %s: %v", wf.Name, err)
	}
	return res.Data
}

func spans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(prev) })
	return rec
}

func TestGoldenAgentOpenAIMemoryTools(t *testing.T) {
	langchain.ResetMemory()
	rec := spans(t)
	fake := langchain.NewFakeLLM(t, func(req map[string]interface{}) map[string]interface{} {
		msgs := langchain.MessagesOf(req)
		last := msgs[len(msgs)-1]
		if last["role"] == "tool" {
			// Second turn: answer from the tool results.
			var results []string
			for _, m := range msgs {
				if m["role"] == "tool" {
					results = append(results, fmt.Sprint(m["content"]))
				}
			}
			return langchain.OpenAIText("12 * (3 + 4) = " + results[0] + " and the phrase has " + results[1] + " words.")
		}
		content := fmt.Sprint(last["content"])
		if strings.Contains(content, "what did I ask") {
			return langchain.OpenAIText(fmt.Sprintf("history:%d", len(msgs)))
		}
		return langchain.OpenAIToolCalls(
			[3]string{"call_calc", "calculator", `{"input":"12 * (3 + 4)"}`},
			[3]string{"call_words", "word_counter", `{"input":"the quick brown fox"}`},
		)
	}, nil)
	t.Setenv("OPENAI_BASE_URL", fake.URL+"/v1")
	t.Setenv("OPENAI_API_KEY", "sk-fake-test")

	eng := newEngine()
	wf := loadWorkflow(t, "agent_openai_memory_tools.json")
	if wf.Connections["Calculator"].ByType("ai_tool") == nil {
		t.Fatal("ai_tool connection not decoded")
	}

	out := run(t, eng, wf, []model.DataItem{{JSON: map[string]interface{}{
		"question": "What is 12 * (3 + 4)? Also count the words in 'the quick brown fox'.",
		"session":  "sess-1",
	}}})
	if len(out) != 1 {
		t.Fatalf("want 1 item, got %+v", out)
	}
	if got := out[0].JSON["reply"]; got != "12 * (3 + 4) = 84 and the phrase has 4 words." {
		t.Fatalf("reply = %v", got)
	}
	if out[0].JSON["session"] != "sess-1" {
		t.Fatalf("$('Edit Fields').item through the agent: %v", out[0].JSON)
	}

	// The tool loop: first call offers both tools, second carries results.
	if len(fake.OpenAI) != 2 {
		t.Fatalf("want 2 model calls, got %d", len(fake.OpenAI))
	}
	first := fake.OpenAI[0]
	if first["model"] != "gpt-4o-mini" || first["temperature"] != 0.2 {
		t.Fatalf("model params: %v %v", first["model"], first["temperature"])
	}
	tools, _ := first["tools"].([]interface{})
	var names []string
	for _, tl := range tools {
		fn := tl.(map[string]interface{})["function"].(map[string]interface{})
		names = append(names, fn["name"].(string))
	}
	if strings.Join(names, ",") != "calculator,word_counter" {
		t.Fatalf("tools offered: %v", names)
	}
	sys := langchain.MessagesOf(first)[0]
	if sys["role"] != "system" || sys["content"] != "You are the support assistant for Support agent with tools. Use the tools for arithmetic and counting." {
		t.Fatalf("system message: %v", sys)
	}
	second := langchain.MessagesOf(fake.OpenAI[1])
	if len(second) != 5 || second[2]["role"] != "assistant" || second[3]["tool_call_id"] != "call_calc" || second[3]["content"] != "84" || second[4]["content"] != "4" {
		t.Fatalf("tool round trip: %+v", second)
	}

	// Memory: a second run in the same session sends the earlier exchange.
	out = run(t, eng, wf, []model.DataItem{{JSON: map[string]interface{}{"question": "And what did I ask before?", "session": "sess-1"}}})
	if out[0].JSON["reply"] != "history:4" { // system, user, assistant, user
		t.Fatalf("memory not applied: %v (request %+v)", out[0].JSON, langchain.MessagesOf(fake.OpenAI[2]))
	}
	// Another session starts empty.
	out = run(t, eng, wf, []model.DataItem{{JSON: map[string]interface{}{"question": "And what did I ask before?", "session": "sess-2"}}})
	if out[0].JSON["reply"] != "history:2" {
		t.Fatalf("sessions leak: %v", out[0].JSON)
	}

	// GenAI spans with cache-read usage.
	var chats, agents int
	for _, s := range rec.Ended() {
		switch s.Name() {
		case "chat gpt-4o-mini":
			chats++
			for _, kv := range s.Attributes() {
				if kv.Key == "gen_ai.usage.cache_read.input_tokens" && chats == 2 && kv.Value.AsInt64() != 32 {
					t.Errorf("cache read tokens = %v", kv.Value.AsInt64())
				}
			}
		case "invoke_agent AI Agent":
			agents++
		}
	}
	if chats != 4 || agents != 3 {
		t.Fatalf("spans: chat=%d invoke_agent=%d", chats, agents)
	}
}

func TestGoldenChainAnthropic(t *testing.T) {
	rec := spans(t)
	fake := langchain.NewFakeLLM(t, nil, func(req map[string]interface{}) map[string]interface{} {
		msgs := langchain.MessagesOf(req)
		blocks := msgs[0]["content"].([]interface{})
		text := blocks[0].(map[string]interface{})["text"].(string)
		return langchain.AnthropicText("haiku<" + text + ">")
	})
	t.Setenv("ANTHROPIC_BASE_URL", fake.URL)
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-fake")

	wf := loadWorkflow(t, "chain_anthropic.json")
	out := run(t, newEngine(), wf, []model.DataItem{
		{JSON: map[string]interface{}{"topic": "autumn"}},
		{JSON: map[string]interface{}{"topic": "the sea"}},
	})
	if len(out) != 2 || out[0].JSON["text"] != "haiku<Write a haiku about autumn.>" || out[1].JSON["text"] != "haiku<Write a haiku about the sea.>" {
		t.Fatalf("chain output: %+v", out)
	}
	req := fake.Anthropic[0]
	if req["system"] != "You are a poet who only writes haiku." || req["model"] != "claude-3-5-haiku-20241022" || req["max_tokens"] != float64(256) {
		t.Fatalf("anthropic request: %+v", req)
	}
	found := false
	for _, s := range rec.Ended() {
		if s.Name() != "chat claude-3-5-haiku-20241022" {
			continue
		}
		for _, kv := range s.Attributes() {
			if kv.Key == "gen_ai.usage.cache_read.input_tokens" && kv.Value.AsInt64() == 7 {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("no chat span with cache_read.input_tokens=7")
	}
}

func TestGoldenUnsupportedToolFailsAtExecutionNotImport(t *testing.T) {
	wf := loadWorkflow(t, "agent_openai_memory_tools.json")
	wf.Nodes = append(wf.Nodes, model.Node{Name: "Wikipedia", Type: "@n8n/n8n-nodes-langchain.toolWikipedia", TypeVersion: 1})
	wf.Connections["Wikipedia"] = model.Connections{Other: map[string][][]model.Connection{"ai_tool": {{{Node: "AI Agent", Type: "ai_tool"}}}}}
	eng := newEngine()
	// Importable: every node type is registered.
	for _, n := range wf.Nodes {
		if _, err := eng.GetNodeExecutor(n.Type); err != nil {
			t.Fatalf("%s not registered: %v", n.Type, err)
		}
	}
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:1/v1")
	t.Setenv("OPENAI_API_KEY", "sk-fake")
	res, err := engine.ExecuteWorkflowWithContext(context.Background(), eng, wf, []model.DataItem{{JSON: map[string]interface{}{"question": "hi", "session": "s"}}})
	err = engine.ResolveExecutionError(res, err)
	if err == nil || !strings.Contains(err.Error(), "Wikipedia") || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("expected a clear unsupported-tool error, got %v", err)
	}
}
