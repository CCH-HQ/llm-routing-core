// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/builtin"
)

var protocolOperation = map[string]string{
	formatAnthropic:       "conversation.anthropic_messages.create",
	formatOpenAIChat:      "conversation.chat_completions.create",
	formatOpenAIResponses: "conversation.responses.create",
	formatGemini:          "conversation.gemini_generate_content.create",
	formatGeminiLive:      "realtime.connect",
	formatInteractions:    "conversation.interactions.create",
}

// Build handles build.
func Build(in Input) (Trace, error) {
	operation, endpoint, format, err := resolveOperation(in)
	if err != nil {
		return Trace{}, err
	}
	coverage, ok := CoverageFor(operation)
	if !ok {
		return Trace{}, fmt.Errorf("tracebuild: operation %q has no declared coverage", operation)
	}
	t := Trace{Schema: Schema, Operation: operation, Endpoint: endpoint, Format: format, Coverage: coverage, Request: []Block{}, Response: []Block{}}
	switch coverage {
	case CoverageFull:
		buildConversation(&t, in, format)
	case CoverageStructured:
		kind := structuredKindOf(operation, endpoint)
		request, err := structuredRequest(kind, endpoint, in, format)
		if err != nil {
			return Trace{}, err
		}
		t.Request = nonNil(request)
		blocks, usage := structuredResponse(kind, endpoint, in)
		t.Response = nonNil(blocks)
		t.Usage = usage
		if format == formatInteractions && gjson.ValidBytes(in.Response) {

			interactionsUsage(&t, gjson.ParseBytes(in.Response))
		}
		if len(in.Request) > 0 && gjson.ValidBytes(in.Request) {
			t.Model = gjson.GetBytes(in.Request, "model").String()
		}
	case CoverageTimeline:
		if err := buildRealtime(&t, in); err != nil {
			return Trace{}, err
		}
	case CoverageRaw:
		fields, err := rawFields(operation, in)
		if err != nil {
			return Trace{}, err
		}
		t.Fields = fields
	}
	warnUndisplayedProviderFields(&t)
	return t, nil
}

// BuildUsage handles build usage.
func BuildUsage(in Input) (*Usage, error) {
	if operation, _, _, err := resolveOperation(in); err == nil {
		if coverage, ok := CoverageFor(operation); ok && coverage == CoverageFull {
			in.Request = nil
		}
	}
	t, err := Build(in)
	if err != nil {
		return nil, err
	}
	return t.Usage, nil
}

func resolveOperation(in Input) (string, string, string, error) {
	if id := strings.TrimSpace(in.CatalogEndpointID); id != "" {
		resolved, ok := catalog.ResolveEndpoint(id)
		if !ok {
			return "", "", "", fmt.Errorf("tracebuild: unknown catalog endpoint %q", id)
		}
		return resolved.Operation.ID, resolved.Endpoint.Key, resolved.Adapter, nil
	}
	op, ok := protocolOperation[in.Protocol]
	if !ok {
		return "", "", "", fmt.Errorf("tracebuild: unknown protocol %q", in.Protocol)
	}
	return op, "", in.Protocol, nil
}

func nonNil(blocks []Block) []Block {
	if blocks == nil {
		return []Block{}
	}
	return blocks
}

func conversationRequest(format string, root gjson.Result, base string) []Block {
	switch format {
	case formatAnthropic:
		return anthropicRequest(root, base)
	case formatOpenAIChat:
		return openAIChatRequest(root, base)
	case formatOpenAIResponses:
		return openAIResponsesRequest(root, base)
	case formatGemini:
		return geminiRequest(root, base)
	case formatInteractions:
		return interactionsRequest(root, base)
	default:
		return nil
	}
}

func conversationResponse(format string, root gjson.Result, base string) []Block {
	switch format {
	case formatAnthropic:
		return anthropicResponse(root, base)
	case formatOpenAIChat:
		return openAIChatResponse(root, base)
	case formatOpenAIResponses:
		return openAIResponsesResponse(root, base)
	case formatGemini:
		return geminiResponse(root, base)
	case formatInteractions:
		return interactionsResponse(root, base)
	default:
		return nil
	}
}

func buildConversation(t *Trace, in Input, format string) {
	adapter, hasAdapter := builtin.NewAdapter(format)
	if len(in.Request) > 0 {
		if gjson.ValidBytes(in.Request) {

			if hasAdapter {
				requestFieldFacts(t, adapter, in.Request)
			}
			root := gjson.ParseBytes(in.Request)
			t.Request = nonNil(append(parametersBlock(root, "request"), conversationRequest(format, root, "request")...))
			t.Model = root.Get("model").String()
		} else {
			t.Warnings = append(t.Warnings, "request body is not valid JSON")
			t.Request = []Block{{Type: BlockUnknown, Text: preview(string(in.Request), 512), Path: "request"}}
		}
	}
	switch {
	case len(in.Frames) > 0:
		if err := checkMergeProtocol(format); err != nil {
			t.Warnings = append(t.Warnings, err.Error())
			return
		}

		stream := in.Stream
		if stream == nil {
			stream = ParseStream(in.Frames)
		}
		merged, events, err := stream.merge(format)
		if err != nil {
			t.Warnings = append(t.Warnings, err.Error())
			return
		}
		mergedRoot := gjson.ParseBytes(merged)
		t.Response = nonNil(append(conversationResponse(format, mergedRoot, "merged"), events...))
		if hasAdapter {
			summarizeStream(t, adapter, stream)
		}
		if format == formatInteractions {
			interactionsUsage(t, mergedRoot)
		}
	case len(in.Response) > 0:
		if !gjson.ValidBytes(in.Response) {
			blockType := BlockUnknown
			if in.StatusCode >= 400 {
				blockType = BlockError
			}
			t.Response = []Block{{Type: blockType, Text: preview(string(in.Response), 1024), Meta: map[string]any{"status": in.StatusCode}, Path: "response"}}
			return
		}
		root := gjson.ParseBytes(in.Response)
		t.Response = nonNil(conversationResponse(format, root, "response"))
		if in.StatusCode >= 400 && !hasErrorBlock(t.Response) {
			t.Response = append(t.Response, Block{Type: BlockError, Output: raw(root), Meta: map[string]any{"status": in.StatusCode}, Path: "response"})
		}
		if hasAdapter && in.StatusCode < 400 && !present(root.Get("error")) {
			summarizeResponse(t, adapter, in.Response)
			if format == formatInteractions {
				interactionsUsage(t, root)
			}
		}
	}
}

func present(v gjson.Result) bool {
	return v.Exists() && v.Type != gjson.Null
}

func hasErrorBlock(blocks []Block) bool {
	for _, b := range blocks {
		if b.Type == BlockError {
			return true
		}
	}
	return false
}

func summarizeResponse(t *Trace, adapter protocol.Adapter, body []byte) {
	resp, err := adapter.DecodeResponse(body, nil)
	if err != nil || resp == nil {
		if err != nil {
			t.Warnings = append(t.Warnings, "decode response: "+err.Error())
		}
		return
	}
	applyCanonical(t, resp.Model, string(resp.StopReason), resp.Usage)
}

const maxStreamWarnings = 20

func summarizeStream(t *Trace, adapter protocol.Adapter, stream *Stream) {
	decoder := protocol.StreamEventDecoder(adapter)
	if factory, ok := adapter.(protocol.StreamDecoderFactory); ok {
		if session := factory.NewStreamDecoder(); session != nil {
			decoder = session
		}
	}
	var (
		usage      canonical.Usage
		stopReason string
		model      string
		failed     int
	)
	for _, frame := range stream.sseFrames() {
		if strings.TrimSpace(frame.Data) == "[DONE]" {
			continue
		}
		events, err := decoder.DecodeStreamEvent(frame.Event, []byte(frame.Data))
		if err != nil {
			if failed++; failed <= maxStreamWarnings {
				t.Warnings = append(t.Warnings, fmt.Sprintf("decode stream frame %d: %v", frame.Index, err))
			}
			continue
		}
		for _, evt := range events {
			if evt == nil {
				continue
			}
			if evt.Usage != nil {
				usage = canonical.MaxUsage(usage, *evt.Usage)
			}
			if evt.Model != "" {
				model = evt.Model
			}
			if evt.Delta != nil && evt.Delta.StopReason != "" {
				stopReason = string(evt.Delta.StopReason)
			}
			if evt.FinishReason != "" && stopReason == "" {
				stopReason = evt.FinishReason
			}
		}
	}
	if failed > maxStreamWarnings {
		t.Warnings = append(t.Warnings, fmt.Sprintf("decode stream frames: %d more frames failed to decode", failed-maxStreamWarnings))
	}
	applyCanonical(t, model, stopReason, usage)
}

func applyCanonical(t *Trace, model, stopReason string, usage canonical.Usage) {
	if model != "" {
		t.Model = model
	}
	t.StopReason = stopReason
	total := usage.TotalTokens
	if total == 0 {
		total = usage.InputTokens + usage.OutputTokens
	}
	if usage.InputTokens == 0 && usage.OutputTokens == 0 && total == 0 {
		return
	}
	t.Usage = &Usage{
		InputTokens:      usage.InputTokens,
		OutputTokens:     usage.OutputTokens,
		TotalTokens:      total,
		ReasoningTokens:  usage.ReasoningTokens,
		CacheReadTokens:  usage.CacheReadTokens,
		CacheWriteTokens: usage.CacheWriteTokens,
	}
}
