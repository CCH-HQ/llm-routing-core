// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestGoogleInputFromDecisionsItems(t *testing.T) {
	userOnly := `{"model":"m","input":[{"type":"message","role":"user","content":[
		{"type":"input_text","text":"Photo of the lamp:"},{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo="},{"type":"input_text","text":"Shade looks bent."}]}],
		"questions":[{"type":"predicate","name":"bent","instructions":"Is the shade bent?"}]}`
	req, _, err := DecodeRequest(FormatDecisions, []byte(userOnly))
	require.NoError(t, err)
	out, err := EncodeRequest(FormatGoogle, "gemini-decision-1", req)
	require.NoError(t, err)
	require.JSONEq(t, `[{"type":"text","text":"Photo of the lamp:"},{"type":"image","data":"iVBORw0KGgo=","mime_type":"image/png"},{"type":"text","text":"Shade looks bent."}]`,
		gjson.GetBytes(out, "input").Raw)

	history := `{"model":"m","input":[
		{"type":"message","role":"user","content":"Where is my teapot?"},
		{"type":"function_call","call_id":"call_1","name":"find_order","arguments":"{\"item\":\"teapot\"}"},
		{"type":"function_call_output","call_id":"call_1","output":"shipped on Monday"},
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"It shipped on Monday."}]}],
		"questions":[{"type":"predicate","name":"answered","instructions":"Was the question answered?"}]}`
	req, _, err = DecodeRequest(FormatDecisions, []byte(history))
	require.NoError(t, err)
	out, err = EncodeRequest(FormatGoogle, "gemini-decision-1", req)
	require.NoError(t, err)
	input := gjson.GetBytes(out, "input")
	require.Equal(t, gjson.String, input.Type, "a conversation without images is one text: %s", out)
	conversation := gjson.Parse(input.Str)
	require.True(t, conversation.IsArray())
	require.Equal(t, "user", conversation.Get("0.role").Str)
	require.Equal(t, "find_order", conversation.Get("1.name").Str)
	require.Equal(t, "shipped on Monday", conversation.Get("2.output").Str)
	require.Equal(t, "assistant", conversation.Get("3.role").Str)
}

func TestGoogleMediaTypeRules(t *testing.T) {
	body := func(url string) string {
		return `{"model":"m","input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"` + url + `"}]}],
			"questions":[{"type":"predicate","name":"lit","instructions":"Is the lamp lit?"}]}`
	}
	req, _, err := DecodeRequest(FormatDecisions, []byte(body("https://example.com/shelf/lamp.JPG?size=large")))
	require.NoError(t, err)
	out, err := EncodeRequest(FormatGoogle, "gemini-decision-1", req)
	require.NoError(t, err)
	require.JSONEq(t, `[{"type":"image","uri":"https://example.com/shelf/lamp.JPG?size=large","mime_type":"image/jpeg"}]`, gjson.GetBytes(out, "input").Raw)

	var unsupported *structure.UnsupportedError
	req, _, err = DecodeRequest(FormatDecisions, []byte(body("https://example.com/media/8821")))
	require.NoError(t, err)
	_, err = EncodeRequest(FormatGoogle, "gemini-decision-1", req)
	require.True(t, errors.As(err, &unsupported), "%v", err)

	audio := `{"model":"gemini-decision-1","input":[{"type":"text","text":"Voicemail about a late book order."},{"type":"audio","data":"UklGRg==","mime_type":"audio/wav"}],
		"questions":{"late":{"type":"noul","instructions":"Is the order late?"}}}`
	req, _, err = DecodeRequest(FormatGoogle, []byte(audio))
	require.NoError(t, err)
	_, err = EncodeRequest(FormatDecisions, "gpt-6-luna", req)
	require.True(t, errors.As(err, &unsupported), "%v", err)
	back, err := EncodeRequest(FormatGoogle, "gemini-decision-1", req)
	require.NoError(t, err)
	require.JSONEq(t, gjson.Get(audio, "input").Raw, gjson.GetBytes(back, "input").Raw)
}

func TestGoogleBlockedInputBothHTTP400AndHTTP200PromptFeedback(t *testing.T) {
	reqBody := `{"model":"m","input":"check this text","questions":[
		{"type":"predicate","name":"safe","instructions":"Is this safe?"},
		{"type":"choice","name":"label","instructions":"Pick one","options":[{"value":"ok","description":"ok"},{"value":"bad","description":"bad"}]}
	]}`
	req, _, err := DecodeRequest(FormatDecisions, []byte(reqBody))
	require.NoError(t, err)

	for _, blocked200 := range []string{
		`{"answers":{},"prompt_feedback":{"block_reason":"safety"},"usage":{"total_input_tokens":12,"total_output_tokens":0,"total_tokens":12}}`,
		`{"prompt_feedback":{"block_reason":"safety"},"usage":{"total_input_tokens":12,"total_output_tokens":0,"total_tokens":12}}`,
		`{"answers":null,"prompt_feedback":{"block_reason":"other"},"usage":{"total_input_tokens":12,"total_output_tokens":0,"total_tokens":12}}`,
	} {
		resp, err := DecodeResponse(FormatGoogle, []byte(blocked200), req)
		require.NoError(t, err, "blocked 200 body: %s", blocked200)
		require.Len(t, resp.Answers, 2)
		for _, qName := range []string{"safe", "label"} {
			require.Equal(t, "refusal", string(resp.Answers[qName].Type), "question %s should be refusal", qName)
		}

		for _, clientFmt := range []string{FormatDecisions, FormatSystemOne, FormatGoogle} {
			encoded, err := EncodeResponse(clientFmt, ResponseInputOf(resp, req))
			require.NoError(t, err, "encode blocked refusal to %s", clientFmt)
			if clientFmt == FormatGoogle {
				require.Equal(t, "other", gjson.GetBytes(encoded, "prompt_feedback.block_reason").Str)
				require.Empty(t, gjson.GetBytes(encoded, "answers").Map())
			}
		}
	}

	http400Err := `{"error":{"code":"safety","message":"Input blocked by safety policy"}}`
	_, err = DecodeResponse(FormatGoogle, []byte(http400Err), req)
	require.Error(t, err)
}
