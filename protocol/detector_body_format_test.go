package protocol

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/catalog/fields"
	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

const (
	chatCreateID      = "openai.conversation.chat_completions.create"
	anthropicCreateID = "anthropic.conversation.anthropic_messages.create"
	responsesCreateID = "openai.conversation.responses.create"
	geminiCreateID    = "google.conversation.gemini_generate_content.create"
)

func TestDetectRequestMatchesTheBodyFormat(t *testing.T) {
	registry := NewRegistry()
	anthropicHeaders := http.Header{"Anthropic-Version": []string{"2023-06-01"}}
	anthropicBetaHeaders := http.Header{"Anthropic-Beta": []string{"mid-conversation-system-2026-04-07"}}
	cases := []struct {
		name    string
		path    string
		headers http.Header
		body    string

		wantEndpoint string
		wantFormat   string
		wantEvidence string
	}{

		{
			name:         "chat body with a system message on the messages path",
			path:         "/v1/messages",
			body:         `{"model":"gpt-4o","messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}]}`,
			wantEndpoint: chatCreateID, wantFormat: bodyFormatChat, wantEvidence: "messages[].role=system",
		},
		{
			name:         "chat body with a chat-only parameter on the messages path",
			path:         "/v1/messages",
			body:         `{"model":"gpt-4o","max_tokens":64,"response_format":{"type":"json_object"},"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: chatCreateID, wantFormat: bodyFormatChat, wantEvidence: "response_format",
		},
		{
			name:         "chat body with function tools on the messages path",
			path:         "/v1/messages",
			body:         `{"model":"gpt-4o","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"f","parameters":{}}}]}`,
			wantEndpoint: chatCreateID, wantFormat: bodyFormatChat, wantEvidence: "tools[0].function",
		},
		{
			name:         "chat body with tool results on the messages path",
			path:         "/v1/messages",
			body:         `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"},{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"ok"}]}`,
			wantEndpoint: chatCreateID, wantFormat: bodyFormatChat, wantEvidence: "messages[].tool_calls",
		},
		{
			name:         "body valid in both formats stays on the messages path",
			path:         "/v1/messages",
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: anthropicCreateID,
		},
		{
			name:         "body without max_tokens and without chat evidence stays on the messages path",
			path:         "/v1/messages",
			body:         `{"model":"claude-sonnet-4","messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`,
			wantEndpoint: anthropicCreateID,
		},
		{
			name:         "anthropic-version header keeps the messages path",
			path:         "/v1/messages",
			headers:      anthropicHeaders,
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"messages":[{"role":"system","content":"mid-conversation"},{"role":"user","content":"hi"}]}`,
			wantEndpoint: anthropicCreateID,
		},
		{

			name:         "anthropic-beta header keeps the messages path",
			path:         "/v1/messages",
			headers:      anthropicBetaHeaders,
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"messages":[{"role":"system","content":"mid-conversation"},{"role":"user","content":"hi"}]}`,
			wantEndpoint: anthropicCreateID,
		},
		{
			name:         "anthropic top-level field keeps the messages path",
			path:         "/v1/messages",
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"system":"be brief","stop":["x"],"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: anthropicCreateID,
		},
		{
			name:         "anthropic tools and tool blocks keep the messages path",
			path:         "/v1/messages",
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"tools":[{"name":"f","input_schema":{"type":"object"}}],"tool_choice":{"type":"auto"},"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"f","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}]}`,
			wantEndpoint: anthropicCreateID,
		},
		{
			name:         "evidence of both formats keeps the messages path",
			path:         "/v1/messages",
			body:         `{"model":"m","max_tokens":64,"messages":[{"role":"system","content":"s"},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}]}`,
			wantEndpoint: anthropicCreateID,
		},
		{
			name:         "responses body on the messages path",
			path:         "/v1/messages",
			headers:      anthropicHeaders,
			body:         `{"model":"gpt-5","instructions":"be brief","input":[{"type":"message","role":"user","content":"hi"}]}`,
			wantEndpoint: responsesCreateID, wantFormat: bodyFormatResponses, wantEvidence: "instructions",
		},

		{
			name:         "anthropic body with a top-level system on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"system":"be brief","messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: anthropicCreateID, wantFormat: bodyFormatAnthropic, wantEvidence: "system",
		},
		{
			name:         "anthropic body with anthropic tools on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"tools":[{"name":"f","description":"d","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: anthropicCreateID, wantFormat: bodyFormatAnthropic, wantEvidence: "tools[0].input_schema",
		},
		{
			name:         "anthropic body with a dated server tool on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"tools":[{"type":"web_search_20250305","name":"web_search"}],"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: anthropicCreateID, wantFormat: bodyFormatAnthropic, wantEvidence: "tools[0].type",
		},
		{
			name:         "body valid in both formats stays on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"gpt-4o","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "anthropic-version header alone does not move a chat body",
			path:         "/v1/chat/completions",
			headers:      anthropicHeaders,
			body:         `{"model":"gpt-4o","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "top-level system without max_tokens stays on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"gpt-4o","system":"be brief","messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "top-level system next to a chat-only parameter stays on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"gpt-4o","max_tokens":64,"system":"be brief","stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "top-level system next to chat messages stays on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"gpt-4o","max_tokens":64,"system":"be brief","messages":[{"role":"developer","content":"d"},{"role":"user","content":"hi"}]}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "extension fields of compatible upstreams stay on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"glm-4.6","max_tokens":64,"thinking":{"type":"enabled"},"top_k":40,"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "chat tools stay on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"gpt-4o","max_tokens":64,"tool_choice":"auto","tools":[{"type":"function","function":{"name":"f","parameters":{}}}],"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "responses body on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"gpt-5","input":[{"role":"user","content":"hi"}],"stream":true}`,
			wantEndpoint: responsesCreateID, wantFormat: bodyFormatResponses, wantEvidence: "input[0].role",
		},
		{
			name:         "responses body with a reasoning item on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"gpt-5","input":[{"type":"reasoning","id":"rs_1","summary":[]}],"tools":[]}`,
			wantEndpoint: responsesCreateID, wantFormat: bodyFormatResponses, wantEvidence: "input[0].type=reasoning",
		},
		{
			name:         "bare input stays on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"gpt-5","input":"hi"}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "embedding body stays on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"text-embedding-3-small","input":["a","b"],"encoding_format":"float","dimensions":256}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "moderation body stays on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"omni-moderation-latest","input":[{"type":"text","text":"hi"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "speech body stays on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"gpt-4o-mini-tts","input":"hello","voice":"alloy","instructions":"calm"}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "interactions body stays on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"model":"gemini-2.5-pro","input":[{"role":"user","content":"hi"}],"system_instruction":"be brief","instructions":"x"}`,
			wantEndpoint: chatCreateID,
		},
		{
			name:         "gemini body stays on the chat path",
			path:         "/v1/chat/completions",
			body:         `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			wantEndpoint: chatCreateID,
		},

		{
			name:         "chat body on the responses path",
			path:         "/v1/responses",
			body:         `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: chatCreateID, wantFormat: bodyFormatChat, wantEvidence: "messages",
		},
		{
			name:         "anthropic body on the responses path",
			path:         "/v1/responses",
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"system":[{"type":"text","text":"be brief"}],"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: anthropicCreateID, wantFormat: bodyFormatAnthropic, wantEvidence: "system",
		},
		{
			name:         "anthropic-version header decides a body valid in both formats on the responses path",
			path:         "/v1/responses",
			headers:      anthropicHeaders,
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: anthropicCreateID, wantFormat: bodyFormatAnthropic, wantEvidence: "header:anthropic-version",
		},
		{
			name:         "anthropic-beta header decides a body valid in both formats on the responses path",
			path:         "/v1/responses",
			headers:      anthropicBetaHeaders,
			body:         `{"model":"claude-sonnet-4","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: anthropicCreateID, wantFormat: bodyFormatAnthropic, wantEvidence: "header:anthropic-beta",
		},
		{
			name:         "evidence of both formats stays on the responses path",
			path:         "/v1/responses",
			body:         `{"model":"m","max_tokens":64,"system":"s","stop":["x"],"messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: responsesCreateID,
		},
		{
			name:         "messages next to a responses field stays on the responses path",
			path:         "/v1/responses",
			body:         `{"model":"gpt-5","instructions":"be brief","messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: responsesCreateID,
		},
		{
			name:         "messages next to input stays on the responses path",
			path:         "/v1/responses",
			body:         `{"model":"gpt-5","input":"hi","messages":[{"role":"user","content":"hi"}]}`,
			wantEndpoint: responsesCreateID,
		},
		{
			name:         "responses body stays on the responses path",
			path:         "/v1/responses",
			body:         `{"model":"gpt-5","input":"hi","user":"u1","stream_options":{"include_obfuscation":false}}`,
			wantEndpoint: responsesCreateID,
		},

		{
			name:         "chat body on the generateContent path",
			path:         "/v1beta/models/gemini-2.5-pro:generateContent",
			body:         `{"model":"gpt-4o","messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}]}`,
			wantEndpoint: chatCreateID, wantFormat: bodyFormatChat, wantEvidence: "messages[].role=system",
		},
		{
			name:         "gemini body stays on the generateContent path",
			path:         "/v1beta/models/gemini-2.5-pro:generateContent",
			body:         `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"systemInstruction":{"parts":[{"text":"s"}]}}`,
			wantEndpoint: geminiCreateID,
		},

		{
			name:         "chat body on the embeddings path",
			path:         "/v1/embeddings",
			body:         `{"model":"gpt-4o","messages":[{"role":"system","content":"s"}]}`,
			wantEndpoint: "openai.embedding.create",
		},
		{
			name:         "chat body on the token counting path",
			path:         "/v1/messages/count_tokens",
			body:         `{"model":"gpt-4o","messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}]}`,
			wantEndpoint: "anthropic.token_count.create",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := tc.headers.Clone()
			if headers == nil {
				headers = http.Header{}
			}
			headers.Set("Content-Type", "application/json")
			input := DetectionInput{
				Method:                http.MethodPost,
				Path:                  tc.path,
				Headers:               headers,
				ContentType:           "application/json",
				Body:                  []byte(tc.body),
				GenericIngressAllowed: true,
				MatchBodyFormat:       true,
			}
			result, err := registry.DetectRequest(input)
			if err != nil {
				t.Fatalf("DetectRequest: %v", err)
			}
			if result.CatalogEndpointID != tc.wantEndpoint {
				t.Fatalf("CatalogEndpointID = %q, want %q (match = %+v)", result.CatalogEndpointID, tc.wantEndpoint, result.BodyFormatMatch)
			}
			if tc.wantFormat == "" {
				if result.BodyFormatMatch != nil {
					t.Fatalf("BodyFormatMatch = %+v, want none", result.BodyFormatMatch)
				}
				if result.Path != tc.path {
					t.Fatalf("Path = %q, want the request path %q", result.Path, tc.path)
				}

				input.MatchBodyFormat = false
				off, err := registry.DetectRequest(input)
				if err != nil {
					t.Fatalf("DetectRequest without MatchBodyFormat: %v", err)
				}
				if off.CatalogEndpointID != result.CatalogEndpointID || off.Conflict != result.Conflict {
					t.Fatalf("without MatchBodyFormat = %q conflict=%v, want %q conflict=%v", off.CatalogEndpointID, off.Conflict, result.CatalogEndpointID, result.Conflict)
				}
				return
			}
			match := result.BodyFormatMatch
			if match == nil {
				t.Fatalf("BodyFormatMatch = nil, want format %q", tc.wantFormat)
			}
			if match.Format != tc.wantFormat || match.Evidence != tc.wantEvidence || match.RequestPath != tc.path {
				t.Fatalf("BodyFormatMatch = %+v, want format %q evidence %q request path %q", match, tc.wantFormat, tc.wantEvidence, tc.path)
			}
			if result.RequestFormatName != tc.wantFormat || result.Path != bodyFormatPaths[tc.wantFormat] {
				t.Fatalf("identity = format %q path %q, want %q %q", result.RequestFormatName, result.Path, tc.wantFormat, bodyFormatPaths[tc.wantFormat])
			}
			if !result.Conflict || !strings.Contains(result.Diagnostics[len(result.Diagnostics)-1].Message, "handled as catalog endpoint id="+tc.wantEndpoint) {
				t.Fatalf("Conflict = %v diagnostics = %+v, want a format_path_mismatch naming the endpoint the request is handled as", result.Conflict, result.Diagnostics)
			}

			input.Path = bodyFormatPaths[tc.wantFormat]
			direct, err := registry.DetectRequest(input)
			if err != nil {
				t.Fatalf("DetectRequest on the format's own path: %v", err)
			}
			if direct.BodyFormatMatch != nil || direct.CatalogEndpointID != result.CatalogEndpointID || direct.Stream != result.Stream {
				t.Fatalf("request on %s = %q stream=%v match=%+v, want the same endpoint without a match", input.Path, direct.CatalogEndpointID, direct.Stream, direct.BodyFormatMatch)
			}
		})
	}
}

func TestDetectRequestKeepsThePathWithoutMatchBodyFormat(t *testing.T) {
	result, err := NewRegistry().DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/chat/completions",
		ContentType:           "application/json",
		Body:                  []byte(`{"model":"claude-sonnet-4","max_tokens":64,"system":"be brief","messages":[{"role":"user","content":"hi"}]}`),
		GenericIngressAllowed: true,
	})
	if err != nil {
		t.Fatalf("DetectRequest: %v", err)
	}
	if result.CatalogEndpointID != chatCreateID || result.BodyFormatMatch != nil || !result.Conflict {
		t.Fatalf("result = %q match=%+v conflict=%v, want the chat endpoint with a recorded conflict", result.CatalogEndpointID, result.BodyFormatMatch, result.Conflict)
	}
}

func TestDetectRequestBodyFormatMatchIsAConflictInStrictMode(t *testing.T) {
	result, err := NewRegistry().DetectRequest(DetectionInput{
		Method:          http.MethodPost,
		Path:            "/v1/messages",
		ContentType:     "application/json",
		Body:            []byte(`{"model":"gpt-4o","messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}]}`),
		MatchBodyFormat: true,
	})
	if !errors.Is(err, ErrDetectionConflict) {
		t.Fatalf("err = %v, want ErrDetectionConflict", err)
	}
	if result.BodyFormatMatch == nil || !result.Conflict {
		t.Fatalf("result match=%+v conflict=%v, want the match recorded on the rejected result", result.BodyFormatMatch, result.Conflict)
	}
}

func TestDetectRequestBodyFormatMatchReadsStreamAndModelFromTheBody(t *testing.T) {
	registry := NewRegistry()
	detect := func(path, body string) DetectionResult {
		t.Helper()
		result, err := registry.DetectRequest(DetectionInput{
			Method:                http.MethodPost,
			Path:                  path,
			ContentType:           "application/json",
			Body:                  []byte(body),
			GenericIngressAllowed: true,
			MatchBodyFormat:       true,
		})
		if err != nil {
			t.Fatalf("DetectRequest %s: %v", path, err)
		}
		return result
	}
	streamed := detect("/v1/messages", `{"model":"gpt-4o","stream":true,"messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}]}`)
	if streamed.CatalogEndpointID != chatCreateID || !streamed.Stream {
		t.Fatalf("stream:true chat body = %q stream=%v, want the chat endpoint streaming", streamed.CatalogEndpointID, streamed.Stream)
	}
	fromGemini := detect("/v1beta/models/gemini-2.5-pro:streamGenerateContent", `{"model":"gpt-4o","messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}]}`)
	if fromGemini.CatalogEndpointID != chatCreateID || fromGemini.Stream {
		t.Fatalf("chat body on the stream path = %q stream=%v, want the chat endpoint without streaming", fromGemini.CatalogEndpointID, fromGemini.Stream)
	}
	if got := fromGemini.ExtractedFacts["request.model.name"]; got != "gpt-4o" {
		t.Fatalf("model fact = %q, want the body's model gpt-4o", got)
	}
	if len(fromGemini.PathParams) != 0 {
		t.Fatalf("PathParams = %v, want none on the chat endpoint", fromGemini.PathParams)
	}
}

func TestBodyFormatMatchEvidenceDoesNotAliasTheBody(t *testing.T) {
	body := []byte(`{"model":"gpt-4o","response_format":{"type":"text"},"messages":[{"role":"user","content":"hi"}]}`)
	result, err := NewRegistry().DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/messages",
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
		MatchBodyFormat:       true,
	})
	if err != nil || result.BodyFormatMatch == nil {
		t.Fatalf("DetectRequest = match %+v err %v, want a body format match", result.BodyFormatMatch, err)
	}
	for i := range body {
		body[i] = 'x'
	}
	if got := result.BodyFormatMatch.Evidence; got != "response_format" {
		t.Fatalf("Evidence after the body changed = %q, want response_format", got)
	}
}

func TestBodyFormatTablesMatchTheCatalog(t *testing.T) {
	for format, path := range bodyFormatPaths {
		detection, err := catalog.Detect(catalog.DetectInput{Method: http.MethodPost, Path: path, Body: catalog.BodyJSON})
		if err != nil {
			t.Fatalf("Detect %s: %v", path, err)
		}
		ep := detection.Endpoint
		if ep.Format != format || ep.EndpointType != catgen.EndpointTypeIDConversation || ep.RequestBodyKind != catgen.EndpointRequestBodyKindJSON {
			t.Errorf("%s = %s format %q type %q body %q, want a JSON conversation endpoint of format %q", path, ep.Key, ep.Format, ep.EndpointType, ep.RequestBodyKind, format)
		}
		if _, ok := bodyFormatCarriers[format]; !ok {
			t.Errorf("format %q is a match target without a carrier", format)
		}
	}
	served := map[string]bool{}
	for _, ep := range conversationCreateEndpoints() {
		served[ep.Format] = true
	}
	for format := range bodyFormatCarriers {
		if !served[format] {
			t.Errorf("format %q has a carrier but no inbound conversation create endpoint", format)
		}
	}
}

func TestBodyFormatMarksAreExclusiveInTheFieldCatalog(t *testing.T) {
	marks := func(name string) bodyProbeFlags {
		var probe bodyProbeFlags
		probe.markFormat(name, jsondoc.Value{})
		return probe
	}
	checked := map[string]int{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ClientInbound || ep.Method != catgen.EndpointMethodPost {
			continue
		}
		top := topLevelRequestFields(t, ep)
		conversation := ep.EndpointType == catgen.EndpointTypeIDConversation
		for name := range top {
			probe := marks(name)
			switch {
			case conversation && ep.Format == bodyFormatAnthropic:
				checked[ep.Format]++
				if probe.chatMark != "" {
					t.Errorf("%s: request field %q is Chat Completions evidence", ep.Key, name)
				}
			case conversation && ep.Format == bodyFormatChat:
				checked[ep.Format]++
				if probe.anthropicMark != "" {
					t.Errorf("%s: request field %q is Anthropic Messages evidence", ep.Key, name)
				}
			case conversation && ep.Format == bodyFormatResponses:
				checked[ep.Format]++
				if probe.interactionsMark != "" {
					t.Errorf("%s: request field %q is Gemini Interactions evidence", ep.Key, name)
				}
			case top[carrierInput] && !top[carrierMessages]:

				checked["input"]++
				if probe.responsesMark != "" {
					t.Errorf("%s: request field %q is Responses evidence", ep.Key, name)
				}
			}
		}
	}
	for _, group := range []string{bodyFormatAnthropic, bodyFormatChat, bodyFormatResponses, "input"} {
		if checked[group] == 0 {
			t.Errorf("field catalog has no request fields for %s endpoints: the evidence tables were not checked", group)
		}
	}
}

func conversationCreateEndpoints() []*catgen.Endpoint {
	var out []*catgen.Endpoint
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if ep.Eligibility.ClientInbound && ep.EndpointType == catgen.EndpointTypeIDConversation &&
			ep.Method == catgen.EndpointMethodPost && ep.RequestBodyKind == catgen.EndpointRequestBodyKindJSON {
			out = append(out, ep)
		}
	}
	return out
}

func topLevelRequestFields(t *testing.T, ep *catgen.Endpoint) map[string]bool {
	t.Helper()
	all, err := fields.Of(ep.Key, fieldsgen.FieldSurfaceRequest)
	if err != nil {
		t.Fatalf("fields.Of(%s): %v", ep.Key, err)
	}
	top := map[string]bool{}
	for _, field := range all {
		name := field.Path
		if cut := strings.IndexAny(name, ".[{("); cut >= 0 {
			name = name[:cut]
		}
		if name != "" {
			top[name] = true
		}
	}
	return top
}
