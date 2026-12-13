// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"testing"

	"pgregory.net/rapid"
)

var fuzzEndpoints = []string{
	epAnthropic, epChat, epResponses, epGemini,
	"openai.embedding_create", "openai.image_edit", "openai.audio_speech", "openai.video_generate",
	"openai.moderation_create", "anthropic.token_count_create", "google.realtime_connect", "openai.file_get",
	"openai.realtime.session.connect", "openai.realtime.live.connect", "dashscope.realtime.session.connect~inference",
	"mistral.realtime.session.connect",
	"mistral.moderation.create", "mistral.moderation.create~chat", "openai.evaluation.create", "typesafe.evaluation.create",
}

// FuzzBuild handles fuzz build.
func FuzzBuild(f *testing.F) {
	f.Add(0, []byte(`{"messages":[{"role":"user","content":[{"type":"tool_result","content":[1]}]}]}`), []byte(`{"content":[{"type":"web_search_tool_result","content":{"error_code":"x"}}]}`), []byte("data: {\"type\":\"content_block_delta\",\"index\":-1}\n\n"), 200)
	f.Add(2, []byte(`{"input":[{"type":"reasoning"}]}`), []byte(`{"output":[null,1,"x"]}`), []byte("event: response.output_text.delta\ndata: {\"item_id\":\"x\",\"content_index\":99999}\n\n"), 200)
	f.Add(10, []byte(`{}`), []byte(`not json`), []byte("{\"dir\":\"server\",\"type\":\"text\",\"text\":\"{\\\"event_type\\\":1,\\\"data\\\":[]}\"}\n"), 500)
	f.Add(12, []byte(`{"input":[1,{"type":"image_url"}]}`), []byte(`{"results":[1,{"categories":[true],"flagged":"x"},{"categories":{"pii":true}}]}`), []byte(""), 200)
	f.Add(13, []byte(`{"input":[[{"role":"user","content":[{"type":"image_url","image_url":"u"}]},1],{"role":"tool"},"x"]}`), []byte(`{"detail":[{"loc":["body",0],"msg":1},2]}`), []byte(""), 422)
	f.Add(14, []byte(`{"input":[{"content":[{"type":"input_image"}]},1],"questions":[1,{"type":"choice","choices":[{"value":true},2]},{"type":"score","levels":[1]}]}`), []byte(`{"answers":[{"type":"choice","choice":false,"probabilities":[{"probability":1e999},3]},{"type":"refusal"},3],"usage":1}`), []byte(""), 200)
	f.Add(15, []byte(`{"state":[1],"questions":{"a":{"type":"noul","criteria":[]},"b":{"type":"choice","criteria":{"x":null}},"c":1}}`), []byte(`{"answers":{"a":{"type":"noul","noul":"x"},"b":{"type":"score","legend":[],"probabilities":{"0":1e999,"x":0.5}},"c":2},"usage":{}}`), []byte(""), 200)
	f.Fuzz(func(t *testing.T, endpoint int, request, response, frames []byte, status int) {
		if endpoint < 0 {
			endpoint = -endpoint
		}
		in := Input{
			CatalogEndpointID:   fuzzEndpoints[endpoint%len(fuzzEndpoints)],
			Request:             request,
			RequestContentType:  "multipart/form-data; boundary=x",
			Response:            response,
			ResponseContentType: "application/json",
			Frames:              frames,
			StatusCode:          status,
		}
		if _, err := Build(in); err != nil {
			t.Fatalf("Build returned error for a known endpoint: %v", err)
		}
		in.RequestContentType = "application/json"
		if _, err := Build(in); err != nil {
			t.Fatalf("Build returned error for a known endpoint: %v", err)
		}
	})
}

func TestBuildNeverPanicsProperty(t *testing.T) {
	jsonish := rapid.SampledFrom([]string{
		`{"messages":[{"role":"assistant","content":[{"type":"server_tool_use","input":{"query":"q"}}]}]}`,
		`{"contents":[{"parts":[{"inlineData":{"mimeType":"video/mp4"}},{"executableCode":{"code":"1"}}]}]}`,
		`{"choices":[{"message":{"tool_calls":[{"function":{"arguments":"{"}}]}}]}`,
		`{"output":[{"type":"web_search_call","action":{"sources":[{"url":"u"}]}}]}`,
		`{"candidates":[{"groundingMetadata":{"groundingChunks":[{}]},"finishReason":"SAFETY"}]}`,
		`{"error":{"message":"m"}}`, `[]`, `null`, `"text"`, `{"data":[{"embedding":"AAAA"}]}`,
		`{"input":"x","questions":[{"type":"choice","choices":[{"value":true}]}],"answers":[{"type":"score","score":1,"probabilities":[{"value":0,"probability":1}]},{"type":"refusal"}]}`,
		`{"state":{"k":1},"questions":{"q":{"type":"score","criteria":["a"]}},"answers":{"q":{"type":"choice","choice":"a","probabilities":{"a":1}}}}`,
		`{"input":[[{"role":"user","content":"x"}]],"results":[{"categories":{"pii":true}}],"detail":[{"loc":["body",0],"msg":"m"}]}`,
	})
	rapid.Check(t, func(t *rapid.T) {
		endpoint := rapid.SampledFrom(fuzzEndpoints).Draw(t, "endpoint")
		in := Input{
			CatalogEndpointID: endpoint,
			Request:           []byte(jsonish.Draw(t, "request")),
			Response:          []byte(jsonish.Draw(t, "response")),
			StatusCode:        rapid.SampledFrom([]int{200, 400, 500}).Draw(t, "status"),
		}
		if rapid.Bool().Draw(t, "stream") {
			in.Frames = []byte("data: " + jsonish.Draw(t, "frame") + "\n\n")
		}
		trace, err := Build(in)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if trace.Schema != Schema || trace.Request == nil || trace.Response == nil {
			t.Fatalf("trace shape = %+v", trace)
		}
	})
}
