// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func userMsg(parts ...composite.UserPart) composite.Message {
	return composite.Message{Role: v4.LanguageModelMessageRoleUser, User: parts}
}

func imgPart(data string) composite.UserPart {
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
		Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr("image/png"),
		Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data},
	}}
}

func conversationRequest(prompt ...composite.Message) *composite.Request {
	return &composite.Request{Kind: composite.KindLanguage, Model: "m", Language: &composite.LanguageRequest{Prompt: prompt}}
}

func auditPaths(x *composite.RequestExt) []string {
	if x == nil || x.Audit == nil {
		return nil
	}
	var out []string
	for _, a := range x.Audit.FieldAudit {
		out = append(out, a.WirePath)
	}
	return out
}

func TestConversationToEmbeddingPicksLastUserText(t *testing.T) {
	req := conversationRequest(
		composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: "sys"},
		userMsg(textPart("first")),
		composite.Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: []composite.AssistantPart{{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeText, Text: structure.Ptr("a")}}}},
		userMsg(textPart("second"), textPart("line")),
	)
	req.Language.Tools = []v4.LanguageModelCallOptionsTools{{Type: v4.LanguageModelCallOptionsToolsTypeFunction, Name: "f"}}
	out, err := Project(req, EndpointConversation, EndpointEmbedding)
	if err != nil {
		t.Fatal(err)
	}
	if err := out.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := out.Embedding.Values; len(got) != 1 || got[0] != "second\nline" {
		t.Fatalf("values %v", got)
	}
	paths := strings.Join(auditPaths(out.Embedding.Ext), ",")
	for _, want := range []string{"$.tools", "$.messages", "$.system_instruction"} {
		if !strings.Contains(paths, want) {
			t.Fatalf("lossy audit %s missing %s", paths, want)
		}
	}
	if req.Kind != composite.KindLanguage || len(req.Language.Prompt) != 4 {
		t.Fatal("projection must not mutate the caller's request")
	}
}

func TestConversationProjectionsNeedUserText(t *testing.T) {
	req := conversationRequest(userMsg(imgPart("AAAA")))
	for _, to := range []string{EndpointEmbedding, EndpointImage, EndpointVideo} {
		_, err := Project(req, EndpointConversation, to)
		var pe *ProjectionError
		if !errors.As(err, &pe) {
			t.Fatalf("%s: err = %v", to, err)
		}
	}
}

func TestConversationToImageCarriesImagesAndBack(t *testing.T) {
	req := conversationRequest(userMsg(textPart("a cat"), imgPart("AAAA")), userMsg(textPart("with a hat"), imgPart("BBBB")))
	img, err := Project(req, EndpointConversation, EndpointImage)
	if err != nil {
		t.Fatal(err)
	}
	if err := img.Validate(); err != nil {
		t.Fatal(err)
	}
	if structure.Deref(img.Image.Prompt) != "with a hat" || len(img.Image.Files) != 2 || img.Image.Files[1].Data != "BBBB" {
		t.Fatalf("image request %+v", img.Image)
	}
	back, err := Project(img, EndpointImage, EndpointConversation)
	if err != nil {
		t.Fatal(err)
	}
	if err := back.Validate(); err != nil {
		t.Fatal(err)
	}
	user := back.Language.Prompt[len(back.Language.Prompt)-1].User
	if structure.Deref(user[0].Text) != "with a hat" || len(user) != 3 || user[2].Data.Data != "BBBB" {
		t.Fatalf("conversation %+v", back.Language.Prompt)
	}
	if len(back.Language.Prompt) != 1 {
		t.Fatal("no params means no params message")
	}
}

func TestImageToConversationParamsBecomeFencedJSON(t *testing.T) {
	opts, _ := json.Marshal(map[string]any{"quality": "hd"})
	req := &composite.Request{Kind: composite.KindImage, Model: "m", Image: &composite.ImageRequest{ImageModelCallOptions: v4.ImageModelCallOptions{
		Prompt: structure.Ptr("p"), N: 2, Size: structure.Ptr("1024x1024"), ProviderOptions: map[string]json.RawMessage{"openai": opts},
	}}}
	out, err := Project(req, EndpointImage, EndpointConversation)
	if err != nil {
		t.Fatal(err)
	}
	sys := out.Language.Prompt[0]
	if sys.Role != v4.LanguageModelMessageRoleSystem || sys.System != "[image params]\n```json\n{\"n\":2,\"quality\":\"hd\",\"size\":\"1024x1024\"}\n```" {
		t.Fatalf("params message %q", sys.System)
	}
}

func TestEmbeddingToConversationCollapsesInputs(t *testing.T) {
	opts, _ := json.Marshal(map[string]any{"dimensions": 256})
	req := &composite.Request{Kind: composite.KindEmbedding, Model: "m", Embedding: &composite.EmbeddingRequest{EmbeddingModelCallOptions: v4.EmbeddingModelCallOptions{
		Values: []string{"a", "", "b"}, ProviderOptions: map[string]json.RawMessage{"openai": opts},
	}}}
	out, err := Project(req, EndpointEmbedding, EndpointConversation)
	if err != nil {
		t.Fatal(err)
	}
	if err := out.Validate(); err != nil {
		t.Fatal(err)
	}
	p := out.Language.Prompt
	if len(p) != 2 || !strings.Contains(p[0].System, `"dimensions":256`) || structure.Deref(p[1].User[0].Text) != "a\nb" {
		t.Fatalf("prompt %+v", p)
	}
	if paths := auditPaths(out.Language.Ext); len(paths) != 1 || paths[0] != "$.input" {
		t.Fatalf("audit %v", paths)
	}
}

func urlImgPart(url string) composite.UserPart {
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
		Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr("image/jpeg"),
		Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(url)},
	}}
}

func TestConversationToVideoFirstFrameAndReferences(t *testing.T) {
	req := conversationRequest(
		userMsg(textPart("old turn"), imgPart("OLD0")),
		composite.Message{Role: v4.LanguageModelMessageRoleAssistant},
		userMsg(textPart("waves"), imgPart("AAAA"), urlImgPart("https://example.com/b.jpg"), imgPart("CCCC")),
	)
	out, err := Project(req, EndpointConversation, EndpointVideo)
	if err != nil {
		t.Fatal(err)
	}
	if err := out.Validate(); err != nil {
		t.Fatal(err)
	}
	v := out.Video
	if structure.Deref(v.Prompt) != "waves" || v.N != 1 {
		t.Fatalf("video %+v", v)
	}
	if v.Image == nil || v.Image.Data != "AAAA" || structure.Deref(v.Image.MediaType) != "image/png" {
		t.Fatalf("first frame %+v", v.Image)
	}
	if len(v.InputReferences) != 2 || structure.Deref(v.InputReferences[0].URL) != "https://example.com/b.jpg" || v.InputReferences[1].Data != "CCCC" {
		t.Fatalf("references %+v", v.InputReferences)
	}
	if paths := auditPaths(v.Ext); len(paths) != 1 || paths[0] != "$.messages" {
		t.Fatalf("audit %v", paths)
	}
}

func TestConversationToVideoEncodesToVideoFormats(t *testing.T) {
	req := conversationRequest(userMsg(textPart("a red kite"), imgPart("AAAA"), imgPart("BBBB")))
	out, err := Project(req, EndpointConversation, EndpointVideo)
	if err != nil {
		t.Fatal(err)
	}
	for endpoint, want := range map[string][]string{
		"xai.video.generate":    {`"prompt":"a red kite"`, `"image":{"url":"data:image/png;base64,AAAA"}`, `"reference_images":[{"url":"data:image/png;base64,BBBB"}]`},
		"google.video.generate": {`"prompt":"a red kite"`, `"image":{"bytesBase64Encoded":"AAAA","mimeType":"image/png"}`, `"referenceImages":[{"image":{"bytesBase64Encoded":"BBBB","mimeType":"image/png"},"referenceType":"asset"}]`},
	} {
		codec, err := Default().RequestCodec(endpoint)
		if err != nil {
			t.Fatal(err)
		}
		w, _, err := codec.EncodeRequest(structure.Call{Endpoint: endpoint, Model: "video-model"}, out)
		if err != nil {
			t.Fatalf("%s: %v", endpoint, err)
		}
		for _, fragment := range want {
			if !strings.Contains(string(w.Body), fragment) {
				t.Fatalf("%s body %s, want %s", endpoint, w.Body, fragment)
			}
		}
	}
}

func TestConversationToModel3D(t *testing.T) {
	cases := []struct {
		name   string
		msg    composite.Message
		task   ext.Model3DRequestTask
		prompt string
		images int
	}{
		{"text", userMsg(textPart("a teapot")), ext.Model3DRequestTaskTextToModel, "a teapot", 0},
		{"image", userMsg(textPart("make it 3D"), imgPart("AAAA")), ext.Model3DRequestTaskImageToModel, "make it 3D", 1},
		{"multiview", userMsg(imgPart("AAAA"), urlImgPart("https://example.com/side.jpg")), ext.Model3DRequestTaskMultiviewToModel, "", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := Project(conversationRequest(tc.msg), EndpointConversation, EndpointModel3D)
			if err != nil {
				t.Fatal(err)
			}
			if err := out.Validate(); err != nil {
				t.Fatal(err)
			}
			m := out.Model3D
			if out.Kind != composite.KindModel3D || m.Task != tc.task || structure.Deref(m.Prompt) != tc.prompt || len(m.Images) != tc.images {
				t.Fatalf("model3d %+v", m)
			}
		})
	}
	out, err := Project(conversationRequest(userMsg(imgPart("AAAA"), urlImgPart("https://example.com/side.jpg"))), EndpointConversation, EndpointModel3D)
	if err != nil {
		t.Fatal(err)
	}
	if out.Model3D.Images[0].Data != "AAAA" || structure.Deref(out.Model3D.Images[0].MediaType) != "image/png" || structure.Deref(out.Model3D.Images[1].URL) != "https://example.com/side.jpg" {
		t.Fatalf("images %+v", out.Model3D.Images)
	}
	_, err = Project(conversationRequest(composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: "sys"}), EndpointConversation, EndpointModel3D)
	var pe *ProjectionError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v, want ProjectionError", err)
	}
}

func TestConversationToTokenCountKeepsPromptAndTools(t *testing.T) {
	req := conversationRequest(composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: "sys"}, userMsg(textPart("hi")))
	req.Language.Tools = []v4.LanguageModelCallOptionsTools{{Type: v4.LanguageModelCallOptionsToolsTypeFunction, Name: "f"}}
	req.Language.Ext = &composite.RequestExt{ReasoningConfig: &ext.ReasoningConfig{BudgetTokens: structure.Ptr(int64(10))}}
	out, err := Project(req, EndpointConversation, EndpointTokenCount)
	if err != nil {
		t.Fatal(err)
	}
	tc := out.Language.Ext.TokenCountRequest
	if tc == nil || !strings.Contains(string(tc.Prompt), `"sys"`) || !strings.Contains(string(tc.Tools), `"f"`) {
		t.Fatalf("token count %+v", tc)
	}
	if paths := auditPaths(out.Language.Ext); len(paths) != 1 || paths[0] != "$.reasoning" {
		t.Fatalf("audit %v", paths)
	}

	codec, err := NewDefault().Codec("anthropic_count_tokens")
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := codec.EncodeRequest(structure.Call{Model: "claude-sonnet-4-5"}, out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(w.Body), `"system":[{"type":"text","text":"sys"}]`) || !strings.Contains(string(w.Body), `"name":"f"`) {
		t.Fatalf("count_tokens body %s", w.Body)
	}
}

func TestProjectionPairs(t *testing.T) {
	if got := len(ProjectionPairs()); got != 11 {
		t.Fatalf("projection pairs = %d", got)
	}
	if !CanProject(EndpointImage, EndpointImage) || CanProject(EndpointEmbedding, EndpointImage) {
		t.Fatal("CanProject")
	}
	if !CanProject(EndpointConversation, EndpointModel3D) || CanProject(EndpointVideo, EndpointConversation) || CanProject(EndpointModel3D, EndpointConversation) {
		t.Fatal("generation endpoints are reached from conversations, never projected back")
	}
}

func TestRequestFinalizerSeesFinalWireExactlyOnce(t *testing.T) {
	registry := Registry()
	calls := 0
	registry.RequestFinalizer("openai_embedding", func(x *structure.Exchange) error {
		calls++
		if x.Wire.Get("model").String() != x.Call.Model {
			t.Fatalf("finalizer has incomplete wire request: %+v model=%s", x.Call, x.Wire.Get("model").Raw)
		}
		x.AuditLossy("$.example", "test finalizer warning")
		return nil
	})
	codec, err := New(registry).Codec("openai_embedding")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Endpoint: "openai.embedding.create", Model: "text-embedding-3-small", WriteModel: true}
	request, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(`{"input":["hello"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, warnings, err := codec.EncodeRequest(call, request)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(warnings) != 1 || warnings[0].Details != "$.example" {
		t.Fatalf("finalizer called %d times, warnings=%+v", calls, warnings)
	}
}

func TestOpenAIUsageCannotProjectNegativeUncachedInput(t *testing.T) {
	for _, tc := range []struct {
		codec, endpoint, body string
	}{
		{"openai_chat", "openai.conversation.chat_completions.create", `{"id":"chat_1","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"prompt_tokens_details":{"cached_tokens":10}}}`},
		{"openai_responses", "openai.conversation.responses.create", `{"id":"resp_1","model":"gpt-4o","output":[],"status":"completed","usage":{"input_tokens":5,"output_tokens":2,"input_tokens_details":{"cached_tokens":10}}}`},
	} {
		t.Run(tc.codec, func(t *testing.T) {
			codec, err := NewDefault().Codec(tc.codec)
			if err != nil {
				t.Fatal(err)
			}
			response, _, err := codec.DecodeResponse(structure.Call{Endpoint: tc.endpoint}, &structure.Wire{Body: []byte(tc.body)})
			if err != nil {
				t.Fatal(err)
			}
			input := response.Language.Usage.InputTokens
			if input.NoCache == nil || *input.NoCache != 0 || structure.Deref(input.CacheRead) != 10 {
				t.Fatalf("usage projection = %+v", input)
			}
		})
	}
}
