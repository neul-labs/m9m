package langchain

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/transform"
)

const lc = TypePrefix

func link(t, target string) model.Connections {
	return model.Connections{Other: map[string][][]model.Connection{t: {{{Node: target, Type: t}}}}}
}

// agentWorkflow: Start -> Agent, with the given sub-nodes linked to it.
func agentWorkflow(agentParams map[string]interface{}, subs ...model.Node) *model.Workflow {
	wf := &model.Workflow{
		ID:   "wf-agent",
		Name: "agent test",
		Nodes: []model.Node{
			{Name: "Start", Type: "start"},
			{Name: "Agent", Type: lc + "agent", TypeVersion: 1.7, Parameters: agentParams},
		},
		Connections: map[string]model.Connections{
			"Start": {Main: [][]model.Connection{{{Node: "Agent", Type: "main"}}}},
		},
	}
	for _, s := range subs {
		wf.Nodes = append(wf.Nodes, s)
		var ct string
		switch {
		case strings.HasPrefix(shortType(s.Type), "lm"):
			ct = "ai_languageModel"
		case strings.HasPrefix(shortType(s.Type), "memory"):
			ct = "ai_memory"
		case strings.HasPrefix(shortType(s.Type), "outputParser"):
			ct = "ai_outputParser"
		default:
			ct = "ai_tool"
		}
		wf.Connections[s.Name] = link(ct, "Agent")
	}
	return wf
}

func testEngine() engine.WorkflowEngine {
	eng := engine.NewWorkflowEngine()
	Register(eng)
	eng.RegisterNodeExecutor("start", base.NewBaseNode(base.NodeDescription{Name: "Start"}))
	return eng
}

func runWF(t *testing.T, eng engine.WorkflowEngine, wf *model.Workflow, in ...map[string]interface{}) ([]model.DataItem, error) {
	t.Helper()
	var items []model.DataItem
	for _, j := range in {
		items = append(items, model.DataItem{JSON: j})
	}
	res, err := engine.ExecuteWorkflowWithContext(context.Background(), eng, wf, items)
	if err := engine.ResolveExecutionError(res, err); err != nil {
		return nil, err
	}
	return res.Data, nil
}

func TestAgentAnthropicToolLoop(t *testing.T) {
	fake := NewFakeLLM(t, nil, func(req map[string]interface{}) map[string]interface{} {
		msgs := MessagesOf(req)
		last := msgs[len(msgs)-1]
		blocks, _ := last["content"].([]interface{})
		if b, ok := blocks[0].(map[string]interface{}); ok && b["type"] == "tool_result" {
			return AnthropicText("The answer is " + fmt.Sprint(b["content"]))
		}
		return AnthropicToolUse("toolu_1", "calculator", map[string]interface{}{"input": "2^10"})
	})
	wf := agentWorkflow(map[string]interface{}{"promptType": "define", "text": "={{ $json.q }}", "options": map[string]interface{}{"returnIntermediateSteps": true}},
		model.Node{Name: "Claude", Type: lc + "lmChatAnthropic", TypeVersion: 1.3,
			Parameters:  map[string]interface{}{"model": map[string]interface{}{"__rl": true, "value": "claude-sonnet-4-5", "mode": "list"}},
			Credentials: map[string]model.Credential{"anthropicApi": {Name: "a", Data: map[string]interface{}{"apiKey": "sk-ant-x", "url": fake.URL}}}},
		model.Node{Name: "Calculator", Type: lc + "toolCalculator", TypeVersion: 1},
	)
	out, err := runWF(t, testEngine(), wf, map[string]interface{}{"q": "What is 2 to the 10th?"})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].JSON["output"] != "The answer is 1024" {
		t.Fatalf("output: %+v", out[0].JSON)
	}
	steps, _ := out[0].JSON["intermediateSteps"].([]interface{})
	if len(steps) != 1 || steps[0].(map[string]interface{})["observation"] != "1024" {
		t.Fatalf("steps: %+v", steps)
	}
	if len(fake.Anthropic) != 2 {
		t.Fatalf("calls: %d", len(fake.Anthropic))
	}
	req := fake.Anthropic[1]
	if req["system"] != defaultSystemMessage {
		t.Fatalf("system: %v", req["system"])
	}
	msgs := MessagesOf(req)
	// user, assistant (text + tool_use), user (tool_result)
	if len(msgs) != 3 || msgs[1]["role"] != "assistant" || msgs[2]["role"] != "user" {
		t.Fatalf("anthropic turns: %+v", msgs)
	}
	tools, _ := req["tools"].([]interface{})
	if len(tools) != 1 || tools[0].(map[string]interface{})["input_schema"] == nil {
		t.Fatalf("tools: %+v", tools)
	}
}

func TestAgentMaxIterations(t *testing.T) {
	fake := NewFakeLLM(t, func(map[string]interface{}) map[string]interface{} {
		return OpenAIToolCalls([3]string{"c", "calculator", `{"input":"1+1"}`})
	}, nil)
	t.Setenv("OPENAI_API_KEY", "sk-x")
	wf := agentWorkflow(map[string]interface{}{"options": map[string]interface{}{"maxIterations": 3}},
		model.Node{Name: "GPT", Type: lc + "lmChatOpenAi", Parameters: map[string]interface{}{"options": map[string]interface{}{"baseURL": fake.URL + "/v1"}}},
		model.Node{Name: "Calculator", Type: lc + "toolCalculator"},
	)
	out, err := runWF(t, testEngine(), wf, map[string]interface{}{"chatInput": "loop forever"})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].JSON["output"] != maxIterationsMessage || len(fake.OpenAI) != 3 {
		t.Fatalf("output %v after %d calls", out[0].JSON, len(fake.OpenAI))
	}
}

func TestAgentStructuredOutputAndHTTPTool(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != "secret" || r.URL.Query().Get("units") != "metric" {
			http.Error(w, "bad request", 400)
			return
		}
		fmt.Fprintf(w, `{"city":%q,"tempC":21}`, strings.TrimPrefix(r.URL.Path, "/weather/"))
	}))
	defer api.Close()
	fake := NewFakeLLM(t, func(req map[string]interface{}) map[string]interface{} {
		msgs := MessagesOf(req)
		last := msgs[len(msgs)-1]
		if last["role"] == "tool" {
			return OpenAIText("```json\n{\"city\":\"Oslo\",\"summary\":\"" + strings.ReplaceAll(fmt.Sprint(last["content"]), `"`, `'`) + "\"}\n```")
		}
		return OpenAIToolCalls([3]string{"w1", "Weather", `{"city":"Oslo"}`})
	}, nil)
	wf := agentWorkflow(map[string]interface{}{"hasOutputParser": true},
		model.Node{Name: "GPT", Type: lc + "lmChatOpenAi", Credentials: map[string]model.Credential{"openAiApi": {Data: map[string]interface{}{"apiKey": "sk-1", "url": fake.URL + "/v1"}}}},
		model.Node{Name: "Weather", Type: lc + "toolHttpRequest", TypeVersion: 1.1, Parameters: map[string]interface{}{
			"toolDescription":        "Get the weather for a city",
			"url":                    api.URL + "/weather/{city}",
			"sendQuery":              true,
			"parametersQuery":        map[string]interface{}{"values": []interface{}{map[string]interface{}{"name": "units", "valueProvider": "fieldValue", "value": "metric"}}},
			"sendHeaders":            true,
			"parametersHeaders":      map[string]interface{}{"values": []interface{}{map[string]interface{}{"name": "X-Key", "valueProvider": "fieldValue", "value": "={{ $json.key }}"}}},
			"placeholderDefinitions": map[string]interface{}{"values": []interface{}{map[string]interface{}{"name": "city", "description": "City name", "type": "string"}}},
		}},
		model.Node{Name: "Parser", Type: lc + "outputParserStructured", TypeVersion: 1.2, Parameters: map[string]interface{}{"jsonSchemaExample": `{"city": "Paris", "summary": "sunny"}`}},
	)
	out, err := runWF(t, testEngine(), wf, map[string]interface{}{"chatInput": "Weather in Oslo?", "key": "secret"})
	if err != nil {
		t.Fatal(err)
	}
	o, ok := out[0].JSON["output"].(map[string]interface{})
	if !ok || o["city"] != "Oslo" || !strings.Contains(fmt.Sprint(o["summary"]), "tempC") {
		t.Fatalf("structured output: %#v", out[0].JSON)
	}
	tools, _ := fake.OpenAI[0]["tools"].([]interface{})
	params := tools[0].(map[string]interface{})["function"].(map[string]interface{})["parameters"].(map[string]interface{})
	if _, ok := params["properties"].(map[string]interface{})["city"]; !ok {
		t.Fatalf("placeholder not in schema: %+v", params)
	}
	if sys := MessagesOf(fake.OpenAI[0])[0]["content"].(string); !strings.Contains(sys, "JSON Schema") {
		t.Fatalf("format instructions missing: %s", sys)
	}
}

func TestToolWorkflowFromParameter(t *testing.T) {
	sub := model.Workflow{
		Name: "sub",
		Nodes: []model.Node{
			{Name: "In", Type: "n8n-nodes-base.executeWorkflowTrigger"},
			{Name: "Out", Type: "n8n-nodes-base.set", TypeVersion: 3.4, Parameters: map[string]interface{}{
				"assignments": map[string]interface{}{"assignments": []interface{}{map[string]interface{}{"name": "response", "value": "=got {{ $json.query }}", "type": "string"}}},
			}},
		},
		Connections: map[string]model.Connections{"In": {Main: [][]model.Connection{{{Node: "Out", Type: "main"}}}}},
	}
	subJSON, _ := json.Marshal(sub)
	fake := NewFakeLLM(t, func(req map[string]interface{}) map[string]interface{} {
		msgs := MessagesOf(req)
		if last := msgs[len(msgs)-1]; last["role"] == "tool" {
			return OpenAIText(fmt.Sprint(last["content"]))
		}
		return OpenAIToolCalls([3]string{"x", "lookup", `{"input":"order 7"}`})
	}, nil)
	t.Setenv("OPENAI_BASE_URL", fake.URL+"/v1")
	t.Setenv("OPENAI_API_KEY", "sk-x")
	eng := testEngine()
	eng.RegisterNodeExecutor("n8n-nodes-base.set", transform.NewSetNode())
	eng.RegisterNodeExecutor("n8n-nodes-base.executeWorkflowTrigger", base.NewBaseNode(base.NodeDescription{Name: "In"}))
	wf := agentWorkflow(map[string]interface{}{},
		model.Node{Name: "GPT", Type: lc + "lmChatOpenAi"},
		model.Node{Name: "Lookup", Type: lc + "toolWorkflow", TypeVersion: 1.3, Parameters: map[string]interface{}{
			"name": "lookup", "description": "Look up an order", "source": "parameter", "workflowJson": string(subJSON),
		}},
	)
	out, err := runWF(t, eng, wf, map[string]interface{}{"chatInput": "find order 7"})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].JSON["output"] != "got order 7" {
		t.Fatalf("output: %+v", out[0].JSON)
	}

	// source "database" without a loader: a clear error the model sees.
	wf.Nodes[3].Parameters = map[string]interface{}{"name": "lookup", "workflowId": map[string]interface{}{"__rl": true, "value": "abc"}}
	out, err = runWF(t, eng, wf, map[string]interface{}{"chatInput": "find order 7"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fmt.Sprint(out[0].JSON["output"]), "no workflow store is configured") {
		t.Fatalf("expected loader error surfaced to the model: %+v", out[0].JSON)
	}
}

func TestAgentErrors(t *testing.T) {
	eng := testEngine()
	_, err := runWF(t, eng, agentWorkflow(map[string]interface{}{}), map[string]interface{}{"chatInput": "hi"})
	if err == nil || !strings.Contains(err.Error(), "no chat model connected") {
		t.Fatalf("missing model: %v", err)
	}
	t.Setenv("OPENAI_API_KEY", "")
	_, err = runWF(t, eng, agentWorkflow(map[string]interface{}{}, model.Node{Name: "GPT", Type: lc + "lmChatOpenAi"}), map[string]interface{}{"chatInput": "hi"})
	if err == nil || !strings.Contains(err.Error(), "no API key") {
		t.Fatalf("missing key: %v", err)
	}
	_, err = runWF(t, eng, agentWorkflow(map[string]interface{}{"agent": "sqlAgent"}, model.Node{Name: "GPT", Type: lc + "lmChatOpenAi"}), map[string]interface{}{"chatInput": "hi"})
	if err == nil || !strings.Contains(err.Error(), "sqlAgent") {
		t.Fatalf("sql agent: %v", err)
	}
}

func TestOllamaAndCompatibleBaseURLs(t *testing.T) {
	fake := NewFakeLLM(t, func(map[string]interface{}) map[string]interface{} { return OpenAIText("pong") }, nil)
	for _, n := range []model.Node{
		{Name: "Ollama", Type: lc + "lmChatOllama", Parameters: map[string]interface{}{"model": "llama3.2"}, Credentials: map[string]model.Credential{"ollamaApi": {Data: map[string]interface{}{"baseUrl": fake.URL}}}},
		{Name: "Groq", Type: lc + "lmChatGroq", Credentials: map[string]model.Credential{"groqApi": {Data: map[string]interface{}{"apiKey": "g", "url": fake.URL + "/v1"}}}},
	} {
		out, err := runWF(t, testEngine(), agentWorkflow(map[string]interface{}{}, n), map[string]interface{}{"chatInput": "ping"})
		if err != nil || out[0].JSON["output"] != "pong" {
			t.Fatalf("%s: %v %+v", n.Name, err, out)
		}
	}
}

func TestEvaluateMath(t *testing.T) {
	cases := map[string]float64{"2+2": 4, "12 * (3 + 4)": 84, "2^10": 1024, "sqrt(16) + pi*0": 4, "10 % 3": 1}
	for in, want := range cases {
		got, err := EvaluateMath(in)
		if err != nil || got != want {
			t.Errorf("EvaluateMath(%q) = %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"this.constructor", "while(true){}", "process.exit()", "x = 1"} {
		if _, err := EvaluateMath(bad); err == nil {
			t.Errorf("EvaluateMath(%q) should fail", bad)
		}
	}
}

func TestSubNodeDirectExecutionFails(t *testing.T) {
	s := newSubNode("lmChatOpenAi", "ai_languageModel", "")
	if !s.IsSubNode() {
		t.Fatal("must be a sub-node")
	}
	if _, err := s.Execute(nil, nil); err == nil {
		t.Fatal("direct execution must fail")
	}
}
