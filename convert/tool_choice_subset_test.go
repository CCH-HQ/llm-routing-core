// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const subsetToolSchema = `{"type":"object","properties":{"title":{"type":"string"}}}`

type subsetFormat struct {
	codec, endpoint, model string

	namespace, carrier string
	body               func(tools, allowed []string, mode string) string

	choice string
}

func subsetList(names []string, format string) string {
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = fmt.Sprintf(format, name)
	}
	return strings.Join(parts, ",")
}

var subsetFormats = []subsetFormat{
	{codec: "openai_responses", endpoint: "openai.conversation.responses.create", model: "gpt-4o", namespace: "openai", carrier: "allowedTools.toolNames", choice: "tool_choice",
		body: func(tools, allowed []string, mode string) string {
			return `{"model":"gpt-4o","input":[{"role":"user","content":[{"type":"input_text","text":"Find a book about teapots."}]}],` +
				`"tools":[` + subsetList(tools, `{"type":"function","name":%q,"description":"d","parameters":`+subsetToolSchema+`}`) + `],` +
				`"tool_choice":{"type":"allowed_tools","mode":"` + mode + `","tools":[` + subsetList(allowed, `{"type":"function","name":%q}`) + `]}}`
		}},
	{codec: "openai_chat", endpoint: "openai.conversation.chat_completions.create", model: "gpt-4o", namespace: "openai", carrier: "allowedTools.toolNames", choice: "tool_choice",
		body: func(tools, allowed []string, mode string) string {
			return `{"model":"gpt-4o","messages":[{"role":"user","content":"Find a book about teapots."}],` +
				`"tools":[` + subsetList(tools, `{"type":"function","function":{"name":%q,"description":"d","parameters":`+subsetToolSchema+`}}`) + `],` +
				`"tool_choice":{"type":"allowed_tools","allowed_tools":{"mode":"` + mode + `","tools":[` + subsetList(allowed, `{"type":"function","function":{"name":%q}}`) + `]}}}`
		}},
	{codec: "google_generate_content", endpoint: "google.conversation.gemini_generate_content.create", model: "gemini-2.5-pro", namespace: "google", carrier: "allowedFunctionNames", choice: "toolConfig",
		body: func(tools, allowed []string, mode string) string {
			geminiMode := "VALIDATED"
			if mode == "required" {
				geminiMode = "ANY"
			}
			return `{"contents":[{"role":"user","parts":[{"text":"Find a book about teapots."}]}],` +
				`"tools":[{"functionDeclarations":[` + subsetList(tools, `{"name":%q,"description":"d","parameters":`+subsetToolSchema+`}`) + `]}],` +
				`"toolConfig":{"functionCallingConfig":{"mode":"` + geminiMode + `","allowedFunctionNames":[` + subsetList(allowed, `%q`) + `]}}}`
		}},
}

func subsetJSONEqual(a, b string) bool {
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return string(xa) == string(ya)
}

var subsetNamePool = []string{"lookup_book", "dim_lamp", "brew_tea", "shelve_book", "polish_teapot", "trim_wick"}

func TestPropertyAllowedToolSubsetSurvivesDecodeAndEncode(t *testing.T) {
	eng := convert.NewDefault()
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(subsetFormats).Draw(rt, "source")
		dst := src
		if src.namespace == "openai" && rapid.Bool().Draw(rt, "cross") {
			dst = subsetFormats[rapid.IntRange(0, 1).Draw(rt, "target")]
		}
		mode := rapid.SampledFrom([]string{"auto", "required"}).Draw(rt, "mode")
		tools := subsetNamePool[:rapid.IntRange(3, len(subsetNamePool)).Draw(rt, "tools")]

		size := rapid.IntRange(2, len(tools)-1).Draw(rt, "subset_size")
		skip := rapid.IntRange(0, len(tools)-size).Draw(rt, "subset_offset")
		allowed := tools[skip : skip+size]

		srcCodec, _ := eng.Codec(src.codec)
		dstCodec, _ := eng.Codec(dst.codec)
		req, _, err := srcCodec.DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, convPBTNewWire([]byte(src.body(tools, allowed, mode))))
		if err != nil {
			rt.Fatalf("decode %s: %v", src.codec, err)
		}
		if got := req.Language.ToolChoice; got == nil || string(got.Type) != mode || got.ToolName != nil {
			rt.Fatalf("%s: canonical toolChoice = %+v, want type %s", src.codec, got, mode)
		}
		var carried []string
		for _, n := range gjson.GetBytes(req.Language.ProviderOptions[src.namespace], src.carrier).Array() {
			carried = append(carried, n.String())
		}
		if !slices.Equal(carried, allowed) {
			rt.Fatalf("%s: providerOptions.%s.%s = %v, want %v", src.codec, src.namespace, src.carrier, carried, allowed)
		}
		wire, _, err := dstCodec.EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec, WriteModel: true}, req)
		if err != nil {
			rt.Fatalf("encode %s -> %s: %v", src.codec, dst.codec, err)
		}
		want := gjson.Get(dst.body(tools, allowed, mode), dst.choice).Raw
		if got := gjson.GetBytes(wire.Body, dst.choice).Raw; !subsetJSONEqual(got, want) {
			rt.Fatalf("%s -> %s: %s = %s, want %s", src.codec, dst.codec, dst.choice, got, want)
		}
	})
}

func TestResponsesAllowedToolEntriesRoundTrip(t *testing.T) {
	const entries = `[{"type":"function","name":"lookup_book"},{"type":"mcp","server_label":"deepwiki"},{"type":"image_generation"},{"type":"custom","name":"lamp_script"}]`
	body := `{"model":"gpt-5","input":"Find a book about teapots.","tools":[` +
		`{"type":"function","name":"lookup_book","description":"d","parameters":` + subsetToolSchema + `},` +
		`{"type":"function","name":"dim_lamp","description":"d","parameters":` + subsetToolSchema + `},` +
		`{"type":"mcp","server_label":"deepwiki","server_url":"https://mcp.example.com/deepwiki"},` +
		`{"type":"mcp","server_label":"gutenberg","server_url":"https://mcp.example.com/gutenberg"},` +
		`{"type":"image_generation"},{"type":"custom","name":"lamp_script","description":"d"}],` +
		`"tool_choice":{"type":"allowed_tools","mode":"required","tools":` + entries + `}}`
	codec, err := convert.NewDefault().Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "gpt-5", Endpoint: "openai.conversation.responses.create", ClientCodec: "openai_responses", WriteModel: true}
	req, _, err := codec.DecodeRequest(call, convPBTNewWire([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := gjson.GetBytes(req.Language.ProviderOptions["openai"], "allowedTools").Raw, `{"mode":"required","toolNames":["lookup_book","mcp:deepwiki","image_generation","lamp_script"]}`; !subsetJSONEqual(got, want) {
		t.Fatalf("providerOptions.openai.allowedTools = %s, want %s", got, want)
	}
	wire, _, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := gjson.GetBytes(wire.Body, "tool_choice").Raw, `{"type":"allowed_tools","mode":"required","tools":`+entries+`}`; !subsetJSONEqual(got, want) {
		t.Fatalf("tool_choice = %s, want %s", got, want)
	}
	if got := gjson.GetBytes(wire.Body, "tools.#").Int(); got != 6 {
		t.Fatalf("tools = %s, want all six tools declared", gjson.GetBytes(wire.Body, "tools").Raw)
	}
}

func TestXAIToolChoiceCarriesOnlyTheModeOfASubset(t *testing.T) {
	eng := convert.NewDefault()
	tools, allowed := []string{"lookup_book", "dim_lamp", "brew_tea"}, []string{"lookup_book", "brew_tea"}
	cases := []struct {
		name               string
		source             subsetFormat
		srcCodec           string
		srcEndpoint        string
		dstCodec           string
		dstEndpoint, model string
	}{
		{"xai chat", subsetFormats[1], "openai_chat", "openai.conversation.chat_completions.create", "openai_chat", "xai.conversation.chat_completions.create", "grok-3"},
		{"xai responses", subsetFormats[0], "xai_responses", "xai.conversation.responses.create", "xai_responses", "xai.conversation.responses.create", "grok-4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srcCodec, _ := eng.Codec(tc.srcCodec)
			dstCodec, _ := eng.Codec(tc.dstCodec)
			req, _, err := srcCodec.DecodeRequest(structure.Call{Model: tc.model, Endpoint: tc.srcEndpoint, ClientCodec: tc.srcCodec}, convPBTNewWire([]byte(tc.source.body(tools, allowed, "required"))))
			if err != nil {
				t.Fatal(err)
			}
			wire, warnings, err := dstCodec.EncodeRequest(structure.Call{Model: tc.model, Endpoint: tc.dstEndpoint, ClientCodec: tc.srcCodec, WriteModel: true}, req)
			if err != nil {
				t.Fatal(err)
			}
			if got := gjson.GetBytes(wire.Body, "tool_choice").Raw; got != `"required"` {
				t.Fatalf("tool_choice = %s, want \"required\"", got)
			}
			if !slices.ContainsFunc(warnings, func(w structure.Warning) bool { return w.Feature == structure.FeatureFieldAuditLossy }) {
				t.Fatalf("warnings = %+v, want a lossy field audit for the subset", warnings)
			}
		})
	}
}

func TestAllowedToolSubsetDecodeEdges(t *testing.T) {
	eng := convert.NewDefault()
	one := []string{"lookup_book"}
	tools := []string{"lookup_book", "dim_lamp"}
	geminiBody := func(mode string) string {
		return strings.Replace(subsetFormats[2].body(tools, one, "required"), `"mode":"ANY"`, `"mode":"`+mode+`"`, 1)
	}
	cases := []struct {
		name     string
		format   subsetFormat
		body     string
		wantType v4.LanguageModelToolChoiceType
		wantTool string
		carried  bool
	}{
		{"responses auto with an empty list", subsetFormats[0], subsetFormats[0].body(tools, nil, "auto"), v4.LanguageModelToolChoiceTypeNone, "", false},
		{"chat auto with an empty list", subsetFormats[1], subsetFormats[1].body(tools, nil, "auto"), v4.LanguageModelToolChoiceTypeNone, "", false},
		{"gemini ANY with one function", subsetFormats[2], geminiBody("ANY"), v4.LanguageModelToolChoiceTypeTool, "lookup_book", false},
		{"gemini NONE with names", subsetFormats[2], geminiBody("NONE"), v4.LanguageModelToolChoiceTypeNone, "", false},
		{"gemini VALIDATED with one function", subsetFormats[2], geminiBody("VALIDATED"), v4.LanguageModelToolChoiceTypeAuto, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			codec, _ := eng.Codec(tc.format.codec)
			req, _, err := codec.DecodeRequest(structure.Call{Model: tc.format.model, Endpoint: tc.format.endpoint, ClientCodec: tc.format.codec}, convPBTNewWire([]byte(tc.body)))
			if err != nil {
				t.Fatal(err)
			}
			choice := req.Language.ToolChoice
			if choice == nil || choice.Type != tc.wantType || structure.Deref(choice.ToolName) != tc.wantTool {
				t.Fatalf("toolChoice = %+v, want type %s tool %q", choice, tc.wantType, tc.wantTool)
			}
			if got := gjson.GetBytes(req.Language.ProviderOptions[tc.format.namespace], tc.format.carrier).Exists(); got != tc.carried {
				t.Fatalf("providerOptions.%s = %s, subset carried = %v, want %v", tc.format.namespace, req.Language.ProviderOptions[tc.format.namespace], got, tc.carried)
			}
		})
	}
}

func TestAnthropicToolChoiceNoneFollowsToolHistory(t *testing.T) {
	eng := convert.NewDefault()
	chat, _ := eng.Codec("openai_chat")
	anthropic, _ := eng.Codec("anthropic_messages")
	const tools = `"tools":[{"type":"function","function":{"name":"dim_lamp","description":"d","parameters":` + subsetToolSchema + `}}],"tool_choice":"none"`
	const history = `{"role":"user","content":"Dim the desk lamp."},` +
		`{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function","function":{"name":"dim_lamp","arguments":"{\"title\":\"desk\"}"}}]},` +
		`{"role":"tool","tool_call_id":"call_lamp_1","content":"dimmed"},{"role":"user","content":"Thanks. Which book next?"}`
	cases := []struct {
		name, messages string
		wantTools      []string
		wantChoice     string
	}{
		{"with tool history", history, []string{"dim_lamp"}, `{"type":"none"}`},
		{"without tool history", `{"role":"user","content":"Which book next?"}`, nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"gpt-4o","messages":[` + tc.messages + `],` + tools + `}`
			req, _, err := chat.DecodeRequest(structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.chat_completions.create", ClientCodec: "openai_chat"}, convPBTNewWire([]byte(body)))
			if err != nil {
				t.Fatal(err)
			}
			wire, _, err := anthropic.EncodeRequest(structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.conversation.anthropic_messages.create", ClientCodec: "openai_chat", WriteModel: true}, req)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, n := range gjson.GetBytes(wire.Body, "tools.#.name").Array() {
				names = append(names, n.String())
			}
			if !slices.Equal(names, tc.wantTools) || gjson.GetBytes(wire.Body, "tools").Exists() != (tc.wantTools != nil) {
				t.Fatalf("tools = %s, want %v", gjson.GetBytes(wire.Body, "tools").Raw, tc.wantTools)
			}
			if got := gjson.GetBytes(wire.Body, "tool_choice").Raw; got != tc.wantChoice {
				t.Fatalf("tool_choice = %s, want %s", got, tc.wantChoice)
			}
		})
	}
}
