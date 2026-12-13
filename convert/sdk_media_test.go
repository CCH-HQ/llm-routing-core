// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/base64"
	"errors"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const samplePNG = "iVBORw0KGgoAAAANSUhEUgAAAAQAAAAECAIAAAAmkwkpAAAAIElEQVR4nGO8Z+cULSgLQYxeTdsQnG3HtBAcJa55cA4ATacLwX/INWwAAAAASUVORK5CYII="

func mediaCodec(t *testing.T, id string) *convert.Codec {
	t.Helper()
	codec, err := convert.NewDefault().Codec(id)
	if err != nil {
		t.Fatal(err)
	}
	return codec
}

func decodeMedia(t *testing.T, codecID, model, body string) []composite.Message {
	t.Helper()
	req, _, err := mediaCodec(t, codecID).DecodeRequest(structure.Call{Model: model, ClientCodec: codecID}, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	return req.Language.Prompt
}

func recode(t *testing.T, clientCodec, targetCodec, model, body string) (gjson.Result, error) {
	t.Helper()
	req, _, err := mediaCodec(t, clientCodec).DecodeRequest(structure.Call{Model: model, ClientCodec: clientCodec}, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	wire, _, err := mediaCodec(t, targetCodec).EncodeRequest(structure.Call{Model: model, ClientCodec: clientCodec, WriteModel: true}, req)
	if err != nil {
		return gjson.Result{}, err
	}
	return gjson.ParseBytes(wire.Body), nil
}

func anthropicUser(blocks string) string {
	return `{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":[` + blocks + `,{"type":"text","text":"Describe it."}]}]}`
}

func TestAnthropicImageFileSourceStaysAnImage(t *testing.T) {
	body := anthropicUser(`{"type":"image","source":{"type":"file","file_id":"file_011CNha8iCJcU1wXNR6q4V8w"}}`)
	part := decodeMedia(t, "anthropic_messages", "claude-sonnet-4-5", body)[0].User[0]
	if structure.TopLevelMediaType(structure.Deref(part.MediaType)) != "image" || part.Data.Type != v4.SharedFileDataTypeReference {
		t.Fatalf("decoded part = %s %s, want an image file reference", structure.Deref(part.MediaType), part.Data.Type)
	}
	out, err := recode(t, "anthropic_messages", "anthropic_messages", "claude-sonnet-4-5", body)
	if err != nil {
		t.Fatal(err)
	}
	block := out.Get("messages.0.content.0")
	if block.Get("type").String() != "image" || block.Get("source.type").String() != "file" || block.Get("source.file_id").String() != "file_011CNha8iCJcU1wXNR6q4V8w" {
		t.Fatalf("re-encoded block = %s", block.Raw)
	}
}

func TestAnthropicContentSourceDocumentKeepsItsBlocks(t *testing.T) {
	body := anthropicUser(`{"type":"document","title":"Lamp assembly","source":{"type":"content","content":[` +
		`{"type":"text","text":"Lamp assembly, step one."},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + samplePNG + `"}}]}}`)
	user := decodeMedia(t, "anthropic_messages", "claude-sonnet-4-5", body)[0].User
	if len(user) != 3 {
		t.Fatalf("user parts = %d, want the document's text and image followed by the prompt text", len(user))
	}
	if structure.Deref(user[0].Text) != "Lamp assembly, step one." {
		t.Fatalf("first part = %+v", user[0])
	}
	if user[1].Data == nil || user[1].Data.Data != samplePNG || structure.Deref(user[1].MediaType) != "image/png" {
		t.Fatalf("second part is not the document's image: %+v", user[1])
	}
	plain := decodeMedia(t, "anthropic_messages", "claude-sonnet-4-5", anthropicUser(`{"type":"document","source":{"type":"content","content":"Fill the teapot."}}`))[0].User
	if len(plain) != 2 || structure.Deref(plain[0].Text) != "Fill the teapot." {
		t.Fatalf("string content source = %+v", plain)
	}
}

func TestAnthropicContainerUploadRoundTrip(t *testing.T) {
	body := anthropicUser(`{"type":"container_upload","file_id":"file_011CQbooksLampTeapotCsv0"}`)
	out, err := recode(t, "anthropic_messages", "anthropic_messages", "claude-sonnet-4-5", body)
	if err != nil {
		t.Fatal(err)
	}
	if got := out.Get("messages.0.content.0").Raw; got != `{"type":"container_upload","file_id":"file_011CQbooksLampTeapotCsv0"}` {
		t.Fatalf("re-encoded block = %s", got)
	}
}

func TestAnthropicToolResultFileAndTextSources(t *testing.T) {
	body := `{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"Fetch."},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"toolu_01Manual","name":"fetch_manual","input":{}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_01Manual","content":[` +
		`{"type":"image","source":{"type":"file","file_id":"file_011CNha8iCJcU1wXNR6q4V8w"}},` +
		`{"type":"document","source":{"type":"text","media_type":"text/plain","data":"Fill the teapot."}}]}]}]}`
	prompt := decodeMedia(t, "anthropic_messages", "claude-sonnet-4-5", body)
	var output gjson.Result
	for _, m := range prompt {
		for _, p := range m.Tool {
			output = gjson.ParseBytes(p.Output.Value)
		}
	}
	if output.Get("0.type").String() != "file" || output.Get("0.data.type").String() != "reference" || output.Get("0.data.reference.anthropic").String() != "file_011CNha8iCJcU1wXNR6q4V8w" {
		t.Fatalf("image item = %s", output.Get("0").Raw)
	}
	if output.Get("1.type").String() != "text" || output.Get("1.text").String() != "Fill the teapot." {
		t.Fatalf("document item = %s", output.Get("1").Raw)
	}
}

func TestPBTAnthropicWritesInlinePlainTextAsTextSource(t *testing.T) {
	gemini, anthropic := mediaCodec(t, "google_generate_content"), mediaCodec(t, "anthropic_messages")
	rapid.Check(t, func(t *rapid.T) {
		text := rapid.String().Draw(t, "text")
		data := base64.StdEncoding.EncodeToString([]byte(text))
		body := `{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"text/plain","data":"` + data + `"}},{"text":"Summarize."}]}]}`
		decoded, _, err := gemini.DecodeRequest(structure.Call{Model: "gemini-2.5-flash", ClientCodec: "google_generate_content"}, &structure.Wire{Body: []byte(body)})
		if err != nil {
			t.Fatal(err)
		}
		wire, _, err := anthropic.EncodeRequest(structure.Call{Model: "claude-sonnet-4-5", ClientCodec: "google_generate_content", WriteModel: true}, decoded)
		if err != nil {
			t.Fatal(err)
		}
		block := gjson.GetBytes(wire.Body, "messages.0.content.0")
		if block.Get("type").String() != "document" || block.Get("source.type").String() != "text" || block.Get("source.media_type").String() != "text/plain" {
			t.Fatalf("block = %s", block.Raw)
		}
		if got := block.Get("source.data").String(); got != text {
			t.Fatalf("source.data = %q, want %q", got, text)
		}
	})
}

func TestAnthropicRejectsPlainTextThatIsNotUTF8(t *testing.T) {
	data := base64.StdEncoding.EncodeToString([]byte{0xff, 0xfe, 0xfd})
	body := `{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"text/plain","data":"` + data + `"}}]}]}`
	_, err := recode(t, "google_generate_content", "anthropic_messages", "claude-sonnet-4-5", body)
	var unsupported *structure.UnsupportedError
	if !errors.As(err, &unsupported) {
		t.Fatalf("err = %v, want a conversion_unsupported rejection", err)
	}
}

func responsesUser(parts string) string {
	return `{"model":"gpt-4o","input":[{"role":"user","content":[` + parts + `,{"type":"input_text","text":"Describe it."}]}]}`
}

func TestResponsesNullOptionalMembersDoNotHideTheMedia(t *testing.T) {
	image := decodeMedia(t, "openai_responses", "gpt-4o", responsesUser(`{"type":"input_image","detail":"auto","file_id":null,"image_url":"data:image/png;base64,`+samplePNG+`"}`))[0].User[0]
	if image.Data.Type != v4.SharedFileDataTypeData || image.Data.Data != samplePNG || structure.Deref(image.MediaType) != "image/png" {
		t.Fatalf("image part = %+v data %+v", image, image.Data)
	}
	file := decodeMedia(t, "openai_responses", "gpt-4o", responsesUser(`{"type":"input_file","filename":"teapot-manual.pdf","file_id":null,"file_url":null,"file_data":"data:application/pdf;base64,JVBERi0xLjQK"}`))[0].User[0]
	if file.Data.Type != v4.SharedFileDataTypeData || file.Data.Data != "JVBERi0xLjQK" || structure.Deref(file.MediaType) != "application/pdf" {
		t.Fatalf("file part = %+v data %+v", file, file.Data)
	}
	ref := decodeMedia(t, "openai_responses", "gpt-4o", responsesUser(`{"type":"input_image","detail":"auto","file_id":"file-LampPhoto8Yk3nQ2vTz7Wb","image_url":null}`))[0].User[0]
	if ref.Data.Type != v4.SharedFileDataTypeReference || ref.Data.Reference["openai"] != "file-LampPhoto8Yk3nQ2vTz7Wb" {
		t.Fatalf("file reference part = %+v data %+v", ref, ref.Data)
	}
}

func TestResponsesInlineFilesFollowTheAcceptedTypeList(t *testing.T) {
	text := base64.StdEncoding.EncodeToString([]byte("Fill the teapot."))
	out, err := recode(t, "google_generate_content", "openai_responses", "gpt-4o",
		`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"text/plain","data":"`+text+`"}}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	part := out.Get("input.0.content.0")
	if part.Get("type").String() != "input_file" || part.Get("file_data").String() != "data:text/plain;base64,"+text || part.Get("filename").String() != "part-0" {
		t.Fatalf("part = %s", part.Raw)
	}
	// Audio is native Responses input (input_audio); video only arrives as a video_read reference, never as inline data.
	audio, err := recode(t, "google_generate_content", "openai_responses", "gpt-4o",
		`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"audio/wav","data":"AAAA"}}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if part := audio.Get("input.0.content.0"); part.Get("type").String() != "input_audio" || part.Get("audio_url").String() != "data:audio/wav;base64,AAAA" || part.Get("format.type").String() != "audio/wav" {
		t.Fatalf("audio part = %s", part.Raw)
	}
	for _, mediaType := range []string{"video/mp4", "audio/flac", "application/zip"} {
		_, err := recode(t, "google_generate_content", "openai_responses", "gpt-4o",
			`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"`+mediaType+`","data":"AAAA"}}]}]}`)
		var unsupported *structure.UnsupportedError
		if !errors.As(err, &unsupported) {
			t.Fatalf("%s: err = %v, want a conversion_unsupported rejection", mediaType, err)
		}
	}
}

func TestXAIWritesInlineFiles(t *testing.T) {
	out, err := recode(t, "anthropic_messages", "xai_responses", "grok-4",
		anthropicUser(`{"type":"document","title":"teapot-manual.pdf","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := out.Get("input.0.content.0").Raw; got != `{"type":"input_file","filename":"teapot-manual.pdf","file_data":"JVBERi0xLjQK","mime_type":"application/pdf"}` {
		t.Fatalf("user part = %s", got)
	}
	body := `{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"Fetch."},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"toolu_01Manual","name":"fetch_manual","input":{}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_01Manual","content":[{"type":"text","text":"fetched"},` +
		`{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}]}]}]}`
	out, err = recode(t, "anthropic_messages", "xai_responses", "grok-4", body)
	if err != nil {
		t.Fatal(err)
	}
	var output gjson.Result
	out.Get("input").ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").String() == "function_call_output" {
			output = item.Get("output")
		}
		return true
	})
	if got := output.Get("1").Raw; got != `{"type":"input_file","filename":"part-1.pdf","file_data":"JVBERi0xLjQK","mime_type":"application/pdf"}` {
		t.Fatalf("function_call_output.output = %s", output.Raw)
	}
}

func TestXAIRejectsInlineAudioAndVideo(t *testing.T) {
	for _, mediaType := range []string{"video/mp4", "audio/wav"} {
		_, err := recode(t, "google_generate_content", "xai_responses", "grok-4",
			`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"`+mediaType+`","data":"AAAA"}}]}]}`)
		var unsupported *structure.UnsupportedError
		if !errors.As(err, &unsupported) {
			t.Fatalf("%s: err = %v, want a conversion_unsupported rejection", mediaType, err)
		}
	}
}

func TestChatAssistantAudioReferenceRoundTrip(t *testing.T) {
	body := `{"model":"gpt-4o-audio-preview","messages":[{"role":"user","content":"Describe a brass lamp aloud."},` +
		`{"role":"assistant","audio":{"id":"audio_lamp_0001"}},{"role":"user","content":"Say it again, slower."}]}`
	out, err := recode(t, "openai_chat", "openai_chat", "gpt-4o-audio-preview", body)
	if err != nil {
		t.Fatal(err)
	}
	if got := out.Get("messages.1").Raw; got != `{"role":"assistant","audio":{"id":"audio_lamp_0001"}}` {
		t.Fatalf("assistant message = %s", got)
	}
}

func TestGeminiFunctionResponseIDPairsWithIDLessCall(t *testing.T) {
	body := `{"contents":[{"role":"user","parts":[{"text":"Take a screenshot."}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"take_screenshot","args":{"window":"lamp"}}}]},` +
		`{"role":"user","parts":[{"functionResponse":{"id":"call_shot","name":"take_screenshot","response":{"output":"captured"},` +
		`"parts":[{"inlineData":{"mimeType":"image/png","data":"` + samplePNG + `"}}]}}]}]}`
	prompt := decodeMedia(t, "google_generate_content", "gemini-2.5-flash", body)
	var callID, resultID string
	for _, m := range prompt {
		for _, p := range m.Assistant {
			if p.Type == v4.LanguageModelMessageAssistantContentTypeToolCall {
				callID = structure.Deref(p.ToolCallID)
			}
		}
		for _, p := range m.Tool {
			resultID = structure.Deref(p.ToolCallID)
		}
	}
	if callID == "" || callID != resultID {
		t.Fatalf("call id %q and result id %q differ: the result would be an orphan", callID, resultID)
	}

	withIDs := `{"contents":[{"role":"model","parts":[{"functionCall":{"id":"call_a","name":"take_screenshot","args":{}}},{"functionCall":{"name":"take_screenshot","args":{}}}]},` +
		`{"role":"user","parts":[{"functionResponse":{"id":"call_a","name":"take_screenshot","response":{"output":"first"}}},` +
		`{"functionResponse":{"id":"call_other","name":"take_screenshot","response":{"output":"second"}}}]}]}`
	prompt = decodeMedia(t, "google_generate_content", "gemini-2.5-flash", withIDs)
	var calls, results []string
	for _, m := range prompt {
		for _, p := range m.Assistant {
			calls = append(calls, structure.Deref(p.ToolCallID))
		}
		for _, p := range m.Tool {
			results = append(results, structure.Deref(p.ToolCallID))
		}
	}
	if len(calls) != 2 || len(results) != 2 || calls[0] != "call_a" || results[0] != "call_a" || results[1] != calls[1] {
		t.Fatalf("calls %v results %v: an id that matches a call pairs by id, the other pairs with the id-less call", calls, results)
	}
}
