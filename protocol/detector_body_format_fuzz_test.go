package protocol

import (
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/catalog"
)

func FuzzDetectRequestBodyFormat(f *testing.F) {
	paths := []string{
		"/v1/chat/completions",
		"/v1/messages",
		"/v1/responses",
		"/v1beta/models/gemini-2.5-pro:generateContent",
		"/v1beta/interactions",
		"/v1/embeddings",
		"/v1/messages/count_tokens",
	}
	bodies := []string{
		`{"model":"gpt-4o","messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}]}`,
		`{"model":"gpt-4o","max_tokens":64,"response_format":{"type":"json_object"},"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"claude-sonnet-4","max_tokens":64,"system":"s","messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"claude-sonnet-4","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"claude-sonnet-4","max_tokens":64,"tools":[{"name":"f","input_schema":{"type":"object"}}],"tool_choice":{"type":"auto"},"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"ok"}]}]}`,
		`{"model":"gpt-4o","max_tokens":64,"tools":[{"type":"function","function":{"name":"f"}}],"tool_choice":"auto","messages":[{"role":"tool","tool_call_id":"c","content":"ok"}]}`,
		`{"model":"m","max_tokens":1,"system":"s","stop":["x"],"messages":[{"role":"system","content":"s"},{"role":"user","content":[{"type":"tool_use","id":"t","name":"f","input":{}}]}]}`,
		`{"model":"gpt-5","instructions":"s","input":[{"type":"message","role":"user","content":"hi"}]}`,
		`{"model":"gpt-5","input":"hi"}`,
		`{"model":"gpt-5","input":[{"role":"user","content":"hi"}],"messages":[]}`,
		`{"model":"tts-1","input":"hi","voice":"alloy"}`,
		`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
		`{"model":"gemini","input":"hi","system_instruction":"s"}`,
		`{"messages":"not an array","max_tokens":"x","tools":{},"tool_choice":[]}`,
		`{"messages":[null,1,"x",{"role":7,"content":[null,{"type":7}]}],"tools":[null]}`,
		`[]`, `null`, `{`, ``,
	}
	for i := range paths {
		for _, body := range bodies {
			f.Add(uint8(i), false, false, body)
		}
	}
	f.Add(uint8(1), true, false, bodies[0])
	f.Add(uint8(1), false, true, bodies[0])
	f.Add(uint8(2), true, false, bodies[3])
	f.Add(uint8(2), false, true, bodies[3])

	registry := NewRegistry()
	f.Fuzz(func(t *testing.T, pathIndex uint8, anthropicVersion, anthropicBeta bool, body string) {
		headers := http.Header{"Content-Type": {"application/json"}}
		if anthropicVersion {
			headers.Set(anthropicVersionHeader, "2023-06-01")
		}
		if anthropicBeta {
			headers.Set(anthropicBetaHeader, "mid-conversation-system-2026-04-07")
		}
		input := DetectionInput{
			Method:                http.MethodPost,
			Path:                  paths[int(pathIndex)%len(paths)],
			Headers:               headers,
			ContentType:           "application/json",
			Body:                  []byte(body),
			GenericIngressAllowed: true,
		}
		off, offErr := registry.DetectRequest(input)
		input.MatchBodyFormat = true
		on, onErr := registry.DetectRequest(input)
		if (offErr == nil) != (onErr == nil) {
			t.Fatalf("errors differ: without MatchBodyFormat %v, with it %v", offErr, onErr)
		}
		match := on.BodyFormatMatch
		if onErr != nil {
			if match != nil {
				t.Fatalf("rejected request carries a match: %+v", match)
			}
			return
		}
		if match == nil {
			if on.CatalogEndpointID != off.CatalogEndpointID || on.Path != off.Path || on.Conflict != off.Conflict || on.Stream != off.Stream {
				t.Fatalf("no match, but the result differs: with %q %q conflict=%v stream=%v, without %q %q conflict=%v stream=%v",
					on.CatalogEndpointID, on.Path, on.Conflict, on.Stream, off.CatalogEndpointID, off.Path, off.Conflict, off.Stream)
			}
			return
		}
		pathEndpoint, ok := catalog.Endpoint(match.PathEndpointID)
		if !ok || match.PathEndpointID != off.CatalogEndpointID {
			t.Fatalf("PathEndpointID = %q, want the endpoint of the request path %q", match.PathEndpointID, off.CatalogEndpointID)
		}
		if _, served := bodyFormatCarriers[pathEndpoint.Format]; !served {
			t.Fatalf("matched away from %q (format %q), not a conversation create endpoint", pathEndpoint.Key, pathEndpoint.Format)
		}
		target, ok := bodyFormatPaths[match.Format]
		if !ok || match.Format == pathEndpoint.Format {
			t.Fatalf("matched format %q from path format %q", match.Format, pathEndpoint.Format)
		}
		if on.Path != target || on.RequestFormatName != match.Format || match.RequestPath != off.Path || !on.Conflict || match.Evidence == "" {
			t.Fatalf("match = %+v, result path %q format %q conflict=%v; want path %q format %q, the request path %q and a conflict",
				match, on.Path, on.RequestFormatName, on.Conflict, target, match.Format, off.Path)
		}

		input.Path = target
		direct, err := registry.DetectRequest(input)
		if err != nil {
			t.Fatalf("DetectRequest on %s: %v", target, err)
		}
		if direct.BodyFormatMatch != nil || direct.CatalogEndpointID != on.CatalogEndpointID {
			t.Fatalf("request moved to %s is %q with match %+v there, want %q and no match", target, direct.CatalogEndpointID, direct.BodyFormatMatch, on.CatalogEndpointID)
		}
	})
}
