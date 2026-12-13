// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/builtin"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

var webProviderFieldNamesFile = filepath.Join("..", "..", "..", "web", "src", "i18n", "trace-provider-field-names.json")

func conversationAdapterNames(t *testing.T) []string {
	t.Helper()
	set := map[string]struct{}{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if coverage, ok := CoverageFor(ep.Operation); !ok || coverage != CoverageFull {
			continue
		}
		set[catalog.AdapterFor(ep)] = struct{}{}
	}
	for format, operation := range protocolOperation {
		if coverage, ok := CoverageFor(operation); ok && coverage == CoverageFull {
			set[format] = struct{}{}
		}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		adapter, ok := builtin.NewAdapter(name)
		if !ok {
			continue
		}
		if _, ok := adapter.(protocol.ProviderScopedMappingNamer); ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	require.NotEmpty(t, names)
	return names
}

func adapterProviderScopedNames(t require.TestingT, format string) []string {
	adapter, ok := builtin.NewAdapter(format)
	require.True(t, ok, "adapter %s is not built in", format)
	namer, ok := adapter.(protocol.ProviderScopedMappingNamer)
	require.True(t, ok, "adapter %s does not implement protocol.ProviderScopedMappingNamer", format)
	return namer.ProviderScopedMappingNames()
}

func TestProviderFieldDisplayNamesCoverAdapterMappings(t *testing.T) {
	declared := map[string]struct{}{}
	for _, format := range conversationAdapterNames(t) {
		names := adapterProviderScopedNames(t, format)
		require.NotEmpty(t, names, "adapter %s declares no provider-scoped mapping names", format)
		for _, name := range names {
			declared[name] = struct{}{}
			assert.NotEmpty(t, providerFieldDisplayNames[name], "%s: provider-scoped field %s has no display name", format, name)
		}
	}
	for name := range providerFieldDisplayNames {
		_, ok := declared[name]
		assert.True(t, ok, "display name registered for %s, which no conversation adapter declares", name)
	}
}

func TestWebProviderFieldNamesFileMatchesDisplayNames(t *testing.T) {
	want, err := json.MarshalIndent(providerFieldDisplayNames, "", "  ")
	require.NoError(t, err)
	want = append(want, '\n')
	if *update {
		require.NoError(t, os.WriteFile(webProviderFieldNamesFile, want, 0o644))
	}
	got, err := os.ReadFile(webProviderFieldNamesFile)
	if os.IsNotExist(err) {
		t.Skipf("web i18n file not available outside monorepo: %s", webProviderFieldNamesFile)
	}
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got), "%s is out of sync with providerFieldDisplayNames; rerun with -update and add the locale texts", webProviderFieldNamesFile)
}

func undisplayedWarnings(trace Trace) []string {
	var out []string
	for _, w := range trace.Warnings {
		if strings.Contains(w, "has no display name") {
			out = append(out, w)
		}
	}
	return out
}

func allProviderFields(trace Trace) []ProviderField {
	out := append([]ProviderField(nil), trace.ProviderFields...)
	for _, blocks := range [][]Block{trace.Request, trace.Response} {
		for _, b := range blocks {
			out = append(out, b.ProviderFields...)
		}
	}
	return out
}

func TestPropertyDecodedProviderFieldsAreDeclaredAndDisplayed(t *testing.T) {
	generators := map[string]func(*rapid.T) protocoltest.GeneratedRequest{
		formatAnthropic:       protocoltest.AnthropicMessagesRequest,
		formatOpenAIChat:      protocoltest.OpenAIChatRequest,
		formatOpenAIResponses: protocoltest.OpenAIResponsesRequest,
		formatGemini:          protocoltest.GeminiGenerateContentRequest,
	}
	for _, format := range conversationAdapterNames(t) {
		generate, ok := generators[format]
		require.True(t, ok, "conversation adapter %s has no raw request generator", format)
		t.Run(format, func(t *testing.T) {
			declared := adapterProviderScopedNames(t, format)
			adapter, _ := builtin.NewAdapter(format)
			rapid.Check(t, func(rt *rapid.T) {
				req := generate(rt)
				if decoded, err := adapter.DecodeRequest(req.Body, req.Headers); err == nil {
					for _, entry := range decoded.FieldAudit {
						if entry.FieldClass == canonical.FieldClassProviderScoped && entry.MappingName != "" && !slices.Contains(declared, entry.MappingName) {
							rt.Fatalf("%s decoded undeclared provider-scoped field %s at %s", format, entry.MappingName, entry.WirePath)
						}
					}
				}
				trace, err := Build(Input{Protocol: format, Request: req.Body})
				if err != nil {
					rt.Fatalf("Build: %v", err)
				}
				if warnings := undisplayedWarnings(trace); len(warnings) > 0 {
					rt.Fatalf("warnings = %v", warnings)
				}
				for _, f := range allProviderFields(trace) {
					if f.DisplayName != providerFieldDisplayNames[f.MappingName] {
						rt.Fatalf("field %s at %s has display name %q", f.MappingName, f.WirePath, f.DisplayName)
					}
				}
			})
		})
	}
}

func sdkResponsesItemTypes(t *testing.T) []string {
	t.Helper()
	set := map[string]struct{}{}
	for _, union := range []reflect.Type{reflect.TypeFor[responses.ResponseInputItemUnionParam](), reflect.TypeFor[openai.BetaResponseInputItemUnionParam]()} {
		for i := range union.NumField() {
			variant := union.Field(i).Type
			if variant.Kind() != reflect.Pointer || variant.Elem().Kind() != reflect.Struct {
				continue
			}
			field, ok := variant.Elem().FieldByName("Type")
			if !ok {
				continue
			}
			if typ := field.Tag.Get("default"); typ != "" {
				set[typ] = struct{}{}
			}
		}
	}
	types := make([]string, 0, len(set))
	for typ := range set {
		types = append(types, typ)
	}
	sort.Strings(types)
	require.Contains(t, types, "web_search_call")
	require.Contains(t, types, "agent_message")
	return types
}

var itemFieldSamples = map[string]any{
	"phase":                   "commentary",
	"status":                  "completed",
	"name":                    "lookup",
	"namespace":               "functions",
	"async":                   true,
	"caller":                  map[string]any{"type": "direct"},
	"encrypted_content":       "gAAAAB-opaque",
	"encrypted_function_args": []string{"gAAAAB-arg"},
}

func TestBuildResponsesEverySDKItemTypeDisplaysItsFields(t *testing.T) {
	itemKeys := openairesponses.ItemProviderScopedMappings()
	declared := adapterProviderScopedNames(t, formatOpenAIResponses)
	adapter := openairesponses.NewAdapter()
	for _, typ := range sdkResponsesItemTypes(t) {
		t.Run(typ, func(t *testing.T) {
			item := map[string]any{"type": typ, "id": "item_1", "call_id": "call_1"}
			if typ == "message" {
				item["role"] = "assistant"
				item["content"] = []any{map[string]any{"type": "output_text", "text": "hi"}}
			}
			for key := range itemKeys {
				item[key] = itemFieldSamples[key]
				if item[key] == nil {
					item[key] = map[string]any{"turn_id": "turn-1"}
				}
			}
			raw, err := json.Marshal(item)
			require.NoError(t, err)
			request := []byte(`{"model":"gpt-5-codex","input":[` + string(raw) + `]}`)
			response := []byte(`{"id":"resp_1","object":"response","model":"gpt-5-codex","status":"completed","output":[` + string(raw) + `]}`)
			decoded, err := adapter.DecodeRequest(request, nil)
			require.NoError(t, err)
			for _, entry := range decoded.FieldAudit {
				if entry.FieldClass == canonical.FieldClassProviderScoped && entry.MappingName != "" {
					assert.Contains(t, declared, entry.MappingName, "undeclared provider-scoped field at %s", entry.WirePath)
				}
			}
			trace, err := Build(Input{Protocol: formatOpenAIResponses, Request: request, Response: response, StatusCode: 200})
			require.NoError(t, err)
			assert.Equal(t, CoverageFull, trace.Coverage)
			assert.Empty(t, undisplayedWarnings(trace))
			for _, f := range allProviderFields(trace) {
				assert.NotEmpty(t, f.DisplayName, "%s at %s", f.MappingName, f.WirePath)
				assert.Equal(t, providerFieldDisplayNames[f.MappingName], f.DisplayName, "%s at %s", f.MappingName, f.WirePath)
			}
		})
	}
}

func TestBuildResponsesReplayedWebSearchCall(t *testing.T) {
	request := `{"model":"gpt-5-codex","stream":true,"input":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"look it up"}]},` +
		`{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"gAAAAB-opaque"},` +
		`{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"cchp release notes","sources":[{"type":"url","url":"https://example.com/notes"}]}},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"found it"}]},` +
		`{"type":"web_search_call","id":"ws_2","status":"completed","action":{"type":"open_page","url":"https://example.com/notes"}}]}`
	trace, err := Build(Input{Protocol: formatOpenAIResponses, Request: []byte(request)})
	require.NoError(t, err)
	assert.Equal(t, CoverageFull, trace.Coverage)
	assert.Empty(t, trace.Warnings)
	assert.Empty(t, trace.UnknownFields)

	calls := blocksOfType(trace.Request, BlockWebSearchCall)
	require.Len(t, calls, 2)
	assert.Equal(t, "cchp release notes", calls[0].Query)
	assert.Equal(t, "https://example.com/notes", calls[1].Query)
	results := blocksOfType(trace.Request, BlockWebSearchResult)
	require.Len(t, results, 1)
	assert.Equal(t, []Source{{URL: "https://example.com/notes"}}, results[0].Sources)
	require.Len(t, blocksOfType(trace.Request, BlockAssistantText), 1)

	assert.Empty(t, trace.ProviderFields)
}

func TestUndisplayedProviderFieldShownByMappingName(t *testing.T) {
	const mapping = "provider.example.unregistered"
	field := providerField("request", "$.unregistered", mapping, gjson.Parse(`{"on":true}`))
	assert.Equal(t, mapping, field.DisplayName)
	assert.Equal(t, "object", field.ValueType)

	trace := Trace{
		ProviderFields: []ProviderField{field, providerField("request", "$.include", "provider.openai.include", gjson.Parse(`[]`))},
		Request:        []Block{{Type: BlockUserInput, ProviderFields: []ProviderField{field}}},
		Response:       []Block{},
	}
	warnUndisplayedProviderFields(&trace)
	assert.Equal(t, []string{`tracebuild: provider-scoped field "provider.example.unregistered" has no display name; shown by its mapping name`}, trace.Warnings)
}

const codexRequest = `{"model":"gpt-5-codex","stream":true,"include":["reasoning.encrypted_content"],"client_metadata":{"x-codex-turn-metadata":"{}"},"input":[` +
	`{"type":"message","role":"user","content":[{"type":"input_text","text":"run the tests"}]},` +
	`{"type":"additional_tools","id":"at_fixture","role":"developer","tools":[{"type":"namespace","name":"functions","description":"Local tools","tools":[` +
	`{"type":"function","name":"exec_command","description":"Run a command","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}},"strict":false},` +
	`{"type":"custom","name":"apply_patch","description":"Apply a patch","format":{"type":"grammar","syntax":"lark","definition":"start: /.+/"}}]}]},` +
	`{"type":"agent_message","id":"am_fixture","author":"/root/worker","recipient":"/root","content":[{"type":"input_text","text":"subtask finished"},{"type":"encrypted_content","encrypted_content":"gAAAAB-opaque"}],"internal_chat_message_metadata_passthrough":{"turn_id":"turn-2","create_time":1759800000}},` +
	`{"type":"compaction","id":"cmp_fixture","encrypted_content":"gAAAAB-compacted","internal_chat_message_metadata_passthrough":{"turn_id":"turn-1"}},` +
	`{"type":"function_call","call_id":"call_1","name":"exec_command","namespace":"functions","arguments":"{\"cmd\":\"ls\"}"},` +
	`{"type":"compaction_trigger"}]}`

const codexStream = "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"object\":\"response\",\"model\":\"gpt-5-codex\",\"status\":\"in_progress\",\"output\":[]}}\n\n" +
	"event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"id\":\"cmp_out\",\"type\":\"compaction\",\"encrypted_content\":\"gAAAAB-out\",\"metadata\":{\"turn_id\":\"turn-3\"},\"internal_chat_message_metadata_passthrough\":{\"turn_id\":\"turn-3\"}}}\n\n" +
	"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"object\":\"response\",\"model\":\"gpt-5-codex\",\"status\":\"completed\",\"output\":[{\"id\":\"cmp_out\",\"type\":\"compaction\",\"encrypted_content\":\"gAAAAB-out\",\"metadata\":{\"turn_id\":\"turn-3\"},\"internal_chat_message_metadata_passthrough\":{\"turn_id\":\"turn-3\"}}],\"usage\":{\"input_tokens\":10,\"output_tokens\":2,\"total_tokens\":12}}}\n\n"

func blocksOfType(blocks []Block, typ BlockType) []Block {
	var out []Block
	for _, b := range blocks {
		if b.Type == typ {
			out = append(out, b)
		}
	}
	return out
}

func TestBuildResponsesProviderItemsNotUnknown(t *testing.T) {
	trace, err := Build(Input{Protocol: "openairesponses", Request: []byte(codexRequest), Frames: []byte(codexStream), StatusCode: 200})
	require.NoError(t, err)
	assert.Empty(t, blocksOfType(trace.Request, BlockUnknown))
	assert.Empty(t, blocksOfType(trace.Response, BlockUnknown))
	assert.Empty(t, trace.UnknownFields)
	assert.Empty(t, trace.Warnings)

	additions := blocksOfType(trace.Request, BlockToolAddition)
	require.Len(t, additions, 1)
	assert.Equal(t, "developer", additions[0].Role)
	assert.Equal(t, "at_fixture", additions[0].ID)
	assert.Equal(t, 2, additions[0].Meta["toolCount"])
	assert.Equal(t, []string{"functions.exec_command", "functions.apply_patch"}, additions[0].Meta["tools"])

	defs := blocksOfType(trace.Request, BlockToolDefinition)
	require.Len(t, defs, 2)
	assert.Equal(t, "exec_command", defs[0].Name)
	assert.Equal(t, map[string]any{"source": "additional_tools", "namespace": "functions", "namespaceDescription": "Local tools"}, defs[0].Meta)
	assert.JSONEq(t, `{"type":"object","properties":{"cmd":{"type":"string"}}}`, string(defs[0].Input))
	assert.Equal(t, "custom", defs[1].Meta["toolType"])
	assert.JSONEq(t, `{"type":"grammar","syntax":"lark","definition":"start: /.+/"}`, string(defs[1].Input))
	assert.Equal(t, "request.input[1].tools[0].tools[1]", defs[1].Path)

	agents := blocksOfType(trace.Request, BlockAgentMessage)
	require.Len(t, agents, 1)
	agent := agents[0]
	assert.Equal(t, "subtask finished", agent.Text)
	assert.True(t, agent.Encrypted)
	assert.Equal(t, "/root/worker", agent.Meta["author"])
	assert.Equal(t, "/root", agent.Meta["recipient"])
	assert.Equal(t, 1, agent.Meta["encryptedParts"])
	require.Len(t, agent.ProviderFields, 1)
	assert.Equal(t, ProviderField{
		Direction: "request", WirePath: "$.input[2].internal_chat_message_metadata_passthrough",
		MappingName: "provider.openai.item.internal_chat_message_metadata_passthrough", DisplayName: "Client item metadata",
		ValueType: "object", Value: []byte(`{"turn_id":"turn-2","create_time":1759800000}`),
	}, agent.ProviderFields[0])

	compactions := blocksOfType(trace.Request, BlockCompaction)
	require.Len(t, compactions, 1)
	assert.True(t, compactions[0].Encrypted)
	assert.Equal(t, len("gAAAAB-compacted"), compactions[0].Meta["encryptedBytes"])
	require.Len(t, compactions[0].ProviderFields, 1)

	require.Len(t, blocksOfType(trace.Request, BlockCompactionTrigger), 1)

	calls := blocksOfType(trace.Request, BlockToolCall)
	require.Len(t, calls, 1)
	assert.Equal(t, "functions", calls[0].Meta["namespace"])

	output := blocksOfType(trace.Response, BlockCompaction)
	require.Len(t, output, 1)
	assert.Equal(t, "cmp_out", output[0].ID)
	var outputMappings []string
	for _, f := range output[0].ProviderFields {
		assert.Equal(t, "response", f.Direction)
		outputMappings = append(outputMappings, f.MappingName)
	}
	assert.Equal(t, []string{"provider.openai.item.internal_chat_message_metadata_passthrough", "provider.openai.item.metadata"}, outputMappings)

	var mappings []string
	for _, f := range trace.ProviderFields {
		assert.NotEmpty(t, f.DisplayName)
		mappings = append(mappings, f.WirePath+" "+f.MappingName)
	}
	assert.Equal(t, []string{
		"$.client_metadata provider.openai.client_metadata",
		"$.include provider.openai.include",
		"$.input[2].internal_chat_message_metadata_passthrough provider.openai.item.internal_chat_message_metadata_passthrough",
		"$.input[3].internal_chat_message_metadata_passthrough provider.openai.item.internal_chat_message_metadata_passthrough",
	}, mappings)
}

func TestBuildResponsesStandardItemFields(t *testing.T) {
	request := `{"model":"gpt-5-codex","input":[` +
		`{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"checking"}],"internal_chat_message_metadata_passthrough":{"turn_id":"turn-1"}},` +
		`{"type":"custom_tool_call","id":"ctc_1","status":"completed","call_id":"call_patch","name":"apply_patch","namespace":"functions","input":"*** Begin Patch"},` +
		`{"type":"custom_tool_call_output","call_id":"call_patch","output":"Success"}]}`
	trace, err := Build(Input{Protocol: "openairesponses", Request: []byte(request)})
	require.NoError(t, err)
	assert.Empty(t, trace.UnknownFields)
	var texts, calls []Block
	texts = blocksOfType(trace.Request, BlockAssistantText)
	calls = blocksOfType(trace.Request, BlockToolCall)
	require.Len(t, texts, 1)
	require.Len(t, calls, 1)
	var mappings []string
	for _, f := range texts[0].ProviderFields {
		mappings = append(mappings, f.MappingName)
	}
	assert.Equal(t, []string{"provider.openai.item.internal_chat_message_metadata_passthrough", "provider.openai.item.phase"}, mappings)
	require.Len(t, calls[0].ProviderFields, 1)
	assert.Equal(t, "provider.openai.item.status", calls[0].ProviderFields[0].MappingName)
	assert.Equal(t, "functions", calls[0].Meta["namespace"])
	assert.JSONEq(t, `"*** Begin Patch"`, string(calls[0].Input))
	results := blocksOfType(trace.Request, BlockToolResult)
	require.Len(t, results, 1)
	assert.Equal(t, "Success", results[0].Text)
}

func TestBuildResponsesChatStyleMessages(t *testing.T) {
	trace, err := Build(Input{Protocol: "openairesponses", Request: []byte(`{"model":"gpt-5","max_completion_tokens":64,"messages":[{"role":"user","content":"hello"}]}`)})
	require.NoError(t, err)
	assert.Empty(t, trace.UnknownFields)
	users := blocksOfType(trace.Request, BlockUserInput)
	require.Len(t, users, 1)
	assert.Equal(t, "hello", users[0].Text)
	assert.Equal(t, "request.messages[0].content", users[0].Path)
}

func TestBuildRecordsUnknownTopLevelFields(t *testing.T) {
	trace, err := Build(Input{Protocol: "openairesponses", Request: []byte(`{"model":"m","input":"hi","max_completion_tokens":64,"x_vendor_flag":{"on":true}}`)})
	require.NoError(t, err)
	require.Len(t, trace.UnknownFields, 1)
	assert.Equal(t, UnknownField{Direction: "request", WirePath: "$.x_vendor_flag", Reason: "sdk_unknown", ValueType: "object", Value: []byte(`{"on":true}`)}, trace.UnknownFields[0])
}

func TestBuildAnthropicContextManagementRecognised(t *testing.T) {
	trace, err := Build(Input{Protocol: "anthropic", Request: []byte(`{"model":"claude-sonnet-4-5","max_tokens":64,"context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]},"messages":[{"role":"user","content":"hi"}]}`)})
	require.NoError(t, err)
	assert.Empty(t, trace.UnknownFields)
	require.Len(t, trace.ProviderFields, 1)
	assert.Equal(t, "provider.anthropic.context_management", trace.ProviderFields[0].MappingName)
	assert.Equal(t, "Context management", trace.ProviderFields[0].DisplayName)
}

func TestBuildResponsesTopLevelNamespaceToolsFlattened(t *testing.T) {
	trace, err := Build(Input{Protocol: "openairesponses", Request: []byte(`{"model":"m","input":"hi","tools":[{"type":"namespace","name":"crm","description":"CRM","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}]}]}`)})
	require.NoError(t, err)
	defs := blocksOfType(trace.Request, BlockToolDefinition)
	require.Len(t, defs, 1)
	assert.Equal(t, "lookup", defs[0].Name)
	assert.Equal(t, "crm", defs[0].Meta["namespace"])
	assert.Equal(t, "tools", defs[0].Meta["source"])
}

func TestBuildResponsesTopLevelCustomToolKeepsItsName(t *testing.T) {
	trace, err := Build(Input{Protocol: "openairesponses", Request: []byte(`{"model":"m","input":"hi","tools":[{"type":"custom","name":"apply_patch","description":"Apply a patch","format":{"type":"text"}},{"type":"web_search"}]}`)})
	require.NoError(t, err)
	defs := blocksOfType(trace.Request, BlockToolDefinition)
	require.Len(t, defs, 2)

	assert.Equal(t, "apply_patch", defs[0].Name)
	assert.Equal(t, "custom", defs[0].Meta["toolType"])
	assert.Equal(t, "web_search", defs[1].Name)
	assert.Equal(t, "web_search", defs[1].Meta["toolType"])
}
