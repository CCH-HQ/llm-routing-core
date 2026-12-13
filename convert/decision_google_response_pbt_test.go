// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestPropertyDecisionGoogleAnswersByKey(t *testing.T) {
	options := []string{"brass lamp", "ceramic teapot", "walnut shelf"}
	rapid.Check(t, func(rt *rapid.T) {
		client := rapid.SampledFrom([]pbtEndpointSpec{pbtOpenAIDe, pbtSystemOn}).Draw(rt, "client")
		questions := pbtDecisionQuestions(rt)
		req := pbtDecodeDecision(rt, client, questions)
		payload, _ := req.MarshalPayload()
		wire, _, err := pbtCodec(rt, pbtGoogle.codec).EncodeRequest(structure.Call{Model: pbtGoogle.model, Endpoint: pbtGoogle.endpoint, ClientCodec: client.codec}, req)
		if err != nil {
			rt.Fatalf("%s -> google: %v", client.codec, err)
		}

		type expect struct {
			noul, score float64
			choice      string
			probs       []float64
		}
		answers := map[string]any{}
		want := make([]expect, len(questions))
		index := 0
		gjson.GetBytes(wire.Body, "questions").ForEach(func(key, q gjson.Result) bool {
			e := &want[index]
			switch q.Get("type").Str {
			case "noul":

				e.noul = float64(rapid.IntRange(0, 1000).Draw(rt, "noul")) / 1000
				answers[key.Str] = map[string]any{"type": "noul", "noul": e.noul, "confidence": math.Max(e.noul, 1-e.noul)}
			case "choice":

				e.choice = rapid.SampledFrom(options).Draw(rt, "choice")
				e.probs = []float64{0.31, 0.33, 0.36}
				probs := map[string]float64{}
				for i, option := range options {
					probs[option] = e.probs[i]
				}
				answers[key.Str] = map[string]any{"type": "choice", "choice": e.choice, "probabilities": probs, "confidence": probs[e.choice]}
			case "score":
				levels := len(q.Get("criteria").Array())
				e.score = float64(rapid.IntRange(0, (levels-1)*100).Draw(rt, "score")) / 100
				probs := map[string]float64{"0": 0.25, "1": 0.75}
				answers[key.Str] = map[string]any{"type": "score", "score": e.score, "probabilities": probs, "legend": map[string]string{}, "confidence": 0.75}
			}
			index++
			return true
		})
		body, _ := json.Marshal(map[string]any{"answers": answers, "usage": map[string]any{"total_input_tokens": 90, "total_output_tokens": 0, "total_tokens": 90}})
		resp, _, err := pbtCodec(rt, pbtGoogle.codec).DecodeResponse(structure.Call{Model: pbtGoogle.model, Endpoint: pbtGoogle.endpoint, ClientCodec: client.codec, CanonicalRequest: payload}, pbtWire(body))
		if err != nil {
			rt.Fatalf("decode google response %s: %v", body, err)
		}
		out, _, err := pbtCodec(rt, client.codec).EncodeResponse(structure.Call{Model: client.model, Endpoint: client.endpoint, ClientCodec: client.codec, CanonicalRequest: payload}, resp)
		if err != nil {
			rt.Fatalf("encode %s response: %v", client.codec, err)
		}
		for i, question := range questions {
			name, e := question["name"].(string), want[i]
			var answer gjson.Result
			if client.codec == pbtOpenAIDe.codec {
				answer = gjson.GetBytes(out.Body, "answers").Array()[i]
				if answer.Get("name").Str != name {
					rt.Fatalf("answer %d is named %q, want %q: %s", i, answer.Get("name").Str, name, out.Body)
				}
			} else {
				answer = gjson.GetBytes(out.Body, "answers").Get(gjsonKeyOf(name))
			}
			switch question["type"] {
			case "predicate":
				if got := answer.Get("probability").Num + answer.Get("noul").Num; got != e.noul {
					rt.Fatalf("question %q probability = %v, want %v: %s", name, got, e.noul, out.Body)
				}
			case "choice":
				if answer.Get("choice").Str != e.choice {
					rt.Fatalf("question %q choice = %q, want %q: %s", name, answer.Get("choice").Str, e.choice, out.Body)
				}
				for j, option := range options {
					got := answer.Get("probabilities." + gjsonKeyOf(option)).Num
					if client.codec == pbtOpenAIDe.codec {
						got = answer.Get(`probabilities.#(value=="` + option + `").probability`).Num
					}
					if got != e.probs[j] {
						rt.Fatalf("question %q probability of %q = %v, want %v: %s", name, option, got, e.probs[j], out.Body)
					}
				}
			case "score":
				if answer.Get("score").Num != e.score {
					rt.Fatalf("question %q score = %v, want %v: %s", name, answer.Get("score").Num, e.score, out.Body)
				}
			}
		}
	})
}

func TestPropertyDecisionGoogleBlockedInput(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		client := rapid.SampledFrom([]pbtEndpointSpec{pbtOpenAIDe, pbtSystemOn}).Draw(rt, "client")
		questions := pbtDecisionQuestions(rt)
		req := pbtDecodeDecision(rt, client, questions)
		payload, _ := req.MarshalPayload()
		reason := rapid.SampledFrom([]string{"safety", "other", "blocklist", "prohibited_content", "image_safety"}).Draw(rt, "reason")
		blocked := map[string]any{"prompt_feedback": map[string]any{"block_reason": reason}}
		switch rapid.SampledFrom([]string{"empty", "null", "absent"}).Draw(rt, "answers") {
		case "empty":
			blocked["answers"] = map[string]any{}
		case "null":
			blocked["answers"] = nil
		}
		body, _ := json.Marshal(blocked)
		resp, _, err := pbtCodec(rt, pbtGoogle.codec).DecodeResponse(structure.Call{Model: pbtGoogle.model, Endpoint: pbtGoogle.endpoint, ClientCodec: client.codec, CanonicalRequest: payload}, pbtWire(body))
		if err != nil {
			rt.Fatalf("decode blocked response %s: %v", body, err)
		}
		out, _, err := pbtCodec(rt, client.codec).EncodeResponse(structure.Call{Model: client.model, Endpoint: client.endpoint, ClientCodec: client.codec, CanonicalRequest: payload}, resp)
		if err != nil {
			rt.Fatalf("encode %s response: %v", client.codec, err)
		}
		answers := gjson.GetBytes(out.Body, "answers")
		if client.codec == pbtSystemOn.codec {
			if !answers.IsObject() || len(answers.Map()) != 0 {
				rt.Fatalf("SystemOne answers must be empty: %s", out.Body)
			}
			return
		}
		list := answers.Array()
		if len(list) != len(questions) {
			rt.Fatalf("%d questions got %d answers: %s", len(questions), len(list), out.Body)
		}
		for i, answer := range list {
			if answer.Get("type").Str != "refusal" || answer.Get("name").Str != questions[i]["name"] {
				rt.Fatalf("answer %d is not the refusal of %q: %s", i, questions[i]["name"], out.Body)
			}
		}
	})
}
