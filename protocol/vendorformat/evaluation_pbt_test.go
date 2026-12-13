// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package vendorformat

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

func genText(t *rapid.T, label string) string {
	return rapid.StringMatching(`[A-Za-z0-9 ,.!?'"\\/\n-]{0,40}`).Draw(t, label)
}

func genName(t *rapid.T, label string) string {
	return rapid.StringMatching(`[a-z][a-z0-9_]{0,12}`).Draw(t, label)
}

func genImageURL(t *rapid.T, label string) string {
	data := base64.StdEncoding.EncodeToString(rapid.SliceOfN(rapid.Byte(), 1, 24).Draw(t, label+":bytes"))
	switch rapid.IntRange(0, 2).Draw(t, label+":kind") {
	case 0:
		return "data:image/png;base64," + data
	case 1:
		return "data:image/jpeg;base64," + data
	}
	return "https://example.com/" + genName(t, label+":path") + ".png"
}

func genDecisionsPart(t *rapid.T, label string, kinds []string) map[string]any {
	kind := rapid.SampledFrom(kinds).Draw(t, label+":type")
	part := map[string]any{"type": kind}
	switch kind {
	case "input_text", "output_text":
		part["text"] = genText(t, label+":text")
	case "refusal":
		part["refusal"] = genText(t, label+":refusal")
	case "input_image":
		part["image_url"] = genImageURL(t, label+":image")
		if rapid.Bool().Draw(t, label+":detail?") {
			part["detail"] = rapid.SampledFrom([]string{"low", "high", "auto", "original"}).Draw(t, label+":detail")
		}
	}
	if (kind == "input_text" || kind == "input_image") && rapid.Bool().Draw(t, label+":breakpoint?") {
		part["prompt_cache_breakpoint"] = map[string]any{"mode": "explicit"}
	}
	return part
}

func genDecisionsContent(t *rapid.T, label string, kinds []string) any {
	if rapid.Bool().Draw(t, label+":string?") {
		return genText(t, label+":string")
	}
	n := rapid.IntRange(0, 3).Draw(t, label+":n")
	parts := make([]any, 0, n)
	for i := 0; i < n; i++ {
		parts = append(parts, genDecisionsPart(t, fmt.Sprintf("%s[%d]", label, i), kinds))
	}
	return parts
}

func genDecisionsItem(t *rapid.T, label string) map[string]any {
	item := map[string]any{}
	optional := func(key string) {
		if rapid.Bool().Draw(t, label+":"+key+"?") {
			item[key] = genName(t, label+":"+key)
		}
	}
	switch kind := rapid.SampledFrom([]string{"message", "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output"}).Draw(t, label+":kind"); kind {
	case "message":
		if rapid.Bool().Draw(t, label+":typed") {
			item["type"] = "message"
		}
		role := rapid.SampledFrom([]string{"user", "developer", "system", "assistant"}).Draw(t, label+":role")
		item["role"] = role
		kinds := map[string][]string{
			"user":      {"input_text", "input_image"},
			"developer": {"input_text"},
			"system":    {"input_text"},
			"assistant": {"output_text", "refusal"},
		}[role]
		item["content"] = genDecisionsContent(t, label+":content", kinds)
		if role == "assistant" && rapid.Bool().Draw(t, label+":phase?") {
			item["phase"] = rapid.SampledFrom([]string{"commentary", "final_answer"}).Draw(t, label+":phase")
		}
	case "function_call", "custom_tool_call":
		item["type"] = kind
		item["call_id"] = genName(t, label+":call_id")
		item["name"] = genName(t, label+":name")
		optional("namespace")
		optional("id")
		if rapid.Bool().Draw(t, label+":status?") {
			item["status"] = rapid.SampledFrom([]string{"in_progress", "completed", "incomplete"}).Draw(t, label+":status")
		}
		if kind == "function_call" {
			item["arguments"] = genText(t, label+":arguments")
		} else {
			item["input"] = genText(t, label+":input")
		}
	default:
		item["type"] = kind
		item["call_id"] = genName(t, label+":call_id")
		optional("id")
		item["output"] = genDecisionsContent(t, label+":output", []string{"input_text", "input_image"})
	}
	return item
}

func genDecisionsQuestion(t *rapid.T, label string, name *string) map[string]any {
	q := map[string]any{"instructions": genText(t, label+":instructions")}
	if name != nil {
		q["name"] = *name
	}
	switch rapid.SampledFrom([]string{"predicate", "choice", "score"}).Draw(t, label+":type") {
	case "predicate":
		q["type"] = "predicate"
	case "choice":
		q["type"] = "choice"
		n := rapid.IntRange(2, 5).Draw(t, label+":choices")
		boolean := rapid.Bool().Draw(t, label+":boolean")
		choices := []any{}
		if boolean {

			choices = append(choices, map[string]any{"value": true, "description": genText(t, label+":true") + "."}, map[string]any{"value": false})
		} else {
			for i := 0; i < n; i++ {
				choice := map[string]any{"value": "opt" + strconv.Itoa(i)}
				if rapid.Bool().Draw(t, fmt.Sprintf("%s:choice%d?", label, i)) {
					choice["description"] = genText(t, fmt.Sprintf("%s:choice%d", label, i)) + "."
				}
				choices = append(choices, choice)
			}
		}
		q["choices"] = choices
	case "score":
		q["type"] = "score"
		n := rapid.IntRange(2, 6).Draw(t, label+":levels")
		levels := make([]any, 0, n)
		for i := 0; i < n; i++ {
			level := map[string]any{"label": genName(t, fmt.Sprintf("%s:label%d", label, i))}
			if rapid.Bool().Draw(t, fmt.Sprintf("%s:level%d?", label, i)) {
				level["description"] = genText(t, fmt.Sprintf("%s:level%d", label, i)) + "."
			}
			levels = append(levels, level)
		}
		q["levels"] = levels
	}
	return q
}

func genDecisionsRequest(t *rapid.T) map[string]any {
	req := map[string]any{"model": "gpt-6-luna"}
	if rapid.Bool().Draw(t, "string input") {
		req["input"] = genText(t, "input")
	} else {
		n := rapid.IntRange(0, 5).Draw(t, "items")
		items := make([]any, 0, n)
		for i := 0; i < n; i++ {
			items = append(items, genDecisionsItem(t, fmt.Sprintf("item%d", i)))
		}
		req["input"] = items
	}
	n := rapid.IntRange(1, 4).Draw(t, "questions")
	questions := make([]any, 0, n)
	for i := 0; i < n; i++ {
		var name *string
		if rapid.Bool().Draw(t, fmt.Sprintf("named%d", i)) {
			s := "question_" + strconv.Itoa(i)
			name = &s
		}
		questions = append(questions, genDecisionsQuestion(t, fmt.Sprintf("q%d", i), name))
	}
	req["questions"] = questions
	if rapid.Bool().Draw(t, "safety?") {
		req["safety_identifier"] = genName(t, "safety")
	}
	if rapid.Bool().Draw(t, "cache key?") {
		req["prompt_cache_key"] = genName(t, "cache key")
	}
	if rapid.Bool().Draw(t, "cache options?") {
		req["prompt_cache_options"] = map[string]any{"ttl": "30m", "mode": rapid.SampledFrom([]string{"implicit", "explicit"}).Draw(t, "cache mode")}
	}
	return req
}

func withGeneratedNames(req map[string]any) map[string]any {
	for i, q := range req["questions"].([]any) {
		question := q.(map[string]any)
		if _, ok := question["name"]; !ok {
			question["name"] = "q" + strconv.Itoa(i)
		}
	}
	return req
}

func TestDecisionsRequestRoundTripProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		original := genDecisionsRequest(t)
		body, err := json.Marshal(original)
		require.NoError(t, err)
		req, model, err := DecodeEvaluationRequest(canonical.EvaluationFormatDecisions, body)
		require.NoError(t, err)
		require.NoError(t, req.Validate())
		back, err := EncodeEvaluationRequest(canonical.EvaluationFormatDecisions, model, req)
		require.NoError(t, err)
		want, err := json.Marshal(withGeneratedNames(original))
		require.NoError(t, err)
		require.JSONEq(t, string(want), string(back))

		again, _, err := DecodeEvaluationRequest(canonical.EvaluationFormatDecisions, back)
		require.NoError(t, err)
		require.Equal(t, normalizedNames(req), normalizedNames(again))
	})
}

func normalizedNames(req *canonical.EvaluationRequest) string {
	clone := *req
	facts := *req.Ext.DecisionFacts
	facts.Questions = append(facts.Questions[:0:0], facts.Questions...)
	for i := range facts.Questions {
		facts.Questions[i].Named = true
	}
	clone.Ext = &composite.RequestExt{DecisionFacts: &facts}
	out, err := json.Marshal(clone)
	if err != nil {
		panic(err)
	}
	return string(out)
}

func genSystemOneRequest(t *rapid.T) map[string]any {
	req := map[string]any{"model": rapid.SampledFrom([]string{"jev-latest", "jev-preview", "jev-1.14.0"}).Draw(t, "model")}
	assets := map[string]any{}
	references := []string{}
	for i, n := 0, rapid.IntRange(0, 2).Draw(t, "assets"); i < n; i++ {
		reference := "ref-" + strconv.Itoa(i) + "-" + genName(t, fmt.Sprintf("ref%d", i))
		references = append(references, reference)
		assets[reference] = map[string]any{
			"type":        "image",
			"format":      rapid.SampledFrom([]string{"png", "jpg", "jpeg"}).Draw(t, fmt.Sprintf("format%d", i)),
			"data_base64": base64.StdEncoding.EncodeToString(rapid.SliceOfN(rapid.Byte(), 1, 24).Draw(t, fmt.Sprintf("data%d", i))),
		}
	}
	switch rapid.IntRange(0, 2).Draw(t, "state kind") {
	case 0:
		state := genText(t, "state")
		for _, reference := range references {
			state += " " + reference
		}
		req["state"] = state
	case 1:
		state := map[string]any{"ticket": genText(t, "ticket"), "plan": genName(t, "plan")}
		for i, reference := range references {
			state["photo"+strconv.Itoa(i)] = reference
		}
		req["state"] = state
	default:
		state := []any{genText(t, "first")}
		for _, reference := range references {
			state = append(state, reference)
		}
		req["state"] = state
	}
	if len(assets) > 0 {
		req["assets"] = assets
	}
	questions := map[string]any{}
	for i, n := 0, rapid.IntRange(1, 4).Draw(t, "questions"); i < n; i++ {
		q := map[string]any{"instructions": genText(t, fmt.Sprintf("instructions%d", i))}
		switch rapid.SampledFrom([]string{"noul", "choice", "score"}).Draw(t, fmt.Sprintf("type%d", i)) {
		case "noul":
			q["type"] = "noul"
			if rapid.Bool().Draw(t, fmt.Sprintf("criteria%d?", i)) {
				q["criteria"] = map[string]any{"true": genText(t, fmt.Sprintf("true%d", i)), "false": genText(t, fmt.Sprintf("false%d", i))}
			}
		case "choice":
			q["type"] = "choice"
			criteria := map[string]any{}
			for j, m := 0, rapid.IntRange(1, 4).Draw(t, fmt.Sprintf("options%d", i)); j < m; j++ {
				var description any
				if rapid.Bool().Draw(t, fmt.Sprintf("option%d.%d?", i, j)) {
					description = genText(t, fmt.Sprintf("option%d.%d", i, j))
				}
				criteria["opt"+strconv.Itoa(j)] = description
			}
			q["criteria"] = criteria
		case "score":
			q["type"] = "score"
			criteria := []any{}
			for j, m := 0, rapid.IntRange(1, 5).Draw(t, fmt.Sprintf("levels%d", i)); j < m; j++ {
				criteria = append(criteria, genText(t, fmt.Sprintf("level%d.%d", i, j)))
			}
			q["criteria"] = criteria
		}
		questions["question_"+strconv.Itoa(i)] = q
	}
	req["questions"] = questions
	return req
}

func TestSystemOneRequestRoundTripProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		original := genSystemOneRequest(t)
		body, err := json.Marshal(original)
		require.NoError(t, err)
		req, model, err := DecodeEvaluationRequest(canonical.EvaluationFormatSystemOne, body)
		require.NoError(t, err)
		back, err := EncodeEvaluationRequest(canonical.EvaluationFormatSystemOne, model, req)
		require.NoError(t, err)
		require.JSONEq(t, string(body), string(back))
		headers := SystemOneHeaders(req)
		_, hasAssets := original["assets"]
		require.Equal(t, hasAssets, headers.Get(HeaderTypeSafeImages) == "true")
	})
}

func genAnswers(t *rapid.T, req *canonical.EvaluationRequest) *composite.DecisionResponse {
	questions, err := req.OrderedQuestions()
	require.NoError(t, err)
	result := NewDecisionResponse()
	probability := func(label string) float64 {
		return float64(rapid.IntRange(0, 1000).Draw(t, label)) / 1000
	}
	for _, question := range questions {
		if rapid.IntRange(0, 4).Draw(t, question.Name+":refusal") == 0 {
			result.Answers[question.Name] = v4.DecisionModelAnswer{Type: v4.DecisionModelAnswerTypeRefusal}
			continue
		}
		switch question.Type {
		case v4.DecisionModelQuestionTypeBoolean:
			p := probability(question.Name + ":p")
			result.Answers[question.Name] = v4.DecisionModelAnswer{Type: v4.DecisionModelAnswerTypeBoolean, Probability: &p}
		case v4.DecisionModelQuestionTypeChoice:
			options, err := question.Options()
			require.NoError(t, err)
			distribution := map[string]float64{}
			for _, option := range options {
				distribution[option.Value] = probability(question.Name + ":" + option.Value)
			}
			choice := options[rapid.IntRange(0, len(options)-1).Draw(t, question.Name+":choice")].Value
			result.Answers[question.Name] = v4.DecisionModelAnswer{Type: v4.DecisionModelAnswerTypeChoice, Choice: &choice, Probabilities: distribution}
			SetConfidence(result, question.Name, probability(question.Name+":confidence"))
		case v4.DecisionModelQuestionTypeScore:
			levels, err := question.Levels()
			require.NoError(t, err)
			distribution := map[string]float64{}
			for i := range levels {
				distribution[strconv.Itoa(i)] = probability(question.Name + ":" + strconv.Itoa(i))
			}
			score := probability(question.Name+":score") * float64(len(levels)-1)
			result.Answers[question.Name] = v4.DecisionModelAnswer{Type: v4.DecisionModelAnswerTypeScore, Score: &score, Probabilities: distribution}
			SetConfidence(result, question.Name, probability(question.Name+":confidence"))
		}
	}
	return result
}

func TestEvaluationAnswersRoundTripProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		body, err := json.Marshal(genDecisionsRequest(t))
		require.NoError(t, err)
		req, _, err := DecodeEvaluationRequest(canonical.EvaluationFormatDecisions, body)
		require.NoError(t, err)
		answers := genAnswers(t, req)
		resp := &canonical.Response{
			Model:      "model-x",
			Usage:      canonical.Usage{InputTokens: int64(rapid.IntRange(0, 5000).Draw(t, "input tokens"))},
			Resource:   canonical.CanonicalResource{OperationID: OperationEvaluationCreate},
			Evaluation: &canonical.EvaluationResult{Format: canonical.EvaluationFormatProjected, Request: req, Result: answers},
		}
		for _, format := range []string{canonical.EvaluationFormatDecisions, canonical.EvaluationFormatSystemOne} {
			encoded, err := EncodeEvaluationResponseAs(format, resp)
			require.NoError(t, err)
			decoded, err := DecodeEvaluationAnswers(format, encoded, req)
			require.NoError(t, err)
			require.Equal(t, answers.Answers, decoded.Answers, format)
			if answers.Ext != nil {
				require.Equal(t, answers.Ext.DecisionResultFacts.Confidence, decoded.Ext.DecisionResultFacts.Confidence, format)
			}
			facts, err := DecodeEvaluationResponse(format, encoded)
			require.NoError(t, err)
			require.Equal(t, resp.Usage.InputTokens, facts.Usage.InputTokens, format)
		}
	})
}
