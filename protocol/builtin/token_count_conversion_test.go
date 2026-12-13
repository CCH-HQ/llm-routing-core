// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

const (
	tokenCountOperation      = "token_count.create"
	tokenCountClaudeModel    = "claude-sonnet-4-5"
	tokenCountGeminiModel    = "gemini-2.5-flash"
	tokenCountSamplePNG      = "iVBORw0KGgo="
	tokenCountSampleJPEG     = "/9j/4AAQ"
	tokenCountAnthropicName  = "anthropic"
	tokenCountGeminiName     = "gemini"
	tokenCountGeminiModelRef = "models/" + tokenCountGeminiModel
)

func convertTokenCountRequest(inbound, outbound protocol.Adapter, upstreamModel, clientBody string) ([]byte, *canonical.Request, error) {
	req := &canonical.Request{Model: upstreamModel, OperationID: tokenCountOperation}
	content, ok := inbound.(protocol.OperationRequestContent)
	if !ok {
		return nil, nil, fmt.Errorf("%s does not decode operation request content", inbound.Name())
	}
	handled, err := content.DecodeOperationRequestContent(tokenCountOperation, []byte(clientBody), req)
	if err != nil {
		return nil, nil, err
	}
	if !handled {
		return nil, nil, fmt.Errorf("%s did not handle %s", inbound.Name(), tokenCountOperation)
	}
	encoded, err := outbound.EncodeRequest(req)
	return encoded, req, err
}

func convertTokenCountResponse(outbound, inbound protocol.Adapter, upstreamBody string) ([]byte, *canonical.Response, error) {
	resp, err := protocol.DecodeResponseFor(outbound, tokenCountOperation, []byte(upstreamBody), nil)
	if err != nil {
		return nil, nil, err
	}
	client, err := inbound.EncodeResponse(resp)
	return client, resp, err
}

func stableGeminiCallID(name string) string {
	sum := sha256.Sum256([]byte("gemini_fc:" + name))
	return "call_" + hex.EncodeToString(sum[:])[:16]
}

func TestTokenCountAnthropicToGeminiRequestBodies(t *testing.T) {
	t.Parallel()
	anthropicAdapter := builtinAdapter(t, tokenCountAnthropicName)
	geminiAdapter := builtinAdapter(t, tokenCountGeminiName)
	cases := []struct {
		name         string
		clientBody   string
		wantUpstream string
	}{
		{

			name:         "messages only use top-level contents",
			clientBody:   `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"How heavy is a teapot?"},{"role":"assistant","content":[{"type":"text","text":"About one kilogram."}]}]}`,
			wantUpstream: `{"contents":[{"role":"user","parts":[{"text":"How heavy is a teapot?"}]},{"role":"model","parts":[{"text":"About one kilogram."}]}]}`,
		},
		{

			name:         "system prompt uses generateContentRequest",
			clientBody:   `{"model":"claude-sonnet-4-5","system":"Answer briefly about teapots.","messages":[{"role":"user","content":"How heavy is a teapot?"}]}`,
			wantUpstream: `{"generateContentRequest":{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"How heavy is a teapot?"}]}],"systemInstruction":{"role":"user","parts":[{"text":"Answer briefly about teapots."}]}}}`,
		},
		{

			name: "tools tool choice tool history and image",
			clientBody: `{"model":"claude-sonnet-4-5","system":"You are a lamp shop assistant.",
				"tools":[{"name":"get_stock","description":"Look up lamp stock","input_schema":{"type":"object","properties":{"sku":{"type":"string"}},"required":["sku"],"additionalProperties":false}}],
				"tool_choice":{"type":"tool","name":"get_stock"},
				"messages":[
					{"role":"user","content":[{"type":"text","text":"Is this lamp in stock?"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]},
					{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"get_stock","input":{"sku":"lamp-7"}}]},
					{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"12 in stock"}]}
				]}`,
			wantUpstream: `{"generateContentRequest":{"model":"models/gemini-2.5-flash",
				"contents":[
					{"role":"user","parts":[{"text":"Is this lamp in stock?"},{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]},
					{"role":"model","parts":[{"functionCall":{"id":"toolu_lamp_1","name":"get_stock","args":{"sku":"lamp-7"}}}]},
					{"role":"user","parts":[{"functionResponse":{"id":"toolu_lamp_1","name":"get_stock","response":{"name":"get_stock","content":"12 in stock"}}}]}
				],
				"systemInstruction":{"role":"user","parts":[{"text":"You are a lamp shop assistant."}]},
				"tools":[{"functionDeclarations":[{"name":"get_stock","description":"Look up lamp stock","parametersJsonSchema":{"type":"object","properties":{"sku":{"type":"string"}},"required":["sku"],"additionalProperties":false}}]}],
				"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["get_stock"]}}}}`,
		},
		{

			name: "tool history without tools stays in contents",
			clientBody: `{"model":"claude-sonnet-4-5","messages":[
				{"role":"user","content":"Photograph the lamp."},
				{"role":"assistant","content":[{"type":"tool_use","id":"toolu_cam_1","name":"take_photo","input":{}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_cam_1","is_error":true,"content":"camera is offline"}]}
			]}`,
			wantUpstream: `{"contents":[
				{"role":"user","parts":[{"text":"Photograph the lamp."}]},
				{"role":"model","parts":[{"functionCall":{"id":"toolu_cam_1","name":"take_photo"}}]},
				{"role":"user","parts":[{"functionResponse":{"id":"toolu_cam_1","name":"take_photo","response":{"name":"take_photo","error":"camera is offline"}}}]}
			]}`,
		},
		{

			name: "tool result image goes to functionResponse parts",
			clientBody: `{"model":"claude-sonnet-4-5","messages":[
				{"role":"user","content":"Show me the lamp."},
				{"role":"assistant","content":[{"type":"tool_use","id":"toolu_cam_2","name":"take_photo","input":{"angle":"front"}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_cam_2","content":[{"type":"text","text":"front view"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}
			]}`,
			wantUpstream: `{"contents":[
				{"role":"user","parts":[{"text":"Show me the lamp."}]},
				{"role":"model","parts":[{"functionCall":{"id":"toolu_cam_2","name":"take_photo","args":{"angle":"front"}}}]},
				{"role":"user","parts":[{"functionResponse":{"id":"toolu_cam_2","name":"take_photo","response":{"name":"take_photo","content":"front view"},"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}}]}
			]}`,
		},
		{

			name:         "tool choice any",
			clientBody:   `{"model":"claude-sonnet-4-5","tools":[{"name":"find_book","input_schema":{"type":"object"}}],"tool_choice":{"type":"any"},"messages":[{"role":"user","content":"Find a book about lamps."}]}`,
			wantUpstream: `{"generateContentRequest":{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"Find a book about lamps."}]}],"tools":[{"functionDeclarations":[{"name":"find_book","parametersJsonSchema":{"type":"object"}}]}],"toolConfig":{"functionCallingConfig":{"mode":"ANY"}}}}`,
		},
		{

			name:         "thinking budget",
			clientBody:   `{"model":"claude-sonnet-4-5","thinking":{"type":"enabled","budget_tokens":2048},"messages":[{"role":"user","content":"Plan a book shelf."}]}`,
			wantUpstream: `{"generateContentRequest":{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"Plan a book shelf."}]}],"generationConfig":{"thinkingConfig":{"thinkingBudget":2048}}}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			upstream, _, err := convertTokenCountRequest(anthropicAdapter, geminiAdapter, tokenCountGeminiModel, tc.clientBody)
			require.NoError(t, err)
			require.JSONEq(t, tc.wantUpstream, string(upstream))
		})
	}
}

func TestTokenCountGeminiToAnthropicRequestBodies(t *testing.T) {
	t.Parallel()
	anthropicAdapter := builtinAdapter(t, tokenCountAnthropicName)
	geminiAdapter := builtinAdapter(t, tokenCountGeminiName)
	switchLampID := stableGeminiCallID("switch_lamp")
	cases := []struct {
		name         string
		clientBody   string
		wantUpstream string
	}{
		{
			name:         "top-level contents with image",
			clientBody:   `{"contents":[{"role":"user","parts":[{"text":"Count the pages of this book."},{"inlineData":{"mimeType":"image/jpeg","data":"/9j/4AAQ"}}]},{"role":"model","parts":[{"text":"It has 320 pages."}]}]}`,
			wantUpstream: `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"Count the pages of this book."},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"/9j/4AAQ"}}]},{"role":"assistant","content":[{"type":"text","text":"It has 320 pages."}]}]}`,
		},
		{

			name: "generateContentRequest with system tools and tool history",
			clientBody: `{"generateContentRequest":{"model":"models/gemini-2.5-flash",
				"systemInstruction":{"parts":[{"text":"You are a book shop assistant."}]},
				"contents":[
					{"role":"user","parts":[{"text":"Do you have this book?"},{"inlineData":{"mimeType":"image/jpeg","data":"/9j/4AAQ"}}]},
					{"role":"model","parts":[{"functionCall":{"id":"call_book_1","name":"find_book","args":{"title":"Dune"}}}]},
					{"role":"user","parts":[{"functionResponse":{"id":"call_book_1","name":"find_book","response":{"shelf":"B4","copies":2}}}]}
				],
				"tools":[{"functionDeclarations":[{"name":"find_book","description":"Find a book","parameters":{"type":"OBJECT","properties":{"title":{"type":"STRING"}},"required":["title"]}}]}],
				"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["find_book"]}}}}`,
			wantUpstream: `{"model":"claude-sonnet-4-5","system":"You are a book shop assistant.",
				"messages":[
					{"role":"user","content":[{"type":"text","text":"Do you have this book?"},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"/9j/4AAQ"}}]},
					{"role":"assistant","content":[{"type":"tool_use","id":"call_book_1","name":"find_book","input":{"title":"Dune"}}]},
					{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_book_1","content":"{\"copies\":2,\"shelf\":\"B4\"}"}]}
				],
				"tools":[{"name":"find_book","description":"Find a book","input_schema":{"type":"object","properties":{"title":{"type":"string"}},"required":["title"]}}],
				"tool_choice":{"type":"tool","name":"find_book"}}`,
		},
		{

			name:         "generateContentRequest wins over top-level contents",
			clientBody:   `{"contents":[{"role":"user","parts":[{"text":"ignored lamp"}]}],"generateContentRequest":{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"counted lamp"}]}]}}`,
			wantUpstream: `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"counted lamp"}]}]}`,
		},
		{

			name: "function call without id and args",
			clientBody: `{"generateContentRequest":{"model":"models/gemini-2.5-flash",
				"contents":[
					{"role":"user","parts":[{"text":"Turn on the lamp."}]},
					{"role":"model","parts":[{"functionCall":{"name":"switch_lamp"}}]},
					{"role":"user","parts":[{"functionResponse":{"name":"switch_lamp","response":{"content":"lamp is on"}}}]}
				],
				"tools":[{"functionDeclarations":[{"name":"switch_lamp"},{"name":"dim_lamp","parametersJsonSchema":{"type":"object","properties":{"level":{"type":"integer"}},"additionalProperties":false}}]}],
				"toolConfig":{"functionCallingConfig":{"mode":"VALIDATED"}}}}`,
			wantUpstream: `{"model":"claude-sonnet-4-5",
				"messages":[
					{"role":"user","content":[{"type":"text","text":"Turn on the lamp."}]},
					{"role":"assistant","content":[{"type":"tool_use","id":"` + switchLampID + `","name":"switch_lamp","input":{}}]},
					{"role":"user","content":[{"type":"tool_result","tool_use_id":"` + switchLampID + `","content":"lamp is on"}]}
				],
				"tools":[{"name":"switch_lamp","input_schema":{"type":"object"}},{"name":"dim_lamp","input_schema":{"type":"object","properties":{"level":{"type":"integer"}},"additionalProperties":false}}],
				"tool_choice":{"type":"auto"}}`,
		},
		{

			name:         "thinking budget",
			clientBody:   `{"generateContentRequest":{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"Plan a book shelf."}]}],"generationConfig":{"thinkingConfig":{"thinkingBudget":4096}}}}`,
			wantUpstream: `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"Plan a book shelf."}]}],"thinking":{"type":"enabled","budget_tokens":4096}}`,
		},
		{

			name:         "thinking budget zero disables thinking",
			clientBody:   `{"generateContentRequest":{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"Plan a book shelf."}]}],"generationConfig":{"thinkingConfig":{"thinkingBudget":0}}}}`,
			wantUpstream: `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"Plan a book shelf."}]}],"thinking":{"type":"disabled"}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			upstream, _, err := convertTokenCountRequest(geminiAdapter, anthropicAdapter, tokenCountClaudeModel, tc.clientBody)
			require.NoError(t, err)
			require.JSONEq(t, tc.wantUpstream, string(upstream))
		})
	}
}

func TestTokenCountGeminiInboundShapesDecodeAlike(t *testing.T) {
	t.Parallel()
	anthropicAdapter := builtinAdapter(t, tokenCountAnthropicName)
	geminiAdapter := builtinAdapter(t, tokenCountGeminiName)
	const contents = `[{"role":"user","parts":[{"text":"How many lamps fit on a shelf?"}]},{"role":"model","parts":[{"text":"About six."}]}]`

	topLevel, topReq, err := convertTokenCountRequest(geminiAdapter, anthropicAdapter, tokenCountClaudeModel, `{"contents":`+contents+`}`)
	require.NoError(t, err)
	wrapped, _, err := convertTokenCountRequest(geminiAdapter, anthropicAdapter, tokenCountClaudeModel, `{"generateContentRequest":{"model":"models/gemini-2.5-flash","contents":`+contents+`}}`)
	require.NoError(t, err)
	snake, _, err := convertTokenCountRequest(geminiAdapter, anthropicAdapter, tokenCountClaudeModel, `{"generate_content_request":{"model":"models/gemini-2.5-flash","contents":`+contents+`}}`)
	require.NoError(t, err)
	require.JSONEq(t, string(topLevel), string(wrapped))
	require.JSONEq(t, string(topLevel), string(snake))
	for _, entry := range topReq.FieldAudit {
		require.NotEqual(t, canonical.FieldAuditKindDecodeTolerated, entry.Kind, "top-level contents is the request itself, not an ignored field")
	}

	_, bothReq, err := convertTokenCountRequest(geminiAdapter, anthropicAdapter, tokenCountClaudeModel, `{"contents":`+contents+`,"generateContentRequest":{"model":"models/gemini-2.5-flash","contents":`+contents+`}}`)
	require.NoError(t, err)
	ignored := 0
	for _, entry := range bothReq.FieldAudit {
		if entry.WirePath == "$.contents" && entry.Kind == canonical.FieldAuditKindDecodeTolerated {
			ignored++
		}
	}
	require.Equal(t, 1, ignored, "ignored top-level contents is recorded once")

	bare := &canonical.Request{OperationID: tokenCountOperation}
	handled, err := geminiAdapter.(protocol.OperationRequestContent).DecodeOperationRequestContent(tokenCountOperation, []byte(`{"generateContentRequest":{"model":"models/gemini-2.5-flash","contents":`+contents+`}}`), bare)
	require.NoError(t, err)
	require.True(t, handled)
	require.Equal(t, tokenCountGeminiModel, bare.Model)
}

func TestTokenCountResponseBodies(t *testing.T) {
	t.Parallel()
	anthropicAdapter := builtinAdapter(t, tokenCountAnthropicName)
	geminiAdapter := builtinAdapter(t, tokenCountGeminiName)

	t.Run("anthropic upstream to gemini client", func(t *testing.T) {
		t.Parallel()
		client, _, err := convertTokenCountResponse(anthropicAdapter, geminiAdapter, `{"input_tokens":37}`)
		require.NoError(t, err)
		require.JSONEq(t, `{"totalTokens":37}`, string(client))
	})

	t.Run("gemini upstream to anthropic client", func(t *testing.T) {
		t.Parallel()
		client, resp, err := convertTokenCountResponse(geminiAdapter, anthropicAdapter, `{"totalTokens":42}`)
		require.NoError(t, err)
		require.JSONEq(t, `{"input_tokens":42}`, string(client))
		require.Empty(t, resp.FieldAudit)
	})

	t.Run("gemini details have no place in the anthropic response", func(t *testing.T) {
		t.Parallel()
		client, resp, err := convertTokenCountResponse(geminiAdapter, anthropicAdapter,
			`{"totalTokens":42,"cachedContentTokenCount":8,"promptTokensDetails":[{"modality":"TEXT","tokenCount":30},{"modality":"IMAGE","tokenCount":12}],"cacheTokensDetails":[{"modality":"TEXT","tokenCount":8}]}`)
		require.NoError(t, err)
		require.JSONEq(t, `{"input_tokens":42}`, string(client))
		var dropped []string
		for _, entry := range resp.FieldAudit {
			require.Equal(t, "response", entry.Direction)
			require.Equal(t, canonical.FieldAuditKindLossy, entry.Kind)
			dropped = append(dropped, entry.MappingName)
		}
		require.Equal(t, []string{"token_count.cached_tokens", "token_count.prompt_tokens_details", "token_count.cache_tokens_details"}, dropped)
	})

	t.Run("gemini details survive a gemini client", func(t *testing.T) {
		t.Parallel()
		const upstream = `{"totalTokens":42,"cachedContentTokenCount":8,"promptTokensDetails":[{"modality":"TEXT","tokenCount":30},{"modality":"IMAGE","tokenCount":12}],"cacheTokensDetails":[{"modality":"TEXT","tokenCount":8}]}`
		client, resp, err := convertTokenCountResponse(geminiAdapter, geminiAdapter, upstream)
		require.NoError(t, err)
		require.JSONEq(t, upstream, string(client))
		require.Empty(t, resp.FieldAudit)
	})
}

type anthropicCountRequest struct {
	Model      string           `json:"model"`
	System     string           `json:"system,omitempty"`
	Messages   []map[string]any `json:"messages"`
	Tools      []map[string]any `json:"tools,omitempty"`
	ToolChoice map[string]any   `json:"tool_choice,omitempty"`
}

var (
	tokenCountPhrases   = []string{"ceramic teapot", "brass reading lamp", "second-hand book", "oak book shelf", "paper lamp shade", "tea tray"}
	tokenCountToolNames = []string{"get_stock", "find_book", "switch_lamp"}
)

func drawTokenCountText(rt *rapid.T, label string) string {
	return fmt.Sprintf("%s %d", rapid.SampledFrom(tokenCountPhrases).Draw(rt, label+"_phrase"), rapid.IntRange(1, 999).Draw(rt, label+"_n"))
}

func drawAnthropicCountRequest(rt *rapid.T) anthropicCountRequest {
	req := anthropicCountRequest{Model: tokenCountClaudeModel}
	if rapid.Bool().Draw(rt, "system") {
		req.System = drawTokenCountText(rt, "system_text")
	}
	for i, name := range tokenCountToolNames[:rapid.IntRange(0, len(tokenCountToolNames)).Draw(rt, "tools")] {
		label := fmt.Sprintf("tool%d", i)
		schema := map[string]any{
			"type":       "object",
			"properties": map[string]any{"query": map[string]any{"type": rapid.SampledFrom([]string{"string", "number", "boolean"}).Draw(rt, label+"_type")}},
		}
		if rapid.Bool().Draw(rt, label+"_required") {
			schema["required"] = []any{"query"}
		}
		if rapid.Bool().Draw(rt, label+"_closed") {
			schema["additionalProperties"] = false
		}
		tool := map[string]any{"name": name, "input_schema": schema}
		if rapid.Bool().Draw(rt, label+"_described") {
			tool["description"] = drawTokenCountText(rt, label+"_description")
		}
		req.Tools = append(req.Tools, tool)
	}
	if len(req.Tools) > 0 {
		switch rapid.SampledFrom([]string{"", "auto", "any", "none", "tool"}).Draw(rt, "tool_choice") {
		case "":
		case "tool":
			req.ToolChoice = map[string]any{"type": "tool", "name": req.Tools[rapid.IntRange(0, len(req.Tools)-1).Draw(rt, "tool_choice_tool")]["name"]}
		case "auto":
			req.ToolChoice = map[string]any{"type": "auto"}
		case "any":
			req.ToolChoice = map[string]any{"type": "any"}
		case "none":
			req.ToolChoice = map[string]any{"type": "none"}
		}
	}

	calls := 0
	var pending []map[string]any
	turns := rapid.IntRange(1, 4).Draw(rt, "turns")
	for turn := range turns {
		label := fmt.Sprintf("turn%d", turn)
		user := append([]map[string]any(nil), pending...)
		pending = nil
		if len(user) == 0 || rapid.Bool().Draw(rt, label+"_user_text") {
			user = append(user, map[string]any{"type": "text", "text": drawTokenCountText(rt, label+"_user")})
		}
		if rapid.Bool().Draw(rt, label+"_image") {
			user = append(user, map[string]any{"type": "image", "source": map[string]any{
				"type":       "base64",
				"media_type": rapid.SampledFrom([]string{"image/png", "image/jpeg"}).Draw(rt, label+"_image_type"),
				"data":       rapid.SampledFrom([]string{tokenCountSamplePNG, tokenCountSampleJPEG}).Draw(rt, label+"_image_data"),
			}})
		}
		req.Messages = append(req.Messages, map[string]any{"role": "user", "content": user})
		if turn == turns-1 && !rapid.Bool().Draw(rt, "ends_with_assistant_text") {
			break
		}
		var assistant []map[string]any
		lastTurn := turn == turns-1
		if lastTurn || rapid.Bool().Draw(rt, label+"_assistant_text") {
			assistant = append(assistant, map[string]any{"type": "text", "text": drawTokenCountText(rt, label+"_assistant")})
		}
		if !lastTurn {
			for range rapid.IntRange(0, 2).Draw(rt, label+"_calls") {
				calls++
				callLabel := fmt.Sprintf("call%d", calls)
				id := fmt.Sprintf("toolu_sample_%d", calls)
				input := map[string]any{}
				if rapid.Bool().Draw(rt, callLabel+"_input") {
					input["query"] = drawTokenCountText(rt, callLabel+"_query")
				}
				assistant = append(assistant, map[string]any{
					"type": "tool_use", "id": id,
					"name":  rapid.SampledFrom(tokenCountToolNames).Draw(rt, callLabel+"_name"),
					"input": input,
				})
				result := map[string]any{"type": "tool_result", "tool_use_id": id, "content": drawTokenCountText(rt, callLabel+"_result")}
				if rapid.Bool().Draw(rt, callLabel+"_error") {
					result["is_error"] = true
				}
				pending = append(pending, result)
			}
		}
		if len(assistant) == 0 {
			assistant = append(assistant, map[string]any{"type": "text", "text": drawTokenCountText(rt, label+"_assistant")})
		}
		req.Messages = append(req.Messages, map[string]any{"role": "assistant", "content": assistant})
	}
	return req
}

func checkGeminiCountTokensBody(rt *rapid.T, body []byte, wantWrapped bool) {
	root := gjson.ParseBytes(body)
	root.ForEach(func(key, _ gjson.Result) bool {
		if key.Str != "contents" && key.Str != "generateContentRequest" {
			rt.Fatalf("CountTokensRequest has no member %q: %s", key.Str, body)
		}
		return true
	})
	wrapped := root.Get("generateContentRequest")
	if wrapped.Exists() == root.Get("contents").Exists() {
		rt.Fatalf("exactly one of contents and generateContentRequest must be sent: %s", body)
	}
	if wrapped.Exists() != wantWrapped {
		rt.Fatalf("generateContentRequest present = %v, want %v: %s", wrapped.Exists(), wantWrapped, body)
	}
	contents := root.Get("contents")
	if wrapped.Exists() {
		if got := wrapped.Get("model").Str; got != tokenCountGeminiModelRef {
			rt.Fatalf("generateContentRequest.model = %q, want %q", got, tokenCountGeminiModelRef)
		}
		wrapped.ForEach(func(key, _ gjson.Result) bool {
			switch key.Str {
			case "model", "contents", "systemInstruction", "tools", "toolConfig", "generationConfig":
			default:
				rt.Fatalf("GenerateContentRequest member %q is not written by the converter: %s", key.Str, body)
			}
			return true
		})
		contents = wrapped.Get("contents")
		if mode := wrapped.Get("toolConfig.functionCallingConfig.mode"); mode.Exists() {
			switch mode.Str {
			case "AUTO", "ANY", "NONE", "VALIDATED":
			default:
				rt.Fatalf("functionCallingConfig.mode = %q is not in the official enum", mode.Str)
			}
			if wrapped.Get("toolConfig.functionCallingConfig.allowedFunctionNames").Exists() && mode.Str != "ANY" && mode.Str != "VALIDATED" {
				rt.Fatalf("allowedFunctionNames with mode %q: %s", mode.Str, body)
			}
		}
	}
	if !contents.IsArray() || len(contents.Array()) == 0 {
		rt.Fatalf("contents must be a non-empty array: %s", body)
	}
	callNames := map[string]string{}
	for _, content := range contents.Array() {
		if role := content.Get("role").Str; role != "user" && role != "model" {
			rt.Fatalf("content role = %q: %s", role, body)
		}
		for _, part := range content.Get("parts").Array() {
			if call := part.Get("functionCall"); call.Exists() {
				callNames[call.Get("id").Str] = call.Get("name").Str
			}
			if response := part.Get("functionResponse"); response.Exists() {
				if want := callNames[response.Get("id").Str]; want == "" || response.Get("name").Str != want {
					rt.Fatalf("functionResponse.name = %q, want the called function %q: %s", response.Get("name").Str, want, body)
				}
			}
		}
	}
}

func TestPropertyTokenCountAnthropicGeminiAnthropicRoundTrip(t *testing.T) {
	t.Parallel()
	anthropicAdapter := builtinAdapter(t, tokenCountAnthropicName)
	geminiAdapter := builtinAdapter(t, tokenCountGeminiName)
	rapid.Check(t, func(rt *rapid.T) {
		original := drawAnthropicCountRequest(rt)
		originalBody, err := json.Marshal(original)
		if err != nil {
			rt.Fatal(err)
		}
		geminiBody, _, err := convertTokenCountRequest(anthropicAdapter, geminiAdapter, tokenCountGeminiModel, string(originalBody))
		if err != nil {
			rt.Fatalf("anthropic -> gemini: %v\nrequest: %s", err, originalBody)
		}
		checkGeminiCountTokensBody(rt, geminiBody, original.System != "" || len(original.Tools) > 0 || original.ToolChoice != nil)

		backBody, _, err := convertTokenCountRequest(geminiAdapter, anthropicAdapter, tokenCountClaudeModel, string(geminiBody))
		if err != nil {
			rt.Fatalf("gemini -> anthropic: %v\ngemini request: %s", err, geminiBody)
		}
		var want, got any
		if err := json.Unmarshal(originalBody, &want); err != nil {
			rt.Fatal(err)
		}
		if err := json.Unmarshal(backBody, &got); err != nil {
			rt.Fatalf("anthropic body is not JSON: %v: %s", err, backBody)
		}
		wantJSON, _ := json.Marshal(want)
		gotJSON, _ := json.Marshal(got)
		if string(wantJSON) != string(gotJSON) {
			rt.Fatalf("round trip changed the request\noriginal: %s\ngemini:   %s\nback:     %s", wantJSON, geminiBody, gotJSON)
		}
	})
}
