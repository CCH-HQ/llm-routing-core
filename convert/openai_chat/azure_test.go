// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestAzureStreamPromptFilterAndAsyncAnnotationChunks(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	decCall := structure.Call{
		Model:       "gpt-4o",
		Streaming:   true,
		Endpoint:    "azure.conversation.chat_completions.create~dated",
		ClientCodec: "openai_chat",
	}
	dec, err := codec.NewStreamDecoder(decCall)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := codec.NewStreamEncoder(structure.Call{
		Model:     "gpt-4o",
		Streaming: true,
		Endpoint:  "openai.conversation.chat_completions.create",
	})
	if err != nil {
		t.Fatal(err)
	}

	frames := []string{
		`{"choices":[],"created":0,"id":"","model":"","object":"","prompt_filter_results":[{"prompt_index":0,"content_filter_results":{"hate":{"filtered":false,"severity":"safe"}}}]}`,
		`{"id":"chatcmpl-az1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"partial "},"finish_reason":null}]}`,
		`{"id":"chatcmpl-az1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":null,"finish_reason":"content_filter","content_filter_results":{"violence":{"filtered":true,"severity":"medium"}}}]}`,
		`[DONE]`,
	}

	var encodedFrames []string
	var finish *v4.LanguageModelFinishReason
	var finishProviderMD map[string][]byte
	collect := func(evs []*composite.StreamEvent) {
		for _, ev := range evs {
			if ev.Type == v4.LanguageModelStreamPartTypeError {
				t.Fatalf("unexpected stream error event: %+v", ev)
			}
			if ev.Type == v4.LanguageModelStreamPartTypeFinish {
				finish = ev.FinishReason
				if ev.ProviderMetadata != nil {
					finishProviderMD = make(map[string][]byte, len(ev.ProviderMetadata))
					for k, v := range ev.ProviderMetadata {
						finishProviderMD[k] = v
					}
				}
			}
			wireFrames, err := enc.Encode(ev)
			if err != nil {
				t.Fatalf("encode stream event: %v", err)
			}
			for _, wf := range wireFrames {
				encodedFrames = append(encodedFrames, string(wf.Data))
			}
		}
	}

	for _, f := range frames {
		evs, err := dec.Decode(structure.Frame{Data: []byte(f)})
		if err != nil {
			t.Fatalf("decode %s: %v", f, err)
		}
		collect(evs)
	}
	evs, err := dec.Close()
	if err != nil {
		t.Fatal(err)
	}
	collect(evs)

	if finish == nil || finish.Unified != v4.LanguageModelFinishReasonUnifiedContentFilter {
		t.Fatalf("finish = %+v, want content-filter", finish)
	}
	azMD := gjson.ParseBytes(finishProviderMD["azure"])
	if !azMD.Get("promptFilterResults").IsArray() || !azMD.Get("contentFilterResults.violence.filtered").Bool() {
		t.Fatalf("azure providerMetadata = %s", finishProviderMD["azure"])
	}
	for _, ef := range encodedFrames {
		if ef == "[DONE]" || strings.TrimSpace(ef) == "" {
			continue
		}
		doc := gjson.Parse(ef)
		if doc.Get("id").String() == "" || doc.Get("object").String() == "" || doc.Get("created").Int() == 0 {
			t.Fatalf("re-encoded OpenAI chunk leaked empty header fields: %s", ef)
		}
	}
}

func TestAzureResponseContentFilterMetadataRoundTrip(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	upstream := []byte(`{
		"id":"chatcmpl-az2",
		"object":"chat.completion",
		"created":1700000001,
		"model":"gpt-4o",
		"prompt_filter_results":[{"prompt_index":0,"content_filter_results":{"jailbreak":{"filtered":false,"detected":false}}}],
		"choices":[{"index":0,"finish_reason":"content_filter","message":{"role":"assistant","content":null},"content_filter_results":{"hate":{"filtered":true,"severity":"high"}}}],
		"usage":{"prompt_tokens":10,"completion_tokens":0,"total_tokens":10}
	}`)
	resp, _, err := codec.DecodeResponse(structure.Call{
		Model:       "gpt-4o",
		Endpoint:    "azure.conversation.chat_completions.create",
		ClientCodec: "openai_chat",
	}, &structure.Wire{Body: upstream})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}

	azOut, _, err := codec.EncodeResponse(structure.Call{
		Model:       "gpt-4o",
		Endpoint:    "azure.conversation.chat_completions.create",
		ClientCodec: "openai_chat",
	}, resp)
	if err != nil {
		t.Fatalf("EncodeResponse azure: %v", err)
	}
	if !gjson.GetBytes(azOut.Body, "prompt_filter_results").IsArray() || !gjson.GetBytes(azOut.Body, "choices.0.content_filter_results.hate.filtered").Bool() {
		t.Fatalf("azure client body lost filter metadata: %s", azOut.Body)
	}

	oaiOut, _, err := codec.EncodeResponse(structure.Call{
		Model:       "gpt-4o",
		Endpoint:    "openai.conversation.chat_completions.create",
		ClientCodec: "openai_chat",
	}, resp)
	if err != nil {
		t.Fatalf("EncodeResponse openai: %v", err)
	}
	if gjson.GetBytes(oaiOut.Body, "prompt_filter_results").Exists() || gjson.GetBytes(oaiOut.Body, "choices.0.content_filter_results").Exists() {
		t.Fatalf("openai client body leaked azure filter fields: %s", oaiOut.Body)
	}
	if gjson.GetBytes(oaiOut.Body, "choices.0.finish_reason").String() != "content_filter" {
		t.Fatalf("openai client finish_reason = %s", oaiOut.Body)
	}
}

func TestAzureInferenceChatEncodeRules(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	reqBody := []byte(`{"model":"o3","max_completion_tokens":120,"parallel_tool_calls":true,"messages":[{"role":"user","content":"hello"}]}`)
	creq, _, err := codec.DecodeRequest(structure.Call{
		Model:       "o3",
		Endpoint:    "openai.conversation.chat_completions.create",
		ClientCodec: "openai_chat",
	}, &structure.Wire{Body: reqBody})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	wire, warnings, err := codec.EncodeRequest(structure.Call{
		Model:       "o3",
		Streaming:   true,
		WriteModel:  true,
		Endpoint:    "azure_inference.conversation.chat_completions.create",
		ClientCodec: "openai_chat",
	}, creq)
	if err != nil {
		t.Fatalf("EncodeRequest azure_inference: %v", err)
	}
	doc := gjson.ParseBytes(wire.Body)
	if doc.Get("max_completion_tokens").Exists() || doc.Get("max_tokens").Int() != 120 {
		t.Fatalf("expected max_tokens=120 without max_completion_tokens: %s", wire.Body)
	}
	if doc.Get("stream_options").Exists() || !doc.Get("stream").Bool() {
		t.Fatalf("expected stream=true without stream_options: %s", wire.Body)
	}
	if doc.Get("parallel_tool_calls").Exists() {
		t.Fatalf("expected parallel_tool_calls omitted: %s", wire.Body)
	}
	if wire.Header.Get("extra-parameters") != "pass-through" {
		t.Fatalf("extra-parameters header = %q, want pass-through", wire.Header.Get("extra-parameters"))
	}
	foundWarn := false
	for _, w := range warnings {
		if w.Feature == "parallel_tool_calls" {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("warnings = %+v, want parallel_tool_calls warning", warnings)
	}

	// Hosted web_search_options must be rejected on azure_inference.
	wsBody := []byte(`{"model":"gpt-4o","web_search_options":{},"messages":[{"role":"user","content":"news"}]}`)
	wsReq, _, err := codec.DecodeRequest(structure.Call{
		Model:       "gpt-4o",
		Endpoint:    "openai.conversation.chat_completions.create",
		ClientCodec: "openai_chat",
	}, &structure.Wire{Body: wsBody})
	if err != nil {
		t.Fatalf("DecodeRequest web_search: %v", err)
	}
	_, _, err = codec.EncodeRequest(structure.Call{
		Model:       "gpt-4o",
		WriteModel:  true,
		Endpoint:    "azure_inference.conversation.chat_completions.create",
		ClientCodec: "openai_chat",
	}, wsReq)
	var unsupported *structure.UnsupportedError
	if !errors.As(err, &unsupported) || unsupported.Field != "web_search_options" {
		t.Fatalf("err = %v, want UnsupportedError on web_search_options", err)
	}
	_ = composite.KindLanguage
}
