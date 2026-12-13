// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestDecisionsArrayInstructionsAreNotDropped(t *testing.T) {
	body := `{"model":"gpt-6-luna","input":"A brass lamp arrived with a cracked shade.","questions":[
		{"type":"predicate","name":"damaged","instructions":[{"type":"input_text","text":"Is the lamp damaged?"},{"type":"input_json","data":{"shelf":"lamps"}}]}]}`
	req, _, err := DecodeRequest(FormatDecisions, []byte(body))
	require.NoError(t, err)
	questions, err := req.OrderedQuestions()
	require.NoError(t, err)
	require.JSONEq(t, `"Is the lamp damaged?\n{\"shelf\":\"lamps\"}"`, string(questions[0].Instructions))

	back, err := EncodeRequest(FormatDecisions, "gpt-6-luna", req)
	require.NoError(t, err)
	require.JSONEq(t, gjson.Get(body, "questions.0.instructions").Raw, gjson.GetBytes(back, "questions.0.instructions").Raw)

	for _, format := range []string{FormatSystemOne, FormatGoogle} {
		out, err := EncodeRequest(format, "m", req)
		require.NoError(t, err, format)
		require.Equal(t, "Is the lamp damaged?\n{\"shelf\":\"lamps\"}", gjson.GetBytes(out, "questions.damaged.instructions").Str, format)
	}
}

func TestDecisionsInstructionImageIsRefusedElsewhere(t *testing.T) {
	body := `{"model":"gpt-6-luna","input":"teapot","questions":[
		{"type":"predicate","instructions":[{"type":"input_text","text":"Does it match this picture?"},{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo="}]}]}`
	req, _, err := DecodeRequest(FormatDecisions, []byte(body))
	require.NoError(t, err)
	back, err := EncodeRequest(FormatDecisions, "gpt-6-luna", req)
	require.NoError(t, err)
	require.Equal(t, "input_image", gjson.GetBytes(back, "questions.0.instructions.1.type").Str)
	for _, format := range []string{FormatSystemOne, FormatGoogle} {
		_, err := EncodeRequest(format, "m", req)
		var unsupported *structure.UnsupportedError
		require.True(t, errors.As(err, &unsupported), "%s: %v", format, err)
		require.Equal(t, "questions[].instructions", unsupported.Field)
	}
}

func TestDecisionsInputJSONPartRoundTrips(t *testing.T) {
	data := `{"order":{"id":"8821","items":["teapot","lamp"]},"tier":null}`
	body := `{"model":"gpt-6-luna","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Order record:"},{"type":"input_json","data":` + data + `}]}],
		"questions":[{"type":"predicate","name":"gold","instructions":"Is the tier Gold?"}]}`
	req, _, err := DecodeRequest(FormatDecisions, []byte(body))
	require.NoError(t, err)

	raw, err := json.Marshal(req)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"input_json"`)

	back, err := EncodeRequest(FormatDecisions, "gpt-6-luna", req)
	require.NoError(t, err)
	part := gjson.GetBytes(back, "input.0.content.1")
	require.Equal(t, "input_json", part.Get("type").Str)
	require.JSONEq(t, data, part.Get("data").Raw)

	google, err := EncodeRequest(FormatGoogle, "gemini-decision-1", req)
	require.NoError(t, err)
	require.Contains(t, gjson.GetBytes(google, "input").Str, `"id":"8821"`)
}

func TestDecisionCountLimitsAreRefused(t *testing.T) {
	oneLevel := `{"model":"jev","state":"a teapot","questions":{"glaze":{"type":"score","instructions":"How even is the glaze?","criteria":["only level"]}}}`
	elevenLevels := `{"model":"gemini-decision-1","input":"a teapot","questions":{"glaze":{"type":"score","instructions":"How even is the glaze?","criteria":["0","1","2","3","4","5","6","7","8","9","10"]}}}`
	cases := []struct {
		name, source, body string
		refused, accepted  []string
	}{
		{"one level", FormatSystemOne, oneLevel, []string{FormatDecisions, FormatGoogle}, []string{FormatSystemOne}},
		{"eleven levels", FormatGoogle, elevenLevels, []string{FormatDecisions, FormatSystemOne}, []string{FormatGoogle}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _, err := DecodeRequest(tc.source, []byte(tc.body))
			require.NoError(t, err)
			for _, format := range tc.refused {
				_, err := EncodeRequest(format, "m", req)
				var unsupported *structure.UnsupportedError
				require.True(t, errors.As(err, &unsupported), "%s: %v", format, err)
				require.Equal(t, "questions", unsupported.Field)
			}
			for _, format := range tc.accepted {
				_, err := EncodeRequest(format, "m", req)
				require.NoError(t, err, format)
			}
		})
	}
}

func TestDashScopeSystemOneLimits(t *testing.T) {
	image := `{"model":"gpt-6-luna","input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo="}]}],
		"questions":[{"type":"predicate","name":"lit","instructions":"Is the lamp lit?"}]}`
	req, _, err := DecodeRequest(FormatDecisions, []byte(image))
	require.NoError(t, err)
	var unsupported *structure.UnsupportedError
	require.True(t, errors.As(CheckSystemOneEndpoint(DashScopeSystemOneEndpoint, req), &unsupported))
	require.Equal(t, "input", unsupported.Field)
	require.NoError(t, CheckSystemOneEndpoint("typesafe.evaluation.create", req))

	questions := make([]string, 0, 17)
	for i := range 17 {
		questions = append(questions, fmt.Sprintf(`{"type":"predicate","name":"q%d","instructions":"Is shelf %d full?"}`, i, i))
	}
	many := `{"model":"gpt-6-luna","input":"seventeen shelves of books","questions":[` + strings.Join(questions, ",") + `]}`
	req, _, err = DecodeRequest(FormatDecisions, []byte(many))
	require.NoError(t, err)
	require.True(t, errors.As(CheckSystemOneEndpoint(DashScopeSystemOneEndpoint, req), &unsupported))
	require.Equal(t, "questions", unsupported.Field)
	require.NoError(t, CheckSystemOneEndpoint("typesafe.evaluation.create", req))
}
