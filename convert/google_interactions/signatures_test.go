// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	generateKey   = "google.conversation.gemini_generate_content.create"
	generateV1Key = "google.conversation.gemini_generate_content.create~v1"
	createV1Key   = "google.conversation.interactions.create~v1"
	messagesKey   = "anthropic.conversation.anthropic_messages.create"
	sentinel      = "skip_thought_signature_validator"
)

var googleVersions = []struct{ name, generate, interactions string }{
	{"v1beta", generateKey, createKey},
	{"v1", generateV1Key, createV1Key},
}

func encodeRequestWith(t *testing.T, id, endpoint, clientCodec string, req *composite.Request, keepMissing bool) (gjson.Result, []structure.Warning) {
	t.Helper()
	wire, warnings, err := codec(t, id).EncodeRequest(structure.Call{Model: model, WriteModel: true, Endpoint: endpoint, ClientCodec: clientCodec, KeepMissingThoughtSignatures: keepMissing}, req)
	if err != nil {
		t.Fatalf("encode %s request: %v", id, err)
	}
	return gjson.ParseBytes(wire.Body), warnings
}

func encodeClientResponse(t *testing.T, id, endpoint string, resp *composite.Response) gjson.Result {
	t.Helper()
	wire, _, err := codec(t, id).EncodeResponse(structure.Call{Model: model, Endpoint: endpoint, ClientCodec: id}, resp)
	if err != nil {
		t.Fatalf("encode %s response: %v", id, err)
	}
	return gjson.ParseBytes(wire.Body)
}

func placeholderWarning(warnings []structure.Warning) (structure.Warning, bool) {
	for _, w := range warnings {
		if w.Feature == structure.FeatureThoughtSignaturePlaceholder {
			return w, true
		}
	}
	return structure.Warning{}, false
}

func stepTypes(steps []gjson.Result) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.Get("type").String()
		if sig := s.Get("signature").String(); sig != "" {
			out[i] += ":" + sig
		}
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestGenerateContentSignaturesToInteractions(t *testing.T) {
	body := `{"contents":[
		{"role":"user","parts":[{"text":"weather?"}]},
		{"role":"model","parts":[{"text":"Plan the call.","thought":true,"thoughtSignature":"sig-thought"},{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"sig-call"}]},
		{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"temp":18}}}]},
		{"role":"model","parts":[{"text":"18 C in Paris.","thoughtSignature":"sig-text"}]},
		{"role":"user","parts":[{"text":"thanks"}]}
	]}`
	for _, v := range googleVersions {
		t.Run(v.name, func(t *testing.T) {
			req := decodeRequest(t, "google_generate_content", v.generate, body)
			out, warnings := encodeRequestWith(t, codecID, v.interactions, "google_generate_content", req, false)
			steps := out.Get("input").Array()
			want := []string{"user_input", "thought:sig-thought", "thought:sig-call", "function_call", "function_result", "thought:sig-text", "model_output", "user_input"}
			if got := stepTypes(steps); !equalStrings(got, want) {
				t.Fatalf("steps = %v, want %v\n%s", got, want, out.Get("input").Raw)
			}
			if steps[1].Get("summary.0.text").String() != "Plan the call." || steps[2].Get("summary").Exists() || steps[5].Get("summary").Exists() {
				t.Fatalf("thought summaries: %s", out.Get("input").Raw)
			}
			if _, ok := placeholderWarning(warnings); ok {
				t.Fatal("every signature is carried, no sentinel")
			}
		})
	}
}

func TestInteractionsSignaturesToGenerateContent(t *testing.T) {
	signed := `{"model":"gemini-3-flash-preview","input":[
		{"type":"user_input","content":[{"type":"text","text":"weather?"}]},
		{"type":"thought","summary":[{"type":"text","text":"check"}],"signature":"sig-1"},
		{"type":"thought","signature":"sig-2"},
		{"type":"function_call","id":"fc_1","name":"get_weather","arguments":{"city":"Paris"}},
		{"type":"user_input","content":[{"type":"function_result","call_id":"fc_1","name":"get_weather","result":"18 C"}]}
	]}`
	unsigned := `{"model":"gemini-3-flash-preview","input":[
		{"type":"user_input","content":[{"type":"text","text":"weather?"}]},
		{"type":"function_call","id":"fc_1","name":"get_weather","arguments":{"city":"Paris"}},
		{"type":"user_input","content":[{"type":"function_result","call_id":"fc_1","name":"get_weather","result":"18 C"}]}
	]}`
	for _, v := range googleVersions {
		t.Run(v.name, func(t *testing.T) {
			req := decodeRequest(t, codecID, v.interactions, signed)
			out, warnings := encodeRequestWith(t, "google_generate_content", v.generate, codecID, req, false)
			parts := out.Get("contents.1.parts").Array()
			if len(parts) != 2 || !parts[0].Get("thought").Bool() || parts[0].Get("thoughtSignature").String() != "sig-1" ||
				parts[1].Get("functionCall.name").String() != "get_weather" || parts[1].Get("thoughtSignature").String() != "sig-2" {
				t.Fatalf("model parts = %s", out.Get("contents.1.parts").Raw)
			}
			if _, ok := placeholderWarning(warnings); ok {
				t.Fatal("the thought step signature reaches the function call, no sentinel")
			}

			req = decodeRequest(t, codecID, v.interactions, unsigned)
			out, warnings = encodeRequestWith(t, "google_generate_content", v.generate, codecID, req, false)
			if got := out.Get("contents.1.parts.0.thoughtSignature").String(); got != sentinel {
				t.Fatalf("function call signature = %q, want the sentinel", got)
			}
			if w, ok := placeholderWarning(warnings); !ok || w.Details != "`get_weather`" {
				t.Fatalf("placeholder warning = %+v", warnings)
			}
		})
	}
}

func TestForeignAndMissingSignaturesMatchGenerateContent(t *testing.T) {
	body := `{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[
		{"role":"user","content":"weather?"},
		{"role":"assistant","content":[{"type":"thinking","thinking":"Use the tool.","signature":"anthropic-sig"},{"type":"tool_use","id":"tu_1","name":"get_weather","input":{"city":"Paris"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":"18 C"}]}
	]}`
	for _, v := range googleVersions {
		t.Run(v.name, func(t *testing.T) {
			req := decodeRequest(t, "anthropic_messages", messagesKey, body)

			generate, generateWarnings := encodeRequestWith(t, "google_generate_content", v.generate, "anthropic_messages", req, false)
			parts := generate.Get("contents.1.parts").Array()
			if len(parts) != 2 || parts[0].Get("thoughtSignature").Exists() || parts[0].Get("text").String() != "Use the tool." || parts[1].Get("thoughtSignature").String() != sentinel {
				t.Fatalf("generateContent parts = %s", generate.Get("contents.1.parts").Raw)
			}
			interactions, interactionsWarnings := encodeRequestWith(t, codecID, v.interactions, "anthropic_messages", req, false)
			steps := interactions.Get("input").Array()
			if got, want := stepTypes(steps), []string{"user_input", "thought:" + sentinel, "function_call", "function_result"}; !equalStrings(got, want) {
				t.Fatalf("steps = %v, want %v", got, want)
			}
			if steps[1].Get("summary.0.text").String() != "Use the tool." {
				t.Fatalf("the foreign reasoning keeps its text: %s", steps[1].Raw)
			}
			gw, ok1 := placeholderWarning(generateWarnings)
			iw, ok2 := placeholderWarning(interactionsWarnings)
			if !ok1 || !ok2 || gw.Details != iw.Details || iw.Details != "`get_weather`" {
				t.Fatalf("placeholder warnings: generateContent %+v, interactions %+v", generateWarnings, interactionsWarnings)
			}

			strictGenerate, w1 := encodeRequestWith(t, "google_generate_content", v.generate, "anthropic_messages", req, true)
			strictInteractions, w2 := encodeRequestWith(t, codecID, v.interactions, "anthropic_messages", req, true)
			if strictGenerate.Get("contents.1.parts.1.thoughtSignature").Exists() {
				t.Fatalf("strict generateContent = %s", strictGenerate.Get("contents.1.parts").Raw)
			}
			if got, want := stepTypes(strictInteractions.Get("input").Array()), []string{"user_input", "thought", "function_call", "function_result"}; !equalStrings(got, want) {
				t.Fatalf("strict steps = %v, want %v", got, want)
			}
			if _, ok := placeholderWarning(append(w1, w2...)); ok {
				t.Fatal("strict mode writes no sentinel")
			}
		})
	}
}

func TestResponseSignaturesBetweenGoogleFormats(t *testing.T) {
	generateResponse := `{"candidates":[{"content":{"role":"model","parts":[
		{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"sig-call"}
	]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":3,"totalTokenCount":8}}`
	interactionsResponse := `{"id":"v1_r","object":"interaction","model":"gemini-3-flash-preview","status":"completed","steps":[
		{"type":"thought","summary":[{"type":"text","text":"check"}],"signature":"sig-thought"},
		{"type":"model_output","content":[{"type":"text","text":"18 C"}]}
	]}`
	for _, v := range googleVersions {
		t.Run(v.name, func(t *testing.T) {
			resp := decodeResponse(t, "google_generate_content", generateResponse)
			out := encodeClientResponse(t, codecID, v.interactions, resp)
			if got, want := stepTypes(out.Get("steps").Array()), []string{"thought:sig-call", "function_call"}; !equalStrings(got, want) {
				t.Fatalf("interactions steps = %v, want %v\n%s", got, want, out.Raw)
			}

			resp = decodeResponse(t, codecID, interactionsResponse)
			generated := encodeClientResponse(t, "google_generate_content", v.generate, resp)
			parts := generated.Get("candidates.0.content.parts").Array()
			if len(parts) != 2 || !parts[0].Get("thought").Bool() || parts[0].Get("thoughtSignature").String() != "sig-thought" || parts[1].Get("text").String() != "18 C" {
				t.Fatalf("generateContent parts = %s", generated.Get("candidates.0.content.parts").Raw)
			}
		})
	}
}

func TestStreamSignatureBeforeFunctionCall(t *testing.T) {
	chunks := []string{
		`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"sig-call"}]}}],"modelVersion":"gemini-3-flash-preview","responseId":"r1"}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"get_time","args":{}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":3,"totalTokenCount":8}}`,
	}
	want := []string{
		"start:thought:", "delta:thought_signature:sig-call",
		"start:function_call:get_weather", `delta:arguments_delta:{"city":"Paris"}`,
		"start:function_call:get_time", "delta:arguments_delta:{}",
	}
	for _, v := range googleVersions {
		t.Run(v.name, func(t *testing.T) {
			dec, err := codec(t, "google_generate_content").NewStreamDecoder(structure.Call{Model: model, Streaming: true, Endpoint: v.generate, ClientCodec: codecID})
			if err != nil {
				t.Fatal(err)
			}
			enc, err := codec(t, codecID).NewStreamEncoder(structure.Call{Model: model, Streaming: true, Endpoint: v.interactions, ClientCodec: codecID})
			if err != nil {
				t.Fatal(err)
			}
			var frames []structure.Frame
			encode := func(evs []*composite.StreamEvent) {
				for _, e := range evs {
					out, err := enc.Encode(e)
					if err != nil {
						t.Fatalf("encode: %v", err)
					}
					frames = append(frames, out...)
				}
			}
			for _, c := range chunks {
				evs, err := dec.Decode(structure.Frame{Data: []byte(c)})
				if err != nil {
					t.Fatal(err)
				}
				encode(evs)
			}
			evs, err := dec.Close()
			if err != nil {
				t.Fatal(err)
			}
			encode(evs)
			tail, err := enc.Close()
			if err != nil {
				t.Fatal(err)
			}
			frames = append(frames, tail...)
			var got []string
			for _, f := range frames {
				data := gjson.ParseBytes(f.Data)
				switch f.Event {
				case "step.start":
					got = append(got, "start:"+data.Get("step.type").String()+":"+data.Get("step.name").String())
				case "step.delta":
					got = append(got, "delta:"+data.Get("delta.type").String()+":"+data.Get("delta.signature").String()+data.Get("delta.arguments").String())
				}
			}
			if !equalStrings(got, want) {
				t.Fatalf("frames = %v, want %v", got, want)
			}
		})
	}
}
