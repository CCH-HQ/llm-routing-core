// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	bedrockconverse "github.com/CCH-HQ/llm-routing-core/convert/bedrock_converse"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	"github.com/CCH-HQ/llm-routing-core/convert/eventstream"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	converseEndpoint      = "amazon_bedrock.conversation.converse.create"
	converseSigV4Endpoint = "amazon_bedrock.conversation.converse.create~sigv4"
	claudeBedrockModel    = "us.anthropic.claude-sonnet-4-5-20250929-v1:0"
)

var testEngine = convert.NewDefault()

func TestPropertyCrossCodecRequestsSatisfyBedrockConverseDocRules(t *testing.T) {
	type clientSource struct {
		codec    string
		endpoint string
	}
	sources := []clientSource{
		{"openai_chat", "openai.conversation.chat_completions.create"},
		{"openai_responses", "openai.conversation.responses.create"},
		{"anthropic_messages", "anthropic.conversation.anthropic_messages.create"},
		{"google_generate_content", "google.conversation.gemini_generate_content.create"},
		{"google_interactions", "google.conversation.interactions.create"},
		{"bedrock_converse", converseEndpoint},
	}

	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(sources).Draw(rt, "src")
		targetEp := rapid.SampledFrom([]string{converseEndpoint, converseSigV4Endpoint}).Draw(rt, "targetEp")
		targetModel := rapid.SampledFrom([]string{
			claudeBedrockModel,
			"amazon.nova-pro-v1:0",
			"openai.gpt-5",
			"openai.gpt-oss-120b-1:0",
		}).Draw(rt, "targetModel")

		srcBody := drawClientRequestJSON(rt, src.codec)
		srcCodec, err := testEngine.Codec(src.codec)
		if err != nil {
			rt.Fatalf("source codec %s: %v", src.codec, err)
		}
		dstCodec, err := testEngine.Codec("bedrock_converse")
		if err != nil {
			rt.Fatalf("bedrock_converse codec: %v", err)
		}

		req, _, err := srcCodec.DecodeRequest(
			structure.Call{Endpoint: src.endpoint, Model: targetModel, ClientCodec: src.codec},
			&structure.Wire{Body: srcBody, Header: http.Header{}},
		)
		if err != nil {
			rt.Fatalf("decode %s (%s): %v", src.codec, srcBody, err)
		}

		wire, _, err := dstCodec.EncodeRequest(
			structure.Call{Endpoint: targetEp, Model: targetModel, ClientCodec: src.codec},
			req,
		)
		if err != nil {
			var unsup *structure.UnsupportedError
			if errors.As(err, &unsup) {
				return
			}
			rt.Fatalf("encode bedrock_converse from %s: %v", src.codec, err)
		}

		bodyBytes := wire.Bytes()
		if !gjson.ValidBytes(bodyBytes) {
			rt.Fatalf("encoded body is not valid JSON: %s", bodyBytes)
		}
		if errs := docrules.Check(docrules.Request{
			Endpoint: targetEp,
			Body:     gjson.ParseBytes(bodyBytes),
		}); len(errs) > 0 {
			rt.Fatalf("src=%s model=%s violated docrules: %v\nbody=%s", src.codec, targetModel, errs, bodyBytes)
		}
	})
}

func drawClientRequestJSON(rt *rapid.T, codec string) []byte {
	userText := rapid.SampledFrom([]string{"Explain event streams.", "Summarize this PDF.", "Call the weather tool."}).Draw(rt, "userText")
	temp := rapid.Float64Range(0.0, 2.0).Draw(rt, "temp")
	topP := rapid.Float64Range(0.0, 1.0).Draw(rt, "topP")
	withTools := rapid.Bool().Draw(rt, "withTools")
	withSchema := rapid.Bool().Draw(rt, "withSchema")
	withDoc := rapid.Bool().Draw(rt, "withDoc")
	longID := "call_" + strings.Repeat("x", 70)

	switch codec {
	case "openai_chat":
		m := map[string]any{
			"model":       "gpt-4o",
			"temperature": temp,
			"top_p":       topP,
			"stop":        []string{"STOP1", ""},
			"messages": []any{
				map[string]any{"role": "system", "content": "Be brief."},
				map[string]any{"role": "user", "content": userText},
			},
		}
		if withDoc {
			m["messages"] = []any{
				map[string]any{
					"role": "user",
					"content": []any{
						map[string]any{"type": "file", "file": map[string]any{"filename": "report.v1..final.pdf", "file_data": "data:application/pdf;base64,JVBERi0="}},
						map[string]any{"type": "file", "file": map[string]any{"filename": "report.v1..final.pdf", "file_data": "data:application/pdf;base64,JVBERi0="}},
					},
				},
			}
		}
		if withTools {
			m["messages"] = append(m["messages"].([]any),
				map[string]any{
					"role": "assistant",
					"tool_calls": []any{
						map[string]any{"id": longID, "type": "function", "function": map[string]any{"name": "get.weather/v2", "arguments": `{"city":"Seattle"}`}},
					},
				},
				map[string]any{"role": "tool", "tool_call_id": longID, "content": `[1, 2, 3]`},
				map[string]any{"role": "user", "content": "Now summarize."},
			)
			if rapid.Bool().Draw(rt, "offerCurrentTools") {
				m["tools"] = []any{
					map[string]any{"type": "function", "function": map[string]any{"name": "get.weather/v2", "description": "", "parameters": map[string]any{"type": "object", "properties": nil}}},
				}
				m["tool_choice"] = rapid.SampledFrom([]string{"auto", "none", "required"}).Draw(rt, "tc")
			}
		}
		if withSchema {
			m["response_format"] = map[string]any{
				"type": "json_schema",
				"json_schema": map[string]any{
					"name":   "weather.answer",
					"schema": map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}},
				},
			}
		}
		b, _ := json.Marshal(m)
		return b

	case "anthropic_messages":
		m := map[string]any{
			"model":       "claude-sonnet-4-5",
			"max_tokens":  512,
			"temperature": min(temp, 1.0),
			"system": []any{
				map[string]any{"type": "text", "text": "System prompt", "cache_control": map[string]any{"type": "ephemeral", "ttl": "5m"}},
			},
			"messages": []any{
				map[string]any{
					"role": "user",
					"content": []any{
						map[string]any{"type": "text", "text": userText, "cache_control": map[string]any{"type": "ephemeral"}},
					},
				},
			},
		}
		if withTools {
			m["tools"] = []any{
				map[string]any{"name": "fetch_data", "description": "", "input_schema": map[string]any{"type": "object"}},
			}
		}
		b, _ := json.Marshal(m)
		return b

	case "openai_responses":
		m := map[string]any{
			"model":        "gpt-4.1",
			"instructions": "Follow instructions.",
			"input":        userText,
			"temperature":  temp,
		}
		b, _ := json.Marshal(m)
		return b

	case "google_generate_content":
		m := map[string]any{
			"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": "System"}}},
			"contents":          []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": userText}}}},
			"generationConfig":  map[string]any{"temperature": temp, "topP": topP, "maxOutputTokens": 256},
		}
		b, _ := json.Marshal(m)
		return b

	case "google_interactions":
		m := map[string]any{
			"model":              "gemini-2.5-flash",
			"system_instruction": "System",
			"input":              userText,
		}
		b, _ := json.Marshal(m)
		return b

	default:
		m := map[string]any{
			"system": []any{
				map[string]any{"guardContent": map[string]any{"text": map[string]any{"text": "Guardrail system policy", "qualifiers": []string{"guard_content"}}}},
				map[string]any{"cachePoint": map[string]any{"type": "default"}},
			},
			"messages": []any{
				map[string]any{
					"role": "user",
					"content": []any{
						map[string]any{"guardContent": map[string]any{"text": map[string]any{"text": userText, "qualifiers": []string{"query"}}}},
						map[string]any{"cachePoint": map[string]any{"type": "default"}},
					},
				},
			},
			"inferenceConfig": map[string]any{"maxTokens": 300, "temperature": 0.5},
		}
		b, _ := json.Marshal(m)
		return b
	}
}

func TestPropertyConverseStreamBinaryEventStreamAndPostStopMetadata(t *testing.T) {
	targets := []struct {
		codec    string
		endpoint string
	}{
		{"anthropic_messages", "anthropic.conversation.anthropic_messages.create"},
		{"openai_chat", "openai.conversation.chat_completions.create"},
		{"openai_responses", "openai.conversation.responses.create"},
		{"google_generate_content", "google.conversation.gemini_generate_content.create"},
		{"google_interactions", "google.conversation.interactions.create"},
		{"bedrock_converse", converseEndpoint},
	}

	rapid.Check(t, func(rt *rapid.T) {
		dst := rapid.SampledFrom(targets).Draw(rt, "dst")
		inTok := rapid.Int64Range(10, 500).Draw(rt, "inTok")
		cacheRead := rapid.Int64Range(0, 200).Draw(rt, "cacheRead")
		cacheWrite := rapid.Int64Range(0, 200).Draw(rt, "cacheWrite")
		outTok := rapid.Int64Range(5, 300).Draw(rt, "outTok")
		hasTool := rapid.Bool().Draw(rt, "hasTool")
		wireStop := rapid.SampledFrom([]string{"end_turn", "max_tokens"}).Draw(rt, "wireStop")

		var wireBuf bytes.Buffer
		mustWriteEvent := func(evType, jsonPayload string) {
			raw, err := eventstream.EncodeEvent(evType, "application/json", []byte(jsonPayload))
			if err != nil {
				rt.Fatalf("EncodeEvent(%s): %v", evType, err)
			}
			wireBuf.Write(raw)
		}

		mustWriteEvent("messageStart", `{"role":"assistant","p":"padding"}`)
		mustWriteEvent("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"reasoningContent":{"text":" step 1 "}}}`)
		mustWriteEvent("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"reasoningContent":{"signature":"sig_1"}}}`)
		mustWriteEvent("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"reasoningContent":{"text":" step 2 "}}}`)
		mustWriteEvent("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"reasoningContent":{"signature":"sig_2"}}}`)
		mustWriteEvent("contentBlockStop", `{"contentBlockIndex":0}`)
		mustWriteEvent("contentBlockDelta", `{"contentBlockIndex":1,"delta":{"text":""}}`)
		mustWriteEvent("contentBlockDelta", `{"contentBlockIndex":1,"delta":{"text":"Hello world"}}`)

		if hasTool {
			mustWriteEvent("contentBlockStart", `{"contentBlockIndex":2,"start":{"toolUse":{"toolUseId":"tooluse_abc","name":"lookup","type":"tool_use"}}}`)
			mustWriteEvent("contentBlockDelta", `{"contentBlockIndex":2,"delta":{"toolUse":{"input":"{\"q\":"}}}`)
			mustWriteEvent("contentBlockDelta", `{"contentBlockIndex":2,"delta":{"toolUse":{"input":"\"aws\"}"}}}`)
			mustWriteEvent("contentBlockStop", `{"contentBlockIndex":2}`)
		}

		mustWriteEvent("messageStop", fmt.Sprintf(`{"stopReason":%q}`, wireStop))
		mustWriteEvent("metadata", fmt.Sprintf(
			`{"usage":{"inputTokens":%d,"outputTokens":%d,"totalTokens":%d,"cacheReadInputTokens":%d,"cacheWriteInputTokens":%d,"cacheDetails":[{"ttl":"5m","inputTokens":%d}]},"metrics":{"latencyMs":412},"serviceTier":{"type":"priority"}}`,
			inTok, outTok, inTok+cacheRead+cacheWrite+outTok, cacheRead, cacheWrite, cacheWrite,
		))

		converseCodec, err := testEngine.Codec("bedrock_converse")
		if err != nil {
			rt.Fatal(err)
		}
		dec, err := converseCodec.NewStreamDecoder(structure.Call{Streaming: true, Endpoint: converseEndpoint, Model: claudeBedrockModel, ClientCodec: dst.codec})
		if err != nil {
			rt.Fatal(err)
		}
		dstCodec, err := testEngine.Codec(dst.codec)
		if err != nil {
			rt.Fatal(err)
		}
		enc, err := dstCodec.NewStreamEncoder(structure.Call{Streaming: true, Endpoint: dst.endpoint, Model: claudeBedrockModel, ClientCodec: dst.codec})
		if err != nil {
			rt.Fatal(err)
		}

		var canonicalEvents []*composite.StreamEvent
		reader := bytes.NewReader(wireBuf.Bytes())
		for {
			msg, rerr := eventstream.ReadMessage(reader, 0)
			if rerr != nil {
				break
			}
			parts, derr := dec.Decode(structure.Frame{
				Event: msg.HeaderString(eventstream.HeaderEventType),
				Data:  msg.Payload,
			})
			if derr != nil {
				rt.Fatalf("Decode frame: %v", derr)
			}
			canonicalEvents = append(canonicalEvents, parts...)
		}
		rest, err := dec.Close()
		if err != nil {
			rt.Fatal(err)
		}
		canonicalEvents = append(canonicalEvents, rest...)

		rsnStarts := 0
		var fin *composite.StreamEvent
		for _, ev := range canonicalEvents {
			if ev.Type == v4.LanguageModelStreamPartTypeReasoningStart {
				rsnStarts++
			}
			if ev.Type == v4.LanguageModelStreamPartTypeFinish {
				fin = ev
			}
		}
		if rsnStarts != 2 {
			rt.Fatalf("reasoning starts = %d, want 2", rsnStarts)
		}
		if fin == nil || fin.LanguageModelStreamPart.Usage == nil || fin.LanguageModelStreamPart.Usage.InputTokens.Total == nil {
			rt.Fatalf("finish event missing post-stop metadata usage: %+v", fin)
		}
		wantTotalIn := inTok + cacheRead + cacheWrite
		if got := *fin.LanguageModelStreamPart.Usage.InputTokens.Total; got != wantTotalIn {
			rt.Fatalf("inputTokens.total = %d, want %d", got, wantTotalIn)
		}
		if hasTool && fin.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedToolCalls {
			rt.Fatalf("hasTool=true with wireStop=%s got unified=%s, want tool-calls", wireStop, fin.FinishReason.Unified)
		}

		var outFrames []structure.Frame
		for _, ev := range canonicalEvents {
			fs, eerr := enc.Encode(ev)
			if eerr != nil {
				rt.Fatalf("Encode to %s: %v", dst.codec, eerr)
			}
			outFrames = append(outFrames, fs...)
		}
		tailFrames, err := enc.Close()
		if err != nil {
			rt.Fatal(err)
		}
		outFrames = append(outFrames, tailFrames...)
		if len(outFrames) == 0 {
			rt.Fatalf("dst %s produced 0 frames", dst.codec)
		}
		if dst.codec == "bedrock_converse" {
			if outFrames[0].Event != "messageStart" {
				rt.Fatalf("first ConverseStream frame = %q, want messageStart", outFrames[0].Event)
			}
			n := len(outFrames)
			if n < 2 || outFrames[n-2].Event != "messageStop" || outFrames[n-1].Event != "metadata" {
				rt.Fatalf("last two ConverseStream frames = (%q, %q), want (messageStop, metadata)", outFrames[n-2].Event, outFrames[n-1].Event)
			}
		}
	})
}

func TestOfficialConverseResponseStreamAndErrors(t *testing.T) {
	codec, err := testEngine.Codec("bedrock_converse")
	if err != nil {
		t.Fatal(err)
	}

	respBody := []byte(`{
		"output": {
			"message": {
				"role": "assistant",
				"content": [
					{"reasoningContent": {"redactedContent": "cmVkYWN0ZWQtblob"}},
					{"text": "Amazon Bedrock Converse unifies model invocation."}
				]
			}
		},
		"stopReason": "end_turn",
		"usage": {
			"inputTokens": 13,
			"outputTokens": 60,
			"totalTokens": 2720,
			"cacheReadInputTokens": 2000,
			"cacheWriteInputTokens": 647,
			"cacheDetails": [
				{"ttl": "1h", "inputTokens": 400},
				{"ttl": "5m", "inputTokens": 247}
			],
			"serverToolUsage": {"webSearchRequests": 1}
		},
		"metrics": {"latencyMs": 1175},
		"serviceTier": {"type": "priority"}
	}`)
	headers := http.Header{"X-Amzn-Requestid": {"req-official-001"}}
	decoded, _, err := codec.DecodeResponse(
		structure.Call{Endpoint: converseEndpoint, Model: claudeBedrockModel, ClientCodec: "anthropic_messages"},
		&structure.Wire{Body: respBody, Header: headers},
	)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	lang := decoded.Language
	if structure.Deref(lang.Response.ID) != "req-official-001" {
		t.Fatalf("response.id = %q, want req-official-001", structure.Deref(lang.Response.ID))
	}
	if *lang.Usage.InputTokens.NoCache != 13 || *lang.Usage.InputTokens.Total != 2660 {
		t.Fatalf("usage input = %+v, want noCache=13 total=2660", lang.Usage.InputTokens)
	}
	if lang.Ext == nil || lang.Ext.UsageExtension == nil ||
		structure.Deref(lang.Ext.UsageExtension.CacheWriteTokens1h) != 400 ||
		structure.Deref(lang.Ext.UsageExtension.CacheWriteTokens5m) != 247 {
		t.Fatalf("cacheDetails 1h/5m mismatch: %+v", lang.Ext)
	}

	reWire, _, err := codec.EncodeResponse(
		structure.Call{Endpoint: converseEndpoint, Model: claudeBedrockModel, ClientCodec: "bedrock_converse"},
		decoded,
	)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if reWire.Header.Get("X-Amzn-Requestid") != "req-official-001" {
		t.Fatalf("X-Amzn-Requestid = %q", reWire.Header.Get("X-Amzn-Requestid"))
	}
	reDoc := gjson.ParseBytes(reWire.Bytes())
	if reDoc.Get("output.message.content.0.reasoningContent.redactedContent").String() != "cmVkYWN0ZWQtblob" {
		t.Fatalf("redactedContent lost on re-encode: %s", reWire.Bytes())
	}
	if reDoc.Get("metrics.latencyMs").Int() != 1175 {
		t.Fatalf("metrics.latencyMs = %d, want 1175", reDoc.Get("metrics.latencyMs").Int())
	}

	dec, err := codec.NewStreamDecoder(structure.Call{Streaming: true, Endpoint: converseEndpoint, Model: claudeBedrockModel, ClientCodec: "anthropic_messages"})
	if err != nil {
		t.Fatal(err)
	}
	excFrame, err := eventstream.EncodeException("throttlingException", "application/json", []byte(`{"message":"Too many requests, please wait before trying again."}`))
	if err != nil {
		t.Fatal(err)
	}
	excMsg, err := eventstream.DecodeBytes(excFrame)
	if err != nil {
		t.Fatal(err)
	}
	evts, err := dec.Decode(structure.Frame{
		Event: "exception:" + excMsg.HeaderString(eventstream.HeaderExceptionType),
		Data:  excMsg.Payload,
	})
	if err != nil {
		t.Fatalf("Decode exception frame: %v", err)
	}
	if len(evts) != 1 || evts[0].Type != v4.LanguageModelStreamPartTypeError {
		t.Fatalf("expected 1 error stream part, got %+v", evts)
	}
	se := structure.ReadStreamError(evts[0].Error)
	if se.Status != http.StatusTooManyRequests || !strings.Contains(se.Message, "Too many requests") {
		t.Fatalf("stream error = %+v, want 429 Too many requests", se)
	}

	truncDec, err := codec.NewStreamDecoder(structure.Call{Streaming: true, Endpoint: converseEndpoint, Model: claudeBedrockModel, ClientCodec: "openai_chat"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := truncDec.Decode(structure.Frame{Event: "messageStart", Data: []byte(`{"role":"assistant"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := truncDec.Decode(structure.Frame{Event: "contentBlockDelta", Data: []byte(`{"contentBlockIndex":0,"delta":{"text":"partial"}}`)}); err != nil {
		t.Fatal(err)
	}
	closedParts, err := truncDec.Close()
	if err != nil {
		t.Fatal(err)
	}
	var sawInterrupted bool
	for _, p := range closedParts {
		if p.Type == v4.LanguageModelStreamPartTypeFinish && p.Interrupted {
			sawInterrupted = true
		}
	}
	if !sawInterrupted {
		t.Fatalf("truncated stream without messageStop did not mark finish Interrupted: %+v", closedParts)
	}

	errBody, err := bedrockconverse.EncodeError(http.StatusBadRequest, "ValidationException: invalid modelId")
	if err != nil || gjson.GetBytes(errBody, "message").String() != "ValidationException: invalid modelId" {
		t.Fatalf("EncodeError = %s, err = %v", errBody, err)
	}
}

func TestConverseResponsePreservesImageOutputCountWithCacheDetails(t *testing.T) {
	eng := convert.NewDefault()
	codec, err := eng.Codec("bedrock_converse")
	if err != nil {
		t.Fatal(err)
	}
	respBody := []byte(`{
		"output": {
			"message": {
				"role": "assistant",
				"content": [
					{"image": {"format": "png", "source": {"bytes": "aGVsbG8="}}},
					{"image": {"format": "jpeg", "source": {"s3Location": {"uri": "s3://bucket/out.jpg"}}}},
					{"text": "Generated two images."}
				]
			}
		},
		"stopReason": "end_turn",
		"usage": {
			"inputTokens": 20,
			"outputTokens": 50,
			"totalTokens": 717,
			"cacheWriteInputTokens": 647,
			"cacheDetails": [
				{"ttl": "1h", "inputTokens": 400},
				{"ttl": "5m", "inputTokens": 247}
			]
		},
		"metrics": {"latencyMs": 320}
	}`)
	decoded, _, err := codec.DecodeResponse(
		structure.Call{Endpoint: converseEndpoint, Model: claudeBedrockModel, ClientCodec: "anthropic_messages"},
		&structure.Wire{Body: respBody},
	)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if decoded.Language == nil || decoded.Language.Ext == nil || decoded.Language.Ext.UsageExtension == nil {
		t.Fatalf("missing UsageExtension: %+v", decoded.Language)
	}
	ux := decoded.Language.Ext.UsageExtension
	if got := structure.Deref(ux.ImageOutputCount); got != 2 {
		t.Fatalf("imageOutputCount = %d, want 2 (cacheDetails must not overwrite imageOutputCount)", got)
	}
	if got := structure.Deref(ux.CacheWriteTokens1h); got != 400 {
		t.Fatalf("cacheWriteTokens1h = %d, want 400", got)
	}
	if got := structure.Deref(ux.CacheWriteTokens5m); got != 247 {
		t.Fatalf("cacheWriteTokens5m = %d, want 247", got)
	}
}
