// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const foreignHistoryPrompt = `[
  {"role":"user","content":[{"type":"text","text":"Find the lamp."}]},
  {"role":"user","content":[{"type":"text","text":"The brass one."},{"type":"text","text":""}]},
  {"role":"assistant","content":[{"type":"text","text":""}]},
  {"role":"assistant","content":[{"type":"tool-call","toolCallId":"call_1","toolName":"find_lamp","input":{"room":"study"}}]},
  {"role":"tool","content":[{"type":"tool-result","toolCallId":"call_1","toolName":"find_lamp","output":{"type":"text","value":"brass desk lamp"}}]},
  {"role":"user","content":[{"type":"text","text":"Is it on?"}]}
]`

func convertContents(t *testing.T, call structure.Call, prompt string) string {
	t.Helper()
	x := &structure.Exchange{Direction: structure.EncodeUpstreamRequest, Call: call,
		Canonical: &structure.Doc{JSON: []byte(`{"prompt":` + prompt + `}`)}, Wire: &structure.Wire{Body: []byte("{}")}}
	if err := ConvertContents(x); err != nil {
		t.Fatal(err)
	}
	return gjson.GetBytes(x.Wire.Body, "contents").Raw
}

func wantJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("got is not JSON: %v\n%s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want is not JSON: %v\n%s", err, want)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestForeignHistoryTurnsAlternate(t *testing.T) {
	for _, client := range []string{"openai_chat", "openai_responses", "anthropic_messages", "google_interactions"} {
		t.Run(client, func(t *testing.T) {
			got := convertContents(t, structure.Call{Model: "gemini-2.5-pro", ClientCodec: client}, foreignHistoryPrompt)
			wantJSON(t, got, `[
			  {"role":"user","parts":[{"text":"Find the lamp."},{"text":"The brass one."}]},
			  {"role":"model","parts":[{"functionCall":{"name":"find_lamp","args":{"room":"study"},"id":"call_1"}}]},
			  {"role":"user","parts":[
			    {"functionResponse":{"name":"find_lamp","id":"call_1","response":{"name":"find_lamp","content":"brass desk lamp"}}},
			    {"text":"Is it on?"}]}
			]`)
		})
	}
}

func TestSameFormatHistoryKeepsMessageBoundaries(t *testing.T) {
	for _, client := range []string{"google_generate_content", ""} {
		t.Run("client="+client, func(t *testing.T) {
			got := convertContents(t, structure.Call{Model: "gemini-2.5-pro", ClientCodec: client}, foreignHistoryPrompt)
			wantJSON(t, got, `[
			  {"role":"user","parts":[{"text":"Find the lamp."}]},
			  {"role":"user","parts":[{"text":"The brass one."},{"text":""}]},
			  {"role":"model","parts":[]},
			  {"role":"model","parts":[{"functionCall":{"name":"find_lamp","args":{"room":"study"},"id":"call_1"}}]},
			  {"role":"user","parts":[{"functionResponse":{"name":"find_lamp","id":"call_1","response":{"name":"find_lamp","content":"brass desk lamp"}}}]},
			  {"role":"user","parts":[{"text":"Is it on?"}]}
			]`)
		})
	}
}

func TestForeignHistoryKeepsSignedEmptyText(t *testing.T) {
	contents := appendForeignTurn(nil, content{Role: "model", Parts: []part{
		{Text: structure.Ptr(""), ThoughtSignature: "c2lnLTE="},
		{Text: structure.Ptr("")},
		{Text: structure.Ptr("The lamp is on.")},
	}})
	if len(contents) != 1 || len(contents[0].Parts) != 2 || contents[0].Parts[0].ThoughtSignature != "c2lnLTE=" ||
		structure.Deref(contents[0].Parts[1].Text) != "The lamp is on." {
		t.Fatalf("contents = %+v, want the signed empty text part and the text part", contents)
	}
	if contents = appendForeignTurn(contents, content{Role: "model", Parts: []part{{Text: structure.Ptr("")}}}); len(contents) != 1 || len(contents[0].Parts) != 2 {
		t.Fatalf("contents = %+v, want a turn with nothing but empty text left out", contents)
	}
}

func TestFileURIWithoutConcreteMediaType(t *testing.T) {
	prompt := func(mediaType string) string {
		return `[{"role":"user","content":[{"type":"file","mediaType":"` + mediaType + `","data":{"type":"url","url":"https://example.com/teapot"}}]}]`
	}
	for _, client := range []string{"openai_chat", "google_generate_content"} {
		call := structure.Call{Model: "gemini-2.5-pro", ClientCodec: client}
		wantJSON(t, convertContents(t, call, prompt("image/*")),
			`[{"role":"user","parts":[{"fileData":{"fileUri":"https://example.com/teapot"}}]}]`)
		wantJSON(t, convertContents(t, call, prompt("image/png")),
			`[{"role":"user","parts":[{"fileData":{"mimeType":"image/png","fileUri":"https://example.com/teapot"}}]}]`)
	}
}
