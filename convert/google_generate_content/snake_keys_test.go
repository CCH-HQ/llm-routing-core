// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestCamelRequestKeys(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{
			name: "top level and generation config",
			body: `{"system_instruction":{"parts":[{"text":"Catalog the teapots."}]},"generation_config":{"max_output_tokens":64,"response_mime_type":"application/json","stop_sequences":["END"],"thinking_config":{"thinking_budget":128,"include_thoughts":true},"speech_config":{"voice_config":{"prebuilt_voice_config":{"voice_name":"Kore"}}}},"safety_settings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}],"cached_content":"cachedContents/lamp","service_tier":"standard"}`,
			want: `{"systemInstruction":{"parts":[{"text":"Catalog the teapots."}]},"generationConfig":{"maxOutputTokens":64,"responseMimeType":"application/json","stopSequences":["END"],"thinkingConfig":{"thinkingBudget":128,"includeThoughts":true},"speechConfig":{"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Kore"}}}},"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}],"cachedContent":"cachedContents/lamp","serviceTier":"standard"}`,
		},
		{
			name: "parts",
			body: `{"contents":[{"role":"user","parts":[{"inline_data":{"mime_type":"image/png","data":"iVBORw0KGgo="}},{"file_data":{"file_uri":"https://example.com/lamp.pdf","mime_type":"application/pdf"}},{"video_metadata":{"start_offset":"1s","end_offset":"2s"}}]},{"role":"model","parts":[{"function_call":{"name":"find_book","args":{"shelf_id":"A_1"}},"thought_signature":"c2ln"},{"executable_code":{"language":"PYTHON","code":"print(1)"}},{"code_execution_result":{"outcome":"OUTCOME_OK","output":"1"}}]},{"role":"user","parts":[{"function_response":{"name":"find_book","will_continue":false,"response":{"book_title":"Euclid"},"parts":[{"inline_data":{"mime_type":"image/png","data":"iVBORw0KGgo="}}]}}]}]}`,
			want: `{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}},{"fileData":{"fileUri":"https://example.com/lamp.pdf","mimeType":"application/pdf"}},{"videoMetadata":{"startOffset":"1s","endOffset":"2s"}}]},{"role":"model","parts":[{"functionCall":{"name":"find_book","args":{"shelf_id":"A_1"}},"thoughtSignature":"c2ln"},{"executableCode":{"language":"PYTHON","code":"print(1)"}},{"codeExecutionResult":{"outcome":"OUTCOME_OK","output":"1"}}]},{"role":"user","parts":[{"functionResponse":{"name":"find_book","willContinue":false,"response":{"book_title":"Euclid"},"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}}]}]}`,
		},
		{

			name: "mixed spellings in one request",
			body: `{"contents":[{"role":"user","parts":[{"inlineData":{"mime_type":"image/png","data":"iVBORw0KGgo="}},{"fileData":{"file_uri":"https://example.com/lamp.pdf","mime_type":"application/pdf"}},{"functionResponse":{"name":"find_book","response":{"book_title":"Euclid"},"will_continue":false,"parts":[{"inline_data":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}}]}],"generationConfig":{"max_output_tokens":64},"tool_config":{"functionCallingConfig":{"allowed_function_names":["find_book"],"mode":"ANY"}}}`,
			want: `{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}},{"fileData":{"fileUri":"https://example.com/lamp.pdf","mimeType":"application/pdf"}},{"functionResponse":{"name":"find_book","response":{"book_title":"Euclid"},"willContinue":false,"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}}]}],"generationConfig":{"maxOutputTokens":64},"toolConfig":{"functionCallingConfig":{"allowedFunctionNames":["find_book"],"mode":"ANY"}}}`,
		},
		{
			name: "tools and tool config",
			body: `{"tools":[{"function_declarations":[{"name":"find_book","parameters_json_schema":{"type":"object","properties":{"shelf_id":{"type":"string"}}}}]},{"google_search":{"time_range_filter":{"start_time":"2026-01-01T00:00:00Z"}}},{"url_context":{}},{"code_execution":{}},{"google_search_retrieval":{"dynamic_retrieval_config":{"dynamic_threshold":0.5}}}],"tool_config":{"function_calling_config":{"mode":"ANY","allowed_function_names":["find_book"]},"retrieval_config":{"lat_lng":{"latitude":1,"longitude":2},"language_code":"en"}}}`,
			want: `{"tools":[{"functionDeclarations":[{"name":"find_book","parametersJsonSchema":{"type":"object","properties":{"shelf_id":{"type":"string"}}}}]},{"googleSearch":{"timeRangeFilter":{"startTime":"2026-01-01T00:00:00Z"}}},{"urlContext":{}},{"codeExecution":{}},{"googleSearchRetrieval":{"dynamicRetrievalConfig":{"dynamicThreshold":0.5}}}],"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["find_book"]},"retrievalConfig":{"latLng":{"latitude":1,"longitude":2},"languageCode":"en"}}}`,
		},
		{

			name: "caller-owned maps stay untouched",
			body: `{"labels":{"cost_center":"lamp_team","cached_content":"x"},"contents":[{"parts":[{"function_call":{"name":"f","args":{"inline_data":{"mime_type":"a"},"function_call":1}}},{"function_response":{"name":"f","response":{"file_data":{"file_uri":"u"},"thought_signature":"s"}}},{"part_metadata":{"my_key":{"mime_type":"m"}}}]}],"tools":[{"function_declarations":[{"name":"f","parameters":{"type":"object","properties":{"max_output_tokens":{"type":"integer"},"system_instruction":{"type":"string"}},"property_ordering":["max_output_tokens"]},"response":{"type":"object","properties":{"file_uri":{"type":"string"}}},"response_json_schema":{"properties":{"mime_type":{}}}}]}],"generation_config":{"response_schema":{"type":"object","properties":{"top_k":{"type":"integer"}}},"response_json_schema":{"properties":{"stop_sequences":{}}}}}`,
			want: `{"labels":{"cost_center":"lamp_team","cached_content":"x"},"contents":[{"parts":[{"functionCall":{"name":"f","args":{"inline_data":{"mime_type":"a"},"function_call":1}}},{"functionResponse":{"name":"f","response":{"file_data":{"file_uri":"u"},"thought_signature":"s"}}},{"partMetadata":{"my_key":{"mime_type":"m"}}}]}],"tools":[{"functionDeclarations":[{"name":"f","parameters":{"type":"object","properties":{"max_output_tokens":{"type":"integer"},"system_instruction":{"type":"string"}},"property_ordering":["max_output_tokens"]},"response":{"type":"object","properties":{"file_uri":{"type":"string"}}},"responseJsonSchema":{"properties":{"mime_type":{}}}}]}],"generationConfig":{"responseSchema":{"type":"object","properties":{"top_k":{"type":"integer"}}},"responseJsonSchema":{"properties":{"stop_sequences":{}}}}}`,
		},
		{
			name: "whitespace and unknown members are preserved",
			body: "{ \"unknown_field\" : {\"max_output_tokens\": 1},\n  \"generation_config\" : { \"top_p\" : 0.5 , \"future_knob\": [ {\"top_k\": 1} ] } }",
			want: "{ \"unknown_field\" : {\"max_output_tokens\": 1},\n  \"generationConfig\" : { \"topP\" : 0.5 , \"future_knob\": [ {\"top_k\": 1} ] } }",
		},
		{
			name: "both spellings: the last one wins",
			body: `{"systemInstruction":{"parts":[{"text":"first"}]},"contents":[],"system_instruction":{"parts":[{"text":"last"}]}}`,
			want: `{"contents":[],"systemInstruction":{"parts":[{"text":"last"}]}}`,
		},
		{
			name: "both spellings: snake first, camel last",
			body: `{"generation_config":{"max_output_tokens":1},"generationConfig":{"top_k":2}}`,
			want: `{"generationConfig":{"topK":2}}`,
		},
		{
			name: "both spellings: null leaves the field unset",
			body: `{"tools":[{"google_search":{"time_range_filter":{}},"googleSearch":null}],"cachedContent":null,"cached_content":null}`,
			want: `{"tools":[{"googleSearch":{"timeRangeFilter":{}}}],"cachedContent":null}`,
		},
		{
			name: "escaped key and snake null in both orders",
			body: `{"tools":[{"ur\u006cContext":{},"url_context":null},{"url_context":null,"ur\u006cContext":{}}]}`,
			want: `{"tools":[{"urlContext":{}},{"urlContext":{}}]}`,
		},
		{
			name: "both spellings nested below a renamed key",
			body: `{"generation_config":{"thinking_config":{"thinkingBudget":1,"thinking_budget":2},"seed":3}}`,
			want: `{"generationConfig":{"thinkingConfig":{"thinkingBudget":2},"seed":3}}`,
		},
		{
			name: "escaped quotes and backslashes in strings",
			body: `{"contents":[{"parts":[{"text":"a \"quoted_word\" and a backslash \\"},{"thought_signature":"c2ln"}]}]}`,
			want: `{"contents":[{"parts":[{"text":"a \"quoted_word\" and a backslash \\"},{"thoughtSignature":"c2ln"}]}]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := []byte(tc.body)
			got := CamelRequestKeys(in)
			if string(got) != tc.want {
				t.Fatalf("CamelRequestKeys:\n got %s\nwant %s", got, tc.want)
			}
			if string(in) != tc.body {
				t.Fatalf("the input was rewritten in place: %s", in)
			}
			if again := CamelRequestKeys(got); string(again) != tc.want || &again[0] != &got[0] {
				t.Fatalf("a normalized body must be returned as is, got %s", again)
			}
		})
	}
}

func TestCamelRequestKeysLeavesOtherBodiesAlone(t *testing.T) {
	for _, body := range []string{
		``,
		`[{"generation_config":{}}]`,
		`"generation_config"`,
		`{"generation_config":{"max_output_tokens":1}`,
		`{"generation_config":{"max_output_tokens" 1}}`,
		`{"contents":[{"parts":[{"inline_data":{"data":"unterminated}]}]}`,
		`{"contents":[{"parts":[{"text":"brass_lamp"}]},{"parts":[{"text":"first"}],"parts":[{"text":"second"}]}],"contents":[]}`,
		`{"contents":[{"parts":[{"functionCall":{"name":"find_book","args":{"shelf_id":"A_1"}}}]}],"labels":{"cost_center":"x"}}`,
	} {
		in := []byte(body)
		got := CamelRequestKeys(in)
		if string(got) != body || (len(in) > 0 && &got[0] != &in[0]) {
			t.Errorf("body %s must be returned as is, got %s", body, got)
		}
	}
}

func TestCamelRequestKeysDoesNotAllocateForCamelBodies(t *testing.T) {
	body := []byte(`{"systemInstruction":{"parts":[{"text":"Catalog the brass_lamp shelf."}]},"contents":[{"role":"user","parts":[{"text":"Which teapot is this?"},{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]},{"role":"model","parts":[{"functionCall":{"name":"find_book","args":{"shelf_id":"A_1"}},"thoughtSignature":"c2ln"}]},{"role":"user","parts":[{"functionResponse":{"name":"find_book","response":{"book_title":"Euclid"}}}]}],"tools":[{"functionDeclarations":[{"name":"find_book","parameters":{"type":"object","properties":{"shelf_id":{"type":"string"}}}}]}],"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["find_book"]}},"generationConfig":{"maxOutputTokens":64,"thinkingConfig":{"thinkingBudget":128}},"labels":{"cost_center":"lamp_team"}}`)
	if allocs := testing.AllocsPerRun(100, func() {
		if out := CamelRequestKeys(body); &out[0] != &body[0] {
			t.Fatal("a camelCase body must be returned as is")
		}
	}); allocs != 0 {
		t.Fatalf("CamelRequestKeys allocated %v times for a camelCase body, want 0", allocs)
	}
}

func TestCamelCountTokensRequestKeys(t *testing.T) {
	body := `{"generate_content_request":{"model":"models/gemini-2.5-pro","system_instruction":{"parts":[{"text":"Catalog the teapots."}]},"contents":[{"parts":[{"inline_data":{"mime_type":"image/png","data":"iVBORw0KGgo="}}]}],"tools":[{"function_declarations":[{"name":"find_book"}]}]}}`
	want := `{"generateContentRequest":{"model":"models/gemini-2.5-pro","systemInstruction":{"parts":[{"text":"Catalog the teapots."}]},"contents":[{"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}],"tools":[{"functionDeclarations":[{"name":"find_book"}]}]}}`
	if got := CamelCountTokensRequestKeys([]byte(body)); string(got) != want {
		t.Fatalf("CamelCountTokensRequestKeys:\n got %s\nwant %s", got, want)
	}
	if got := CamelKeysForCodec("google_count_tokens", []byte(body)); string(got) != want {
		t.Fatalf("CamelKeysForCodec(google_count_tokens):\n got %s\nwant %s", got, want)
	}
	if got := CamelKeysForCodec("openai_chat", []byte(body)); string(got) != body {
		t.Fatalf("other codecs must keep the body, got %s", got)
	}
}

var keyTemplateMarker = regexp.MustCompile(`"@([A-Za-z]+)"`)

var officialSnakeNames = map[string]string{
	"systemInstruction": "system_instruction", "generationConfig": "generation_config", "maxOutputTokens": "max_output_tokens",
	"topP": "top_p", "topK": "top_k", "stopSequences": "stop_sequences", "responseMimeType": "response_mime_type",
	"thinkingConfig": "thinking_config", "thinkingBudget": "thinking_budget", "includeThoughts": "include_thoughts",
	"toolConfig": "tool_config", "functionCallingConfig": "function_calling_config", "allowedFunctionNames": "allowed_function_names",
	"safetySettings": "safety_settings", "cachedContent": "cached_content", "inlineData": "inline_data", "mimeType": "mime_type",
	"fileData": "file_data", "fileUri": "file_uri", "functionCall": "function_call", "functionResponse": "function_response",
	"thoughtSignature": "thought_signature", "functionDeclarations": "function_declarations", "willContinue": "will_continue",
	"candidateCount": "candidate_count", "responseSchema": "response_schema",
}

const keyTemplate = `{"@systemInstruction":{"parts":[{"text":"Catalog the brass_lamp shelf."}]},` +
	`"contents":[{"role":"user","parts":[{"text":"Which teapot is this?"},{"@inlineData":{"@mimeType":"image/png","data":"iVBORw0KGgo="}},{"@fileData":{"@fileUri":"https://example.com/lamp.pdf","@mimeType":"application/pdf"}}]},` +
	`{"role":"model","parts":[{"@functionCall":{"name":"find_book","args":{"shelf_id":"A_1","max_output_tokens":2}},"@thoughtSignature":"c2ln"}]},` +
	`{"role":"user","parts":[{"@functionResponse":{"name":"find_book","response":{"book_title":"Euclid","inline_data":{"mime_type":"x"}},"@willContinue":false}}]}],` +
	`"tools":[{"@functionDeclarations":[{"name":"find_book","parameters":{"type":"object","properties":{"shelf_id":{"type":"string"},"file_uri":{"type":"string"}}}}]}],` +
	`"@toolConfig":{"@functionCallingConfig":{"mode":"ANY","@allowedFunctionNames":["find_book"]}},` +
	`"@generationConfig":{"@maxOutputTokens":64,"temperature":0.4,"@topP":0.9,"@topK":20,"@stopSequences":["END_OF_SHELF"],"@candidateCount":1,"@responseMimeType":"application/json","@responseSchema":{"type":"object","properties":{"top_k":{"type":"integer"}}},"@thinkingConfig":{"@thinkingBudget":128,"@includeThoughts":true}},` +
	`"@safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}],"@cachedContent":"cachedContents/lamp","labels":{"cost_center":"lamp_team"}}`

func TestPropertyCamelRequestKeysMatchesCamelTwin(t *testing.T) {
	camel := keyTemplateMarker.ReplaceAllString(keyTemplate, `"$1"`)
	if !json.Valid([]byte(camel)) {
		t.Fatalf("template is not valid JSON: %s", camel)
	}
	rapid.Check(t, func(rt *rapid.T) {
		mixed := keyTemplateMarker.ReplaceAllStringFunc(keyTemplate, func(m string) string {
			name := m[2 : len(m)-1]
			snake, ok := officialSnakeNames[name]
			if !ok {
				rt.Fatalf("template key %s has no official proto name listed", name)
			}
			if rapid.Bool().Draw(rt, "snake") {
				return `"` + snake + `"`
			}
			return `"` + name + `"`
		})
		in := []byte(mixed)
		got := CamelRequestKeys(in)
		if string(got) != camel {
			rt.Fatalf("CamelRequestKeys(%s)\n got %s\nwant %s", mixed, got, camel)
		}
		if mixed == camel && &got[0] != &in[0] {
			rt.Fatalf("a camelCase body must be returned as is")
		}
	})
}

func TestRequestKeyTableIsSound(t *testing.T) {
	for _, table := range []map[string]string{requestMessages, liveMessages, supplementalMessages} {
		for name, list := range table {
			for _, entry := range strings.Fields(list) {
				field, _, _ := strings.Cut(entry, ":")
				if strings.ContainsAny(field, "0123456789") {
					t.Errorf("%s.%s has a digit: its proto name cannot be derived", name, field)
				}
				m := keyMessages[name]
				if m.fields[field] == nil || m.fields[field] != m.fields[snakeName(field)] || m.fields[field].camel != field {
					t.Errorf("%s.%s: both spellings must resolve to the field", name, field)
				}
			}
		}
	}
	var visit func(m *keyMessage, path []*keyMessage)
	visit = func(m *keyMessage, path []*keyMessage) {
		for _, p := range path {
			if p == m {
				t.Fatalf("message types form a cycle of length %d", len(path))
			}
		}
		for _, f := range m.fields {
			if f.child != nil {
				visit(f.child, append(path, m))
			}
		}
	}
	visit(generateContentRequestKeys, nil)
	visit(countTokensRequestKeys, nil)
	visit(liveClientMessageKeys, nil)
	visit(authTokenKeys, nil)
	for _, names := range []map[string]string{officialSnakeNames, officialLiveSnakeNames} {
		for camel, snake := range names {
			if got := snakeName(camel); got != snake {
				t.Errorf("snakeName(%s) = %s, want the official proto name %s", camel, got, snake)
			}
		}
	}
}

var officialLiveSnakeNames = map[string]string{
	"clientContent": "client_content", "realtimeInput": "realtime_input", "toolResponse": "tool_response",
	"turnComplete": "turn_complete", "mediaChunks": "media_chunks", "audioStreamEnd": "audio_stream_end",
	"activityStart": "activity_start", "activityEnd": "activity_end", "functionResponses": "function_responses",
	"realtimeInputConfig": "realtime_input_config", "sessionResumption": "session_resumption",
	"contextWindowCompression": "context_window_compression", "inputAudioTranscription": "input_audio_transcription",
	"outputAudioTranscription": "output_audio_transcription", "automaticActivityDetection": "automatic_activity_detection",
	"prefixPaddingMs": "prefix_padding_ms", "silenceDurationMs": "silence_duration_ms",
	"slidingWindow": "sliding_window", "targetTokens": "target_tokens", "triggerTokens": "trigger_tokens",
}

func TestCamelLiveKeys(t *testing.T) {
	frames := []struct{ name, in, want string }{
		{
			name: "realtime_input audio",
			in:   `{"realtime_input": {"audio": {"data": "-__-v_r7_P0=", "mime_type": "audio/pcm;rate=16000"}}}`,
			want: `{"realtimeInput": {"audio": {"data": "-__-v_r7_P0=", "mimeType": "audio/pcm;rate=16000"}}}`,
		},
		{
			name: "client_content",
			in:   `{"client_content":{"turnComplete":true,"turns":[{"parts":[{"text":"look"},{"inlineData":{"data":"-__-v_r7_P0=","mime_type":"image/png"}}],"role":"user"}]}}`,
			want: `{"clientContent":{"turnComplete":true,"turns":[{"parts":[{"text":"look"},{"inlineData":{"data":"-__-v_r7_P0=","mimeType":"image/png"}}],"role":"user"}]}}`,
		},
		{
			name: "tool_response keeps the caller's response object",
			in:   `{"tool_response":{"functionResponses":[{"id":"call_1","name":"get_time","response":{"local_time":"12:00","mime_type":"x"}}]}}`,
			want: `{"toolResponse":{"functionResponses":[{"id":"call_1","name":"get_time","response":{"local_time":"12:00","mime_type":"x"}}]}}`,
		},
		{
			name: "setup",
			in:   `{"setup":{"generationConfig":{"responseModalities":["AUDIO"],"speechConfig":{"voice_config":{"prebuilt_voice_config":{"voice_name":"Kore"}}}},"model":"models/gemini-live-lamp","tools":[{"functionDeclarations":[{"name":"get_time","parameters_json_schema":{"type":"object","properties":{"time_zone":{"type":"string"}}}}]}],"session_resumption":{"handle":"h_1"},"proactivity":{"proactive_audio":true}}}`,
			want: `{"setup":{"generationConfig":{"responseModalities":["AUDIO"],"speechConfig":{"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Kore"}}}},"model":"models/gemini-live-lamp","tools":[{"functionDeclarations":[{"name":"get_time","parametersJsonSchema":{"type":"object","properties":{"time_zone":{"type":"string"}}}}]}],"sessionResumption":{"handle":"h_1"},"proactivity":{"proactiveAudio":true}}}`,
		},
	}
	for _, tc := range frames {
		t.Run(tc.name, func(t *testing.T) {
			if got := CamelLiveClientMessageKeys([]byte(tc.in)); string(got) != tc.want {
				t.Fatalf("CamelLiveClientMessageKeys(%s)\n got %s\nwant %s", tc.in, got, tc.want)
			}
			in := []byte(tc.want)
			if got := CamelLiveClientMessageKeys(in); &got[0] != &in[0] {
				t.Fatalf("a camelCase frame must be returned as is")
			}
		})
	}
	setup := `{"generation_config":{"response_modalities":["AUDIO"]},"realtime_input_config":{"automatic_activity_detection":{"silence_duration_ms":500}},"context_window_compression":{"sliding_window":{"target_tokens":"1024"}}}`
	if got, want := string(CamelLiveSetupKeys([]byte(setup))), `{"generationConfig":{"responseModalities":["AUDIO"]},"realtimeInputConfig":{"automaticActivityDetection":{"silenceDurationMs":500}},"contextWindowCompression":{"slidingWindow":{"targetTokens":"1024"}}}`; got != want {
		t.Fatalf("CamelLiveSetupKeys\n got %s\nwant %s", got, want)
	}
	token := `{"bidi_generate_content_setup":{"model":"models/gemini-live-lamp","generation_config":{"speechConfig":{"voice_config":{"prebuilt_voice_config":{"voice_name":"Kore"}}}}},"expire_time":"2030-01-01T00:00:00Z","new_session_expire_time":"2030-01-01T00:00:00Z","field_mask":"generationConfig.response_modalities","uses":2}`
	if got, want := string(CamelAuthTokenRequestKeys([]byte(token))), `{"bidiGenerateContentSetup":{"model":"models/gemini-live-lamp","generationConfig":{"speechConfig":{"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Kore"}}}}},"expireTime":"2030-01-01T00:00:00Z","newSessionExpireTime":"2030-01-01T00:00:00Z","fieldMask":"generationConfig.response_modalities","uses":2}`; got != want {
		t.Fatalf("CamelAuthTokenRequestKeys\n got %s\nwant %s", got, want)
	}

	for path, want := range map[string]string{
		"generationConfig.response_modalities":                                 "generationConfig.responseModalities",
		"generation_config.speech_config.voice_config":                         "generationConfig.speechConfig.voiceConfig",
		"generationConfig.temperature":                                         "generationConfig.temperature",
		"system_instruction.parts":                                             "systemInstruction.parts",
		"session_resumption":                                                   "sessionResumption",
		"realtime_input_config.automatic_activity_detection.prefix_padding_ms": "realtimeInputConfig.automaticActivityDetection.prefixPaddingMs",
		"model":                         "model",
		"labels.cost_center":            "labels.cost_center",
		"unknown_field.inner_name":      "unknown_field.inner_name",
		"generation_config.unknown_key": "generationConfig.unknown_key",
	} {
		if got := CamelFieldMaskPath("BidiGenerateContentSetup", path); got != want {
			t.Errorf("CamelFieldMaskPath(%s) = %s, want %s", path, got, want)
		}
	}
}

func TestCamelGenerationConfig(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"camelCase is returned as written", `{"contents":[{"parts":[{"inline_data":{"mime_type":"image/png","data":"AAAA"}}]}],"generationConfig":{"responseModalities":["IMAGE"],"candidateCount":2}}`, `{"responseModalities":["IMAGE"],"candidateCount":2}`},
		{"proto field names", `{"generation_config":{"response_modalities":["AUDIO"],"speech_config":{"voice_config":{"prebuilt_voice_config":{"voice_name":"Kore"}}}}}`, `{"responseModalities":["AUDIO"],"speechConfig":{"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Kore"}}}}`},
		{"the SDK's mixed spelling", `{"generationConfig":{"maxOutputTokens":256,"thinkingConfig":{"include_thoughts":true,"thinking_budget":128},"speechConfig":{"voice_config":{"prebuilt_voice_config":{"voice_name":"Kore"}}}}}`, `{"maxOutputTokens":256,"thinkingConfig":{"includeThoughts":true,"thinkingBudget":128},"speechConfig":{"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Kore"}}}}`},
		{"a JSON schema keeps its own keys", `{"generation_config":{"response_json_schema":{"type":"object","properties":{"book_title":{"type":"string"}}}}}`, `{"responseJsonSchema":{"type":"object","properties":{"book_title":{"type":"string"}}}}`},
		{"the later spelling wins", `{"generationConfig":{"candidateCount":1},"generation_config":{"candidate_count":3}}`, `{"candidateCount":3}`},
		{"the later spelling wins, camelCase last", `{"generation_config":{"candidate_count":3},"generationConfig":{"candidateCount":1}}`, `{"candidateCount":1}`},
		{"null does not replace a value", `{"generationConfig":{"candidateCount":1},"generation_config":null}`, `{"candidateCount":1}`},
		{"null is replaced by a value", `{"generation_config":{"candidate_count":3},"generationConfig":null}`, `{"candidateCount":3}`},
		{"no generation config", `{"contents":[{"parts":[{"text":"generation_config"}]}]}`, ``},
		{"not JSON", `teapot`, ``},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(CamelGenerationConfig([]byte(tc.body))); got != tc.want {
				t.Fatalf("CamelGenerationConfig(%s)\n got %s\nwant %s", tc.body, got, tc.want)
			}
		})
	}
}
