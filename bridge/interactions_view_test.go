// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/geminiinteractions"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

const interactionsCreateKey = "google.conversation.interactions.create"

func interactionsBridge(t testing.TB) protocol.Adapter {
	t.Helper()
	bridge, err := NewAdapter(geminiinteractions.NewAdapter()).(*Adapter).ForEndpoint(interactionsCreateKey)
	if err != nil {
		t.Fatal(err)
	}
	return bridge
}

var interactionsInputPieces = []string{
	`{"type":"user_input","content":[{"type":"text","text":"Weather where this photo was taken?"},{"type":"image","mime_type":"image/png","uri":"https://example.com/paris.png"}]}`,
	`{"type":"user_input","content":[{"type":"image","data":"iVBORw0KGgo="},{"type":"document","uri":"https://example.com/a.pdf"},{"type":"audio","mime_type":"audio/wav","data":"UklGRg=="},{"type":"video","uri":"gs://bucket/v.mp4"},{"type":"image"},"bare",{"type":"unknown_block"}]}`,
	`{"type":"user_input","content":[{"type":"function_result","call_id":"call_1","name":"get_weather","result":"18 C, light rain"},{"type":"text","text":"and tomorrow?"}]}`,
	`{"type":"user_input","content":[{"type":"function_result","call_id":"call_2","result":{"temp":18,"unit":"C","tags":["rain"]}}]}`,
	`{"type":"user_input","content":[{"type":"function_result","call_id":"call_3","name":"render","result":[{"type":"text","text":"chart"},{"type":"image","mime_type":"image/png","data":"AAAA"},{"type":"text","text":"done"}]}]}`,
	`{"type":"user_input","content":[{"type":"function_result","call_id":"call_4","name":"notes","result":[{"type":"text","text":"a"},{"type":"text","text":"b"}],"is_error":true}]}`,
	`{"type":"user_input","content":[{"type":"function_result","call_id":"call_5","name":"empty"}]}`,
	`{"type":"model_output","content":[{"type":"text","text":"Here is the picture."},{"type":"image","mime_type":"image/jpeg","data":"/9j/"},{"type":"thought"}]}`,
	`{"type":"model_output","content":[]}`,
	`{"type":"thought","summary":[{"type":"text","text":"Plan the answer."},{"type":"text","text":"Then check."}],"signature":"c2lnLTE="}`,
	`{"type":"thought","signature":"c2lnLTI="}`,
	`{"type":"function_call","id":"call_1","name":"get_weather","arguments":{"city":"Paris","days":2},"signature":"c2lnLTM="}`,
	`{"type":"function_call","id":"call_6","name":"raw_args","arguments":"{\"q\":\"x\"}"}`,
	`{"type":"function_call","id":"call_7","name":"no_args"}`,
	`{"type":"function_result","call_id":"call_1","name":"get_weather","result":"18 C, light rain"}`,
	`{"type":"function_result","call_id":"call_2","result":{"temp":18,"unit":"C"}}`,
	`{"type":"google_search_call","id":"s1","arguments":{"queries":["paris weather"]}}`,
	`{"type":"google_search_result","call_id":"s1","result":[{"url":"https://w.example.com","title":"W"}]}`,
	`{"type":"processing_call","id":"p1","signature":"c2lnLTQ="}`,
	`{"type":"processing_result","call_id":"p1"}`,
	`{"type":"not_a_step"}`,
	`"bare"`,
}

var interactionsViewBodies = []string{
	`{"model":"gemini-3-flash-preview","input":"hi"}`,
	`{"model":"gemini-3-flash-preview","system_instruction":"Be brief.","input":"hi","previous_interaction_id":"v1_prev","store":true}`,
	`{"model":"gemini-3-flash-preview","system_instruction":"","input":{"type":"text","text":"single block"}}`,
	`{"model":"gemini-3-flash-preview","input":[{"type":"text","text":"look"},{"type":"image","mime_type":"image/*","uri":"https://example.com/x"},{"type":"function_result","call_id":"c","result":"r"}]}`,
	`{"model":"gemini-3-flash-preview","input":[` + strings.Join(interactionsInputPieces, ",") + `]}`,
	`{"model":"gemini-3-flash-preview","input":42}`,
	`{"model":"gemini-3-flash-preview","input":[]}`,
	`{"model":"gemini-3-flash-preview","input":"x","tools":[
		{"type":"function","name":"get_weather","description":"Current weather","parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"],"x-extra":true}},
		{"type":"function","name":"no_params"},
		{"type":"function","name":"bad_params","parameters":"string schema"},
		{"type":"google_search","search_types":["web_search","image_search"]},
		{"type":"url_context"},
		{"type":"code_execution"},
		{"type":"file_search","file_search_store_names":["stores/a"],"top_k":3},
		{"type":"mcp_server","name":"docs","url":"https://mcp.example.com","allowed_tools":["search"]},
		{"type":"custom","description":"free text","format":{"type":"grammar","definition":"start: x"}},
		{"type":"brand_new_tool","option":1}
	]}`,
	`{"model":"gemini-3-flash-preview","input":"x","speed":"fast","generation_config":{"temperature":0.2},"labels":{"team":"a"},"Model":"case variant"}`,
	`{"model":"gemini-3-flash-preview","input":[{"type":"function_result","call_id":"call_1","name":"get_weather","result":"18 C"},{"type":"user_input","content":[{"type":"text","text":"next lamp?"}]}]}`,
	`{"model":"gemini-3-flash-preview","input":[{"type":"user_input","content":[{"type":"text","text":"weather?"}]},{"type":"function_call","id":"call_1","name":"get_weather","arguments":{"city":"Paris"}},{"type":"function_result","call_id":"call_1","result":"18 C"},{"type":"function_result","call_id":"call_2","result":"21 C"}]}`,
}

func TestInteractionsRequestViewFollowsBridgeDecode(t *testing.T) {
	bridge := interactionsBridge(t)
	for _, body := range interactionsViewBodies {
		assertInteractionsView(t, bridge, []byte(body))
	}
	reader := bridge.(protocol.OnDemandRequestReader)
	steps := reader.ReadRequestView([]byte(interactionsViewBodies[4]), http.Header{})
	kinds := map[canonical.ContentType]int{}
	for _, m := range steps.Messages {
		for _, b := range m.Blocks {
			kinds[b.Type]++
		}
	}
	for _, kind := range []canonical.ContentType{canonical.ContentTypeText, canonical.ContentTypeImage, canonical.ContentTypeDocument, canonical.ContentTypeReasoning, canonical.ContentTypeToolCall, canonical.ContentTypeToolResult} {
		if kinds[kind] == 0 {
			t.Fatalf("step body projects no %s block: %v", kind, kinds)
		}
	}
	if tools := reader.ReadRequestView([]byte(interactionsViewBodies[7]), http.Header{}).Tools; len(tools) != 10 || tools[3].Name != "web_search" || tools[8].FormatDefinition == nil {
		t.Fatalf("tools = %+v", tools)
	}
}

func TestPropertyInteractionsRequestViewFollowsBridgeDecode(t *testing.T) {
	bridge := interactionsBridge(t)
	rapid.Check(t, func(rt *rapid.T) {
		pieces := rapid.SliceOfN(rapid.SampledFrom(interactionsInputPieces), 0, 12).Draw(rt, "steps")
		system := rapid.SampledFrom([]string{``, `"system_instruction":"Be brief.",`}).Draw(rt, "system")
		body := `{"model":"gemini-3-flash-preview",` + system + `"input":[` + strings.Join(pieces, ",") + `]}`
		assertInteractionsView(rt, bridge, []byte(body))
	})
}

func assertInteractionsView(t interface {
	Helper()
	Fatalf(string, ...any)
}, bridge protocol.Adapter, body []byte) {
	t.Helper()
	if !protocol.ReadsRequestOnDemand(catalog.MustEndpoint(interactionsCreateKey), bridge, body) {
		t.Fatalf("the ingress does not read the request on demand: %s", body)
	}
	if diff := protocoltest.CompareRequestView(bridge, body, http.Header{}, protocoltest.ViewCompareOptions{SemanticToolJSON: true}); diff != "" {
		t.Fatalf("%s", diff)
	}
	decoded, err := bridge.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("decode: %v body=%s", err, body)
	}
	var want, got []string
	for _, entry := range decoded.FieldAudit {
		if entry.Reason == "sdk_unknown" {
			want = append(want, entry.WirePath)
		}
	}
	for _, member := range bridge.(protocol.OnDemandRequestReader).UnknownRequestMembers(body) {
		got = append(got, jsonfacts.UnknownMemberFieldAudit(jsonfacts.UnknownFieldIdentity{}, member).WirePath)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("unknown members %q, decoder sdk_unknown %q body=%s", got, want, body)
	}
}
