// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

func TestFitsEndpoint_DifferentialEquivalence(t *testing.T) {
	endpoints := []string{
		"",
		"google.conversation.generate_content",
		"google.conversation.generate_content~v1",
		"google.conversation.generate_content~vertex",
	}

	largeB64 := string(bytes.Repeat([]byte("A"), 256<<10))

	cases := []struct {
		name string
		body string
	}{
		{name: "empty", body: ``},
		{name: "malformed", body: `{"model":"x","contents":[`},
		{name: "malformed_inside_skipped", body: `{"model":"x","extra":[1,]}`},
		{name: "array_root", body: `[1,2,3]`},
		{name: "null_root", body: `null`},
		{name: "minimal_camel", body: `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "minimal_snake", body: `{"contents":[{"role":"user","parts":[{"inline_data":{"mime_type":"image/jpeg","data":"` + largeB64 + `"}}]}],"generation_config":{"max_output_tokens":1024}}`},
		{name: "inline_data_display_name_camel", body: `{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/jpeg","data":"` + largeB64 + `","displayName":"pic.jpg"}}]}]}`},
		{name: "inline_data_display_name_snake", body: `{"contents":[{"role":"user","parts":[{"inline_data":{"mime_type":"image/jpeg","data":"` + largeB64 + `","display_name":"pic.jpg"}}]}]}`},
		{name: "file_data_gs", body: `{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"image/jpeg","fileUri":"gs://bucket/a.jpg"}}]}]}`},
		{name: "file_data_gemini_files", body: `{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"image/jpeg","fileUri":"https://generativelanguage.googleapis.com/v1beta/files/abc123"}}]}]}`},
		{name: "file_data_wildcard_mime", body: `{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"image/*","fileUri":"https://example.com/a.jpg"}}]}]}`},
		{name: "file_data_missing_mime", body: `{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://example.com/a.jpg"}}]}]}`},
		{name: "vertex_forbidden_model", body: `{"model":"gemini-2.5-pro","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "vertex_forbidden_service_tier_snake", body: `{"service_tier":"flex","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "vertex_forbidden_store", body: `{"store":true,"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "vertex_xhigh_thinking_camel", body: `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"xhigh"}},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "vertex_xhigh_thinking_snake", body: `{"generation_config":{"thinking_config":{"thinking_level":"XHIGH"}},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "gemini_video_modality_snake", body: `{"generation_config":{"response_modalities":["TEXT","VIDEO"]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "gemini_image_config_person_gen", body: `{"generation_config":{"image_config":{"person_generation":"ALLOW_ALL"}},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "discovery_cache_control_mode", body: `{"cache_control":{"mode":"AUTO"},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "discovery_image_mime_png", body: `{"generation_config":{"response_format":{"image":{"mime_type":"IMAGE_PNG"}}},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "discovery_image_mime_jpeg", body: `{"generation_config":{"response_format":{"image":{"mime_type":"IMAGE_JPEG"}}},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "cached_content_vertex_valid", body: `{"cachedContent":"projects/p/locations/us-central1/cachedContents/123","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "cached_content_gemini_valid", body: `{"cached_content":"cachedContents/123","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "cached_content_both_camel_and_snake", body: `{"cachedContent":"projects/p/locations/us-central1/cachedContents/123","cached_content":"cachedContents/123","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "model_armor_and_safety", body: `{"modelArmorConfig":{},"safetySettings":[{"category":"HARM_CATEGORY_HATE_SPEECH"}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "safety_method_and_category", body: `{"safety_settings":[{"category":"HARM_CATEGORY_JAILBREAK","method":"PROBABILITY"}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "labels_valid_and_invalid", body: `{"labels":{"env":"prod","BAD_KEY":"x"},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "tools_vertex_and_gemini", body: `{"tools":[{"googleSearch":{"timeRangeFilter":{},"excludeDomains":["a.com"]}}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "tools_file_search_snake", body: `{"tools":[{"file_search":{}}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "tools_retrieval", body: `{"tools":[{"retrieval":{}}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "consecutive_user_roles", body: `{"contents":[{"role":"user","parts":[{"text":"a"}]},{"role":"user","parts":[{"text":"b"}]}]}`},
		{name: "alternating_roles", body: `{"contents":[{"role":"user","parts":[{"text":"a"}]},{"role":"model","parts":[{"text":"b"}]},{"role":"user","parts":[{"text":"c"}]}]}`},
		{name: "function_call_partial_args", body: `{"contents":[{"role":"model","parts":[{"function_call":{"name":"f","partial_args":[]}}]}]}`},
		{name: "function_response_media_parts", body: `{"contents":[{"role":"user","parts":[{"function_response":{"name":"f","parts":[{"video_metadata":{}}]}}]}]}`},
		{name: "system_instruction_image_metadata", body: `{"system_instruction":{"parts":[{"image_metadata":{}}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "escaped_keys", body: `{"\u0063\u006f\u006e\u0074\u0065\u006e\u0074\u0073":[{"role":"user","parts":[{"inline\u0044ata":{"mimeType":"image/jpeg","data":"AAAA","display\u004eame":"x.jpg"}}]}]}`},
		{name: "contents_null", body: `{"contents":null}`},
		{name: "contents_parts_null", body: `{"contents":[{"role":"user","parts":null}]}`},
		{name: "dual_gen_config_snake_video_then_camel_text", body: `{"generation_config":{"responseModalities":["VIDEO"]},"generationConfig":{"responseModalities":["TEXT"]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "dual_gen_config_camel_video_then_snake_text", body: `{"generationConfig":{"responseModalities":["VIDEO"]},"generation_config":{"responseModalities":["TEXT"]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "dual_response_modalities_camel_video_snake_text", body: `{"generationConfig":{"responseModalities":["VIDEO"],"response_modalities":["TEXT"]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "dual_response_modalities_snake_video_camel_text", body: `{"generationConfig":{"response_modalities":["VIDEO"],"responseModalities":["TEXT"]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	}

	rng := rand.New(rand.NewSource(20261226))
	for i := range 80 {
		m := map[string]any{}
		snake := rng.Intn(2) == 0
		if rng.Intn(5) == 0 {
			m["model"] = "gemini-2.5-pro"
		}
		if rng.Intn(5) == 0 {
			if snake {
				m["service_tier"] = "flex"
			} else {
				m["serviceTier"] = "flex"
			}
		}
		if rng.Intn(5) == 0 {
			if snake {
				m["output_config"] = map[string]any{}
			} else {
				m["outputConfig"] = map[string]any{}
			}
		}
		if rng.Intn(3) == 0 {
			gc := map[string]any{"maxOutputTokens": 1024}
			if rng.Intn(3) == 0 {
				if snake {
					gc["thinking_config"] = map[string]any{"thinking_level": []string{"LOW", "HIGH", "XHIGH"}[rng.Intn(3)]}
				} else {
					gc["thinkingConfig"] = map[string]any{"thinkingLevel": []string{"LOW", "HIGH", "XHIGH"}[rng.Intn(3)]}
				}
			}
			if rng.Intn(4) == 0 {
				gc["response_modalities"] = []string{"TEXT", "VIDEO"}[:1+rng.Intn(2)]
			}
			if snake {
				m["generation_config"] = gc
			} else {
				m["generationConfig"] = gc
			}
		}
		numTurns := 1 + rng.Intn(3)
		contents := make([]any, 0, numTurns)
		for range numTurns {
			role := []string{"user", "model", "system"}[rng.Intn(3)]
			part := map[string]any{"text": "hi"}
			if rng.Intn(2) == 0 {
				id := map[string]any{"mimeType": "image/jpeg", "data": "AAAA"}
				if rng.Intn(4) == 0 {
					id["displayName"] = "img.jpg"
				}
				if snake {
					part = map[string]any{"inline_data": id}
				} else {
					part = map[string]any{"inlineData": id}
				}
			} else if rng.Intn(3) == 0 {
				fd := map[string]any{
					"mimeType": []string{"image/jpeg", "image/*", ""}[rng.Intn(3)],
					"fileUri":  []string{"gs://b/a.jpg", "https://example.com/a.jpg", "https://generativelanguage.googleapis.com/v1beta/files/1"}[rng.Intn(3)],
				}
				if snake {
					part = map[string]any{"file_data": fd}
				} else {
					part = map[string]any{"fileData": fd}
				}
			}
			contents = append(contents, map[string]any{"role": role, "parts": []any{part}})
		}
		m["contents"] = contents
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, struct {
			name string
			body string
		}{name: "rand_" + string(rune('0'+i/10)) + string(rune('0'+i%10)), body: string(raw)})
	}

	for _, tc := range cases {
		raw := []byte(tc.body)
		doc, docErr := jsondoc.New(raw)
		docOK := docErr == nil
		for _, ep := range endpoints {
			want := true
			if gjson.ValidBytes(raw) {
				want = fitsEndpointGJSON(ep, gjson.ParseBytes(CamelRequestKeys(raw)))
			}
			gotFast := fitsEndpointBytesFast(ep, raw)
			if gotFast != want {
				t.Fatalf("case %s endpoint %q: fitsEndpointBytesFast=%v, want %v\nbody=%s", tc.name, ep, gotFast, want, truncateGeminiBody(tc.body))
			}
			if docOK {
				gotDoc := FitsEndpointDoc(ep, doc)
				if gotDoc != want {
					t.Fatalf("case %s endpoint %q: FitsEndpointDoc=%v, want %v\nbody=%s", tc.name, ep, gotDoc, want, truncateGeminiBody(tc.body))
				}
			}
		}
	}
}

func truncateGeminiBody(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}
