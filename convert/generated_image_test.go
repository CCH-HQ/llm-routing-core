// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const generatedImageB64 = "iVBORw0KGgo="

const geminiImageResponse = `{"candidates":[{"content":{"role":"model","parts":[{"text":"here it is"},{"inlineData":{"mimeType":"image/png","data":"` + generatedImageB64 + `"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":1290,"totalTokenCount":1295}}`

func encodeGeminiImageResponse(t *testing.T, client string) []byte {
	t.Helper()
	e := convert.NewDefault()
	up, err := e.Codec("google_generate_content")
	if err != nil {
		t.Fatal(err)
	}
	down, err := e.Codec(client)
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "gemini-3.1-flash-image-preview", ClientCodec: down.ID()}
	resp, _, err := up.DecodeResponse(call, &structure.Wire{Body: []byte(geminiImageResponse)})
	if err != nil {
		t.Fatalf("decode upstream: %v", err)
	}
	w, _, err := down.EncodeResponse(call, resp)
	if err != nil {
		t.Fatalf("encode %s: %v", client, err)
	}
	return w.Body
}

func TestGeneratedImageResponseAcrossClientFormats(t *testing.T) {
	dataURL := "data:image/png;base64," + generatedImageB64
	markdown := "![generated image](" + dataURL + ")"

	chat := gjson.ParseBytes(encodeGeminiImageResponse(t, "openai_chat"))
	if got := chat.Get("choices.0.message.content").String(); got != "here it is\n\n"+markdown {
		t.Fatalf("chat content = %q", got)
	}
	if got := chat.Get("choices.0.message.images.0.image_url.url").String(); got != dataURL {
		t.Fatalf("chat images = %s", chat.Get("choices.0.message.images").Raw)
	}

	responses := gjson.ParseBytes(encodeGeminiImageResponse(t, "openai_responses"))
	call := responses.Get(`output.#(type=="image_generation_call")`)
	if call.Get("result").String() != generatedImageB64 || call.Get("status").String() != "completed" || call.Get("output_format").String() != "png" {
		t.Fatalf("responses output = %s", responses.Get("output").Raw)
	}
	if !strings.HasPrefix(call.Get("id").String(), "ig_") {
		t.Fatalf("image_generation_call id = %q", call.Get("id").String())
	}

	messages := gjson.ParseBytes(encodeGeminiImageResponse(t, "anthropic_messages"))
	blocks := messages.Get("content").Array()
	if len(blocks) != 2 || blocks[1].Get("type").String() != "text" || blocks[1].Get("text").String() != markdown {
		t.Fatalf("messages content = %s", messages.Get("content").Raw)
	}
	if strings.Contains(messages.Get("content").Raw, `"type":"image"`) {
		t.Fatalf("messages response carries an image block: %s", messages.Get("content").Raw)
	}

	gemini := gjson.ParseBytes(encodeGeminiImageResponse(t, "google_generate_content"))
	if got := gemini.Get("candidates.0.content.parts.1.inlineData.data").String(); got != generatedImageB64 {
		t.Fatalf("gemini parts = %s", gemini.Get("candidates.0.content.parts").Raw)
	}
}

func TestChatResponseImagesDecode(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"id":"c1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"done","images":[{"type":"image_url","image_url":{"url":"data:image/webp;base64,UklGRg=="}},{"type":"image_url","image_url":{"url":"https://cdn.example.test/out.jpg?sig=1"}}]}}]}`
	resp, _, err := codec.DecodeResponse(structure.Call{Model: "m"}, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	var files []composite.Content
	for _, c := range resp.Language.Content {
		if c.Type == v4.LanguageModelContentTypeFile {
			files = append(files, c)
		}
	}
	if len(files) != 2 {
		t.Fatalf("file contents = %+v", resp.Language.Content)
	}
	if structure.Deref(files[0].MediaType) != "image/webp" || files[0].Data.Data != "UklGRg==" {
		t.Fatalf("data URL image = %+v", files[0])
	}
	if structure.Deref(files[1].MediaType) != "image/jpeg" || structure.Deref(files[1].Data.URL) != "https://cdn.example.test/out.jpg?sig=1" {
		t.Fatalf("remote image = %+v", files[1])
	}
}

func encodeImageStream(t *testing.T, client string, data *v4.LanguageModelStreamPartData) string {
	t.Helper()
	codec, err := convert.NewDefault().Codec(client)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := codec.NewStreamEncoder(structure.Call{Model: "m", Streaming: true, ClientCodec: codec.ID()})
	if err != nil {
		t.Fatal(err)
	}
	finish := v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}
	parts := []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFile, MediaType: structure.Ptr("image/png"), Data: data}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &finish}},
	}
	var b strings.Builder
	for _, p := range parts {
		frames, err := enc.Encode(p)
		if err != nil {
			t.Fatalf("encode %s: %v", p.Type, err)
		}
		for _, f := range frames {
			b.WriteString(f.Event + " " + string(f.Data) + "\n")
		}
	}
	frames, err := enc.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		b.WriteString(f.Event + " " + string(f.Data) + "\n")
	}
	return b.String()
}

func TestGeneratedImageStreamAcrossClientFormats(t *testing.T) {
	inline := &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeData, Data: generatedImageB64}
	dataURL := "data:image/png;base64," + generatedImageB64

	chat := encodeImageStream(t, "openai_chat", inline)
	if !strings.Contains(chat, `"images":[{"type":"image_url","image_url":{"url":"`+dataURL+`"}}]`) ||
		!strings.Contains(chat, `"content":"![generated image](`+dataURL+`)"`) {
		t.Fatalf("chat stream = %s", chat)
	}

	responses := encodeImageStream(t, "openai_responses", inline)
	for _, want := range []string{
		"response.image_generation_call.in_progress", "response.image_generation_call.generating",
		"response.image_generation_call.completed", `"result":"` + generatedImageB64 + `"`,
	} {
		if !strings.Contains(responses, want) {
			t.Fatalf("responses stream lacks %q:\n%s", want, responses)
		}
	}

	messages := encodeImageStream(t, "anthropic_messages", inline)
	if !strings.Contains(messages, `{"text":"![generated image](`+dataURL+`)","type":"text_delta"}`) || strings.Contains(messages, `"type":"image"`) {
		t.Fatalf("messages stream = %s", messages)
	}

	remote := &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeURL, URL: structure.Ptr("https://cdn.example.test/a.png")}
	responses = encodeImageStream(t, "openai_responses", remote)
	if strings.Contains(responses, "image_generation_call") || !strings.Contains(responses, "![generated image](https://cdn.example.test/a.png)") {
		t.Fatalf("responses stream with remote image = %s", responses)
	}
}
