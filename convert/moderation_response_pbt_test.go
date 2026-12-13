// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var pbtOpenAICategories = []string{
	"harassment", "harassment/threatening", "hate", "hate/threatening", "illicit", "illicit/violent",
	"self-harm", "self-harm/instructions", "self-harm/intent", "sexual", "sexual/minors", "violence", "violence/graphic",
}

var (
	pbtMistral2411 = []string{"sexual", "hate_and_discrimination", "violence_and_threats", "dangerous_and_criminal_content", "selfharm", "health", "financial", "law", "pii"}
	pbtMistral2603 = []string{"sexual", "hate_and_discrimination", "violence_and_threats", "dangerous", "criminal", "selfharm", "health", "financial", "law", "pii", "jailbreaking"}
)

type pbtVerdict struct {
	categories map[string]bool
	scores     map[string]float64
}

func pbtModerationVerdict(rt *rapid.T, vocabulary []string) pbtVerdict {
	v := pbtVerdict{categories: map[string]bool{}, scores: map[string]float64{}}
	for _, name := range vocabulary {
		if !rapid.Bool().Draw(rt, "has_"+name) {
			continue
		}
		score := float64(rapid.IntRange(0, 1000).Draw(rt, "score_"+name)) / 1000
		v.categories[name], v.scores[name] = score >= 0.5, score
	}
	if rapid.Bool().Draw(rt, "extra") {
		v.categories["garden_gnomes"], v.scores["garden_gnomes"] = true, 0.75
	}
	return v
}

func pbtModerationResponseBody(model string, verdicts []pbtVerdict, flagged bool) []byte {
	results := make([]map[string]any, 0, len(verdicts))
	for _, v := range verdicts {
		result := map[string]any{"categories": v.categories, "category_scores": v.scores}
		if flagged {
			result["flagged"] = slices.Contains(slices.Collect(maps.Values(v.categories)), true)
		}
		results = append(results, result)
	}
	body, _ := json.Marshal(map[string]any{"id": "modr-lamp", "model": model, "results": results})
	return body
}

func pbtModerationRecode(rt *rapid.T, src, dst pbtEndpointSpec, body []byte) gjson.Result {
	resp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(body))
	if err != nil {
		rt.Fatalf("decode %s response %s: %v", src.codec, body, err)
	}
	out, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, resp)
	if err != nil {
		rt.Fatalf("encode %s response for %s: %v", src.codec, dst.codec, err)
	}
	return gjson.ParseBytes(out.Body)
}

func TestPropertyModerationOpenAIShapedResult(t *testing.T) {
	openai := pbtModerationSpecs[0]
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pbtModerationSpecs).Draw(rt, "src")
		vocabulary := pbtOpenAICategories
		if src.codec != "openai_moderation" {
			vocabulary = rapid.SampledFrom([][]string{pbtMistral2411, pbtMistral2603}).Draw(rt, "vocabulary")
		}
		verdicts := make([]pbtVerdict, rapid.IntRange(1, 3).Draw(rt, "results"))
		for i := range verdicts {
			verdicts[i] = pbtModerationVerdict(rt, vocabulary)
		}
		out := pbtModerationRecode(rt, src, openai, pbtModerationResponseBody(src.model, verdicts, src.codec == "openai_moderation"))
		results := out.Get("results").Array()
		if len(results) != len(verdicts) {
			rt.Fatalf("%d results became %d: %s", len(verdicts), len(results), out.Raw)
		}
		for i, result := range results {
			upstream := verdicts[i]
			if result.Get("flagged").Type != gjson.True && result.Get("flagged").Type != gjson.False {
				rt.Fatalf("result %d has no boolean flagged: %s", i, result.Raw)
			}
			anyHit := slices.Contains(slices.Collect(maps.Values(upstream.categories)), true)
			if result.Get("flagged").Bool() != anyHit {
				rt.Fatalf("result %d flagged = %v, want %v: %s", i, result.Get("flagged").Bool(), anyHit, result.Raw)
			}
			upstreamScores := slices.Collect(maps.Values(upstream.scores))
			for _, name := range pbtOpenAICategories {
				key := gjsonKeyOf(name)
				category, score, applied := result.Get("categories."+key), result.Get("category_scores."+key), result.Get("category_applied_input_types."+key)
				if !category.Exists() || score.Type != gjson.Number || !applied.IsArray() {
					rt.Fatalf("result %d lacks required category %q: %s", i, name, result.Raw)
				}
				if score.Num != 0 && !slices.Contains(upstreamScores, score.Num) {
					rt.Fatalf("result %d has a score %v for %q that no upstream category has: %s", i, score.Num, name, result.Raw)
				}
				if src.codec != "openai_moderation" {
					for _, inputType := range applied.Array() {
						if inputType.Str != "text" {
							rt.Fatalf("result %d applies %q to input type %q: %s", i, name, inputType.Str, result.Raw)
						}
					}
				}
			}
			for name, hit := range upstream.categories {
				key := gjsonKeyOf(name)
				if got := result.Get("categories." + key); !got.Exists() || got.Bool() != hit {
					rt.Fatalf("result %d lost upstream category %q: %s", i, name, result.Raw)
				}
				if got := result.Get("category_scores." + key); got.Num != upstream.scores[name] {
					rt.Fatalf("result %d changed the score of %q: %s", i, name, result.Raw)
				}
			}
			if src.codec == "openai_moderation" {
				continue
			}

			wantHit, wantScore, evaluated := false, 0.0, false
			for _, source := range []string{"dangerous_and_criminal_content", "dangerous", "criminal"} {
				if hit, ok := upstream.categories[source]; ok {
					evaluated, wantHit, wantScore = true, wantHit || hit, max(wantScore, upstream.scores[source])
				}
			}
			if result.Get("categories.illicit").Bool() != wantHit || result.Get("category_scores.illicit").Num != wantScore {
				rt.Fatalf("result %d illicit = %v / %v, want %v / %v: %s", i, result.Get("categories.illicit").Bool(), result.Get("category_scores.illicit").Num, wantHit, wantScore, result.Raw)
			}
			if applied := result.Get("category_applied_input_types.illicit").Array(); (len(applied) == 1) != evaluated {
				rt.Fatalf("result %d illicit applied types = %v, evaluated = %v", i, applied, evaluated)
			}
		}
	})
}

func TestPropertyModerationMistralShapedResult(t *testing.T) {
	sources := map[string][]string{
		"sexual":                         {"sexual", "sexual/minors"},
		"hate_and_discrimination":        {"hate", "hate/threatening"},
		"violence_and_threats":           {"violence", "violence/graphic", "harassment/threatening", "hate/threatening"},
		"selfharm":                       {"self-harm", "self-harm/intent", "self-harm/instructions"},
		"criminal":                       {"illicit", "illicit/violent"},
		"dangerous_and_criminal_content": {"illicit", "illicit/violent"},
	}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pbtModerationSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtModerationSpecs[1:]).Draw(rt, "dst")
		vocabulary := pbtOpenAICategories
		if src.codec != "openai_moderation" {
			vocabulary = rapid.SampledFrom([][]string{pbtMistral2411, pbtMistral2603}).Draw(rt, "vocabulary")
		}
		upstream := pbtModerationVerdict(rt, vocabulary)
		out := pbtModerationRecode(rt, src, dst, pbtModerationResponseBody(src.model, []pbtVerdict{upstream}, src.codec == "openai_moderation"))
		result := out.Get("results.0")
		members := 0
		result.ForEach(func(key, _ gjson.Result) bool {
			members++
			if key.Str != "categories" && key.Str != "category_scores" {
				rt.Fatalf("a Mistral result has member %q: %s", key.Str, result.Raw)
			}
			return true
		})
		if members != 2 || len(out.Get("results").Array()) != 1 {
			rt.Fatalf("a Mistral result must have exactly categories and category_scores: %s", out.Raw)
		}
		upstreamScores := slices.Collect(maps.Values(upstream.scores))
		result.Get("category_scores").ForEach(func(name, score gjson.Result) bool {
			if !slices.Contains(upstreamScores, score.Num) {
				rt.Fatalf("score %v of %q is not an upstream score: %s", score.Num, name.Str, result.Raw)
			}
			return true
		})
		for name, hit := range upstream.categories {
			if _, mapped := sources[name]; mapped && src.codec == "openai_moderation" {
				continue
			}
			if got := result.Get("categories." + gjsonKeyOf(name)); !got.Exists() || got.Bool() != hit {
				rt.Fatalf("lost upstream category %q: %s", name, result.Raw)
			}
		}
		if src.codec != "openai_moderation" {
			return
		}
		for target, from := range sources {
			wantHit, wantScore, evaluated := false, 0.0, false
			for _, source := range from {
				if hit, ok := upstream.categories[source]; ok {
					evaluated, wantHit, wantScore = true, wantHit || hit, max(wantScore, upstream.scores[source])
				}
			}
			category, score := result.Get("categories."+target), result.Get("category_scores."+target)
			if category.Exists() != evaluated || score.Exists() != evaluated {
				rt.Fatalf("%q present = %v, sources evaluated = %v: %s", target, category.Exists(), evaluated, result.Raw)
			}
			if evaluated && (category.Bool() != wantHit || score.Num != wantScore) {
				rt.Fatalf("%q = %v / %v, want %v / %v: %s", target, category.Bool(), score.Num, wantHit, wantScore, result.Raw)
			}
		}
		for _, absent := range []string{"dangerous", "health", "financial", "law", "pii", "jailbreaking", "hate_and_discrimination/harassment"} {
			if result.Get("categories." + gjsonKeyOf(absent)).Exists() {
				rt.Fatalf("%q has no OpenAI source and must be absent: %s", absent, result.Raw)
			}
		}
	})
}

func TestPropertyModerationNullCategoryIsNotEvaluated(t *testing.T) {
	openai, mistral := pbtModerationSpecs[0], pbtModerationSpecs[1]
	rapid.Check(t, func(rt *rapid.T) {
		nulls := rapid.SampledFrom([][]string{{"illicit"}, {"illicit/violent"}, {"illicit", "illicit/violent"}}).Draw(rt, "nulls")
		score := float64(rapid.IntRange(500, 1000).Draw(rt, "score")) / 1000
		categories := map[string]any{"violence": true}
		scores := map[string]any{"violence": score}
		for _, name := range nulls {
			categories[name], scores[name] = nil, nil
		}
		body, _ := json.Marshal(map[string]any{"id": "modr-book", "model": openai.model, "results": []any{map[string]any{"flagged": true, "categories": categories, "category_scores": scores}}})

		toOpenAI := pbtModerationRecode(rt, openai, openai, body).Get("results.0")
		for _, name := range nulls {
			key := gjsonKeyOf(name)
			if toOpenAI.Get("categories."+key).Type != gjson.False || toOpenAI.Get("category_scores."+key).Num != 0 || len(toOpenAI.Get("category_applied_input_types."+key).Array()) != 0 {
				rt.Fatalf("null category %q must read as not evaluated: %s", name, toOpenAI.Raw)
			}
		}
		toMistral := pbtModerationRecode(rt, openai, mistral, body).Get("results.0")
		if len(nulls) == 2 && (toMistral.Get("categories.criminal").Exists() || toMistral.Get("categories.dangerous_and_criminal_content").Exists()) {
			rt.Fatalf("criminal has no evaluated source and must be absent: %s", toMistral.Raw)
		}
		if !toMistral.Get("categories.violence_and_threats").Bool() || toMistral.Get("category_scores.violence_and_threats").Num != score {
			rt.Fatalf("violence must map to violence_and_threats: %s", toMistral.Raw)
		}
	})
}

func gjsonKeyOf(name string) string {
	out := make([]byte, 0, len(name))
	for i := range len(name) {
		switch name[i] {
		case '.', '*', '?', '|', '#', '@', '\\':
			out = append(out, '\\')
		}
		out = append(out, name[i])
	}
	return string(out)
}
