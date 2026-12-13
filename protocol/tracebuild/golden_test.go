// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/tidwall/gjson"
)

var wireRoot = filepath.Join("..", "..", "..", "test", "fixtures", "wire")

const (
	epAnthropic   = "anthropic.conversation_anthropic_messages_create"
	epChat        = "openai.conversation_chat_completions_create"
	epResponses   = "openai.conversation_responses_create"
	epGemini      = "google.conversation_gemini_generate_content_create"
	multipartCT   = "multipart/form-data; boundary=cchpboundary"
	jsonCT        = "application/json"
	eventStreamCT = "text/event-stream"

	wireClaudeCodeCreate = "anthropic/anthropic-messages/conversation.messages/create/claude-code-full-0001"
	wireClaudeCodeStream = "anthropic/anthropic-messages/conversation.messages/stream/claude-code-full-0001"
)

type goldenCase struct {
	name     string
	endpoint string
	protocol string

	wire     string
	dir      string
	reqCT    string
	respCT   string
	response []byte

	status int
}

var goldenCases = []goldenCase{

	{name: "anthropic_create", endpoint: epAnthropic, wire: "anthropic/anthropic-messages/conversation.messages/create/happy-0001"},
	{name: "anthropic_create_tooluse", endpoint: epAnthropic, wire: "anthropic/anthropic-messages/conversation.messages/create/edge-tooluse-0001"},
	{name: "anthropic_error", endpoint: epAnthropic, wire: "anthropic/anthropic-messages/conversation.messages/create/error-badmodel-0001"},
	{name: "anthropic_stream_tooluse", endpoint: epAnthropic, wire: "anthropic/anthropic-messages/conversation.messages/stream/edge-tooluse-0001"},
	{name: "anthropic_stream_thinking", endpoint: epAnthropic, wire: "anthropic/anthropic-messages/conversation.messages/stream/edge-thinking-sig-0001"},

	{name: "anthropic_claude_code_create", endpoint: epAnthropic, wire: wireClaudeCodeCreate},
	{name: "anthropic_claude_code_stream", endpoint: epAnthropic, wire: wireClaudeCodeStream},
	{name: "chat_create", endpoint: epChat, wire: "openai/openai-compatible/conversation.chat_completion/create/happy-0001"},
	{name: "chat_create_tooluse", endpoint: epChat, wire: "openai/openai-compatible/conversation.chat_completion/create/edge-tooluse-0001"},
	{name: "chat_error", endpoint: epChat, wire: "openai/openai-compatible/conversation.chat_completion/create/error-badmodel-0001"},
	{name: "chat_stream", endpoint: epChat, wire: "openai/openai-compatible/conversation.chat_completion/stream/happy-0001"},
	{name: "chat_stream_tooluse", endpoint: epChat, wire: "openai/openai-compatible/conversation.chat_completion/stream/edge-tooluse-0001"},
	{name: "responses_create", endpoint: epResponses, wire: "openai/openai-responses/conversation.responses/create/happy-0001"},
	{name: "responses_create_reasoning", endpoint: epResponses, wire: "openai/openai-responses/conversation.responses/create/edge-reasoning-0001"},
	{name: "responses_error", endpoint: epResponses, wire: "openai/openai-responses/conversation.responses/create/error-badmodel-0001"},
	{name: "responses_stream", endpoint: epResponses, wire: "openai/openai-responses/conversation.responses/stream/happy-0001"},
	{name: "responses_stream_reasoning", endpoint: epResponses, wire: "openai/openai-responses/conversation.responses/stream/edge-reasoning-0001"},
	{name: "gemini_generate", endpoint: epGemini, wire: "google/gemini-generate/conversation.gemini_generate_content/generate/happy-0001"},
	{name: "gemini_generate_tooluse", endpoint: epGemini, wire: "google/gemini-generate/conversation.gemini_generate_content/generate/edge-tooluse-0001"},
	{name: "gemini_error", endpoint: epGemini, wire: "google/gemini-generate/conversation.gemini_generate_content/generate/error-badmodel-0001"},
	{name: "gemini_stream", endpoint: epGemini, wire: "google/gemini-generate/conversation.gemini_generate_content/stream_generate/happy-0001"},

	{name: "anthropic_web_search", endpoint: epAnthropic, dir: "anthropic_web_search"},
	{name: "anthropic_web_search_stream", endpoint: epAnthropic, dir: "anthropic_web_search_stream"},
	{name: "responses_web_search_stream", endpoint: epResponses, dir: "responses_web_search"},
	{name: "gemini_grounding", endpoint: epGemini, dir: "gemini_grounding"},
	{name: "chat_multimodal", endpoint: epChat, dir: "chat_multimodal"},

	{name: "interactions_create", endpoint: "google.conversation.interactions.create", dir: "interactions_create"},
	{name: "interactions_stream", endpoint: "google.conversation.interactions.create", dir: "interactions_stream"},
	{name: "interactions_error", endpoint: "google.conversation.interactions.create", dir: "interactions_error", status: 400},
	{name: "omni_video_submit", endpoint: "google.video.generate~interactions", dir: "omni_video_submit"},
	{name: "omni_video_done", endpoint: "google.video.get~interactions", dir: "omni_video_done"},

	{name: "embedding_openai", endpoint: "openai.embedding_create", wire: "openai/openai-compatible/embedding/create/happy-0001"},
	{name: "embedding_gemini", endpoint: "google.embedding.create", wire: "google/gemini-embed/embedding/create/happy-0001"},

	{name: "embedding_cohere", endpoint: "cohere.embedding.create", dir: "embedding_cohere"},
	{name: "embedding_voyage_multimodal", endpoint: "voyage.embedding.create~multimodal", dir: "embedding_voyage_multimodal"},
	{name: "embedding_voyage_contextualized", endpoint: "voyage.embedding.create~contextualized", dir: "embedding_voyage_contextualized"},
	{name: "embedding_dashscope_multimodal", endpoint: "dashscope.embedding.create~multimodal", dir: "embedding_dashscope_multimodal"},
	{name: "embedding_vertex_multimodal", endpoint: "google.embedding.create~vertex_predict", dir: "embedding_vertex_multimodal"},
	{name: "rerank_cohere", endpoint: "cohere.rerank.create", dir: "rerank_cohere"},
	{name: "rerank_tei", endpoint: "tei.rerank.create", dir: "rerank_tei"},
	{name: "rerank_dashscope", endpoint: "dashscope.rerank.create", dir: "rerank_dashscope"},
	{name: "image_generate", endpoint: "openai.image_generate", wire: "openai/openai-compatible/image/generate/happy-0001"},
	{name: "image_edit", endpoint: "openai.image_edit", dir: "image_edit", reqCT: multipartCT},
	{name: "image_variation", endpoint: "openai.image.variation", dir: "image_variation", reqCT: multipartCT},
	{name: "image_ark", endpoint: "ark.image.generate", dir: "image_ark"},
	{name: "image_dashscope", endpoint: "dashscope.image.generate", dir: "image_dashscope"},
	{name: "image_minimax", endpoint: "minimax.image.generate", dir: "image_minimax"},
	{name: "image_fal_result", endpoint: "fal.image.get", dir: "image_fal_result"},
	{name: "audio_speech", endpoint: "openai.audio_speech", dir: "audio_speech", respCT: "audio/mpeg", response: []byte("ID3\x03\x00\x00\x00binary-mp3-frames")},
	{name: "audio_transcribe", endpoint: "openai.audio_transcribe", dir: "audio_transcribe", reqCT: multipartCT},
	{name: "video_generate", endpoint: "openai.video_generate", dir: "video_generate"},
	{name: "veo_operation", endpoint: "google.video.get", dir: "veo_operation"},
	{name: "veo_vertex_operation", endpoint: "google.video.get~vertex", dir: "veo_vertex_operation"},

	{name: "video_dashscope_running", endpoint: "dashscope.video.get", dir: "video_dashscope_running"},
	{name: "video_xai_done", endpoint: "xai.video.get", dir: "video_xai_done"},
	{name: "model3d_tripo_success", endpoint: "tripo.model3d.get", dir: "model3d_tripo_success"},
	{name: "model3d_meshy_image_submit", endpoint: "meshy.model3d.generate~image", dir: "model3d_meshy_image_submit"},
	{name: "model3d_meshy_success", endpoint: "meshy.model3d.get~image", dir: "model3d_meshy_success"},
	{name: "model3d_fal_result", endpoint: "fal.model3d.get", dir: "model3d_fal_result"},
	{name: "model3d_stability", endpoint: "stability.model3d.generate", dir: "model3d_stability", reqCT: multipartCT, respCT: "model/gltf-binary", response: []byte("glTF\x02\x00\x00\x00binary-glb-chunks")},
	{name: "moderation", endpoint: "openai.moderation_create", dir: "moderation"},

	{name: "moderation_mistral_flagged", endpoint: "mistral.moderation.create", dir: "moderation_mistral_flagged"},
	{name: "moderation_mistral_clean", endpoint: "mistral.moderation.create", dir: "moderation_mistral_clean"},
	{name: "moderation_chat_single", endpoint: "mistral.moderation.create~chat", dir: "moderation_chat_single"},
	{name: "moderation_chat_multi", endpoint: "mistral.moderation.create~chat", dir: "moderation_chat_multi"},

	{name: "evaluation_decisions", endpoint: "openai.evaluation.create", dir: "evaluation_decisions"},
	{name: "evaluation_systemone", endpoint: "typesafe.evaluation.create", dir: "evaluation_systemone"},
	{name: "evaluation_systemone_invalid", endpoint: "typesafe.evaluation.create", dir: "evaluation_systemone_invalid", status: 422},

	{name: "evaluation_gemini_decisions", endpoint: "google.evaluation.create", dir: "evaluation_gemini_decisions"},
	{name: "evaluation_gemini_decisions_blocked", endpoint: "google.evaluation.create", dir: "evaluation_gemini_decisions_blocked"},
	{name: "token_count", endpoint: "anthropic.token_count_create", dir: "token_count"},

	{name: "realtime_gemini_live", endpoint: "google.realtime_connect", dir: "realtime_gemini_live"},
	{name: "realtime_openai", endpoint: "openai.realtime.session.connect", dir: "realtime_openai"},
	{name: "realtime_dashscope_inference", endpoint: "dashscope.realtime.session.connect~inference", dir: "realtime_dashscope_inference"},

	{name: "raw_file_get", endpoint: "openai.file_get", dir: "file_get"},
}

func readOptional(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (c goldenCase) input(t *testing.T) Input {
	t.Helper()
	in := Input{CatalogEndpointID: c.endpoint, Protocol: c.protocol, RequestContentType: jsonCT, ResponseContentType: jsonCT, StatusCode: 200}
	if c.reqCT != "" {
		in.RequestContentType = c.reqCT
	}
	if c.respCT != "" {
		in.ResponseContentType = c.respCT
	}
	if c.wire != "" {
		if _, err := os.Stat(wireRoot); os.IsNotExist(err) {
			t.Skipf("wire fixtures not available outside monorepo: %s", wireRoot)
		}
		dir := filepath.Join(wireRoot, c.wire)
		in.Request = readOptional(t, filepath.Join(dir, "outbound.request.json"))
		in.Response = readOptional(t, filepath.Join(dir, "response.body.json"))
		in.Frames = readOptional(t, filepath.Join(dir, "response.stream.sse"))
		if manifest := readOptional(t, filepath.Join(dir, "case.json")); manifest != nil {
			if status := gjson.GetBytes(manifest, "response.status").Int(); status > 0 {
				in.StatusCode = int(status)
			}
		}
	} else {
		dir := filepath.Join("testdata", "fixtures", c.dir)
		in.Request = readOptional(t, filepath.Join(dir, "request.json"))
		if multipartBody := readOptional(t, filepath.Join(dir, "request.multipart")); multipartBody != nil {
			in.Request = multipartBody
		}
		in.Response = readOptional(t, filepath.Join(dir, "response.json"))
		in.Frames = readOptional(t, filepath.Join(dir, "response.sse"))
		if frames := readOptional(t, filepath.Join(dir, "frames.ndjson")); frames != nil {
			in.Frames = frames
		}
	}
	if c.response != nil {
		in.Response = c.response
	}
	if c.status != 0 {
		in.StatusCode = c.status
	}
	if len(in.Frames) > 0 {
		in.ResponseContentType = eventStreamCT
	}
	return in
}

func TestBuildGolden(t *testing.T) {
	for _, c := range goldenCases {
		t.Run(c.name, func(t *testing.T) {
			in := c.input(t)
			trace, err := Build(in)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			got, err := json.MarshalIndent(trace, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			path := filepath.Join("testdata", "golden", c.name+".json")
			if *update {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden (run with -update to create): %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("trace differs from %s (run with -update and review the diff)\n--- got ---\n%s", path, got)
			}
		})
	}
}
