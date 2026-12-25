// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestNonGemini3MultiPartToolResultEmitsSingleFunctionResponse(t *testing.T) {
	t.Run("multiple text parts merge into one functionResponse", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"check status"}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_1","toolName":"status","input":{}}]},
			{"role":"tool","content":[{"type":"tool-result","toolCallId":"call_1","toolName":"status","output":{"type":"content","value":[
				{"type":"text","text":"line 1"},
				{"type":"text","text":"line 2"}
			]}}]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-2.5-pro", ClientCodec: "openai_responses"}, prompt)
		wantJSON(t, got, `[
			{"role":"user","parts":[{"text":"check status"}]},
			{"role":"model","parts":[{"functionCall":{"name":"status","args":{},"id":"call_1"}}]},
			{"role":"user","parts":[{"functionResponse":{"name":"status","id":"call_1","response":{"name":"status","content":"line 1\nline 2"}}}]}
		]`)
	})

	t.Run("mixed text and inline image emits one functionResponse plus sibling inlineData", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"snap"}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_2","toolName":"camera","input":{}}]},
			{"role":"tool","content":[{"type":"tool-result","toolCallId":"call_2","toolName":"camera","output":{"type":"content","value":[
				{"type":"text","text":"front"},
				{"type":"file","mediaType":"image/png","data":{"type":"data","data":"AAAA"}},
				{"type":"text","text":"captured"}
			]}}]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-2.5-flash", ClientCodec: "openai_responses"}, prompt)
		wantJSON(t, got, `[
			{"role":"user","parts":[{"text":"snap"}]},
			{"role":"model","parts":[{"functionCall":{"name":"camera","args":{},"id":"call_2"}}]},
			{"role":"user","parts":[
				{"functionResponse":{"name":"camera","id":"call_2","response":{"name":"camera","content":"front\ncaptured"}}},
				{"inlineData":{"mimeType":"image/png","data":"AAAA"}},
				{"text":"Tool executed successfully and returned this image as a response"}
			]}
		]`)
	})

	t.Run("image-only tool result on non-gemini-3 still emits one functionResponse", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"snap"}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_3","toolName":"camera","input":{}}]},
			{"role":"tool","content":[{"type":"tool-result","toolCallId":"call_3","toolName":"camera","output":{"type":"content","value":[
				{"type":"file","mediaType":"image/png","data":{"type":"data","data":"AAAA"}}
			]}}]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-2.5-pro", ClientCodec: "anthropic_messages"}, prompt)
		wantJSON(t, got, `[
			{"role":"user","parts":[{"text":"snap"}]},
			{"role":"model","parts":[{"functionCall":{"name":"camera","args":{},"id":"call_3"}}]},
			{"role":"user","parts":[
				{"functionResponse":{"name":"camera","id":"call_3","response":{"name":"camera","content":"Tool executed successfully."}}},
				{"inlineData":{"mimeType":"image/png","data":"AAAA"}},
				{"text":"Tool executed successfully and returned this image as a response"}
			]}
		]`)
	})

	t.Run("empty content array on non-gemini-3 still emits one functionResponse", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"run"}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_4","toolName":"noop","input":{}}]},
			{"role":"tool","content":[{"type":"tool-result","toolCallId":"call_4","toolName":"noop","output":{"type":"content","value":[]}}]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-2.5-pro", ClientCodec: "openai_responses"}, prompt)
		wantJSON(t, got, `[
			{"role":"user","parts":[{"text":"run"}]},
			{"role":"model","parts":[{"functionCall":{"name":"noop","args":{},"id":"call_4"}}]},
			{"role":"user","parts":[
				{"functionResponse":{"name":"noop","id":"call_4","response":{"name":"noop","content":"Tool executed successfully."}}}
			]}
		]`)
	})
}

func TestConvertContentsReconcilesFunctionCallResponseIDs(t *testing.T) {
	t.Run("duplicate functionResponse id in same turn merges into one functionResponse", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"read"}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_1","toolName":"read_file","input":{"path":"a.go"},"providerOptions":{"google":{"thoughtSignature":"sig-1"}}}]},
			{"role":"tool","content":[
				{"type":"tool-result","toolCallId":"call_1","toolName":"read_file","output":{"type":"text","value":"chunk 1"}},
				{"type":"tool-result","toolCallId":"call_1","toolName":"read_file","output":{"type":"text","value":"chunk 2"}}
			]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-4-neon", ClientCodec: "openai_chat"}, prompt)
		wantJSON(t, got, `[
			{"role":"user","parts":[{"text":"read"}]},
			{"role":"model","parts":[{"functionCall":{"name":"read_file","args":{"path":"a.go"},"id":"call_1"},"thoughtSignature":"sig-1"}]},
			{"role":"user","parts":[{"functionResponse":{"name":"read_file","id":"call_1","response":{"name":"read_file","content":"chunk 1\nchunk 2"}}}]}
		]`)
	})

	t.Run("reused functionCall id across turns is disambiguated 1:1", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"step 1"}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_1","toolName":"search","input":{"q":"a"},"providerOptions":{"google":{"thoughtSignature":"sig-1"}}}]},
			{"role":"tool","content":[{"type":"tool-result","toolCallId":"call_1","toolName":"search","output":{"type":"text","value":"res a"}}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_1","toolName":"search","input":{"q":"b"},"providerOptions":{"google":{"thoughtSignature":"sig-2"}}}]},
			{"role":"tool","content":[{"type":"tool-result","toolCallId":"call_1","toolName":"search","output":{"type":"text","value":"res b"}}]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-4-neon", ClientCodec: "openai_responses"}, prompt)
		arr := gjson.Parse(got)
		fc1 := arr.Get("1.parts.0.functionCall.id").String()
		fr1 := arr.Get("2.parts.0.functionResponse.id").String()
		fc2 := arr.Get("3.parts.0.functionCall.id").String()
		fr2 := arr.Get("4.parts.0.functionResponse.id").String()
		if fc1 == "" || fc1 != fr1 || fc2 == "" || fc2 != fr2 || fc1 == fc2 {
			t.Fatalf("expected distinct 1:1 call/response ids across turns, got turn1=(%q,%q) turn2=(%q,%q)\ncontents=%s", fc1, fr1, fc2, fr2, got)
		}
	})

	t.Run("orphaned foreign functionResponse does not emit unmatched functionResponse id", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"continue"}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_live","toolName":"lookup","input":{},"providerOptions":{"google":{"thoughtSignature":"sig-1"}}}]},
			{"role":"tool","content":[
				{"type":"tool-result","toolCallId":"call_live","toolName":"lookup","output":{"type":"text","value":"ok"}},
				{"type":"tool-result","toolCallId":"call_orphan","toolName":"stale","output":{"type":"text","value":"old result"}}
			]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-4-carbon", ClientCodec: "openai_responses"}, prompt)
		parts := gjson.Parse(got).Get("2.parts").Array()
		var frIDs []string
		hasOrphanText := false
		for _, p := range parts {
			if fr := p.Get("functionResponse"); fr.Exists() {
				frIDs = append(frIDs, fr.Get("id").String())
			}
			if p.Get("text").Exists() && p.Get("text").String() != "" {
				hasOrphanText = true
			}
		}
		if len(frIDs) != 1 || frIDs[0] != "call_live" {
			t.Fatalf("expected exactly one matched functionResponse [call_live], got %v\ncontents=%s", frIDs, got)
		}
		if !hasOrphanText {
			t.Fatalf("expected orphaned tool output preserved as text part\ncontents=%s", got)
		}
	})

	t.Run("native orphaned functionResponse strips unmatched id", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"continue"}]},
			{"role":"tool","content":[{"type":"tool-result","toolCallId":"call_missing","toolName":"lookup","output":{"type":"text","value":"ok"}}]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-2.5-pro", ClientCodec: "google_generate_content"}, prompt)
		if gjson.Parse(got).Get("1.parts.0.functionResponse.id").Exists() {
			t.Fatalf("expected unmatched functionResponse.id stripped, got %s", got)
		}
	})

	t.Run("empty toolCallId omits id field on both call and response", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"run"}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"","toolName":"lookup","input":{}}]},
			{"role":"tool","content":[{"type":"tool-result","toolCallId":"","toolName":"lookup","output":{"type":"text","value":"ok"}}]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-2.5-pro", ClientCodec: "openai_chat"}, prompt)
		parsed := gjson.Parse(got)
		if parsed.Get("1.parts.0.functionCall.id").Exists() {
			t.Fatalf("expected empty functionCall.id omitted, got %s", got)
		}
		if parsed.Get("2.parts.0.functionResponse.id").Exists() {
			t.Fatalf("expected empty functionResponse.id omitted, got %s", got)
		}
	})

	t.Run("duplicate functionResponse with structured object preserves non-content and colliding keys", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"weather"}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_w","toolName":"weather","input":{},"providerOptions":{"google":{"thoughtSignature":"sig-1"}}}]},
			{"role":"tool","content":[
				{"type":"tool-result","toolCallId":"call_w","toolName":"weather","output":{"type":"content","value":[
					{"type":"text","text":"{\"sky\":\"clear\",\"city\":\"Paris\"}","providerOptions":{"google":{"functionResponseObject":true}}}
				]}},
				{"type":"tool-result","toolCallId":"call_w","toolName":"weather","output":{"type":"content","value":[
					{"type":"text","text":"{\"sky\":\"sunny\",\"temp\":22}","providerOptions":{"google":{"functionResponseObject":true}}}
				]}}
			]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-4-neon", ClientCodec: "google_generate_content"}, prompt)
		wantJSON(t, got, `[
			{"role":"user","parts":[{"text":"weather"}]},
			{"role":"model","parts":[{"functionCall":{"name":"weather","args":{},"id":"call_w"},"thoughtSignature":"sig-1"}]},
			{"role":"user","parts":[{"functionResponse":{"name":"weather","id":"call_w","response":{"city":"Paris","sky":["clear","sunny"],"temp":22}}}]}
		]`)
	})

	t.Run("google_interactions continuation orphaned functionResponse keeps attachments and strips id", func(t *testing.T) {
		prompt := `[
			{"role":"tool","content":[{"type":"tool-result","toolCallId":"call_prev","toolName":"lookup","output":{"type":"content","value":[
				{"type":"text","text":"ok"},
				{"type":"file","mediaType":"image/png","data":{"type":"data","data":"AAAA"}}
			]}}]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-3-flash-preview", ClientCodec: "google_interactions"}, prompt)
		parsed := gjson.Parse(got)
		if parsed.Get("0.parts.0.functionResponse.id").Exists() {
			t.Fatalf("expected orphaned id stripped on continuation, got %s", got)
		}
		if parsed.Get("0.parts.0.functionResponse.parts.0.inlineData.data").String() != "AAAA" {
			t.Fatalf("expected functionResponse attachment preserved on continuation, got %s", got)
		}
	})

	t.Run("missing functionResponse id inherits matching functionCall id", func(t *testing.T) {
		prompt := `[
			{"role":"user","content":[{"type":"text","text":"run"}]},
			{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_abc","toolName":"lookup","input":{}}]},
			{"role":"tool","content":[{"type":"tool-result","toolName":"lookup","output":{"type":"text","value":"ok"}}]}
		]`
		got := convertContents(t, structure.Call{Model: "gemini-2.5-pro", ClientCodec: "openai_chat"}, prompt)
		if id := gjson.Parse(got).Get("2.parts.0.functionResponse.id").String(); id != "call_abc" {
			t.Fatalf("functionResponse.id = %q, want call_abc\ncontents=%s", id, got)
		}
	})
}

func TestDecodeToolsNormalizesOpenAPIUppercaseTypes(t *testing.T) {
	wireBody := `{
		"tools": [{
			"functionDeclarations": [
				{
					"name": "webview_browser",
					"description": "Browse web pages",
					"parameters": {
						"type": "OBJECT",
						"properties": {
							"url": {"type": "STRING", "description": "Target URL"},
							"timeout": {"type": "INTEGER"},
							"scale": {"type": "NUMBER"},
							"headless": {"type": "BOOLEAN"},
							"nullable_note": {"type": ["STRING", "NULL"]},
							"unknown_any": {"type": "TYPE_UNSPECIFIED", "description": "Any value"},
							"type": {
								"type": "STRING",
								"enum": ["STRING", "OBJECT", "GET", "POST"],
								"default": "STRING"
							},
							"tags": {
								"type": "ARRAY",
								"items": {"type": "STRING"}
							},
							"tuple": {
								"type": "ARRAY",
								"prefixItems": [{"type": "STRING"}, {"type": "INTEGER"}]
							},
							"choice": {
								"anyOf": [{"type": "STRING"}, {"type": "NUMBER"}],
								"oneOf": [{"type": "BOOLEAN"}],
								"allOf": [{"type": "OBJECT", "additionalProperties": {"type": "STRING"}}]
							},
							"strict_map": {
								"type": "OBJECT",
								"additionalProperties": false
							},
							"literal_holder": {
								"type": "OBJECT",
								"const": {"type": "STRING"},
								"default": {"type": "OBJECT"},
								"examples": [{"type": "ARRAY"}],
								"example": {"type": "INTEGER"}
							}
						},
						"$defs": {
							"Node": {"type": "OBJECT", "properties": {"id": {"type": "STRING"}}}
						},
						"definitions": {
							"Legacy": {"type": "ARRAY", "items": {"type": "BOOLEAN"}}
						},
						"required": ["url"]
					}
				},
				{
					"name": "fallback_when_json_schema_null",
					"parametersJsonSchema": null,
					"parameters": {
						"type": "OBJECT",
						"properties": {"q": {"type": "STRING"}}
					}
				}
			]
		}]
	}`

	x := &structure.Exchange{
		Direction: structure.DecodeClientRequest,
		Canonical: &structure.Doc{JSON: []byte(`{}`)},
		Wire:      &structure.Wire{Body: []byte(wireBody)},
	}
	if err := DecodeTools(x); err != nil {
		t.Fatalf("DecodeTools: %v", err)
	}

	s0 := x.Canonical.Get("tools.0.inputSchema")
	checks := map[string]string{
		"type":                                                "object",
		"properties.url.type":                                 "string",
		"properties.timeout.type":                             "integer",
		"properties.scale.type":                               "number",
		"properties.headless.type":                            "boolean",
		"properties.nullable_note.type.0":                     "string",
		"properties.nullable_note.type.1":                     "null",
		"properties.type.type":                                "string",
		"properties.type.enum.0":                              "STRING",
		"properties.type.enum.1":                              "OBJECT",
		"properties.type.default":                             "STRING",
		"properties.tags.type":                                "array",
		"properties.tags.items.type":                          "string",
		"properties.tuple.prefixItems.0.type":                 "string",
		"properties.tuple.prefixItems.1.type":                 "integer",
		"properties.choice.anyOf.0.type":                      "string",
		"properties.choice.anyOf.1.type":                      "number",
		"properties.choice.oneOf.0.type":                      "boolean",
		"properties.choice.allOf.0.type":                      "object",
		"properties.choice.allOf.0.additionalProperties.type": "string",
		"properties.strict_map.additionalProperties":          "false",
		"properties.literal_holder.const.type":                "STRING",
		"properties.literal_holder.default.type":              "OBJECT",
		"properties.literal_holder.examples.0.type":           "ARRAY",
		"properties.literal_holder.example.type":              "INTEGER",
		"$defs.Node.type":                                     "object",
		"$defs.Node.properties.id.type":                       "string",
		"definitions.Legacy.type":                             "array",
		"definitions.Legacy.items.type":                       "boolean",
	}
	for path, want := range checks {
		if got := s0.Get(path).String(); got != want {
			t.Errorf("tools.0.inputSchema.%s = %q, want %q\nschema=%s", path, got, want, s0.Raw)
		}
	}
	if s0.Get("properties.unknown_any.type").Exists() {
		t.Errorf("TYPE_UNSPECIFIED should be omitted, got %s", s0.Get("properties.unknown_any").Raw)
	}

	s1 := x.Canonical.Get("tools.1.inputSchema")
	if got := s1.Get("type").String(); got != "object" {
		t.Errorf("tools.1.inputSchema.type = %q, want object (null parametersJsonSchema fallback)\nschema=%s", got, s1.Raw)
	}
	if got := s1.Get("properties.q.type").String(); got != "string" {
		t.Errorf("tools.1.inputSchema.properties.q.type = %q, want string", got)
	}
}

func TestDecodeResponseFormatNormalizesOpenAPIUppercaseTypes(t *testing.T) {
	wireBody := `{
		"generationConfig": {
			"responseMimeType": "application/json",
			"responseSchema": {
				"type": "OBJECT",
				"properties": {
					"status": {"type": "STRING", "enum": ["OK", "ERROR"]},
					"items": {"type": "ARRAY", "items": {"type": "INTEGER"}}
				}
			}
		}
	}`
	x := &structure.Exchange{
		Direction: structure.DecodeClientRequest,
		Canonical: &structure.Doc{JSON: []byte(`{}`)},
		Wire:      &structure.Wire{Body: []byte(wireBody)},
	}
	if err := DecodeResponseFormat(x); err != nil {
		t.Fatalf("DecodeResponseFormat: %v", err)
	}
	schema := x.Canonical.Get("responseFormat.schema")
	if got := schema.Get("type").String(); got != "object" {
		t.Fatalf("responseFormat.schema.type = %q, want object", got)
	}
	if got := schema.Get("properties.status.type").String(); got != "string" {
		t.Fatalf("status.type = %q, want string", got)
	}
	if got := schema.Get("properties.status.enum.0").String(); got != "OK" {
		t.Fatalf("status.enum.0 = %q, want OK", got)
	}
	if got := schema.Get("properties.items.items.type").String(); got != "integer" {
		t.Fatalf("items.items.type = %q, want integer", got)
	}
}

func TestGemini3PlusCapabilitiesAndThoughtSignatures(t *testing.T) {
	gemini3Plus := []string{
		"gemini-3-pro-preview",
		"gemini-3-flash-preview",
		"gemini-3.1-flash-lite",
		"gemini-3.1-flash-lite-preview",
		"models/gemini-3.1-flash-lite",
		"publishers/google/models/gemini-3.1-flash-lite",
		"gemini-4-neon",
		"gemini-4-carbon",
		"gemini-5-pro",
		"gemini-10-flash",
	}
	for _, model := range gemini3Plus {
		if !UsesGemini3Features(model) {
			t.Errorf("UsesGemini3Features(%q) = false, want true", model)
		}
		prompt := `{"prompt":[{"role":"user","content":[{"type":"text","text":"x"}]},{"role":"assistant","content":[{"type":"tool-call","toolCallId":"c1","toolName":"Bash","input":{"cmd":"ls"}}]}]}`
		x := &structure.Exchange{
			Direction: structure.EncodeUpstreamRequest,
			Call:      structure.Call{Model: model, ClientCodec: "openai_chat"},
			Canonical: &structure.Doc{JSON: []byte(prompt)},
			Wire:      &structure.Wire{Body: []byte("{}")},
		}
		if err := ConvertContents(x); err != nil {
			t.Fatalf("%s ConvertContents: %v", model, err)
		}
		if got := gjson.GetBytes(x.Wire.Body, "contents.1.parts.0.thoughtSignature").String(); got != SkipThoughtSignature {
			t.Errorf("%s thoughtSignature = %q, want %q", model, got, SkipThoughtSignature)
		}
	}

	preGemini3 := []string{
		"gemini-2.5-pro",
		"gemini-2.5-flash",
		"gemini-2.0-flash",
		"models/gemini-2.5-pro",
		"gemini-1.5-pro",
		"gemini-pro",
		"gemini-pro-vision",
		"gemini-robotics-er-1.5-preview",
		"gemma-3-27b-it",
		"gpt-5",
	}
	for _, model := range preGemini3 {
		if UsesGemini3Features(model) {
			t.Errorf("UsesGemini3Features(%q) = true, want false", model)
		}
	}
}
