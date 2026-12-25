// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

var operationContentSamples = map[string]struct{ request, response string }{
	openAIDecisionsEndpointID: {
		request:  `{"model":"sample-model","input":"hello","questions":[{"type":"predicate","name":"greeting","instructions":"a greeting?"}]}`,
		response: `{"model":"sample-model","answers":[{"type":"predicate","name":"greeting","probability":0.9}],"usage":{"input_tokens":7,"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":0},"output_tokens":1,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":8}}`,
	},
	typeSafeSystemOneEndpointID: {
		request:  `{"model":"sample-model","state":"hello","questions":{"greeting":{"type":"noul","instructions":"a greeting?"}}}`,
		response: `{"model":"sample-model","answers":{"greeting":{"type":"noul","noul":0.9}},"usage":{"input_tokens":7,"output_tokens":1}}`,
	},
	dashScopeSystemOneEndpointID: {

		request:  `{"model":"sample-model","state":"hello","questions":{"greeting":{"type":"noul","instructions":"a greeting?"}}}`,
		response: `{"model":"sample-model","request_id":"c3948b1d","answers":{"greeting":{"type":"noul","noul":0.9}},"usage":{"input_tokens":7},"latency_ms":52.9}`,
	},
	googleDecisionsEndpointID: {

		request:  `{"model":"sample-model","input":"hello","questions":{"greeting":{"type":"noul","instructions":"a greeting?"}}}`,
		response: `{"answers":{"greeting":{"type":"noul","noul":0.9,"confidence":0.9}},"usage":{"total_input_tokens":7,"input_tokens_by_modality":[{"modality":"text","tokens":7}],"total_output_tokens":0,"total_tokens":7}}`,
	},
	cloudflareClefEndpointID: {
		request:  `{"state":"hello","questions":{"greeting":{"type":"noul","instructions":"a greeting?"}}}`,
		response: `{"result":{"model":"clef","answers":{"greeting":{"type":"noul","noul":0.9}},"usage":{"input_tokens":7,"output_tokens":0}},"success":true,"errors":[],"messages":[]}`,
	},
	openAIModerationEndpointID: {
		request:  `{"model":"sample-model","input":"hello"}`,
		response: `{"id":"modr-1","model":"sample-model","results":[{"flagged":true,"categories":{"violence":true},"category_scores":{"violence":0.9}}]}`,
	},
	mistralModerationEndpointID: {
		request:  `{"model":"sample-model","input":"hello"}`,
		response: `{"id":"m-1","model":"sample-model","results":[{"categories":{"violence_and_threats":true},"category_scores":{"violence_and_threats":0.9}}]}`,
	},
	mistralChatModerationEndpointID: {

		request:  `{"model":"sample-model","input":[{"role":"user","content":"hello"}]}`,
		response: `{"id":"m-2","model":"sample-model","results":[{"categories":{"violence_and_threats":true},"category_scores":{"violence_and_threats":0.9}}]}`,
	},
	azureContentSafetyModerationEndpointID: {
		request:  `{"text":"hello","categories":["Hate","SelfHarm","Sexual","Violence"]}`,
		response: `{"blocklistsMatch":[],"categoriesAnalysis":[{"category":"Hate","severity":0},{"category":"SelfHarm","severity":0},{"category":"Sexual","severity":0},{"category":"Violence","severity":4}]}`,
	},
	googleModelArmorEndpointID: {
		request:  `{"userPromptData":{"text":"hello"}}`,
		response: `{"sanitizationResult":{"filterMatchState":"MATCH_FOUND","invocationResult":"SUCCESS","filterResults":{"rai":{"raiFilterResult":{"executionState":"EXECUTION_SUCCESS","matchState":"MATCH_FOUND","raiFilterTypeResults":{"dangerous":{"matchState":"MATCH_FOUND","confidenceLevel":"HIGH"}}}}}}}`,
	},
	anthropicTokenCountEndpointID: {
		request:  `{"model":"sample-model","system":"be brief","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]},{"role":"assistant","content":[{"type":"text","text":"hi"}]}],"tools":[{"name":"lookup","description":"Look up item","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}]}`,
		response: `{"input_tokens":42}`,
	},
	gnfziqdAnthropicTokenCountID: {
		request:  `{"model":"sample-model","system":"be brief","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]},{"role":"assistant","content":[{"type":"text","text":"hi"}]}],"tools":[{"name":"lookup","description":"Look up item","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}]}`,
		response: `{"input_tokens":42}`,
	},
	gnfziqdAnthropicTokenCountSigV4: {
		request:  `{"model":"sample-model","system":"be brief","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]},{"role":"assistant","content":[{"type":"text","text":"hi"}]}],"tools":[{"name":"lookup","description":"Look up item","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}]}`,
		response: `{"input_tokens":42}`,
	},
	bedrockTokenCountEndpointID: {
		request:  `{"input":{"converse":{"messages":[{"role":"user","content":[{"text":"hello"}]},{"role":"assistant","content":[{"text":"hi"}]}],"system":[{"text":"be brief"}],"toolConfig":{"tools":[{"toolSpec":{"name":"lookup","description":"Look up item","inputSchema":{"json":{"type":"object","properties":{"q":{"type":"string"}}}}}}]}}}}`,
		response: `{"inputTokens":42}`,
	},
	bedrockTokenCountSigV4EndpointID: {
		request:  `{"input":{"converse":{"messages":[{"role":"user","content":[{"text":"hello"}]},{"role":"assistant","content":[{"text":"hi"}]}],"system":[{"text":"be brief"}],"toolConfig":{"tools":[{"toolSpec":{"name":"lookup","description":"Look up item","inputSchema":{"json":{"type":"object","properties":{"q":{"type":"string"}}}}}}]}}}}`,
		response: `{"inputTokens":42}`,
	},
	arkTokenCountEndpointID: {
		request:  `{"model":"sample-model","system":"be brief","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]},{"role":"assistant","content":[{"type":"text","text":"hi"}]}],"tools":[{"name":"lookup","description":"Look up item","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}]}`,
		response: `{"input_tokens":42}`,
	},
	googleTokenCountEndpointID: {

		request:  `{"generateContentRequest":{"model":"models/sample-model","systemInstruction":{"role":"user","parts":[{"text":"be brief"}]},"contents":[{"role":"user","parts":[{"text":"hello"}]},{"role":"model","parts":[{"text":"hi"}]}],"tools":[{"functionDeclarations":[{"name":"lookup","description":"Look up item","parametersJsonSchema":{"type":"object","properties":{"q":{"type":"string"}}}}]}]}}`,
		response: `{"totalTokens":42,"cachedContentTokenCount":8}`,
	},
	googleVertexTokenCountEndpointID: {
		request:  `{"contents":[{"role":"user","parts":[{"text":"hello"}]},{"role":"model","parts":[{"text":"hi"}]}],"systemInstruction":{"role":"user","parts":[{"text":"be brief"}]},"tools":[{"functionDeclarations":[{"name":"lookup","description":"Look up item","parametersJsonSchema":{"type":"object","properties":{"q":{"type":"string"}}}}]}]}`,
		response: `{"totalTokens":42,"totalBillableCharacters":20}`,
	},
	googleVertexExpressTokenCountEndpointID: {
		request:  `{"contents":[{"role":"user","parts":[{"text":"hello"}]},{"role":"model","parts":[{"text":"hi"}]}],"systemInstruction":{"role":"user","parts":[{"text":"be brief"}]},"tools":[{"functionDeclarations":[{"name":"lookup","description":"Look up item","parametersJsonSchema":{"type":"object","properties":{"q":{"type":"string"}}}}]}]}`,
		response: `{"totalTokens":42,"totalBillableCharacters":20}`,
	},
	azureAnthropicTokenCountEndpointID: {
		request:  `{"model":"sample-model","system":"be brief","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]},{"role":"assistant","content":[{"type":"text","text":"hi"}]}],"tools":[{"name":"lookup","description":"Look up item","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}]}`,
		response: `{"input_tokens":42}`,
	},
	googleVertexAnthropicTokenCountEndpointID: {
		request:  `{"anthropic_version":"vertex-2023-10-16","model":"sample-model","system":"be brief","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]},{"role":"assistant","content":[{"type":"text","text":"hi"}]}],"tools":[{"name":"lookup","description":"Look up item","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}]}`,
		response: `{"input_tokens":42}`,
	},
}

func TestOperationContentConversionsRoundTripThroughBuiltinAdapters(t *testing.T) {
	t.Parallel()
	conversions := OperationContentConversions()
	if len(conversions) == 0 {
		t.Fatal("operation content conversion declaration is empty")
	}
	seen := map[CrossFormatConversion]struct{}{}
	for _, conversion := range conversions {
		if _, duplicate := seen[conversion]; duplicate {
			t.Fatalf("duplicate conversion %+v", conversion)
		}
		seen[conversion] = struct{}{}
		t.Run(conversion.InboundCatalogEndpointID+"->"+conversion.OutboundCatalogEndpointID, func(t *testing.T) {
			t.Parallel()
			inbound := resolveCrossFormatEndpoint(t, conversion.InboundCatalogEndpointID)
			outbound := resolveCrossFormatEndpoint(t, conversion.OutboundCatalogEndpointID)
			if inbound.Operation.ID != outbound.Operation.ID {
				t.Fatalf("operations differ: inbound %q outbound %q", inbound.Operation.ID, outbound.Operation.ID)
			}
			if inbound.RequestFormat() == outbound.RequestFormat() &&
				(inbound.Endpoint.Codec == "" || inbound.Endpoint.Codec == outbound.Endpoint.Codec) {
				t.Fatalf("conversion %+v crosses neither request formats (%q) nor codecs (%q)", conversion, inbound.RequestFormat(), inbound.Endpoint.Codec)
			}
			if !inbound.Endpoint.Eligibility.ClientInbound || !outbound.Endpoint.Eligibility.ProviderOutbound {
				t.Fatalf("conversion %+v needs a client-inbound endpoint and a provider-outbound endpoint", conversion)
			}
			inboundAdapter, err := protocol.BindEndpoint(builtinAdapter(t, inbound.Adapter), inbound.Endpoint.Key)
			require.NoError(t, err)
			outboundAdapter, err := protocol.BindEndpoint(builtinAdapter(t, outbound.Adapter), outbound.Endpoint.Key)
			require.NoError(t, err)
			operation := inbound.Operation.ID

			req := &canonical.Request{Model: "sample-model", OperationID: operation}
			content, ok := inboundAdapter.(protocol.OperationRequestContent)
			if !ok {
				t.Fatalf("inbound %s does not decode operation request content", inboundAdapter.Name())
			}
			handled, err := content.DecodeOperationRequestContent(operation, []byte(operationContentSamples[conversion.InboundCatalogEndpointID].request), req)
			if err != nil || !handled {
				t.Fatalf("inbound %s DecodeOperationRequestContent: handled=%v err=%v", inboundAdapter.Name(), handled, err)
			}
			encoded, err := outboundAdapter.EncodeRequest(req)
			if err != nil {
				t.Fatalf("outbound %s EncodeRequest: %v", outboundAdapter.Name(), err)
			}
			require.JSONEq(t, operationContentSamples[conversion.OutboundCatalogEndpointID].request, string(encoded))

			resp, err := protocol.DecodeResponseFor(outboundAdapter, operation, []byte(operationContentSamples[conversion.OutboundCatalogEndpointID].response), nil)
			if err != nil {
				t.Fatalf("outbound %s DecodeOperationResponse: %v", outboundAdapter.Name(), err)
			}
			if resp.Evaluation != nil {
				resp.Evaluation.Request = req.Evaluation
			}
			clientBody, err := inboundAdapter.EncodeResponse(resp)
			if err != nil {
				t.Fatalf("inbound %s EncodeResponse: %v", inboundAdapter.Name(), err)
			}
			client := gjson.ParseBytes(clientBody)
			switch conversion.InboundCatalogEndpointID {
			case openAIDecisionsEndpointID:
				if client.Get("answers.0.type").Str != "predicate" || client.Get("answers.0.probability").Num != 0.9 || client.Get("answers.0.name").Str != "greeting" {
					t.Fatalf("client body = %s", clientBody)
				}
			case typeSafeSystemOneEndpointID, dashScopeSystemOneEndpointID:
				if client.Get("answers.greeting.type").Str != "noul" || client.Get("answers.greeting.noul").Num != 0.9 {
					t.Fatalf("client body = %s", clientBody)
				}
			case googleDecisionsEndpointID:

				if client.Get("answers.greeting.type").Str != "noul" || client.Get("answers.greeting.noul").Num != 0.9 || client.Get("answers.greeting.confidence").Num != 0.9 {
					t.Fatalf("client body = %s", clientBody)
				}
			case cloudflareClefEndpointID:
				if !client.Get("success").Bool() || client.Get("result.answers.greeting.type").Str != "noul" || client.Get("result.answers.greeting.noul").Num != 0.9 {
					t.Fatalf("client body = %s", clientBody)
				}
			case openAIModerationEndpointID:
				if conversion.OutboundCatalogEndpointID == googleModelArmorEndpointID {
					if !client.Get("results.0.flagged").Bool() || !client.Get("results.0.categories.illicit").Bool() {
						t.Fatalf("client body = %s", clientBody)
					}
				} else {
					wantSourceCat := `results.0.categories.violence_and_threats`
					if conversion.OutboundCatalogEndpointID == azureContentSafetyModerationEndpointID {
						wantSourceCat = `results.0.categories.Violence`
					}
					if !client.Get("results.0.flagged").Bool() || !client.Get(wantSourceCat).Bool() || !client.Get("results.0.categories.violence").Bool() {
						t.Fatalf("client body = %s", clientBody)
					}
				}
			case mistralModerationEndpointID, mistralChatModerationEndpointID:
				if conversion.OutboundCatalogEndpointID == googleModelArmorEndpointID {
					if client.Get("results.0.flagged").Exists() || !client.Get("results.0.categories.dangerous").Bool() {
						t.Fatalf("client body = %s", clientBody)
					}
				} else if client.Get("results.0.flagged").Exists() || !client.Get("results.0.categories.violence_and_threats").Bool() {
					t.Fatalf("client body = %s", clientBody)
				}
			case googleModelArmorEndpointID:
				if client.Get("sanitizationResult.filterMatchState").Str != "MATCH_FOUND" {
					t.Fatalf("client body = %s", clientBody)
				}
			case azureContentSafetyModerationEndpointID:
				if client.Get(`categoriesAnalysis.#(category=="Violence").severity`).Int() < 2 {
					t.Fatalf("client body = %s", clientBody)
				}
			case anthropicTokenCountEndpointID:
				if client.Get("input_tokens").Int() != 42 || client.Get("totalTokens").Exists() {
					t.Fatalf("client body = %s", clientBody)
				}
			case googleTokenCountEndpointID:
				if client.Get("totalTokens").Int() != 42 || client.Get("input_tokens").Exists() {
					t.Fatalf("client body = %s", clientBody)
				}
			}
		})
	}
}
