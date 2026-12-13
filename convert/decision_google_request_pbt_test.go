// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var (
	pbtGoogle   = pbtEndpointSpec{codec: "google_decisions", endpoint: "google.evaluation.create", model: "gemini-decision-1"}
	pbtOpenAIDe = pbtEndpointSpec{codec: "openai_decisions", endpoint: "openai.evaluation.create", model: "decision-m"}
	pbtSystemOn = pbtEndpointSpec{codec: "typesafe_systemone", endpoint: "typesafe.evaluation.create", model: "jev-m"}

	pbtGoogleQuestionKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

var pbtQuestionNames = []string{
	"damaged", "tone_of-voice", "is the lamp lit?", "茶壶完好", "shelf.row#3",
	"a_question_name_that_is_far_longer_than_sixty_four_characters_in_total_len", "cchp_q0",
}

func pbtDecisionQuestions(rt *rapid.T) []map[string]any {
	names := rapid.SliceOfNDistinct(rapid.SampledFrom(pbtQuestionNames), 1, 5, rapid.ID[string]).Draw(rt, "names")
	questions := make([]map[string]any, 0, len(names))
	for i, name := range names {
		q := map[string]any{"name": name, "instructions": pbtText(rt, fmt.Sprintf("ask%d", i))}
		switch rapid.SampledFrom([]string{"predicate", "choice", "score"}).Draw(rt, fmt.Sprintf("type%d", i)) {
		case "choice":
			q["type"] = "choice"
			q["choices"] = []any{
				map[string]any{"value": "walnut shelf", "description": "wooden"},
				map[string]any{"value": "brass lamp"},
				map[string]any{"value": "ceramic teapot", "description": "glazed"},
			}
		case "score":
			q["type"] = "score"
			levels := rapid.IntRange(2, 6).Draw(rt, fmt.Sprintf("levels%d", i))
			list := make([]any, levels)
			for j := range list {
				list[j] = map[string]any{"label": fmt.Sprintf("level %d", j), "description": fmt.Sprintf("rubric step %d", j)}
			}
			q["levels"] = list
		default:
			q["type"] = "predicate"
		}
		questions = append(questions, q)
	}
	return questions
}

func pbtDecodeDecision(rt *rapid.T, client pbtEndpointSpec, questions []map[string]any) *composite.Request {
	body, _ := json.Marshal(map[string]any{"model": pbtOpenAIDe.model, "input": "A parcel with a teapot and a lamp arrived.", "questions": questions})
	req, _, err := pbtCodec(rt, pbtOpenAIDe.codec).DecodeRequest(structure.Call{Model: pbtOpenAIDe.model, Endpoint: pbtOpenAIDe.endpoint, ClientCodec: pbtOpenAIDe.codec}, pbtWire(body))
	if err != nil {
		rt.Fatalf("decode decisions request: %v", err)
	}
	if client.codec == pbtOpenAIDe.codec {
		return req
	}
	wire, _, err := pbtCodec(rt, client.codec).EncodeRequest(structure.Call{Model: client.model, Endpoint: client.endpoint, ClientCodec: pbtOpenAIDe.codec}, req)
	if err != nil {
		rt.Fatalf("encode %s request: %v", client.codec, err)
	}
	req, _, err = pbtCodec(rt, client.codec).DecodeRequest(structure.Call{Model: client.model, Endpoint: client.endpoint, ClientCodec: client.codec}, wire)
	if err != nil {
		rt.Fatalf("decode %s request: %v", client.codec, err)
	}
	return req
}

func TestPropertyDecisionGoogleRequestLimits(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		client := rapid.SampledFrom([]pbtEndpointSpec{pbtOpenAIDe, pbtSystemOn}).Draw(rt, "client")
		questions := pbtDecisionQuestions(rt)
		req := pbtDecodeDecision(rt, client, questions)
		wire, _, err := pbtCodec(rt, pbtGoogle.codec).EncodeRequest(structure.Call{Model: pbtGoogle.model, Endpoint: pbtGoogle.endpoint, ClientCodec: client.codec}, req)
		if err != nil {
			rt.Fatalf("%s -> google: %v", client.codec, err)
		}
		root := gjson.ParseBytes(wire.Body)
		if input := root.Get("input"); input.Type == gjson.String && input.Str == "" || input.IsArray() && len(input.Array()) == 0 || !input.Exists() {
			rt.Fatalf("empty input: %s", wire.Body)
		}
		seen := map[string]bool{}
		root.Get("questions").ForEach(func(key, q gjson.Result) bool {
			if !pbtGoogleQuestionKey.MatchString(key.Str) || seen[key.Str] {
				rt.Fatalf("question key %q is invalid or repeated: %s", key.Str, wire.Body)
			}
			seen[key.Str] = true
			if q.Get("instructions").Type != gjson.String {
				rt.Fatalf("instructions of %q are not text: %s", key.Str, wire.Body)
			}
			switch q.Get("type").Str {
			case "noul":
			case "choice":
				options := 0
				q.Get("criteria").ForEach(func(option, description gjson.Result) bool {
					options++
					if option.Str == "" || description.Type != gjson.String {
						rt.Fatalf("choice %q has a bad option: %s", key.Str, wire.Body)
					}
					return true
				})
				if options < 2 || options > 255 {
					rt.Fatalf("choice %q has %d options", key.Str, options)
				}
			case "score":
				levels := q.Get("criteria").Array()
				if len(levels) < 2 || len(levels) > 255 {
					rt.Fatalf("score %q has %d levels", key.Str, len(levels))
				}
				for _, level := range levels {
					if level.Type != gjson.String || level.Str == "" {
						rt.Fatalf("score %q has an empty level: %s", key.Str, wire.Body)
					}
				}
			default:
				rt.Fatalf("question %q has type %q", key.Str, q.Get("type").Str)
			}
			return true
		})
		if len(seen) != len(questions) {
			rt.Fatalf("%d questions became %d: %s", len(questions), len(seen), wire.Body)
		}
	})
}
