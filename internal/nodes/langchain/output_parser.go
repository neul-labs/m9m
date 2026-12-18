package langchain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// outputParser turns a model's final text into structured output.
type outputParser struct {
	schema map[string]interface{}
}

// outputParser returns the root's connected output parser, or nil.
func (r *rootContext) outputParser() (*outputParser, error) {
	ps := r.ofType("ai_outputParser")
	if len(ps) == 0 {
		return nil, nil
	}
	sub := ps[0]
	if shortType(sub.Node.Type) != "outputParserStructured" {
		return nil, fmt.Errorf("%s: output parser %s is not supported by m9m yet (use the Structured Output Parser)", sub.Node.Name, sub.Node.Type)
	}
	p, err := r.params(sub)
	if err != nil {
		return nil, err
	}
	var schema map[string]interface{}
	switch str(p, "schemaType", "") {
	case "manual":
		if err := json.Unmarshal([]byte(str(p, "inputSchema", "{}")), &schema); err != nil {
			return nil, fmt.Errorf("%s: invalid input schema: %w", sub.Node.Name, err)
		}
	default:
		// v1.0/1.1 used jsonSchema (a JSON schema); v1.2+ jsonSchemaExample.
		if js := str(p, "jsonSchema", ""); js != "" && str(p, "jsonSchemaExample", "") == "" {
			if err := json.Unmarshal([]byte(js), &schema); err != nil {
				return nil, fmt.Errorf("%s: invalid JSON schema: %w", sub.Node.Name, err)
			}
			break
		}
		var ex interface{}
		if err := json.Unmarshal([]byte(str(p, "jsonSchemaExample", "{}")), &ex); err != nil {
			return nil, fmt.Errorf("%s: invalid JSON example: %w", sub.Node.Name, err)
		}
		schema = schemaFromExample(ex)
	}
	return &outputParser{schema: schema}, nil
}

// instructions are appended to the prompt, as LangChain's
// StructuredOutputParser.getFormatInstructions does.
func (o *outputParser) instructions() string {
	b, _ := json.Marshal(o.schema)
	return "You must format your output as a JSON value that adheres to a given \"JSON Schema\" instance.\n\n" +
		"Your output will be parsed and type-checked according to the provided schema instance, so make sure all fields in your output match the schema exactly and there are no trailing commas!\n\n" +
		"Here is the JSON Schema instance your output must adhere to. Include the enclosing markdown codeblock:\n```json\n" + string(b) + "\n```"
}

// parse extracts the JSON value from text (fenced or bare).
func (o *outputParser) parse(text string) (interface{}, error) {
	s := strings.TrimSpace(text)
	if i := strings.Index(s, "```"); i >= 0 {
		rest := s[i+3:]
		rest = strings.TrimPrefix(rest, "json")
		if j := strings.Index(rest, "```"); j >= 0 {
			s = strings.TrimSpace(rest[:j])
		}
	}
	if !strings.HasPrefix(s, "{") && !strings.HasPrefix(s, "[") {
		if i := strings.IndexAny(s, "{["); i >= 0 {
			s = s[i:]
		}
	}
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return nil, fmt.Errorf("model output is not valid JSON for the structured output parser: %w", err)
	}
	// n8n's parser schema wraps the value in {"output": ...} when the model
	// returns that shape; unwrap it.
	if m, ok := v.(map[string]interface{}); ok && len(m) == 1 {
		if inner, ok := m["output"]; ok {
			props, _ := o.schema["properties"].(map[string]interface{})
			if _, has := props["output"]; !has {
				return inner, nil
			}
		}
	}
	return v, nil
}
