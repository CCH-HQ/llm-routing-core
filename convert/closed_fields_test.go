// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	geminiGenerateV1Beta = "google.conversation.gemini_generate_content.create"
	geminiGenerateV1     = "google.conversation.gemini_generate_content.create~v1"
	interactionsV1Beta   = "google.conversation.interactions.create"
	interactionsV1       = "google.conversation.interactions.create~v1"
)

func segs(path ...fieldsgen.FieldSegment) []fieldsgen.FieldSegment { return path }

func member(name string) fieldsgen.FieldSegment {
	return fieldsgen.FieldSegment{Kind: fieldsgen.FieldSegmentKindMember, Name: name}
}

var (
	anyItem  = fieldsgen.FieldSegment{Kind: fieldsgen.FieldSegmentKindArray}
	anyValue = fieldsgen.FieldSegment{Kind: fieldsgen.FieldSegmentKindMap}
)

func selector(prop, value string) fieldsgen.FieldSegment {
	return fieldsgen.FieldSegment{Kind: fieldsgen.FieldSegmentKindSelect, Name: prop, Value: value}
}

func TestCloseJSONFollowsTheFieldStructure(t *testing.T) {
	root := &fieldNode{}
	for _, p := range [][]fieldsgen.FieldSegment{
		segs(member("model")),
		segs(member("config"), member("temperature")),
		segs(member("labels"), anyValue),
		segs(member("parts"), anyItem, member("type")),
		segs(member("parts"), anyItem, selector("type", "text"), member("text")),
		segs(member("parts"), anyItem, selector("type", "image"), member("data")),
		segs(member("schema")),
		segs(member("ids")),
	} {
		root.insert(p)
	}
	in := `{"model":"m","config":{"temperature":0.2,"speech":{"voice":"a"}},"labels":{"team":"x"},` +
		`"parts":[{"type":"text","text":"hi","data":"no"},{"type":"image","data":"QQ==","text":"no"},{"type":"audio","data":"no"}],` +
		`"schema":{"type":"object","properties":{"a":{}}},"ids":[1,2],"extra":true}`
	out, dropped := closeJSON(root, []byte(in))
	require.JSONEq(t, `{"model":"m","config":{"temperature":0.2},"labels":{"team":"x"},`+
		`"parts":[{"type":"text","text":"hi"},{"type":"image","data":"QQ=="},{"type":"audio"}],`+
		`"schema":{"type":"object","properties":{"a":{}}},"ids":[1,2]}`, string(out))
	require.Equal(t, []string{"$.config.speech", "$.parts[].data", "$.parts[].text", "$.extra"}, dropped)

	same := []byte(`{"model":"m","parts":[{"type":"text","text":"hi"}]}`)
	out, dropped = closeJSON(root, same)
	require.Equal(t, string(same), string(out))
	require.Empty(t, dropped)
}

func TestClosedSchemasCoverTheDeclaredSurfaces(t *testing.T) {
	for _, endpoint := range []string{geminiGenerateV1, interactionsV1} {
		for _, surface := range []fieldsgen.FieldSurface{fieldsgen.FieldSurfaceRequest, fieldsgen.FieldSurfaceResponse, fieldsgen.FieldSurfaceStream} {
			require.NotNil(t, closedSchema(endpoint, surface), "%s %s", endpoint, surface)
		}
	}
	for _, endpoint := range []string{geminiGenerateV1Beta, interactionsV1Beta, "openai.conversation.chat_completions.create"} {
		require.Nil(t, closedSchema(endpoint, fieldsgen.FieldSurfaceRequest), endpoint)
	}
}

func TestEncodeRequestKeepsTheV1Schema(t *testing.T) {
	engine := Default()
	chat, err := engine.Codec("openai_chat")
	require.NoError(t, err)
	body := `{"model":"gemini-2.5-flash-preview-tts","messages":[{"role":"user","content":"hi"}],"modalities":["audio"],"audio":{"voice":"Kore","format":"wav"},"temperature":0.4}`
	req, _, err := chat.DecodeRequest(structure.Call{Model: "gemini-2.5-flash-preview-tts", Endpoint: "openai.conversation.chat_completions.create", ClientCodec: "openai_chat"}, &structure.Wire{Body: []byte(body)})
	require.NoError(t, err)
	gemini, err := engine.RequestCodec(geminiGenerateV1)
	require.NoError(t, err)

	encode := func(endpoint string) (*structure.Wire, []structure.Warning) {
		wire, warnings, err := gemini.EncodeRequest(structure.Call{Model: "gemini-2.5-flash-preview-tts", Endpoint: endpoint, ClientCodec: "openai_chat"}, req)
		require.NoError(t, err)
		return wire, warnings
	}
	v1beta, warnings := encode(geminiGenerateV1Beta)
	require.True(t, gjson.GetBytes(v1beta.Body, "generationConfig.speechConfig").Exists(), string(v1beta.Body))
	require.Empty(t, lossyPaths(warnings))

	v1, warnings := encode(geminiGenerateV1)
	require.False(t, gjson.GetBytes(v1.Body, "generationConfig.speechConfig").Exists(), string(v1.Body))
	require.Equal(t, `["AUDIO"]`, gjson.GetBytes(v1.Body, "generationConfig.responseModalities").Raw)
	require.Equal(t, 0.4, gjson.GetBytes(v1.Body, "generationConfig.temperature").Float())
	require.Equal(t, []string{"$.generationConfig.speechConfig"}, lossyPaths(warnings))
}

func TestEncodeInteractionsRequestKeepsTheV1Schema(t *testing.T) {
	engine := Default()
	messages, err := engine.Codec("anthropic_messages")
	require.NoError(t, err)
	body := `{"model":"gemini-3.5-flash","max_tokens":64,"temperature":0.3,"messages":[{"role":"user","content":"hi"}]}`
	req, _, err := messages.DecodeRequest(structure.Call{Model: "gemini-3.5-flash", Endpoint: "anthropic.conversation.anthropic_messages.create", ClientCodec: "anthropic_messages"}, &structure.Wire{Body: []byte(body)})
	require.NoError(t, err)
	interactions, err := engine.RequestCodec(interactionsV1)
	require.NoError(t, err)

	v1beta, _, err := interactions.EncodeRequest(structure.Call{Model: "gemini-3.5-flash", Endpoint: interactionsV1Beta, ClientCodec: "anthropic_messages", WriteModel: true}, req)
	require.NoError(t, err)
	require.Equal(t, 0.3, gjson.GetBytes(v1beta.Body, "generation_config.temperature").Float(), string(v1beta.Body))

	v1, warnings, err := interactions.EncodeRequest(structure.Call{Model: "gemini-3.5-flash", Endpoint: interactionsV1, ClientCodec: "anthropic_messages", WriteModel: true}, req)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(v1.Body, "generation_config.temperature").Exists(), string(v1.Body))
	require.Equal(t, int64(64), gjson.GetBytes(v1.Body, "generation_config.max_output_tokens").Int())
	require.Equal(t, "gemini-3.5-flash", gjson.GetBytes(v1.Body, "model").String())
	require.Contains(t, lossyPaths(warnings), "$.generation_config.temperature")
}

func TestCloseFramesKeepsTheV1StreamSchema(t *testing.T) {
	frames := []structure.Frame{
		{Event: "interaction.created", Data: []byte(`{"event_type":"interaction.created","event_id":"e1","interaction":{"id":"i1","status":"in_progress","continuation_token":"tok"}}`)},
		{Event: "done", Data: []byte(`{"event_type":"done","note":"kept"}`)},
		{Event: "done", Data: []byte(`[DONE]`)},
	}
	closeFrames(interactionsV1, frames)
	require.JSONEq(t, `{"event_type":"interaction.created","event_id":"e1","interaction":{"id":"i1","status":"in_progress"}}`, string(frames[0].Data))
	require.Equal(t, `{"event_type":"done","note":"kept"}`, string(frames[1].Data))
	require.Equal(t, `[DONE]`, string(frames[2].Data))

	base := []structure.Frame{{Data: []byte(`{"event_type":"interaction.created","interaction":{"id":"i1","continuation_token":"tok"}}`)}}
	closeFrames(interactionsV1Beta, base)
	require.Contains(t, string(base[0].Data), "continuation_token")
}

func lossyPaths(warnings []structure.Warning) []string {
	var out []string
	for _, w := range warnings {
		if w.Feature == structure.FeatureFieldAuditLossy {
			out = append(out, w.Details)
		}
	}
	return out
}
