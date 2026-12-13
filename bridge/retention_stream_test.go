// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/geminiinteractions"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func TestSamplingAndFormatRetentionAcrossBridge(t *testing.T) {
	chatIn := bindTo(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create")
	geminiOut := bindTo(t, gemini.NewAdapter(), "google.conversation.gemini_generate_content.create")
	xaiOut := bindTo(t, openairesponses.NewAdapter(), "xai.conversation.responses.create")

	chatBody := []byte(`{
		"model":"gemini-2.0-flash",
		"seed":42,
		"frequency_penalty":0.25,
		"presence_penalty":-0.5,
		"response_format":{"type":"json_schema","json_schema":{"name":"answer","description":"structured reply","strict":true,"schema":{"type":"object","properties":{"ok":{"type":"boolean"}}}}},
		"messages":[{"role":"user","content":[
			{"type":"text","text":"inspect"},
			{"type":"image_url","image_url":{"url":"https://example.com/a.png","detail":"high"}}
		]}]
	}`)
	req, err := chatIn.DecodeRequest(chatBody, nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Seed == nil || *req.Seed != 42 {
		t.Fatalf("Seed = %v, want 42", req.Seed)
	}
	if req.FrequencyPenalty == nil || *req.FrequencyPenalty != 0.25 || req.PresencePenalty == nil || *req.PresencePenalty != -0.5 {
		t.Fatalf("penalties = (%v, %v), want (0.25, -0.5)", req.FrequencyPenalty, req.PresencePenalty)
	}
	if req.ResponseFormat == nil || req.ResponseFormat.Description != "structured reply" {
		t.Fatalf("ResponseFormat = %+v, want description 'structured reply'", req.ResponseFormat)
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 2 || req.Messages[0].Content[1].Image == nil || req.Messages[0].Content[1].Image.Detail != "high" {
		t.Fatalf("ImageContent.Detail = %+v, want 'high'", req.Messages)
	}

	geminiEncoded, err := geminiOut.EncodeRequest(req)
	if err != nil {
		t.Fatalf("gemini EncodeRequest: %v", err)
	}
	if gjson.GetBytes(geminiEncoded, "generationConfig.seed").Int() != 42 ||
		gjson.GetBytes(geminiEncoded, "generationConfig.frequencyPenalty").Float() != 0.25 ||
		gjson.GetBytes(geminiEncoded, "generationConfig.presencePenalty").Float() != -0.5 {
		t.Fatalf("gemini generationConfig = %s", gjson.GetBytes(geminiEncoded, "generationConfig").Raw)
	}

	req.Model = "grok-4"
	xaiEncoded, err := xaiOut.EncodeRequest(req)
	if err != nil {
		t.Fatalf("xai EncodeRequest: %v", err)
	}
	if got := gjson.GetBytes(xaiEncoded, "text.format.description").String(); got != "structured reply" {
		t.Fatalf("xai text.format.description = %q, want 'structured reply'; body=%s", got, xaiEncoded)
	}
	if got := gjson.GetBytes(xaiEncoded, "input.0.content.1.detail").String(); got != "high" {
		t.Fatalf("xai input_image.detail = %q, want 'high'; body=%s", got, xaiEncoded)
	}

	anthIn := bindTo(t, anthropic.NewAdapter(), "anthropic.conversation.anthropic_messages.create")
	anthReq, err := anthIn.DecodeRequest([]byte(`{"model":"claude-sonnet-4-5","max_tokens":64,"top_k":17,"messages":[{"role":"user","content":"hi"}]}`), nil)
	if err != nil {
		t.Fatalf("anthropic DecodeRequest: %v", err)
	}
	if anthReq.TopK == nil || *anthReq.TopK != 17 {
		t.Fatalf("TopK = %v, want 17", anthReq.TopK)
	}
	anthReq.Model = "gemini-2.5-flash"
	geminiTopK, err := geminiOut.EncodeRequest(anthReq)
	if err != nil {
		t.Fatalf("gemini EncodeRequest top_k: %v", err)
	}
	if gjson.GetBytes(geminiTopK, "generationConfig.topK").Int() != 17 {
		t.Fatalf("gemini generationConfig.topK = %s, want 17", gjson.GetBytes(geminiTopK, "generationConfig").Raw)
	}
}

func TestParallelToolCallsBridgeBetweenOpenAIXAIAndAnthropic(t *testing.T) {
	anthBridge := bindTo(t, anthropic.NewAdapter(), "anthropic.conversation.anthropic_messages.create")
	anthBody := []byte(`{
		"model":"claude-sonnet-4-5",
		"max_tokens":128,
		"tools":[{"name":"ping","input_schema":{"type":"object","properties":{}}}],
		"tool_choice":{"type":"auto","disable_parallel_tool_use":true},
		"messages":[{"role":"user","content":"call ping"}]
	}`)
	req, err := anthBridge.DecodeRequest(anthBody, nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.ParallelToolCalls == nil || *req.ParallelToolCalls {
		t.Fatalf("ParallelToolCalls = %v, want false", req.ParallelToolCalls)
	}

	creqOpenAI, err := oldRequestToComposite(req, "openai_chat")
	if err != nil {
		t.Fatalf("oldRequestToComposite openai_chat: %v", err)
	}
	if got := option(creqOpenAI.Language.ProviderOptions, "openai", "parallelToolCalls"); !got.IsBool() || got.Bool() {
		t.Fatalf("providerOptions.openai.parallelToolCalls = %s, want false", got.Raw)
	}

	creqXAI, err := oldRequestToComposite(req, "xai_responses")
	if err != nil {
		t.Fatalf("oldRequestToComposite xai_responses: %v", err)
	}
	if got := option(creqXAI.Language.ProviderOptions, "xai", "parallelToolCalls"); !got.IsBool() || got.Bool() {
		t.Fatalf("providerOptions.xai.parallelToolCalls = %s, want false", got.Raw)
	}

	// OpenAI parallelToolCalls: false without toolChoice -> Anthropic synthesizes tool_choice: {type: auto, disable_parallel_tool_use: true}.
	fromOpenAI := &canonical.Request{
		Model:        "claude-sonnet-4-5",
		ClientFormat: canonical.FormatOpenAI,
		MaxTokens:    128,
		Tools:        []canonical.Tool{{Type: "function", Name: "ping", Parameters: map[string]any{"type": "object", "properties": map[string]any{}}}},
		Messages:     []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "ping"}}}},
	}
	if err := ApplyCompositeRequest(fromOpenAI, creqOpenAI); err != nil {
		t.Fatalf("ApplyCompositeRequest: %v", err)
	}
	fromOpenAI.ToolChoice = nil
	encodedAnth, err := anthBridge.EncodeRequest(fromOpenAI)
	if err != nil {
		t.Fatalf("EncodeRequest anthropic: %v", err)
	}
	if gjson.GetBytes(encodedAnth, "tool_choice.type").String() != "auto" || !gjson.GetBytes(encodedAnth, "tool_choice.disable_parallel_tool_use").Bool() {
		t.Fatalf("anthropic tool_choice = %s, want auto + disable_parallel_tool_use=true", gjson.GetBytes(encodedAnth, "tool_choice").Raw)
	}
}

func TestResponseStopSequenceAndLogprobsRetention(t *testing.T) {
	anth := bindTo(t, anthropic.NewAdapter(), "anthropic.conversation.anthropic_messages.create")
	anthWire := []byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"hello"}],"stop_reason":"stop_sequence","stop_sequence":"</done>","usage":{"input_tokens":5,"output_tokens":2}}`)
	oldAnth, err := anth.DecodeResponse(anthWire, nil)
	if err != nil {
		t.Fatalf("anthropic DecodeResponse: %v", err)
	}
	if oldAnth.StopSequence == nil || *oldAnth.StopSequence != "</done>" {
		t.Fatalf("StopSequence = %v, want '</done>'", oldAnth.StopSequence)
	}
	reencodedAnth, err := anth.EncodeResponse(oldAnth)
	if err != nil {
		t.Fatalf("anthropic EncodeResponse: %v", err)
	}
	if got := gjson.GetBytes(reencodedAnth, "stop_sequence").String(); got != "</done>" {
		t.Fatalf("reencoded stop_sequence = %q, want '</done>'; body=%s", got, reencodedAnth)
	}

	chat := bindTo(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create")
	chatWire := []byte(`{"id":"chatcmpl_1","object":"chat.completion","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"logprobs":{"content":[{"token":"hi","logprob":-0.1,"bytes":[104,105],"top_logprobs":[]}]},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
	oldChat, err := chat.DecodeResponse(chatWire, nil)
	if err != nil {
		t.Fatalf("chat DecodeResponse: %v", err)
	}
	if len(oldChat.LogprobsRawPayload) == 0 {
		t.Fatal("LogprobsRawPayload is empty, want logprobs.content preserved")
	}
	reencodedChat, err := chat.EncodeResponse(oldChat)
	if err != nil {
		t.Fatalf("chat EncodeResponse: %v", err)
	}
	if got := gjson.GetBytes(reencodedChat, "choices.0.logprobs.content.0.token").String(); got != "hi" {
		t.Fatalf("reencoded logprobs = %s, want token 'hi'", gjson.GetBytes(reencodedChat, "choices.0.logprobs").Raw)
	}
}

func TestXAINamespaceRoundTripForResponses(t *testing.T) {
	xai := bindTo(t, openairesponses.NewAdapter(), "xai.conversation.responses.create")

	// 1. Decode upstream xAI response carrying reasoning encrypted_content + item ids.
	upstreamResp := []byte(`{
		"id":"resp_xai_1",
		"object":"response",
		"model":"grok-4",
		"status":"completed",
		"output":[
			{"type":"reasoning","id":"rs_xai_1","summary":[{"type":"summary_text","text":"think"}],"encrypted_content":"enc_xai_secret"},
			{"type":"message","id":"msg_xai_1","role":"assistant","content":[{"type":"output_text","text":"answer"}]},
			{"type":"function_call","id":"fc_xai_1","call_id":"call_xai_1","name":"lookup","arguments":"{\"q\":\"go\"}"}
		],
		"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}
	}`)
	decodedResp, err := xai.DecodeResponse(upstreamResp, nil)
	if err != nil {
		t.Fatalf("xai DecodeResponse: %v", err)
	}
	blocks := decodedResp.Choices[0].Message.Content
	if len(blocks) != 3 {
		t.Fatalf("blocks len = %d, want 3: %+v", len(blocks), blocks)
	}
	if blocks[0].ItemID != "rs_xai_1" || blocks[0].Reasoning == nil || blocks[0].Reasoning.EncryptedContent != "enc_xai_secret" {
		t.Fatalf("reasoning block = %+v (reasoning=%+v), want rs_xai_1 & enc_xai_secret", blocks[0], blocks[0].Reasoning)
	}
	if blocks[1].ItemID != "msg_xai_1" || blocks[2].ItemID != "fc_xai_1" {
		t.Fatalf("message/tool itemIds = (%q, %q), want (msg_xai_1, fc_xai_1)", blocks[1].ItemID, blocks[2].ItemID)
	}

	// 2. Encode follow-up request targeting xai.conversation.responses.create: must retain itemId & encrypted_content.
	followUp := &canonical.Request{
		Model:        "grok-4",
		ClientFormat: canonical.FormatOpenAIResponses,
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "start"}}},
			{Role: canonical.RoleAssistant, Content: blocks},
			{Role: canonical.RoleTool, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeToolResult, ToolResult: &canonical.ToolResult{ToolCallID: "call_xai_1", Content: "found"}}}},
		},
	}
	encodedReq, err := xai.EncodeRequest(followUp)
	if err != nil {
		t.Fatalf("xai EncodeRequest: %v", err)
	}
	input := gjson.GetBytes(encodedReq, "input").Array()
	if len(input) != 5 {
		t.Fatalf("xai input len = %d, want 5: %s", len(input), gjson.GetBytes(encodedReq, "input").Raw)
	}
	if input[1].Get("type").String() != "reasoning" || input[1].Get("id").String() != "rs_xai_1" || input[1].Get("encrypted_content").String() != "enc_xai_secret" {
		t.Fatalf("xai reasoning item = %s", input[1].Raw)
	}
	if input[2].Get("role").String() != "assistant" || input[2].Get("id").String() != "msg_xai_1" {
		t.Fatalf("xai assistant message = %s", input[2].Raw)
	}
	if input[3].Get("type").String() != "function_call" || input[3].Get("id").String() != "fc_xai_1" {
		t.Fatalf("xai function_call = %s", input[3].Raw)
	}
}

func TestStreamTerminationAndErrorCodeFixes(t *testing.T) {
	// 1. xAI response.done terminates stream and emits Done.
	xaiDec := bindTo(t, openairesponses.NewAdapter(), "xai.conversation.responses.create").NewStreamDecoder()
	_, err := xaiDec.DecodeStreamEvent("response.created", []byte(`{"type":"response.created","response":{"id":"resp_1","model":"grok-4"}}`))
	if err != nil {
		t.Fatal(err)
	}
	doneEvts, err := xaiDec.DecodeStreamEvent("response.done", []byte(`{"type":"response.done","response":{"id":"resp_1","status":"completed","output":[{"type":"reasoning","id":"rs_s1","encrypted_content":"enc_s1","summary":[{"type":"summary_text","text":"plan"}]}],"usage":{"input_tokens":4,"output_tokens":2}}}`))
	if err != nil {
		t.Fatal(err)
	}
	sawDone, sawEnc := false, false
	for _, e := range doneEvts {
		if e.Type == canonical.StreamEventDone {
			sawDone = true
		}
		for _, r := range e.ReasoningDelta {
			if r.ItemID == "rs_s1" && r.Reasoning != nil && r.Reasoning.EncryptedContent == "enc_s1" {
				sawEnc = true
			}
		}
	}
	if !sawDone || !sawEnc {
		t.Fatalf("xai response.done: sawDone=%v sawEnc=%v events=%+v", sawDone, sawEnc, doneEvts)
	}

	// 2. Gemini promptFeedback.blockReason terminates stream (while BLOCK_REASON_UNSPECIFIED does not).
	gemDec := bindTo(t, gemini.NewAdapter(), "google.conversation.gemini_generate_content.create").NewStreamDecoder()
	nonTerm, err := gemDec.DecodeStreamEvent("", []byte(`{"promptFeedback":{"blockReason":"BLOCK_REASON_UNSPECIFIED"},"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range nonTerm {
		if e.Type == canonical.StreamEventDone {
			t.Fatalf("BLOCK_REASON_UNSPECIFIED prematurely terminated stream: %+v", nonTerm)
		}
	}
	gemBlockedDec := bindTo(t, gemini.NewAdapter(), "google.conversation.gemini_generate_content.create").NewStreamDecoder()
	blockedEvts, err := gemBlockedDec.DecodeStreamEvent("", []byte(`{"promptFeedback":{"blockReason":"SAFETY"}}`))
	if err != nil {
		t.Fatal(err)
	}
	sawBlockedDone := false
	for _, e := range blockedEvts {
		if e.Type == canonical.StreamEventDone && e.FinishReason == "content_filter" {
			sawBlockedDone = true
		}
	}
	if !sawBlockedDone {
		t.Fatalf("Gemini SAFETY blockReason did not emit Done(content_filter): %+v", blockedEvts)
	}

	// 3. Google Interactions interaction.complete and status_update + [DONE] sentinel.
	giCompleteDec := bindTo(t, geminiinteractions.NewAdapter(), "google.conversation.interactions.create").NewStreamDecoder()
	completeEvts, err := giCompleteDec.DecodeStreamEvent("interaction.complete", []byte(`{"event_type":"interaction.complete","interaction":{"id":"in_1","model":"gemini-2.5-flash","status":"completed"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(completeEvts) == 0 || completeEvts[len(completeEvts)-1].Type != canonical.StreamEventDone {
		t.Fatalf("interaction.complete did not emit StreamEventDone: %+v", completeEvts)
	}

	giDoneDec := bindTo(t, geminiinteractions.NewAdapter(), "google.conversation.interactions.create").NewStreamDecoder()
	if _, err := giDoneDec.DecodeStreamEvent("interaction.status_update", []byte(`{"event_type":"interaction.status_update","interaction_id":"in_2","status":"incomplete"}`)); err != nil {
		t.Fatal(err)
	}
	sentinelEvts, err := giDoneDec.DecodeStreamEvent("done", []byte("[DONE]"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sentinelEvts) == 0 || sentinelEvts[len(sentinelEvts)-1].Type != canonical.StreamEventDone {
		t.Fatalf("done/[DONE] after incomplete status_update did not emit StreamEventDone: %+v", sentinelEvts)
	}

	// 4. StreamError.Code extracted by oldEvents and preserved by streamEncoder.
	rawErr, _ := json.Marshal(map[string]any{"error": map[string]any{"type": "invalid_request_error", "code": "context_length_exceeded", "message": "too long"}})
	sd := &streamDecoder{name: "openairesponses"}
	errEvts := sd.oldEvents(&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeError, Error: rawErr}})
	if len(errEvts) != 1 || errEvts[0].Error == nil || errEvts[0].Error.Code != "context_length_exceeded" || errEvts[0].Error.Type != "invalid_request_error" {
		t.Fatalf("StreamError = %+v, want type=invalid_request_error code=context_length_exceeded", errEvts)
	}
	respEnc := bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create").NewStreamEncoder()
	prepared, err := respEnc.PrepareStreamEvents(errEvts[0])
	if err != nil {
		t.Fatal(err)
	}
	foundCode := false
	for _, ev := range prepared.Events() {
		if gjson.GetBytes(ev.Data, "code").String() == "context_length_exceeded" || gjson.GetBytes(ev.Data, "error.code").String() == "context_length_exceeded" || gjson.GetBytes(ev.Data, "response.error.code").String() == "context_length_exceeded" {
			foundCode = true
		}
	}
	if !foundCode {
		t.Fatalf("encoded error frames missing code=context_length_exceeded: %+v", prepared.Events())
	}
}
