// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	BedrockConverse      = "amazon_bedrock.conversation.converse.create"
	BedrockConverseSigV4 = "amazon_bedrock.conversation.converse.create~sigv4"
)

var (
	bedrockConverseEndpoints = []string{BedrockConverse, BedrockConverseSigV4}
	converseToolNamePattern  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	converseToolIDPattern    = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,64}$`)
	converseDocNamePattern   = regexp.MustCompile(`^[A-Za-z0-9 ()\[\]-]{1,200}$`)
	converseDocFormats       = map[string]bool{
		"pdf": true, "csv": true, "doc": true, "docx": true,
		"xls": true, "xlsx": true, "html": true, "txt": true, "md": true,
	}
)

func init() {
	Register(bedrockConverseRules()...)
}

func converseEx(body string) []Example {
	return []Example{{Endpoint: BedrockConverse, Body: body}}
}

func bedrockConverseRules() []Rule {
	const validBase = `{"messages":[{"role":"user","content":[{"text":"Hello"}]}]}`
	return []Rule{
		{
			ID:        "bedrock.converse.non_blank_text",
			Source:    "https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_SystemContentBlock.html & API_runtime_ContentBlock.html",
			Quote:     "system[].text: Minimum length of 1; messages[].content[].text: The text field in the ContentBlock object cannot be empty.",
			Endpoints: bedrockConverseEndpoints,
			Check: func(r Request) error {
				for i, s := range r.Body.Get("system").Array() {
					if t := s.Get("text"); t.Exists() && len(t.String()) == 0 {
						return fmt.Errorf("system[%d].text is empty", i)
					}
				}
				for i, m := range r.Body.Get("messages").Array() {
					for j, c := range m.Get("content").Array() {
						if t := c.Get("text"); t.Exists() && len(t.String()) == 0 {
							return fmt.Errorf("messages[%d].content[%d].text is empty", i, j)
						}
					}
				}
				return nil
			},
			Valid:   converseEx(`{"system":[{"text":"You are helpful."}],"messages":[{"role":"user","content":[{"text":"Hi"}]}]}`),
			Invalid: converseEx(`{"messages":[{"role":"user","content":[{"text":""}]}]}`),
		},
		{
			ID:        "bedrock.converse.non_empty_message_content",
			Source:    "https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_Message.html",
			Quote:     "The content field in the Message object is required and must contain at least one ContentBlock.",
			Endpoints: bedrockConverseEndpoints,
			Check: func(r Request) error {
				for i, m := range r.Body.Get("messages").Array() {
					c := m.Get("content")
					if !c.IsArray() || len(c.Array()) == 0 {
						return fmt.Errorf("messages[%d].content is empty", i)
					}
				}
				return nil
			},
			Valid:   converseEx(validBase),
			Invalid: converseEx(`{"messages":[{"role":"user","content":[]}]}`),
		},
		{
			ID:        "bedrock.converse.inference_config_bounds",
			Source:    "https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_InferenceConfiguration.html",
			Quote:     "maxTokens: Minimum value of 1. temperature: Minimum value of 0, Maximum value of 1. topP: Minimum value of 0, Maximum value of 1. stopSequences: Maximum number of 2500 items, item minimum length of 1.",
			Endpoints: bedrockConverseEndpoints,
			Check: func(r Request) error {
				ic := r.Body.Get("inferenceConfig")
				if !ic.IsObject() {
					return nil
				}
				if mt := ic.Get("maxTokens"); mt.Exists() && mt.Int() < 1 {
					return fmt.Errorf("inferenceConfig.maxTokens = %d < 1", mt.Int())
				}
				if temp := ic.Get("temperature"); temp.Exists() && (temp.Float() < 0 || temp.Float() > 1) {
					return fmt.Errorf("inferenceConfig.temperature = %v outside [0, 1]", temp.Float())
				}
				if tp := ic.Get("topP"); tp.Exists() && (tp.Float() < 0 || tp.Float() > 1) {
					return fmt.Errorf("inferenceConfig.topP = %v outside [0, 1]", tp.Float())
				}
				if stops := ic.Get("stopSequences"); stops.Exists() {
					arr := stops.Array()
					if len(arr) > 2500 {
						return fmt.Errorf("inferenceConfig.stopSequences length %d > 2500", len(arr))
					}
					for i, s := range arr {
						if len(s.String()) < 1 {
							return fmt.Errorf("inferenceConfig.stopSequences[%d] is empty", i)
						}
					}
				}
				return nil
			},
			Valid: converseEx(`{"messages":[{"role":"user","content":[{"text":"Hi"}]}],"inferenceConfig":{"maxTokens":256,"temperature":0.7,"topP":0.9,"stopSequences":["STOP"]}}`),
			Invalid: []Example{
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"user","content":[{"text":"Hi"}]}],"inferenceConfig":{"temperature":1.5}}`},
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"user","content":[{"text":"Hi"}]}],"inferenceConfig":{"stopSequences":[""]}}`},
			},
		},
		{
			ID:        "bedrock.converse.tool_config_when_history_has_tools",
			Source:    "https://docs.aws.amazon.com/bedrock/latest/userguide/tool-use.html",
			Quote:     "The toolConfig field must be defined when using toolUse and toolResult content blocks. toolConfig.tools: Minimum number of 1 item.",
			Endpoints: bedrockConverseEndpoints,
			Check: func(r Request) error {
				hasHistoryTools := false
				for _, m := range r.Body.Get("messages").Array() {
					for _, c := range m.Get("content").Array() {
						if c.Get("toolUse").Exists() || c.Get("toolResult").Exists() {
							hasHistoryTools = true
						}
					}
				}
				tc := r.Body.Get("toolConfig")
				if tc.Exists() {
					tools := tc.Get("tools")
					if !tools.IsArray() || len(tools.Array()) == 0 {
						return fmt.Errorf("toolConfig.tools must contain at least 1 item")
					}
				} else if hasHistoryTools {
					return fmt.Errorf("toolConfig must be defined when messages contain toolUse or toolResult")
				}
				return nil
			},
			Valid: converseEx(`{"messages":[{"role":"user","content":[{"text":"Hi"}]},{"role":"assistant","content":[{"toolUse":{"toolUseId":"t1","name":"get_time","input":{}}}]},{"role":"user","content":[{"toolResult":{"toolUseId":"t1","content":[{"text":"12:00"}]}}]}],"toolConfig":{"tools":[{"toolSpec":{"name":"get_time","inputSchema":{"json":{"type":"object","properties":{}}}}}]}}`),
			Invalid: []Example{
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"assistant","content":[{"toolUse":{"toolUseId":"t1","name":"get_time","input":{}}}]}]}`},
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"user","content":[{"text":"Hi"}]}],"toolConfig":{"tools":[]}}`},
			},
		},
		{
			ID:        "bedrock.converse.tool_spec_and_block_shapes",
			Source:    "https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_ToolSpecification.html & API_runtime_ToolUseBlock.html & API_runtime_ToolResultContentBlock.html",
			Quote:     "toolSpec.name: Pattern ^[a-zA-Z0-9_-]+$, Length 1..64. toolSpec.description: Minimum length of 1. inputSchema.json: The top level schema type must be object. toolUse.toolUseId: Pattern ^[a-zA-Z0-9_.:-]+$, Length 1..64. toolUse.input and toolResult.content[].json must be JSON objects.",
			Endpoints: bedrockConverseEndpoints,
			Check: func(r Request) error {
				for i, item := range r.Body.Get("toolConfig.tools").Array() {
					ts := item.Get("toolSpec")
					if !ts.IsObject() {
						continue
					}
					if !converseToolNamePattern.MatchString(ts.Get("name").String()) {
						return fmt.Errorf("toolConfig.tools[%d].toolSpec.name %q invalid", i, ts.Get("name").String())
					}
					if d := ts.Get("description"); d.Exists() && len(d.String()) < 1 {
						return fmt.Errorf("toolConfig.tools[%d].toolSpec.description is empty", i)
					}
					js := ts.Get("inputSchema.json")
					if !js.IsObject() || js.Get("type").String() != "object" {
						return fmt.Errorf("toolConfig.tools[%d].toolSpec.inputSchema.json must have type=object", i)
					}
				}
				for i, m := range r.Body.Get("messages").Array() {
					for j, c := range m.Get("content").Array() {
						if tu := c.Get("toolUse"); tu.IsObject() {
							if !converseToolIDPattern.MatchString(tu.Get("toolUseId").String()) {
								return fmt.Errorf("messages[%d].content[%d].toolUse.toolUseId invalid", i, j)
							}
							if !converseToolNamePattern.MatchString(tu.Get("name").String()) {
								return fmt.Errorf("messages[%d].content[%d].toolUse.name invalid", i, j)
							}
							if !tu.Get("input").IsObject() {
								return fmt.Errorf("messages[%d].content[%d].toolUse.input must be a JSON object", i, j)
							}
						}
						if tr := c.Get("toolResult"); tr.IsObject() {
							if !converseToolIDPattern.MatchString(tr.Get("toolUseId").String()) {
								return fmt.Errorf("messages[%d].content[%d].toolResult.toolUseId invalid", i, j)
							}
							for k, rc := range tr.Get("content").Array() {
								if jv := rc.Get("json"); jv.Exists() && !jv.IsObject() {
									return fmt.Errorf("messages[%d].content[%d].toolResult.content[%d].json must be a JSON object", i, j, k)
								}
							}
						}
					}
				}
				return nil
			},
			Valid: converseEx(`{"messages":[{"role":"user","content":[{"text":"Hi"}]}],"toolConfig":{"tools":[{"toolSpec":{"name":"weather_lookup","description":"Get weather","inputSchema":{"json":{"type":"object","properties":{}}}}}]}}`),
			Invalid: []Example{
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"user","content":[{"text":"Hi"}]}],"toolConfig":{"tools":[{"toolSpec":{"name":"weather_lookup","description":"","inputSchema":{"json":{"type":"object","properties":{}}}}}]}}`},
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"user","content":[{"toolResult":{"toolUseId":"t1","content":[{"json":[1,2,3]}]}}]}],"toolConfig":{"tools":[{"toolSpec":{"name":"f","inputSchema":{"json":{"type":"object","properties":{}}}}}]}}`},
			},
		},
		{
			ID:        "bedrock.converse.document_name_and_format",
			Source:    "https://docs.aws.amazon.com/bedrock/latest/userguide/conversation-inference.html & API_runtime_DocumentBlock.html",
			Quote:     "You must specify the format field. The document file name can only contain alphanumeric characters, whitespace characters (no more than one in a row), hyphens, parentheses, and square brackets, length 1..200, and messages can't contain duplicate document names.",
			Endpoints: bedrockConverseEndpoints,
			Check: func(r Request) error {
				seen := map[string]bool{}
				checkDoc := func(doc gjson.Result, loc string) error {
					f := doc.Get("format").String()
					if !converseDocFormats[f] {
						return fmt.Errorf("%s.format %q invalid or missing", loc, f)
					}
					name := doc.Get("name").String()
					if !converseDocNamePattern.MatchString(name) || strings.Contains(name, "  ") {
						return fmt.Errorf("%s.name %q violates charset/length/whitespace constraint", loc, name)
					}
					if seen[name] {
						return fmt.Errorf("%s.name %q is duplicated in request", loc, name)
					}
					seen[name] = true
					return nil
				}
				for i, m := range r.Body.Get("messages").Array() {
					for j, c := range m.Get("content").Array() {
						if doc := c.Get("document"); doc.IsObject() {
							if err := checkDoc(doc, fmt.Sprintf("messages[%d].content[%d].document", i, j)); err != nil {
								return err
							}
						}
						if tr := c.Get("toolResult"); tr.IsObject() {
							for k, rc := range tr.Get("content").Array() {
								if doc := rc.Get("document"); doc.IsObject() {
									if err := checkDoc(doc, fmt.Sprintf("messages[%d].content[%d].toolResult.content[%d].document", i, j, k)); err != nil {
										return err
									}
								}
							}
						}
					}
				}
				return nil
			},
			Valid: converseEx(`{"messages":[{"role":"user","content":[{"document":{"format":"pdf","name":"report-1","source":{"bytes":"JVBERi0="}}},{"text":"Summarize"}]}]}`),
			Invalid: []Example{
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"user","content":[{"document":{"format":"pdf","name":"report.v1.pdf","source":{"bytes":"JVBERi0="}}},{"text":"Summarize"}]}]}`},
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"user","content":[{"document":{"format":"pdf","name":"dup","source":{"bytes":"JVBERi0="}}},{"document":{"format":"pdf","name":"dup","source":{"bytes":"JVBERi0="}}},{"text":"Summarize"}]}]}`},
			},
		},
		{
			ID:        "bedrock.converse.structured_output_json_schema_string",
			Source:    "https://docs.aws.amazon.com/bedrock/latest/userguide/structured-output.html & API_runtime_JsonSchemaDefinition.html",
			Quote:     "outputConfig.textFormat.structure.jsonSchema.schema is a JSON string, and every object in the schema must set additionalProperties: false.",
			Endpoints: bedrockConverseEndpoints,
			Check: func(r Request) error {
				js := r.Body.Get("outputConfig.textFormat.structure.jsonSchema")
				if !js.IsObject() {
					return nil
				}
				s := js.Get("schema")
				if s.Type != gjson.String || s.Str == "" {
					return fmt.Errorf("jsonSchema.schema must be a non-empty JSON string")
				}
				var parsed map[string]any
				if err := json.Unmarshal([]byte(s.Str), &parsed); err != nil {
					return fmt.Errorf("jsonSchema.schema is not valid JSON object string: %w", err)
				}
				if parsed["type"] == "object" {
					if ap, ok := parsed["additionalProperties"].(bool); !ok || ap {
						return fmt.Errorf("jsonSchema.schema object must set additionalProperties: false")
					}
				}
				return nil
			},
			Valid: converseEx(`{"messages":[{"role":"user","content":[{"text":"Hi"}]}],"outputConfig":{"textFormat":{"type":"json_schema","structure":{"jsonSchema":{"name":"ans","schema":"{\"type\":\"object\",\"properties\":{\"ok\":{\"type\":\"boolean\"}},\"additionalProperties\":false}"}}}}}`),
			Invalid: []Example{
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"user","content":[{"text":"Hi"}]}],"outputConfig":{"textFormat":{"type":"json_schema","structure":{"jsonSchema":{"schema":{"type":"object"}}}}}}`},
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"user","content":[{"text":"Hi"}]}],"outputConfig":{"textFormat":{"type":"json_schema","structure":{"jsonSchema":{"schema":"{\"type\":\"object\",\"properties\":{}}"}}}}}`},
			},
		},
		{
			ID:        "bedrock.converse.cache_point_placement",
			Source:    "https://docs.aws.amazon.com/bedrock/latest/userguide/prompt-caching.html",
			Quote:     "cachePoint is placed in system[], toolConfig.tools[], or messages[].content[] after cacheable blocks (never inside toolResult.content[] or after toolUse).",
			Endpoints: bedrockConverseEndpoints,
			Check: func(r Request) error {
				for i, m := range r.Body.Get("messages").Array() {
					arr := m.Get("content").Array()
					for j, c := range arr {
						if c.Get("cachePoint").IsObject() {
							if j == 0 || arr[j-1].Get("toolUse").IsObject() {
								return fmt.Errorf("messages[%d].content[%d].cachePoint cannot be at start or immediately after toolUse", i, j)
							}
						}
						if tr := c.Get("toolResult"); tr.IsObject() {
							for k, rc := range tr.Get("content").Array() {
								if rc.Get("cachePoint").Exists() {
									return fmt.Errorf("messages[%d].content[%d].toolResult.content[%d] must not contain cachePoint", i, j, k)
								}
							}
						}
					}
				}
				return nil
			},
			Valid: converseEx(`{"messages":[{"role":"user","content":[{"text":"Context"},{"cachePoint":{"type":"default"}}]}]}`),
			Invalid: []Example{
				{Endpoint: BedrockConverse, Body: `{"messages":[{"role":"assistant","content":[{"toolUse":{"toolUseId":"t1","name":"fn","input":{}}},{"cachePoint":{"type":"default"}}]}],"toolConfig":{"tools":[{"toolSpec":{"name":"fn","inputSchema":{"json":{"type":"object","properties":{}}}}}]}}`},
			},
		},
	}
}
