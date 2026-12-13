// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestfacts_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/catalog/requestfacts"
)

var (
	chatDiscriminators      = []string{"messages[].role", "messages[].content[].type", "tool_choice.type", "tool_choice.function.name"}
	responsesDiscriminators = []string{
		"tools[].type", "input[].type", "input[].role", "input[].content[].type", "input[].output[].type",
		"messages[].type", "messages[].role", "messages[].content[].type", "messages[].output[].type",
		"tool_choice.type", "tool_choice.name", "tool_choice.function.name",
	}
	messagesDiscriminators = []string{"messages[].role", "messages[].content[].type", "tool_choice.type", "tool_choice.name"}
	geminiDiscriminators   = []string{
		"contents[].role",
		"contents[].parts[].inlineData.mimeType", "contents[].parts[].inlineData.mime_type",
		"contents[].parts[].inline_data.mimeType", "contents[].parts[].inline_data.mime_type",
		"contents[].parts[].fileData.mimeType", "contents[].parts[].fileData.mime_type",
		"contents[].parts[].file_data.mimeType", "contents[].parts[].file_data.mime_type",
		"toolConfig.functionCallingConfig.mode", "toolConfig.function_calling_config.mode",
		"tool_config.functionCallingConfig.mode", "tool_config.function_calling_config.mode",
	}
)

var discriminatorCases = map[string][]string{
	"openai.conversation.chat_completions.create":        chatDiscriminators,
	"xai.conversation.chat_completions.create":           chatDiscriminators,
	"openai.conversation.responses.create":               responsesDiscriminators,
	"xai.conversation.responses.create":                  responsesDiscriminators,
	"anthropic.conversation.anthropic_messages.create":   messagesDiscriminators,
	"xai.conversation.anthropic_messages.create":         messagesDiscriminators,
	"google.conversation.gemini_generate_content.create": geminiDiscriminators,
}

func bodyAt(t *testing.T, path string, v any) []byte {
	t.Helper()
	body, err := json.Marshal(nodeAt(strings.Split(path, "."), v))
	require.NoError(t, err)
	return body
}

func nodeAt(segs []string, v any) any {
	if len(segs) == 0 {
		return v
	}
	name, isArray := strings.CutSuffix(segs[0], "[]")
	child := nodeAt(segs[1:], v)
	if isArray {
		return map[string]any{name: []any{child}}
	}
	return map[string]any{name: child}
}

func extractAt(t *testing.T, key string, body []byte) error {
	t.Helper()
	ep, ok := catalog.EndpointByID(key)
	require.True(t, ok, key)
	u, err := url.Parse(defaultPath(catalog.AdapterFor(ep)))
	require.NoError(t, err)
	vars, _, matched := catalog.MatchEndpoint(ep, u.Path, u.Query())
	require.True(t, matched, key)
	_, err = requestfacts.Extract(context.Background(), requestfacts.Request{
		Endpoint: ep, ContentType: "application/json", Body: body, PathVars: vars, Query: u.Query(),
	}, requestfacts.Options{})
	return err
}

func TestDiscriminatorsTypeCheckedAtIngress(t *testing.T) {
	wrong := []struct {
		value any
		kind  string
	}{{map[string]any{}, "an object"}, {[]any{}, "an array"}, {5, "a number"}, {true, "a boolean"}}
	for _, key := range slices.Sorted(maps.Keys(discriminatorCases)) {
		for _, path := range discriminatorCases[key] {
			t.Run(key+"/"+path, func(t *testing.T) {
				for _, w := range wrong {
					err := extractAt(t, key, bodyAt(t, path, w.value))
					var te *requestfacts.FieldTypeError
					require.True(t, errors.As(err, &te), "value %v: err = %v, want a FieldTypeError", w.value, err)
					require.Equal(t, path, te.Path)
					require.Equal(t, catgen.RequestFeatureValueTypeString, te.Want)
					require.ErrorIs(t, err, requestfacts.ErrMalformedRequest)
					p, text, ok := requestfacts.FieldProblem(err)
					require.True(t, ok)
					require.Equal(t, path, p)
					require.Equal(t, path+" must be a string, got "+w.kind, text)
				}
				for _, v := range []any{"image", nil} {
					require.NoError(t, extractAt(t, key, bodyAt(t, path, v)), "value %v", v)
				}
			})
		}
	}
}

var (
	chatKeys      = []string{"openai.conversation.chat_completions.create", "xai.conversation.chat_completions.create"}
	responsesKeys = []string{"openai.conversation.responses.create", "xai.conversation.responses.create"}
	messagesKeys  = []string{"anthropic.conversation.anthropic_messages.create", "xai.conversation.anthropic_messages.create"}
	geminiKeys    = []string{"google.conversation.gemini_generate_content.create"}
)

func defaultPath(adapter string) string {
	switch adapter {
	case "openaicompat":
		return "/v1/chat/completions"
	case "anthropic":
		return "/v1/messages"
	case "openairesponses":
		return "/v1/responses"
	}
	return "/v1beta/models/gemini-2.5-flash:generateContent"
}

var (
	wholeIntegers = []string{`1.0`, `1e3`, `1E3`, `2.5e2`, `1000.000`}
	notIntegers   = []string{`1.5`, `1e-3`, `1e19`, `-1e19`}
)

var documentedForms = []struct {
	keys           []string
	path           string
	valid, invalid []string
}{

	{chatKeys, "model", []string{`"gpt-4o"`}, []string{`5`}},
	{chatKeys, "stream", []string{`true`, `false`, `null`}, []string{`"yes"`}},
	{chatKeys, "messages", []string{
		`[]`, `[{"role":"user","content":"hi"}]`, `[{"role":"assistant","content":null}]`,
		`[{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image_url","image_url":{"url":"https://x/a.png"}}]}]`,
	}, []string{`{}`, `"hi"`, `[{"role":5}]`, `[{"role":"user","content":[{"type":{}}]}]`, `[{"role":"user","content":5}]`, `[{"role":"user","content":{"type":"text"}}]`}},
	{chatKeys, "tools", []string{`[]`, `[{"type":"function","function":{"name":"f"}}]`}, []string{`{}`, `"f"`}},
	{chatKeys, "tool_choice", []string{
		`"none"`, `"auto"`, `"required"`, `null`,
		`{"type":"function","function":{"name":"f"}}`,
		`{"type":"allowed_tools","allowed_tools":{"mode":"auto","tools":[{"type":"function","function":{"name":"f"}}]}}`,
		`{"type":"custom","custom":{"name":"c"}}`,
	}, []string{`3`, `[]`, `true`, `{"type":{}}`, `{"type":"function","function":"f"}`, `{"type":"function","function":{"name":5}}`}},
	{chatKeys, "response_format", []string{`{"type":"text"}`, `{"type":"json_object"}`, `{"type":"json_schema","json_schema":{"name":"x","schema":{"type":"object"}}}`}, []string{`"json"`, `{"type":5}`}},
	{chatKeys, "max_completion_tokens", slices.Concat([]string{`16`, `null`}, wholeIntegers), slices.Concat([]string{`"16"`}, notIntegers)},
	{chatKeys, "max_tokens", slices.Concat([]string{`16`, `null`}, wholeIntegers), slices.Concat([]string{`"16"`}, notIntegers)},
	{chatKeys, "n", slices.Concat([]string{`1`, `null`}, wholeIntegers), slices.Concat([]string{`"1"`}, notIntegers)},
	{chatKeys, "reasoning_effort", []string{`"none"`, `"minimal"`, `"low"`, `"medium"`, `"high"`, `"xhigh"`}, []string{`5`}},
	{chatKeys, "service_tier", []string{`"auto"`, `"default"`, `"flex"`, `"priority"`, `"scale"`}, []string{`1`}},
	{chatKeys, "prompt_cache_key", []string{`"k"`, `null`}, []string{`5`}},
	{chatKeys[:1], "modalities", []string{`["text"]`, `["text","audio"]`, `["text","image"]`}, []string{`"text"`, `[5]`}},
	{chatKeys[:1], "metadata", []string{`{"k":"v"}`, `{}`, `null`}, []string{`{"k":5}`, `"k"`}},
	{chatKeys[:1], "prompt_cache_retention", []string{`"in-memory"`, `"24h"`}, []string{`24`}},

	{responsesKeys, "model", []string{`"gpt-5"`}, []string{`5`}},
	{responsesKeys, "conversation", []string{`"conv_1"`, `{"id":"conv_1"}`, `null`}, []string{`5`, `[]`, `{"id":5}`}},
	{responsesKeys, "input", []string{
		`"hi"`,
		`[{"role":"user","content":"hi"}]`,
		`[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"},{"type":"input_image","image_url":"https://x/a.png"}]}]`,
		`[{"type":"function_call_output","call_id":"c","output":"ok"}]`,
		`[{"type":"function_call_output","call_id":"c","output":[{"type":"input_text","text":"ok"}]}]`,
		`[{"type":"computer_call_output","call_id":"c","output":{"type":"computer_screenshot","image_url":"https://x/s.png"}}]`,
		`[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"e"}]`,
	}, []string{
		`5`, `{}`, `true`,
		`[{"type":5}]`, `[{"role":{}}]`, `[{"type":"message","role":"user","content":[{"type":5}]}]`,
		`[{"role":"user","content":5}]`, `[{"role":"user","content":{"type":"input_text"}}]`,
	}},
	{responsesKeys, "messages", []string{`[{"role":"user","content":"hi"}]`, `null`}, []string{`{}`, `"hi"`, `[{"role":"user","content":5}]`}},
	{responsesKeys, "tools", []string{`[]`, `[{"type":"function","name":"f"}]`, `[{"type":"web_search"}]`}, []string{`{}`, `"f"`, `[{"type":5}]`}},
	{responsesKeys, "tool_choice", []string{
		`"none"`, `"auto"`, `"required"`, `null`,
		`{"type":"allowed_tools","mode":"auto","tools":[{"type":"function","name":"f"}]}`,
		`{"type":"file_search"}`, `{"type":"web_search_preview"}`,
		`{"type":"function","name":"f"}`, `{"type":"mcp","server_label":"s","name":"t"}`, `{"type":"custom","name":"c"}`,
	}, []string{`3`, `true`, `{"type":5}`, `{"type":"function","name":5}`}},
	{responsesKeys, "text", []string{`{"format":{"type":"text"}}`, `{"format":{"type":"json_schema","name":"x","schema":{}}}`, `{"verbosity":"low"}`, `null`}, []string{`"text"`, `{"format":"text"}`}},
	{responsesKeys, "reasoning", []string{`{"effort":"low","summary":"auto"}`, `null`}, []string{`"low"`}},
	{responsesKeys, "store", []string{`true`, `false`, `null`}, []string{`"yes"`}},
	{responsesKeys, "stream", []string{`true`, `false`}, []string{`1`}},
	{responsesKeys, "max_output_tokens", slices.Concat([]string{`16`, `null`}, wholeIntegers), slices.Concat([]string{`"16"`}, notIntegers)},
	{responsesKeys, "max_completion_tokens", slices.Concat([]string{`16`, `null`}, wholeIntegers), slices.Concat([]string{`"16"`}, notIntegers)},
	{responsesKeys, "previous_response_id", []string{`"resp_1"`, `null`}, []string{`5`}},
	{responsesKeys, "prompt_cache_key", []string{`"k"`}, []string{`5`}},
	{responsesKeys, "prompt_cache_retention", []string{`"in-memory"`, `"24h"`}, []string{`24`}},
	{responsesKeys, "metadata", []string{`{"k":"v"}`, `null`}, []string{`{"k":5}`}},
	{responsesKeys, "service_tier", []string{`"auto"`, `"default"`, `"flex"`, `"priority"`}, []string{`1`}},

	{messagesKeys, "model", []string{`"claude-sonnet-4-5"`}, []string{`5`}},
	{messagesKeys, "max_tokens", slices.Concat([]string{`1024`}, wholeIntegers), slices.Concat([]string{`"1024"`}, notIntegers)},
	{messagesKeys, "stream", []string{`true`, `false`}, []string{`"true"`}},
	{messagesKeys, "messages", []string{`[{"role":"user","content":"hi"}]`, `[{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}}]}]`}, []string{`{}`, `"hi"`, `[{"role":5}]`, `[{"role":"user","content":[{"type":{}}]}]`, `[{"role":"user","content":5}]`, `[{"role":"user","content":{"type":"text","text":"hi"}}]`}},
	{messagesKeys, "tools", []string{`[{"name":"t","input_schema":{"type":"object"}}]`, `[{"type":"web_search_20250305","name":"web_search"}]`}, []string{`{}`, `"t"`}},
	{messagesKeys, "tool_choice", []string{`{"type":"auto"}`, `{"type":"any"}`, `{"type":"tool","name":"t"}`, `{"type":"none"}`, `{"type":"auto","disable_parallel_tool_use":true}`, `"auto"`}, []string{`3`, `[]`, `{"type":5}`, `{"type":"tool","name":5}`}},
	{messagesKeys, "metadata", []string{`{"user_id":"u"}`, `{"user_id":null}`, `{}`}, []string{`{"user_id":5}`}},
	{messagesKeys[:1], "thinking", []string{`{"type":"enabled","budget_tokens":1024}`, `{"type":"enabled","budget_tokens":1.024e3}`, `{"type":"disabled"}`, `{"type":"adaptive"}`, `{"type":"enabled","budget_tokens":2048,"display":"omitted"}`}, []string{`"enabled"`, `{"type":"sometimes"}`, `{"type":"enabled","budget_tokens":"1024"}`, `{"type":"enabled","budget_tokens":1024.5}`}},
	{messagesKeys[:1], "output_config", []string{`{"effort":"low"}`, `{"effort":"medium"}`, `{"effort":"high"}`, `{"effort":"max"}`, `{"format":{"type":"json_schema","schema":{"type":"object"}}}`}, []string{`"high"`, `{"effort":"ultra"}`, `{"format":"json"}`}},
	{messagesKeys[:1], "service_tier", []string{`"auto"`, `"standard_only"`}, []string{`1`}},
	{messagesKeys[:1], "cache_control", []string{`{"type":"ephemeral"}`, `{"type":"ephemeral","ttl":"5m"}`, `{"type":"ephemeral","ttl":"1h"}`}, []string{`"ephemeral"`, `{"type":"ephemeral","ttl":60}`}},

	{geminiKeys, "contents", []string{
		`[{"role":"user","parts":[{"text":"hi"}]}]`,
		`[{"parts":[{"inlineData":{"mimeType":"image/png","data":"AA=="}}]}]`,
		`[{"parts":[{"fileData":{"mimeType":"application/pdf","fileUri":"gs://b/a.pdf"}}]}]`,
	}, []string{`{}`, `"hi"`, `[{"role":5}]`, `[{"parts":[{"inlineData":{"mimeType":5,"data":"AA=="}}]}]`, `[{"parts":{}}]`, `[{"parts":"hi"}]`}},
	{geminiKeys, "generationConfig", []string{
		`{"responseMimeType":"application/json","responseSchema":{"type":"OBJECT"}}`,
		`{"responseMimeType":"text/plain"}`,
		`{"responseJsonSchema":{"type":"object"}}`, `{"responseJsonSchema":true}`,
		`{"responseModalities":["TEXT","IMAGE"]}`,
		`{"thinkingConfig":{"thinkingBudget":0}}`, `{"thinkingConfig":{"thinkingBudget":-1}}`, `{"thinkingConfig":{"thinkingBudget":1.024e3}}`, `{"thinkingConfig":{"thinkingLevel":"low"}}`,
		`{"candidateCount":1,"maxOutputTokens":16}`, `{"candidateCount":1.0,"maxOutputTokens":1e3}`,
	}, []string{
		`"x"`, `{"responseSchema":"x"}`, `{"responseModalities":"TEXT"}`, `{"responseModalities":[5]}`, `{"maxOutputTokens":"16"}`, `{"thinkingConfig":5}`,
		`{"maxOutputTokens":16.5}`, `{"candidateCount":1e19}`, `{"thinkingConfig":{"thinkingBudget":0.5}}`,
	}},
	{geminiKeys, "toolConfig", []string{`{"functionCallingConfig":{"mode":"AUTO"}}`, `{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["f"]}}`}, []string{`"AUTO"`, `{"functionCallingConfig":"AUTO"}`, `{"functionCallingConfig":{"mode":5}}`}},
	{geminiKeys, "tools", []string{`[{"functionDeclarations":[{"name":"f"}]}]`, `[{"function_declarations":[]}]`, `[{"googleSearch":{}}]`, `[{"urlContext":{}}]`}, []string{`{}`, `"f"`, `[{"functionDeclarations":""}]`, `[{"functionDeclarations":{"name":"f"}}]`, `[{"function_declarations":5}]`}},
	{geminiKeys, "cachedContent", []string{`"cachedContents/c1"`}, []string{`5`}},
}

func TestConsumedFieldsAcceptDocumentedForms(t *testing.T) {
	for _, c := range documentedForms {
		for _, key := range c.keys {
			t.Run(key+"/"+c.path, func(t *testing.T) {
				for _, raw := range c.valid {
					require.NoError(t, extractAt(t, key, bodyAt(t, c.path, json.RawMessage(raw))), "documented form %s", raw)
				}
				for _, raw := range c.invalid {
					err := extractAt(t, key, bodyAt(t, c.path, json.RawMessage(raw)))
					require.ErrorIs(t, err, requestfacts.ErrMalformedRequest, "form %s", raw)
					p, _, ok := requestfacts.FieldProblem(err)
					require.True(t, ok, "form %s: err = %v, want a field error", raw, err)
					require.True(t, p == c.path || strings.HasPrefix(p, c.path+".") || strings.HasPrefix(p, c.path+"[]"), "form %s: field %s is not under %s", raw, p, c.path)
				}
			})
		}
	}
}

type quirkFacts struct {
	model        string
	maxTokens    int64
	hasMaxTokens bool
	messages     int
	tools        bool
	stream       bool
	respFormat   bool
	reasonMode   string
	budget       int64
	hasBudget    bool
	metadata     map[string]string
}

func quirkFactsOf(res requestfacts.Result) quirkFacts {
	n, ok := res.MaxOutputTokens()
	budget, hasBudget := res.ReasoningBudget()
	return quirkFacts{
		model: res.Model(), maxTokens: n, hasMaxTokens: ok, messages: res.MessageCount(), tools: res.HasTools(),
		stream: res.Stream, respFormat: res.HasResponseFormat(), reasonMode: res.ReasoningMode(),
		budget: budget, hasBudget: hasBudget, metadata: res.Metadata(),
	}
}

func TestDecoderQuirkRules(t *testing.T) {
	read := func(key, body string) (requestfacts.Result, error) {
		ep, ok := catalog.EndpointByID(key)
		require.True(t, ok, key)
		u, err := url.Parse(defaultPath(catalog.AdapterFor(ep)))
		require.NoError(t, err)
		vars, _, matched := catalog.MatchEndpoint(ep, u.Path, u.Query())
		require.True(t, matched, key)
		return requestfacts.Extract(context.Background(), requestfacts.Request{Endpoint: ep, ContentType: "application/json", Body: []byte(body), PathVars: vars, Query: u.Query()}, requestfacts.Options{})
	}
	for _, tc := range decoderQuirks {
		t.Run(tc.name, func(t *testing.T) {
			res, err := read(tc.key, tc.body)
			if tc.problem != "" {
				require.ErrorIs(t, err, requestfacts.ErrMalformedRequest)
				_, text, ok := requestfacts.FieldProblem(err)
				require.True(t, ok, "err = %v", err)
				require.Equal(t, tc.problem, text)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, quirkFactsOf(res))
		})
	}
}

var quirkChat, quirkMessages, quirkGemini = chatKeys[0], messagesKeys[0], geminiKeys[0]

func escapedName(name string) string {
	var b strings.Builder
	for _, r := range name {
		fmt.Fprintf(&b, "%cu%04x", '\\', r)
	}
	return b.String()
}

var decoderQuirks = []struct {
	name, key, body string
	want            quirkFacts
	problem         string
}{

	{name: "Model is not model", key: quirkChat, body: `{"Model":"gpt-4o","messages":[]}`, want: quirkFacts{}},
	{name: "MAX_TOKENS is not max_tokens", key: quirkChat, body: `{"model":"m","MAX_TOKENS":5,"Messages":[{}]}`, want: quirkFacts{model: "m"}},
	{name: "json_sChemA is not json_schema", key: quirkChat, body: `{"model":"m","response_format":{"type":"json_schema","json_sChemA":{"name":{}}}}`, want: quirkFacts{model: "m", respFormat: true}},
	{name: "Kelvin sign is not k", key: quirkMessages, body: `{"model":"m","max_tokens":4,"thinking":{"type":"enabled","budget_toKens":5}}`, want: quirkFacts{model: "m", maxTokens: 4, hasMaxTokens: true, reasonMode: "enabled"}},
	{name: "budget_tokens is read", key: quirkMessages, body: `{"model":"m","max_tokens":4,"thinking":{"type":"enabled","budget_tokens":5}}`, want: quirkFacts{model: "m", maxTokens: 4, hasMaxTokens: true, reasonMode: "enabled", budget: 5, hasBudget: true}},
	{name: "Contents is not contents", key: quirkGemini, body: `{"Contents":[{"parts":[]}]}`, want: quirkFacts{model: "gemini-2.5-flash"}},

	{name: "escaped model", key: quirkChat, body: `{"` + escapedName("model") + `":"gpt-4o","max` + escapedName("_") + `tokens":8}`, want: quirkFacts{model: "gpt-4o", maxTokens: 8, hasMaxTokens: true}},
	{name: "escaped name still validated", key: quirkChat, body: `{"model":"m","` + escapedName("max_tokens") + `":1.5}`, problem: "max_tokens must be an integer, got a number with a fractional part"},

	{name: "last model wins", key: quirkChat, body: `{"model":"a","model":"b"}`, want: quirkFacts{model: "b"}},
	{name: "escaped duplicate", key: quirkChat, body: `{"model":"a","` + escapedName("model") + `":"b"}`, want: quirkFacts{model: "b"}},
	{name: "null then value", key: quirkChat, body: `{"model":null,"model":"b","max_tokens":5,"max_tokens":7}`, want: quirkFacts{model: "b", maxTokens: 7, hasMaxTokens: true}},
	{name: "value then null", key: quirkChat, body: `{"model":"a","model":null}`, want: quirkFacts{}},
	{name: "last object wins", key: quirkMessages, body: `{"model":"m","thinking":{"type":"enabled","budget_tokens":5},"thinking":{"type":"disabled"}}`, want: quirkFacts{model: "m", reasonMode: "disabled"}},
	{name: "nested duplicate", key: quirkChat, body: `{"model":"m","messages":[{"role":"user","role":"assistant","content":"x"}],"stream":false,"stream":true}`, want: quirkFacts{model: "m", messages: 1, stream: true}},
	{name: "mixed number and string", key: quirkChat, body: `{"model":5,"model":"x"}`, problem: "duplicate member model has values of different types (number, string)"},
	{name: "mixed array and object", key: quirkChat, body: `{"model":"m","tools":[],"tools":{}}`, problem: "duplicate member tools has values of different types (array, object)"},
	{name: "mixed inside an array element", key: quirkChat, body: `{"model":"m","messages":[{"role":"user","role":1}]}`, problem: "duplicate member messages[].role has values of different types (string, number)"},

	{name: "negative zero", key: quirkChat, body: `{"model":"m","max_tokens":-0}`, want: quirkFacts{model: "m", maxTokens: 0, hasMaxTokens: true}},
	{name: "exponent", key: quirkChat, body: `{"model":"m","max_tokens":1E3}`, want: quirkFacts{model: "m", maxTokens: 1000, hasMaxTokens: true}},
	{name: "big integer", key: quirkChat, body: `{"model":"m","max_tokens":123456789012345678901234567890}`, problem: "max_tokens must be an integer, got a number outside the 64-bit integer range"},

	{name: "nulls are absent", key: quirkChat, body: `{"model":null,"messages":null,"tools":null,"stream":null,"max_tokens":null,"metadata":null,"response_format":null}`, want: quirkFacts{}},
	{name: "anthropic nulls", key: quirkMessages, body: `{"model":"m","max_tokens":null,"thinking":null,"metadata":{"user_id":null}}`, want: quirkFacts{model: "m", metadata: map[string]string{"user_id": ""}}},
}

func TestIntegerFieldsReadWholeNumbers(t *testing.T) {
	read := func(key, body string) (requestfacts.Result, error) {
		ep, ok := catalog.EndpointByID(key)
		require.True(t, ok, key)
		u, err := url.Parse(defaultPath(catalog.AdapterFor(ep)))
		require.NoError(t, err)
		vars, _, matched := catalog.MatchEndpoint(ep, u.Path, u.Query())
		require.True(t, matched, key)
		return requestfacts.Extract(context.Background(), requestfacts.Request{Endpoint: ep, ContentType: "application/json", Body: []byte(body), PathVars: vars, Query: u.Query()}, requestfacts.Options{})
	}
	res, err := read(chatKeys[0], `{"model":"gpt-4o","max_tokens":1e3,"n":2.0}`)
	require.NoError(t, err)
	n, ok := res.MaxOutputTokens()
	require.True(t, ok)
	require.EqualValues(t, 1000, n)
	choices, ok := res.Facts.Int(catgen.RequestFeatureFeatureChoicesCount)
	require.True(t, ok)
	require.EqualValues(t, 2, choices)
	res, err = read(messagesKeys[0], `{"model":"claude-sonnet-4-5","max_tokens":4.096e3,"thinking":{"type":"enabled","budget_tokens":1.024e3}}`)
	require.NoError(t, err)
	budget, ok := res.ReasoningBudget()
	require.True(t, ok)
	require.EqualValues(t, 1024, budget)
	res, err = read(geminiKeys[0], `{"contents":[],"generationConfig":{"maxOutputTokens":3e1,"thinkingConfig":{"thinkingBudget":5.12e2}}}`)
	require.NoError(t, err)
	budget, ok = res.ReasoningBudget()
	require.True(t, ok)
	require.EqualValues(t, 512, budget)
	for body, text := range map[string]string{
		`{"model":"gpt-4o","max_tokens":1.5}`:  "max_tokens must be an integer, got a number with a fractional part",
		`{"model":"gpt-4o","max_tokens":1e19}`: "max_tokens must be an integer, got a number outside the 64-bit integer range",
	} {
		_, err := read(chatKeys[0], body)
		_, got, ok := requestfacts.FieldProblem(err)
		require.True(t, ok, body)
		require.Equal(t, text, got, body)
	}
}

func TestConversationBodiesMustBeObjects(t *testing.T) {
	keys := slices.Concat(chatKeys, responsesKeys, messagesKeys, geminiKeys)
	for _, key := range keys {
		for _, body := range []string{`null`, `[]`, `[{"model":"m"}]`, `"x"`, `1`, `true`} {
			err := extractAt(t, key, []byte(body))
			require.ErrorIs(t, err, requestfacts.ErrMalformedRequest, "%s: body %s", key, body)
			require.ErrorContains(t, err, "body is not a JSON object", "%s: body %s", key, body)
			_, _, fieldErr := requestfacts.FieldProblem(err)
			require.False(t, fieldErr, "%s: body %s reported as a field error", key, body)
		}
		require.NoError(t, extractAt(t, key, []byte(`{}`)), key)
	}
}

func TestContainsReadsStringElements(t *testing.T) {
	cases := []struct{ key, path string }{
		{"openai.conversation.chat_completions.create", "modalities"},
		{"google.conversation.gemini_generate_content.create", "generationConfig.responseModalities"},
	}
	for _, c := range cases {
		err := extractAt(t, c.key, bodyAt(t, c.path, []any{"text", map[string]any{}}))
		var te *requestfacts.FieldTypeError
		require.True(t, errors.As(err, &te), "%s: err = %v", c.key, err)
		require.Equal(t, c.path+"[]", te.Path)
		require.NoError(t, extractAt(t, c.key, bodyAt(t, c.path, []any{"text", nil})))
	}
}

func TestDiscriminatorCasesCoverCatalog(t *testing.T) {
	for key, paths := range discriminatorCases {
		ep, ok := catalog.EndpointByID(key)
		require.True(t, ok, key)
		checked := map[string]bool{}
		for _, f := range ep.RequestFeatures {
			for _, p := range f.Paths {
				for _, d := range selectorMembers(p.Path) {
					require.Contains(t, paths, d, "%s: selector member %s of %s is not in the table", key, d, p.Path)
				}
				if f.ValueType == catgen.RequestFeatureValueTypeString {
					checked[p.Path] = true
				}
			}
		}
		for _, p := range paths {
			require.True(t, checked[p], "%s: %s is not checked as a string by any feature", key, p)
		}
	}
}

func selectorMembers(path string) []string {
	var out []string
	var prefix []string
	for _, seg := range strings.Split(path, ".") {
		name, selector, hasSelector := strings.Cut(seg, "(")
		if hasSelector {
			member, _, _ := strings.Cut(selector, "=")
			out = append(out, strings.Join(append(slices.Clone(prefix), name, member), "."))
		}
		prefix = append(prefix, name)
	}
	return out
}
