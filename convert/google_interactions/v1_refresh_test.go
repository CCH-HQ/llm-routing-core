// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestV1RefreshMediaProcessingAndToolResults(t *testing.T) {
	blocks := `[
		{"type":"text","text":"results"},
		{"type":"image","data":"AAAA","mime_type":"image/png","resolution":"high"},
		{"type":"audio","data":"AAAA","mime_type":"audio/wav","processing":{"type":"static","start_offset":"1.5s","end_offset":"3s"}},
		{"type":"video","uri":"https://example.com/video.mp4","mime_type":"video/mp4","processing":{"type":"static","start_offset":"2s","end_offset":"4s","fps":1,"content_layers":["frames","transcript"]}},
		{"type":"document","uri":"https://example.com/report.pdf","mime_type":"application/pdf","resolution":"high","processing":{"type":"static","page_options":{"start_page":2,"end_page":4,"content_layers":["page_text"]}}},
		{"type":"document","uri":"https://example.com/report.xlsx","mime_type":"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet","processing":{"type":"static","spreadsheet_options":{"visible_cells":"A1:D10","sheet_index":1,"content_layers":["data","formulas"]}}},
		{"type":"audio","data":"AAAA","mime_type":"audio/wav","processing":"static"},
		{"type":"document","uri":"https://example.com/report.pdf","mime_type":"application/pdf","processing":"static"}
	]`
	for _, container := range []string{"user_input", "model_output", "function_result"} {
		t.Run(container, func(t *testing.T) {
			key := "content"
			resultAttrs := ""
			if container == "function_result" {
				key = "result"
				resultAttrs = `"call_id":"call_1","name":"lookup","is_error":true,`
			}
			body := `{"model":"` + model + `","previous_interaction_id":"previous","input":[{"type":"` + container + `",` + resultAttrs + `"` + key + `":` + blocks + `}]}`
			req := decodeRequest(t, codecID, createV1Key, body)
			out := encodeRequest(t, codecID, createV1Key, codecID, req, false)
			got := out.Get("input.0." + key)
			if got.Get("#").Int() != 8 {
				t.Fatalf("media lost: %s", out.Raw)
			}
			for _, path := range []string{"1.resolution", "2.processing.start_offset", "2.processing.end_offset", "3.processing.start_offset", "3.processing.fps", "3.processing.content_layers", "4.resolution", "4.processing.page_options", "5.processing.spreadsheet_options", "6.processing", "7.processing"} {
				if want := gjson.Get(blocks, path); got.Get(path).Raw != want.Raw {
					t.Errorf("%s = %s, want %s", path, got.Get(path).Raw, want.Raw)
				}
			}
			if violations := docrules.CheckBody(createV1Key, "", nil, []byte(out.Raw)); len(violations) != 0 {
				t.Fatalf("v1 media rejected: %+v", violations)
			}
			if container == "function_result" {
				if !out.Get("input.0.is_error").Bool() {
					t.Fatal("multimodal error lost is_error")
				}
				beta := encodeRequest(t, codecID, createKey, codecID, req, false)
				if beta.Get("input.0.result.#").Int() != 2 {
					t.Fatalf("beta result must contain text and image: %s", beta.Raw)
				}
				other := encodeRequest(t, "google_generate_content", generateKey, codecID, req, false)
				parts := other.Get("contents.0.parts.0.functionResponse.parts")
				for path, want := range map[string]string{
					"0.mediaResolution.level": "MEDIA_RESOLUTION_HIGH", "1.audioMetadata.startOffset": "1.5s",
					"2.videoMetadata.contentLayers.1": "TRANSCRIPT", "3.documentMetadata.startPage": "2",
					"4.spreadsheetMetadata.visibleCells": "A1:D10", "5.mediaProcessing": "STATIC",
				} {
					if parts.Get(path).String() != want {
						t.Errorf("generateContent %s = %s, want %s", path, parts.Get(path).Raw, want)
					}
				}
				back := decodeRequest(t, "google_generate_content", generateKey, other.Raw)
				result := encodeRequest(t, codecID, createV1Key, "google_generate_content", back, false).Get("input.0.result")
				for _, path := range []string{"1.resolution", "2.processing.end_offset", "3.processing.content_layers.0", "4.processing.page_options.start_page", "5.processing.spreadsheet_options.visible_cells", "6.processing"} {
					if result.Get(path).Raw != got.Get(path).Raw {
						t.Errorf("generateContent round trip %s = %s, want %s", path, result.Get(path).Raw, got.Get(path).Raw)
					}
				}
			}
		})
	}
}

func TestV1RefreshContinuationThinkingAndComputerUse(t *testing.T) {
	body := `{"model":"` + model + `","input":"continue","continuation_token":"dG9rZW4=","generation_config":{"thinking_level":"xhigh"},"tools":[{"type":"computer_use","environment":"desktop","excluded_predefined_functions":["click"],"enable_prompt_injection_detection":false,"disabled_safety_policies":["communication_tool"]}]}`
	req := decodeRequest(t, codecID, createV1Key, body)
	out := encodeRequest(t, codecID, createV1Key, codecID, req, false)
	for _, path := range []string{"continuation_token", "generation_config.thinking_level", "tools.0.environment", "tools.0.excluded_predefined_functions", "tools.0.enable_prompt_injection_detection", "tools.0.disabled_safety_policies"} {
		if out.Get(path).Raw != gjson.Get(body, path).Raw {
			t.Errorf("%s = %s, want %s", path, out.Get(path).Raw, gjson.Get(body, path).Raw)
		}
	}
	if violations := docrules.CheckBody(createV1Key, "", nil, []byte(out.Raw)); len(violations) != 0 {
		t.Fatalf("refreshed request rejected: %+v", violations)
	}
	beta := encodeRequest(t, codecID, createKey, codecID, req, false)
	if beta.Get("generation_config.thinking_level").String() != "high" || beta.Get("continuation_token").Exists() {
		t.Fatalf("beta thinking level = %s", beta.Raw)
	}
}

// A portable xhigh effort only reaches Google as xhigh when the model declares that level;
// models without effort data keep high, as before the v1 refresh.
func TestV1PortableXHighNeedsModelSupport(t *testing.T) {
	chat := `{"model":"gpt-5","reasoning_effort":"xhigh","messages":[{"role":"user","content":"Is the lamp on?"}]}`
	req := decodeRequest(t, "openai_chat", "openai.conversation.chat_completions.create", chat)
	for _, tc := range []struct {
		name    string
		efforts []string
		want    string
	}{
		{"without effort data", nil, "high"},
		{"model without xhigh", []string{"low", "high"}, "high"},
		{"model with xhigh", []string{"low", "medium", "high", "xhigh"}, "xhigh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := structure.Call{Model: model, WriteModel: true, Endpoint: createV1Key, ClientCodec: "openai_chat", ReasoningEfforts: tc.efforts}
			wire, _, err := codec(t, codecID).EncodeRequest(call, req)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			if got := gjson.GetBytes(wire.Body, "generation_config.thinking_level").String(); got != tc.want {
				t.Fatalf("thinking_level = %q, want %q; body=%s", got, tc.want, wire.Body)
			}
		})
	}
}

func TestV1RefreshResponseUsageStatusAndResults(t *testing.T) {
	body := `{"id":"interaction_1","object":"interaction","status":"requires_continuation","continuation_token":"dG9rZW4=","usage":{"initial_input_tokens":7,"total_input_tokens":20,"total_tool_use_tokens":3,"total_cached_tokens":4,"total_output_tokens":5,"total_thought_tokens":2},"steps":[{"type":"model_output","content":[{"type":"document","uri":"https://example.com/report.pdf","mime_type":"application/pdf","resolution":"high","processing":{"type":"static","page_options":{"start_page":2}}}]},{"type":"code_execution_result","call_id":"code_1","result":[{"type":"audio","mime_type":"audio/wav","data":"AAAA"}]},{"type":"mcp_server_tool_result","call_id":"mcp_1","result":[{"type":"video","mime_type":"video/mp4","uri":"https://example.com/movie.mp4"}]}]}`
	call := structure.Call{Model: model, Endpoint: createV1Key, ClientCodec: codecID}
	c := codec(t, codecID)
	resp, _, err := c.DecodeResponse(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Language.Content) != 3 || *resp.Language.Usage.InputTokens.Total != 23 {
		t.Fatalf("content or billed usage: %+v", resp.Language)
	}
	for _, op := range []string{"create", "get", "cancel"} {
		t.Run(op, func(t *testing.T) {
			endpoint := "google.conversation.interactions." + op
			v1 := encodeClientResponse(t, codecID, endpoint+"~v1", resp)
			assertInputUsage(t, v1.Get("usage"), "7")
			if v1.Get("status").String() != "requires_continuation" || v1.Get("continuation_token").String() != gjson.Get(body, "continuation_token").String() {
				t.Fatalf("v1 continuation response: %s", v1.Raw)
			}
			beta := encodeClientResponse(t, codecID, endpoint, resp)
			assertInputUsage(t, beta.Get("usage"), "")
			if beta.Get("status").String() != "incomplete" || beta.Get("continuation_token").Exists() {
				t.Fatalf("beta continuation response: %s", beta.Raw)
			}
		})
	}
	out := encodeClientResponse(t, codecID, createV1Key, resp)
	for path, want := range map[string]string{
		"status": `"requires_continuation"`, "continuation_token": `"dG9rZW4="`,
		"usage.total_tokens": "30", "usage.total_output_tokens": "5",
		"steps.0.content.0.type": `"document"`, "steps.0.content.0.resolution": `"high"`,
		"steps.0.content.0.processing.page_options.start_page": "2",
		"steps.1.result.0.type":                                `"audio"`, "steps.2.result.0.type": `"video"`,
	} {
		if out.Get(path).Raw != want {
			t.Errorf("%s = %s, want %s", path, out.Get(path).Raw, want)
		}
	}
}

func TestV1RefreshClosedFieldsPreservesNewNestedMembers(t *testing.T) {
	body := []byte(`{"input":[{"type":"function_result","call_id":"call_1","result":[{"type":"audio","data":"AAAA","processing":{"type":"static","start_offset":"1s","invented":true}},{"type":"document","uri":"https://example.com/file.pdf","resolution":"high","processing":{"type":"static","page_options":{"start_page":2,"invented":true}}}]}],"continuation_token":"dG9rZW4=","invented":true}`)
	out, dropped := convert.CloseBody(createV1Key, fieldsgen.FieldSurfaceRequest, body)
	doc := gjson.ParseBytes(out)
	if len(dropped) != 3 || doc.Get("input.0.result.0.processing.start_offset").String() != "1s" || doc.Get("input.0.result.1.processing.page_options.start_page").Int() != 2 || !doc.Get("continuation_token").Exists() {
		t.Fatalf("closed fields = %s, dropped %v", out, dropped)
	}
}

func assertInputUsage(t *testing.T, usage gjson.Result, initial string) {
	t.Helper()
	if usage.Get("total_input_tokens").Raw != "20" || usage.Get("total_tool_use_tokens").Raw != "3" || usage.Get("initial_input_tokens").Raw != initial {
		t.Fatalf("wire input/tool use/initial = %s/%s/%s, want 20/3/%q", usage.Get("total_input_tokens").Raw, usage.Get("total_tool_use_tokens").Raw, usage.Get("initial_input_tokens").Raw, initial)
	}
}

func encodeV1Stream(t *testing.T, endpoint string, input ...string) []structure.Frame {
	t.Helper()
	c := codec(t, codecID)
	call := structure.Call{Model: model, Endpoint: createV1Key, Streaming: true}
	dec, err := c.NewStreamDecoder(call)
	if err != nil {
		t.Fatal(err)
	}
	call.Endpoint = endpoint
	enc, err := c.NewStreamEncoder(call)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []*composite.StreamEvent
	for _, data := range input {
		events, err := dec.Decode(structure.Frame{Data: []byte(data)})
		if err != nil {
			t.Fatal(err)
		}
		decoded = append(decoded, events...)
	}
	tail, err := dec.Close()
	if err != nil {
		t.Fatal(err)
	}
	var frames []structure.Frame
	for _, ev := range append(decoded, tail...) {
		if u := ev.LanguageModelStreamPart.Usage; u != nil && gjson.GetBytes(u.Raw, "total_tool_use_tokens").Raw == "3" {
			if structure.Deref(u.InputTokens.Total) != 23 {
				t.Fatalf("canonical stream input = %v, want 23", u.InputTokens.Total)
			}
		}
		batch, err := enc.Encode(ev)
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, batch...)
	}
	return frames
}

func TestV1RefreshStreamUsageAndContinuationStatus(t *testing.T) {
	input := []string{
		`{"event_type":"interaction.created","interaction":{"id":"interaction_1","status":"in_progress"}}`,
		`{"event_type":"interaction.status_update","interaction_id":"interaction_1","status":"in_progress","continuation_token":"checkpoint"}`,
		`{"event_type":"interaction.status_update","interaction_id":"interaction_1","status":"requires_continuation","continuation_token":"token"}`,
		`{"event_type":"interaction.completed","interaction":{"id":"interaction_1","status":"requires_continuation","usage":{"initial_input_tokens":7,"total_tool_use_tokens":3,"total_input_tokens":20,"total_output_tokens":5}}}`,
	}
	for _, op := range []string{"create", "get"} {
		for _, version := range []string{"", "~v1"} {
			t.Run(op+version, func(t *testing.T) {
				wantStatus, initial := "incomplete", ""
				if version == "~v1" {
					wantStatus, initial = "requires_continuation", "7"
				}
				var tokens []string
				for _, f := range encodeV1Stream(t, "google.conversation.interactions."+op+version, input...) {
					if f.Event == "interaction.status_update" && gjson.GetBytes(f.Data, "continuation_token").Exists() {
						tokens = append(tokens, gjson.GetBytes(f.Data, "continuation_token").String())
					}
					if f.Event != "interaction.completed" {
						continue
					}
					in := gjson.GetBytes(f.Data, "interaction")
					assertInputUsage(t, in.Get("usage"), initial)
					if in.Get("usage.total_tokens").Int() != 28 || in.Get("continuation_token").Exists() || in.Get("status").String() != wantStatus {
						t.Fatalf("completion: %s", f.Data)
					}
					if version == "~v1" && (len(tokens) != 2 || tokens[0] != "checkpoint" || tokens[1] != "token") || version == "" && len(tokens) != 0 {
						t.Fatalf("checkpoint tokens: %v", tokens)
					}
					return
				}
				t.Fatal("missing completion frame")
			})
		}
	}
}

func TestV1RefreshStreamResultDeltas(t *testing.T) {
	for _, kind := range []string{"function_result", "mcp_server_tool_result"} {
		t.Run(kind, func(t *testing.T) {
			frames := encodeV1Stream(t, createV1Key,
				`{"event_type":"step.start","index":0,"step":{"type":"`+kind+`","call_id":"call_1","result":[{"type":"text","text":"start"}]}}`,
				`{"event_type":"step.delta","index":0,"delta":{"type":"`+kind+`","name":"lookup","result":[{"type":"audio","data":"AAAA","processing":"static"}]}}`,
				`{"event_type":"step.delta","index":0,"delta":{"type":"`+kind+`","result":[{"type":"document","uri":"https://example.com/file.pdf","resolution":"high"}]}}`,
				`{"event_type":"step.stop","index":0}`,
				`{"event_type":"interaction.completed","interaction":{"id":"abc","status":"completed"}}`,
			)
			for _, f := range frames {
				s := gjson.GetBytes(f.Data, "step")
				if s.Get("type").String() == kind {
					if s.Get("call_id").String() != "call_1" || s.Get("name").String() != "lookup" || s.Get("result.0.text").String() != "start" || s.Get("result.1.processing").String() != "static" || s.Get("result.2.resolution").String() != "high" {
						t.Fatalf("incomplete result: %s", s.Raw)
					}
					return
				}
			}
			t.Fatal("no result step")
		})
	}
}
