// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

var crossFormatSampleRequests = map[string]string{
	vertexAnthropicMessagesEndpointID:            `{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	vertexOpenAIChatEndpointID:                   `{"model":"gpt-4o","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	geminiVertexGenerateContentEndpointID:        `{"contents":[{"role":"user","parts":[{"text":"ping-cross-format"}]}]}`,
	geminiVertexExpressGenerateContentEndpointID: `{"contents":[{"role":"user","parts":[{"text":"ping-cross-format"}]}]}`,
	xaiChatEndpointID:                            `{"model":"gpt-4o","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	anthropicMessagesEndpointID:                  `{"model":"sample-model","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	openAIChatEndpointID:                         `{"model":"sample-model","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	openAIResponsesEndpointID:                    `{"model":"sample-model","input":"ping-cross-format"}`,
	geminiGenerateContentEndpoint:                `{"contents":[{"role":"user","parts":[{"text":"ping-cross-format"}]}]}`,
	xaiResponsesEndpointID:                       `{"model":"grok-4","input":"ping-cross-format"}`,
	xaiMessagesEndpointID:                        `{"model":"grok-4","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	deepseekChatEndpointID:                       `{"model":"deepseek-chat","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	deepseekBetaChatEndpointID:                   `{"model":"deepseek-chat","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	moonshotChatEndpointID:                       `{"model":"kimi-k2","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	zhipuChatEndpointID:                          `{"model":"glm-4.6","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	deepseekMessagesEndpointID:                   `{"model":"deepseek-flash","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	moonshotMessagesEndpointID:                   `{"model":"kimi-k3","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	zhipuMessagesEndpointID:                      `{"model":"glm-5.3","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	zhipuResponsesEndpointID:                     `{"model":"glm-5.3","input":"ping-cross-format"}`,
	minimaxChatEndpointID:                        `{"model":"MiniMax-M3.1-Flash","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	minimaxChatV2EndpointID:                      `{"model":"MiniMax-M3.1-Flash","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	minimaxMessagesEndpointID:                    `{"model":"MiniMax-M3.1-Flash","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	qianfanChatEndpointID:                        `{"model":"ernie-4.5-8k-preview","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	azureChatEndpointID:                          `{"model":"gpt-4o","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	azureDatedChatEndpointID:                     `{"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	azureResponsesEndpointID:                     `{"model":"gpt-4o","input":"ping-cross-format"}`,
	azureDatedResponsesEndpointID:                `{"model":"gpt-4o","input":"ping-cross-format"}`,
	azureInferenceChatEndpointID:                 `{"model":"gpt-4o","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	dashscopeChatEndpointID:                      `{"model":"qwen-plus","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	dashscopeResponsesEndpointID:                 `{"model":"qwen-plus","input":"ping-cross-format"}`,
	dashscopeMessagesEndpointID:                  `{"model":"qwen-plus","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	arkChatEndpointID:                            `{"model":"doubao-seed-2-0-pro-260215","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	arkResponsesEndpointID:                       `{"model":"doubao-seed-2-0-pro-260215","input":"ping-cross-format"}`,
	arkMessagesEndpointID:                        `{"model":"doubao-seed-2-0-pro-260215","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	hunyuanChatEndpointID:                        `{"model":"hunyuan-turbos-latest","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	hunyuanMessagesEndpointID:                    `{"model":"hunyuan-2.0-instruct-20251111","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	tokenhubChatEndpointID:                       `{"model":"hy3","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	tokenhubResponsesEndpointID:                  `{"model":"hy3","input":"ping-cross-format"}`,
	tokenhubMessagesEndpointID:                   `{"model":"hy3","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	siliconflowChatEndpointID:                    `{"model":"Qwen/Qwen3-8B","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	siliconflowMessagesEndpointID:                `{"model":"Qwen/Qwen3-8B","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	infiniaiChatEndpointID:                       `{"model":"qwen3-8b","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	infiniaiMessagesEndpointID:                   `{"model":"qwen3-8b","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	modelscopeChatEndpointID:                     `{"model":"Qwen/Qwen3.5-35B-A3B","messages":[{"role":"user","content":"ping-cross-format"}]}`,
	modelscopeMessagesEndpointID:                 `{"model":"Qwen/Qwen3.5-35B-A3B","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	ppioChatEndpointID:                           `{"model":"deepseek/deepseek-v4","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
	ppioResponsesEndpointID:                      `{"model":"deepseek/deepseek-v4","input":"ping-cross-format"}`,
	ppioMessagesEndpointID:                       `{"model":"deepseek/deepseek-v4","max_tokens":64,"messages":[{"role":"user","content":"ping-cross-format"}]}`,
}

const (
	crossFormatUserText      = "ping-cross-format"
	crossFormatAssistantText = "pong-cross-format"
)

var engineOnlyAdapters = map[string]bool{"google_interactions": true, "bedrock_converse": true, "dashscope_generation": true, "hunyuan_chat": true, "mistral": true, "cohere": true, "ollama": true}

func TestCrossFormatConversionsRoundTripThroughBuiltinAdapters(t *testing.T) {
	t.Parallel()

	conversions := CrossFormatConversions()
	if len(conversions) == 0 {
		t.Fatal("cross-format conversion declaration is empty")
	}
	seen := make(map[CrossFormatConversion]struct{}, len(conversions))
	for _, conversion := range conversions {
		if _, duplicate := seen[conversion]; duplicate {
			t.Fatalf("duplicate cross-format conversion %+v", conversion)
		}
		seen[conversion] = struct{}{}
		t.Run(conversion.InboundCatalogEndpointID+"->"+conversion.OutboundCatalogEndpointID, func(t *testing.T) {
			t.Parallel()
			inbound := resolveCrossFormatEndpoint(t, conversion.InboundCatalogEndpointID)
			outbound := resolveCrossFormatEndpoint(t, conversion.OutboundCatalogEndpointID)
			if inbound.Operation.EndpointType != outbound.Operation.EndpointType {
				t.Fatalf("endpoint types differ: inbound %q outbound %q", inbound.Operation.EndpointType, outbound.Operation.EndpointType)
			}
			if inbound.RequestFormat() == outbound.RequestFormat() {
				t.Fatalf("conversion %+v does not cross request formats (%q)", conversion, inbound.RequestFormat())
			}
			if !inbound.Endpoint.Eligibility.ClientInbound {
				t.Fatalf("inbound endpoint %q is not client-inbound eligible", inbound.Endpoint.Key)
			}
			if engineOnlyAdapters[inbound.Adapter] || engineOnlyAdapters[outbound.Adapter] {
				return
			}
			inboundAdapter := builtinAdapter(t, inbound.Adapter)
			outboundAdapter := builtinAdapter(t, outbound.Adapter)

			assertCrossFormatRequest(t, conversion, inboundAdapter, outboundAdapter)
			assertCrossFormatResponse(t, inboundAdapter, outboundAdapter)
		})
	}
}

func TestCrossFormatConversionsReturnsCopy(t *testing.T) {
	t.Parallel()

	first := CrossFormatConversions()
	first[0] = CrossFormatConversion{}
	if CrossFormatConversions()[0] == (CrossFormatConversion{}) {
		t.Fatal("CrossFormatConversions must return a copy of the declaration")
	}
}

func resolveCrossFormatEndpoint(t *testing.T, endpointID string) catalog.Resolved {
	t.Helper()
	resolved, ok := catalog.ResolveEndpoint(endpointID)
	if !ok {
		t.Fatalf("ResolveEndpoint(%q): not in the endpoint catalog", endpointID)
	}
	return resolved
}

func builtinAdapter(t *testing.T, name string) protocol.Adapter {
	t.Helper()
	adapter, ok := NewAdapter(name)
	if !ok {
		t.Fatalf("builtin adapter %q is not registered", name)
	}
	return adapter
}

func assertCrossFormatRequest(t *testing.T, conversion CrossFormatConversion, inboundAdapter, outboundAdapter protocol.Adapter) {
	t.Helper()
	body, ok := crossFormatSampleRequests[conversion.InboundCatalogEndpointID]
	if !ok {
		t.Fatalf("no sample request for inbound endpoint %q", conversion.InboundCatalogEndpointID)
	}
	decoded, err := inboundAdapter.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("inbound %s DecodeRequest: %v", inboundAdapter.Name(), err)
	}
	decoded.Model = "sample-model"
	encoded, err := outboundAdapter.EncodeRequest(decoded)
	if err != nil {
		t.Fatalf("outbound %s EncodeRequest: %v", outboundAdapter.Name(), err)
	}
	upstream, err := outboundAdapter.DecodeRequest(encoded, http.Header{})
	if err != nil {
		t.Fatalf("outbound %s DecodeRequest of recomposed body: %v body=%s", outboundAdapter.Name(), err, encoded)
	}
	if got := messagesText(upstream.Messages, canonical.RoleUser); !strings.Contains(got, crossFormatUserText) {
		t.Fatalf("recomposed %s request lost user text: got %q body=%s", outboundAdapter.Name(), got, encoded)
	}
}

func assertCrossFormatResponse(t *testing.T, inboundAdapter, outboundAdapter protocol.Adapter) {
	t.Helper()
	upstreamBody, err := outboundAdapter.EncodeResponse(&canonical.Response{
		ID:         "resp-cross-format",
		Model:      "sample-model",
		StopReason: canonical.StopReasonEnd,
		Choices: []canonical.Choice{{Message: canonical.Message{
			Role:    canonical.RoleAssistant,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: crossFormatAssistantText}},
		}}},
		Usage: canonical.Usage{InputTokens: 3, OutputTokens: 2},
	})
	if err != nil {
		t.Fatalf("outbound %s EncodeResponse: %v", outboundAdapter.Name(), err)
	}
	upstream, err := outboundAdapter.DecodeResponse(upstreamBody, http.Header{})
	if err != nil {
		t.Fatalf("outbound %s DecodeResponse: %v body=%s", outboundAdapter.Name(), err, upstreamBody)
	}
	clientBody, err := inboundAdapter.EncodeResponse(upstream)
	if err != nil {
		t.Fatalf("inbound %s EncodeResponse: %v", inboundAdapter.Name(), err)
	}
	client, err := inboundAdapter.DecodeResponse(clientBody, http.Header{})
	if err != nil {
		t.Fatalf("inbound %s DecodeResponse: %v body=%s", inboundAdapter.Name(), err, clientBody)
	}
	var text strings.Builder
	for _, choice := range client.Choices {
		text.WriteString(messagesText([]canonical.Message{choice.Message}, canonical.RoleAssistant))
	}
	if !strings.Contains(text.String(), crossFormatAssistantText) {
		t.Fatalf("client %s response lost assistant text: got %q body=%s", inboundAdapter.Name(), text.String(), clientBody)
	}
}

func messagesText(messages []canonical.Message, role canonical.Role) string {
	var out strings.Builder
	for _, message := range messages {
		if message.Role != role {
			continue
		}
		for _, block := range message.Content {
			if block.Type == canonical.ContentTypeText {
				out.WriteString(block.Text)
			}
		}
	}
	return out.String()
}
