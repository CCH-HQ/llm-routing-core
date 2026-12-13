package gemini

import (
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

var geminiHostedToolViewBodies = []string{
	`{"tools":[{"urlContext":{}}]}`,
	`{"tools":[{"urlContext":{"x":1}}]}`,
	`{"tools":[{"urlContext":null}]}`,
	`{"tools":[{"urlContext":"x"}]}`,
	`{"tools":[{"urlContext":[]}]}`,
	`{"tools":[{"url_context":{}}]}`,
	`{"tools":[{"url_context":1}]}`,
	`{"tools":[{"urlContext":null,"url_context":{}}]}`,
	`{"tools":[{"google_search":{}}]}`,
	`{"tools":[{"google_search":"x"}]}`,
	`{"tools":[{"google_search":{"exclude_domains":["a.example"]}}]}`,
	`{"tools":[{"google_search":{"exclude_domains":1}}]}`,
	`{"tools":[{"googleSearch":{"exclude_domains":[1]}}]}`,
	`{"tools":[{"googleSearch":{"excludeDomains":[],"exclude_domains":["b.example"]}}]}`,
	`{"tools":[{"googleSearch":{"excludeDomains":["a.example"],"exclude_domains":["b.example"]}}]}`,
	`{"tools":[{"googleSearch":{"blockingConfidence":" ","blocking_confidence":"BLOCK_LOW"}}]}`,
	`{"tools":[{"googleSearch":{"blocking_confidence":2}}]}`,
	`{"tools":[{"googleSearch":{"searchTypes":{},"search_types":{"webSearch":{}}}}]}`,
	`{"tools":[{"googleSearch":{"search_types":{"webSearch":{}},"time_range_filter":{"startTime":"x"}}}]}`,
	`{"tools":[{"googleSearch":{"time_range_filter":[]}}]}`,
	`{"tools":[{"googleSearch":null,"google_search":{"exclude_domains":["c.example"]}}]}`,
	`{"tools":[{"googleSearch":{},"google_search":{"exclude_domains":["c.example"]}}]}`,
	`{"tools":[{"google_search_retrieval":{}}]}`,
	`{"tools":[{"google_search_retrieval":"x"}]}`,
	`{"tools":[{"function_declarations":[{"name":"f"}]}]}`,
	`{"tools":[{"function_declarations":[{"name":1}]}]}`,
	`{"tools":[{"function_declarations":{}}]}`,
	`{"tools":[{"functionDeclarations":[],"function_declarations":[{"name":"f","description":"d"}]}]}`,
	`{"tools":[{"functionDeclarations":[{"name":"camel"}],"function_declarations":[{"name":"snake"}]}]}`,
	`{"tools":[{"googleSearch":{},"urlContext":{},"functionDeclarations":[{"name":"f"}]}]}`,
	`{"tool_config":{"function_calling_config":{"mode":"ANY"}}}`,
	`{"tool_config":{"functionCallingConfig":{"mode":"NONE"}}}`,
	`{"tool_config":"x"}`,
	`{"tool_config":{"function_calling_config":"x"}}`,
	`{"tool_config":{"function_calling_config":{"mode":1}}}`,
	`{"toolConfig":{"function_calling_config":{"mode":"ANY"}}}`,
	`{"toolConfig":{"functionCallingConfig":null,"function_calling_config":{"mode":"AUTO"}}}`,
	`{"toolConfig":{},"tool_config":{"functionCallingConfig":{"mode":"ANY"}}}`,
	`{"toolConfig":null,"tool_config":{"functionCallingConfig":{"mode":"ANY"}}}`,
}

func TestRequestViewHostedToolKeysMatchDecode(t *testing.T) {
	adapter := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.5-pro:generateContent")
	for _, body := range geminiHostedToolViewBodies {
		if diff := protocoltest.CompareRequestView(adapter, []byte(body), headers, geminiViewOptions); diff != "" {
			t.Error(diff)
		}
	}
}
