// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const generateRequest = `{
  "systemInstruction": {"parts": [{"text": "be brief"}]},
  "contents": [
    {"role": "user", "parts": [{"text": "read a.go"}, {"inlineData": {"mimeType": "image/png", "data": "AAAA"}}]},
    {"role": "model", "parts": [{"text": "plan", "thought": true}, {"functionCall": {"name": "Read", "args": {"path": "a.go"}}, "thoughtSignature": "sig-1"}]},
    {"role": "user", "parts": [{"functionResponse": {"name": "Read", "response": {"name": "Read", "content": "package a"}}}]}
  ]
}`

func TestContentsRoundTrip(t *testing.T) {
	dec := &structure.Exchange{Direction: structure.DecodeClientRequest, Call: structure.Call{Model: "gemini-2.5-pro"},
		Canonical: &structure.Doc{JSON: []byte("{}")}, Wire: &structure.Wire{Body: []byte(generateRequest)}}
	if err := DecodeContents(dec); err != nil {
		t.Fatal(err)
	}
	var prompt []composite.Message
	if err := json.Unmarshal([]byte(dec.Canonical.Get("prompt").Raw), &prompt); err != nil {
		t.Fatal(err)
	}
	if len(prompt) != 4 || prompt[3].Tool[0].ToolCallID == nil || *prompt[3].Tool[0].ToolCallID != *prompt[2].Assistant[1].ToolCallID {
		t.Fatalf("prompt: %s", dec.Canonical.Get("prompt").Raw)
	}
	enc := &structure.Exchange{Direction: structure.EncodeUpstreamRequest, Call: structure.Call{Model: "gemini-2.5-pro"},
		Canonical: dec.Canonical, Wire: &structure.Wire{Body: []byte("{}")}}
	if err := ConvertContents(enc); err != nil {
		t.Fatal(err)
	}
	out := gjson.ParseBytes(enc.Wire.Body)
	if out.Get("systemInstruction.parts.0.text").String() != "be brief" {
		t.Fatalf("systemInstruction: %s", enc.Wire.Body)
	}
	model := out.Get("contents.1.parts")
	if !model.Get("0.thought").Bool() || model.Get("1.thoughtSignature").String() != "sig-1" || model.Get("1.functionCall.args.path").String() != "a.go" {
		t.Fatalf("model turn: %s", model.Raw)
	}
	if out.Get("contents.2.parts.0.functionResponse.response.content").String() != "package a" {
		t.Fatalf("function response: %s", enc.Wire.Body)
	}
	if out.Get("contents.1.parts.1.functionCall.id").String() != out.Get("contents.2.parts.0.functionResponse.id").String() {
		t.Fatalf("call and response ids differ: %s", enc.Wire.Body)
	}
}

func TestContentsImageMetadataRoundTrip(t *testing.T) {
	cases := map[string]string{
		"camelCase": `{"contents":[{"role":"user","parts":[` +
			`{"inlineData":{"mimeType":"image/png","data":"AAAA"},"imageMetadata":{"referenceType":"BASE_IMAGE"}},` +
			`{"inlineData":{"mimeType":"image/png","data":"BBBB"},"imageMetadata":{"referenceType":"MASK"}},` +
			`{"text":"replace the mug"}]}]}`,
		"snake_case": `{"contents":[{"role":"user","parts":[` +
			`{"inline_data":{"mime_type":"image/png","data":"AAAA"},"image_metadata":{"reference_type":"BASE_IMAGE"}},` +
			`{"inline_data":{"mime_type":"image/png","data":"BBBB"},"image_metadata":{"reference_type":"MASK"}},` +
			`{"text":"replace the mug"}]}]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			camel := CamelRequestKeys([]byte(body))
			dec := &structure.Exchange{
				Direction: structure.DecodeClientRequest,
				Call:      structure.Call{Model: "gemini-nano-banana-3"},
				Canonical: &structure.Doc{JSON: []byte("{}")},
				Wire:      &structure.Wire{Body: camel},
			}
			if err := DecodeContents(dec); err != nil {
				t.Fatalf("DecodeContents: %v", err)
			}
			enc := &structure.Exchange{
				Direction: structure.EncodeUpstreamRequest,
				Call:      structure.Call{Model: "gemini-nano-banana-3"},
				Canonical: dec.Canonical,
				Wire:      &structure.Wire{Body: []byte("{}")},
			}
			if err := ConvertContents(enc); err != nil {
				t.Fatalf("ConvertContents: %v", err)
			}
			out := gjson.ParseBytes(enc.Wire.Body)
			if got := out.Get("contents.0.parts.0.imageMetadata.referenceType").String(); got != "BASE_IMAGE" {
				t.Fatalf("part[0].imageMetadata.referenceType = %q, want BASE_IMAGE; body=%s", got, enc.Wire.Body)
			}
			if got := out.Get("contents.0.parts.1.imageMetadata.referenceType").String(); got != "MASK" {
				t.Fatalf("part[1].imageMetadata.referenceType = %q, want MASK; body=%s", got, enc.Wire.Body)
			}
			if got := out.Get("contents.0.parts.2.text").String(); got != "replace the mug" {
				t.Fatalf("part[2].text = %q, want replace the mug", got)
			}
		})
	}
}

func TestGemini3MissingSignature(t *testing.T) {
	prompt := `{"prompt":[{"role":"user","content":[{"type":"text","text":"x"}]},{"role":"assistant","content":[{"type":"tool-call","toolCallId":"c1","toolName":"f","input":{}}]}]}`
	x := &structure.Exchange{Direction: structure.EncodeUpstreamRequest, Call: structure.Call{Model: "gemini-3-pro-preview"},
		Canonical: &structure.Doc{JSON: []byte(prompt)}, Wire: &structure.Wire{Body: []byte("{}")}}
	if err := ConvertContents(x); err != nil {
		t.Fatal(err)
	}
	if got := gjson.GetBytes(x.Wire.Body, "contents.1.parts.0.thoughtSignature").String(); got != skipThoughtSignature || len(x.Warnings) != 1 {
		t.Fatalf("signature %q warnings %+v", got, x.Warnings)
	}
}

func TestGemini3ToolResultContent(t *testing.T) {
	output := `{"type":"content","value":[{"type":"text","text":"map"},` +
		`{"type":"file","mediaType":"image/png","data":{"type":"data","data":"AAAA"}},` +
		`{"type":"file","mediaType":"image/jpeg","data":{"type":"url","url":"data:image/jpeg;base64,BBBB"}},` +
		`{"type":"custom","providerOptions":{"anthropic":{"type":"tool-reference","toolName":"lookup"}}}]}`
	prompt := `{"prompt":[{"role":"user","content":[{"type":"text","text":"x"}]},` +
		`{"role":"assistant","content":[{"type":"tool-call","toolCallId":"c1","toolName":"f","input":{},"providerOptions":{"google":{"thoughtSignature":"sig"}}}]},` +
		`{"role":"tool","content":[{"type":"tool-result","toolCallId":"c1","toolName":"f","output":` + output + `}]}]}`
	x := &structure.Exchange{Direction: structure.EncodeUpstreamRequest, Call: structure.Call{Model: "gemini-3-pro-preview"},
		Canonical: &structure.Doc{JSON: []byte(prompt)}, Wire: &structure.Wire{Body: []byte("{}")}}
	if err := ConvertContents(x); err != nil {
		t.Fatal(err)
	}
	fr := gjson.GetBytes(x.Wire.Body, "contents.2.parts.0.functionResponse")
	wantContent := "map\n" + `{"type":"custom","providerOptions":{"anthropic":{"type":"tool-reference","toolName":"lookup"}}}`
	if got := fr.Get("response.content").String(); got != wantContent {
		t.Fatalf("response.content = %q, want %q", got, wantContent)
	}
	parts := fr.Get("parts").Array()
	if len(parts) != 2 ||
		parts[0].Get("inlineData.mimeType").String() != "image/png" || parts[0].Get("inlineData.data").String() != "AAAA" ||
		parts[1].Get("inlineData.mimeType").String() != "image/jpeg" || parts[1].Get("inlineData.data").String() != "BBBB" {
		t.Fatalf("functionResponse.parts = %s", fr.Get("parts").Raw)
	}
}

func TestJSONAccumulator(t *testing.T) {
	a := newJSONAccumulator()
	batches := []string{
		`[{"jsonPath":"$.path","stringValue":"a/","willContinue":true}]`,
		`[{"jsonPath":"$.path","stringValue":"b.go"}]`,
		`[{"jsonPath":"$.opts.limit","numberValue":10},{"jsonPath":"$.opts.tags[0]","stringValue":"x"},{"jsonPath":"$.force","boolValue":true}]`,
	}
	var text string
	for _, b := range batches {
		delta, err := a.process(gjson.Parse(b).Array())
		if err != nil {
			t.Fatal(err)
		}
		text += delta
	}
	final, closing, err := a.finalize()
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"path":"a/b.go","opts":{"limit":10,"tags":["x"]},"force":true}`; final != want {
		t.Fatalf("final %s want %s", final, want)
	}
	if text+closing != final {
		t.Fatalf("deltas %q + %q do not rebuild %q", text, closing, final)
	}
}

func TestMinimumThinkingLevel(t *testing.T) {
	cases := map[string]string{
		"gemini-3-pro-preview":       "minimal",
		"gemini-3.7-flash":           "low",
		"gemini-3.7-flash-lite":      "minimal",
		"models/gemini-flash-latest": "low",
		"gemini-4.0-flash-preview":   "low",
	}
	for model, want := range cases {
		if got := minimumThinkingLevel(model); got != want {
			t.Fatalf("%s: %s want %s", model, got, want)
		}
	}
}

func TestMidConversationSystemMergedIntoSystemInstruction(t *testing.T) {
	const user = `{"role":"user","content":[{"type":"text","text":"hi"}]}`
	const assistant = `{"role":"assistant","content":[{"type":"text","text":"hello"}]}`
	for _, tc := range []struct {
		name, model, prompt, system, firstUser string
		warned                                 bool
	}{
		{
			name: "mid-conversation", model: "gemini-2.5-pro",
			prompt: `[{"role":"system","content":"A"},` + user + `,` + assistant + `,{"role":"system","content":"B"},` + user + `]`,
			system: `[{"text":"A"},{"text":"B"}]`, firstUser: `[{"text":"hi"}]`, warned: true,
		},
		{
			name: "system only after user", model: "gemini-2.5-pro",
			prompt: `[` + user + `,{"role":"system","content":"B"},` + assistant + `]`,
			system: `[{"text":"B"}]`, firstUser: `[{"text":"hi"}]`, warned: true,
		},
		{

			name: "empty mid-conversation", model: "gemini-2.5-pro",
			prompt: `[{"role":"system","content":""},` + user + `,{"role":"system","content":""},` + assistant + `]`,
			system: `[{"text":""}]`, firstUser: `[{"text":"hi"}]`,
		},
		{
			name: "leading only", model: "gemini-2.5-pro",
			prompt: `[{"role":"system","content":"A"},{"role":"system","content":"B"},` + user + `,` + assistant + `]`,
			system: `[{"text":"A"},{"text":"B"}]`, firstUser: `[{"text":"hi"}]`,
		},
		{
			name: "gemma", model: "gemma-3-27b-it",
			prompt:    `[{"role":"system","content":"A"},` + user + `,{"role":"system","content":"B"},` + assistant + `]`,
			firstUser: `[{"text":"A\n\nB\n\n"},{"text":"hi"}]`, warned: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := &structure.Exchange{Direction: structure.EncodeUpstreamRequest, Call: structure.Call{Model: tc.model},
				Canonical: &structure.Doc{JSON: []byte(`{"prompt":` + tc.prompt + `}`)}, Wire: &structure.Wire{Body: []byte("{}")}}
			if err := ConvertContents(x); err != nil {
				t.Fatal(err)
			}
			if got := gjson.GetBytes(x.Wire.Body, "systemInstruction.parts").Raw; got != tc.system {
				t.Fatalf("systemInstruction.parts = %s, want %s", got, tc.system)
			}
			if got := gjson.GetBytes(x.Wire.Body, "contents.0.parts").Raw; got != tc.firstUser {
				t.Fatalf("contents.0.parts = %s, want %s", got, tc.firstUser)
			}
			if gjson.GetBytes(x.Wire.Body, `contents.#(role=="system")`).Exists() {
				t.Fatalf("contents carry a system role: %s", x.Wire.Body)
			}
			warned := len(x.Warnings) == 1 && x.Warnings[0].Feature == structure.FeatureFieldAuditTransformed && x.Warnings[0].Details == "systemInstruction"
			if warned != tc.warned || (!tc.warned && len(x.Warnings) != 0) {
				t.Fatalf("warnings = %+v, want transformed warning %v", x.Warnings, tc.warned)
			}
		})
	}
}

func TestGemini2MixedFunctionAndProviderToolsKeepFunctions(t *testing.T) {
	canonicalTools := `{"prompt":[{"role":"user","content":[{"type":"text","text":"run pwd"}]}],"tools":[` +
		`{"type":"function","name":"exec_command","description":"run shell","inputSchema":{"type":"object","properties":{"cmd":{"type":"string"}}}},` +
		`{"type":"provider","id":"google.google_search","name":"google_search","args":{}}]}`

	t.Run("gemini-2.5-pro keeps functionDeclarations over googleSearch", func(t *testing.T) {
		x := &structure.Exchange{
			Direction: structure.EncodeUpstreamRequest,
			Call:      structure.Call{Model: "gemini-2.5-pro"},
			Canonical: &structure.Doc{JSON: []byte(canonicalTools)},
			Wire:      &structure.Wire{Body: []byte("{}")},
		}
		if err := PrepareTools(x); err != nil {
			t.Fatalf("PrepareTools: %v", err)
		}
		if got := gjson.GetBytes(x.Wire.Body, "tools.0.functionDeclarations.0.name").String(); got != "exec_command" {
			t.Fatalf("expected exec_command functionDeclaration preserved on gemini-2.5-pro, got tools=%s", gjson.GetBytes(x.Wire.Body, "tools").Raw)
		}
		if gjson.GetBytes(x.Wire.Body, "tools.#(googleSearch)").Exists() {
			t.Fatalf("gemini-2.5-pro must not combine googleSearch with functionDeclarations: tools=%s", gjson.GetBytes(x.Wire.Body, "tools").Raw)
		}
		if len(x.Warnings) == 0 {
			t.Fatalf("expected compatibility warning when omitting provider tools on gemini-2.5-pro")
		}
	})

	t.Run("gemini-3-pro-preview keeps both googleSearch and functionDeclarations", func(t *testing.T) {
		x := &structure.Exchange{
			Direction: structure.EncodeUpstreamRequest,
			Call:      structure.Call{Model: "gemini-3-pro-preview"},
			Canonical: &structure.Doc{JSON: []byte(canonicalTools)},
			Wire:      &structure.Wire{Body: []byte("{}")},
		}
		if err := PrepareTools(x); err != nil {
			t.Fatalf("PrepareTools: %v", err)
		}
		if !gjson.GetBytes(x.Wire.Body, "tools.#(googleSearch)").Exists() {
			t.Fatalf("gemini-3-pro-preview should keep googleSearch: tools=%s", gjson.GetBytes(x.Wire.Body, "tools").Raw)
		}
		if got := gjson.GetBytes(x.Wire.Body, "tools.#(functionDeclarations).functionDeclarations.0.name").String(); got != "exec_command" {
			t.Fatalf("gemini-3-pro-preview should keep functionDeclarations: tools=%s", gjson.GetBytes(x.Wire.Body, "tools").Raw)
		}
	})

	t.Run("gemini-2.5-pro with only googleSearch keeps googleSearch", func(t *testing.T) {
		onlySearch := `{"prompt":[{"role":"user","content":[{"type":"text","text":"news"}]}],"tools":[{"type":"provider","id":"google.google_search","name":"google_search","args":{}}]}`
		x := &structure.Exchange{
			Direction: structure.EncodeUpstreamRequest,
			Call:      structure.Call{Model: "gemini-2.5-pro"},
			Canonical: &structure.Doc{JSON: []byte(onlySearch)},
			Wire:      &structure.Wire{Body: []byte("{}")},
		}
		if err := PrepareTools(x); err != nil {
			t.Fatalf("PrepareTools: %v", err)
		}
		if !gjson.GetBytes(x.Wire.Body, "tools.0.googleSearch").Exists() {
			t.Fatalf("gemini-2.5-pro with only googleSearch should keep googleSearch: tools=%s", gjson.GetBytes(x.Wire.Body, "tools").Raw)
		}
	})
}

func TestDecodeToolsKeepsTopLevelTuplePrefixItems(t *testing.T) {
	x := &structure.Exchange{
		Canonical: &structure.Doc{JSON: []byte(`{}`)},
		Wire:      &structure.Wire{Body: []byte(`{"tools":[{"functionDeclarations":[{"name":"lookup","parametersJsonSchema":{"type":"array","prefixItems":[{"type":"string"},{"type":"number"}]}}]}]}`)},
	}
	if err := DecodeTools(x); err != nil {
		t.Fatal(err)
	}
	if got := x.Canonical.Get("tools.0.inputSchema.prefixItems.#").Int(); got != 2 {
		t.Fatalf("tuple parameters lost their schema: %s", x.Canonical.JSON)
	}
}
