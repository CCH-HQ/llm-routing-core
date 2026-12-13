// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var (
	anthropicCountMembers  = map[string]bool{"cache_control": true, "messages": true, "model": true, "output_config": true, "system": true, "thinking": true, "tool_choice": true, "tools": true}
	anthropicToolName      = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
	anthropicServerToolish = regexp.MustCompile(`^(web_search|web_fetch|code_execution|tool_search_tool)`)
)

type geminiCountDraw struct {
	body      string
	fileURI   bool
	hosted    int
	functions int
}

func drawGeminiCountRequest(rt *rapid.T, allowFileData bool) geminiCountDraw {
	var out geminiCountDraw
	inner := map[string]any{"model": tokenCountGeminiModelRef}
	if rapid.Bool().Draw(rt, "system") {
		inner["systemInstruction"] = map[string]any{"parts": []any{map[string]any{"text": drawTokenCountText(rt, "system_text")}}}
	}
	var tools []any
	out.functions = rapid.IntRange(0, len(tokenCountToolNames)).Draw(rt, "functions")
	if out.functions > 0 {
		var declarations []any
		for i, name := range tokenCountToolNames[:out.functions] {
			declaration := map[string]any{"name": name}
			if rapid.Bool().Draw(rt, fmt.Sprintf("fn%d_schema", i)) {
				declaration["parametersJsonSchema"] = map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}}
			}
			declarations = append(declarations, declaration)
		}
		tools = append(tools, map[string]any{"functionDeclarations": declarations})
	}
	for _, hosted := range []string{"googleSearch", "codeExecution", "urlContext"} {
		if rapid.Bool().Draw(rt, hosted) {
			out.hosted++
			tools = append(tools, map[string]any{hosted: map[string]any{}})
		}
	}
	if len(tools) > 0 {
		inner["tools"] = tools
	}
	if rapid.Bool().Draw(rt, "thinking") {
		budget := rapid.SampledFrom([]int{-1, 0, 1, 512, 1023, 1024, 8000}).Draw(rt, "budget")
		inner["generationConfig"] = map[string]any{"thinkingConfig": map[string]any{"thinkingBudget": budget}}
	}
	var contents []any
	turns := rapid.IntRange(1, 3).Draw(rt, "turns")
	for turn := range turns {
		label := fmt.Sprintf("turn%d", turn)
		parts := []any{map[string]any{"text": drawTokenCountText(rt, label+"_user")}}
		if rapid.Bool().Draw(rt, label+"_image") {
			parts = append(parts, map[string]any{"inlineData": map[string]any{"mimeType": "image/png", "data": tokenCountSamplePNG}})
		}
		if allowFileData && rapid.Bool().Draw(rt, label+"_file") {
			out.fileURI = true
			parts = append(parts, map[string]any{"fileData": map[string]any{
				"mimeType": rapid.SampledFrom([]string{"image/png", "application/pdf"}).Draw(rt, label+"_file_type"),
				"fileUri":  "https://example.com/catalogue/teapot-" + label,
			}})
		}
		contents = append(contents, map[string]any{"role": "user", "parts": parts})
		if turn < turns-1 {
			contents = append(contents, map[string]any{"role": "model", "parts": []any{map[string]any{"text": drawTokenCountText(rt, label+"_model")}}})
		}
	}
	inner["contents"] = contents
	body, _ := json.Marshal(map[string]any{"generateContentRequest": inner})
	out.body = string(body)
	return out
}

func TestPropertyTokenCountAnthropicUpstreamBody(t *testing.T) {
	inbound, outbound := builtinAdapter(t, tokenCountGeminiName), builtinAdapter(t, tokenCountAnthropicName)
	rapid.Check(t, func(rt *rapid.T) {
		draw := drawGeminiCountRequest(rt, false)
		body, req, err := convertTokenCountRequest(inbound, outbound, tokenCountClaudeModel, draw.body)
		if err != nil {
			rt.Fatalf("convert %s: %v", draw.body, err)
		}
		root := gjson.ParseBytes(body)
		root.ForEach(func(key, _ gjson.Result) bool {
			if !anthropicCountMembers[key.Str] {
				rt.Fatalf("CountMessageTokensParams has no member %q: %s", key.Str, body)
			}
			return true
		})
		if root.Get("model").Str != tokenCountClaudeModel || len(root.Get("messages").Array()) == 0 {
			rt.Fatalf("model and messages are required: %s", body)
		}
		for _, message := range root.Get("messages").Array() {
			if role := message.Get("role").Str; role != "user" && role != "assistant" {
				rt.Fatalf("message role %q: %s", role, body)
			}
			for _, block := range message.Get("content").Array() {
				if blockType := block.Get("type").Str; (blockType == "image" || blockType == "document") && block.Get("source.type").Str != "base64" {
					rt.Fatalf("%s block with a %s source: %s", blockType, block.Get("source.type").Str, body)
				}
			}
		}
		custom := 0
		for _, tool := range root.Get("tools").Array() {
			if toolType := tool.Get("type").Str; toolType != "" && toolType != "custom" {
				if anthropicServerToolish.MatchString(toolType) {
					rt.Fatalf("server tool %q in a count_tokens request: %s", toolType, body)
				}
				continue
			}
			custom++
			if !anthropicToolName.MatchString(tool.Get("name").Str) || tool.Get("input_schema.type").Str != "object" {
				rt.Fatalf("custom tool breaks the Tool schema: %s", tool.Raw)
			}
		}
		if custom != draw.functions {
			rt.Fatalf("%d function declarations became %d custom tools: %s", draw.functions, custom, body)
		}
		if budget := root.Get("thinking.budget_tokens"); budget.Exists() && budget.Int() < 1024 {
			rt.Fatalf("thinking.budget_tokens %d is below the minimum: %s", budget.Int(), body)
		}

		dropped := 0
		for _, audit := range req.FieldAudit {
			if audit.Kind == canonical.FieldAuditKindLossy && strings.HasPrefix(audit.WirePath, "$.tools") {
				dropped++
			}
		}
		if dropped != draw.hosted {
			rt.Fatalf("%d hosted tools, %d lossy audits, body %s", draw.hosted, dropped, body)
		}
	})
}

func TestPropertyTokenCountAnthropicRefusesURLMedia(t *testing.T) {
	inbound, outbound := builtinAdapter(t, tokenCountGeminiName), builtinAdapter(t, tokenCountAnthropicName)
	rapid.Check(t, func(rt *rapid.T) {
		draw := drawGeminiCountRequest(rt, true)
		_, _, err := convertTokenCountRequest(inbound, outbound, tokenCountClaudeModel, draw.body)
		var unsupported *structure.UnsupportedError
		switch {
		case draw.fileURI && !errors.As(err, &unsupported):
			rt.Fatalf("fileData must be refused, got %v for %s", err, draw.body)
		case !draw.fileURI && err != nil:
			rt.Fatalf("convert %s: %v", draw.body, err)
		}
	})
}

func TestPropertyTokenCountResponseCarriesUpstreamCount(t *testing.T) {
	anthropicAdapter, geminiAdapter := builtinAdapter(t, tokenCountAnthropicName), builtinAdapter(t, tokenCountGeminiName)
	rapid.Check(t, func(rt *rapid.T) {
		count := rapid.Int64Range(1, 2_000_000).Draw(rt, "count")
		if rapid.Bool().Draw(rt, "anthropic_upstream") {
			client, _, err := convertTokenCountResponse(anthropicAdapter, geminiAdapter, fmt.Sprintf(`{"input_tokens":%d}`, count))
			if err != nil {
				rt.Fatal(err)
			}
			root := gjson.ParseBytes(client)
			if root.Get("totalTokens").Int() != count || root.Get("totalTokens").Type != gjson.Number || root.Get("input_tokens").Exists() || root.Get("cachedContentTokenCount").Exists() {
				rt.Fatalf("gemini client body = %s, want totalTokens %d only", client, count)
			}
			return
		}
		cached := rapid.Int64Range(0, count).Draw(rt, "cached")
		upstream := map[string]any{"totalTokens": count}
		wantAudits := 0
		if cached > 0 {
			upstream["cachedContentTokenCount"] = cached
			wantAudits++
		}
		if rapid.Bool().Draw(rt, "details") {
			upstream["promptTokensDetails"] = []any{map[string]any{"modality": "TEXT", "tokenCount": count}}
			wantAudits++
		}
		body, _ := json.Marshal(upstream)
		client, resp, err := convertTokenCountResponse(geminiAdapter, anthropicAdapter, string(body))
		if err != nil {
			rt.Fatal(err)
		}
		if string(client) != fmt.Sprintf(`{"input_tokens":%d}`, count) {
			rt.Fatalf("anthropic client body = %s, want only input_tokens %d", client, count)
		}
		audits := 0
		for _, audit := range resp.FieldAudit {
			if audit.Kind == canonical.FieldAuditKindLossy {
				audits++
			}
		}
		if audits != wantAudits {
			rt.Fatalf("%d lossy audits for %s, want %d", audits, body, wantAudits)
		}
	})
}
