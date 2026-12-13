// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package moderation

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const FormatModelArmor = "google_model_armor"

var (
	openAIFromModelArmor = []categoryMapping{
		{target: "sexual", sources: []string{"sexually_explicit", "csam"}},
		{target: "sexual/minors", sources: []string{"csam"}},
		{target: "hate", sources: []string{"hate_speech"}},
		{target: "harassment", sources: []string{"harassment"}},
		{target: "illicit", sources: []string{"dangerous", "malicious_uris"}},
	}
	mistralFromModelArmor = []categoryMapping{
		{target: "sexual", sources: []string{"sexually_explicit", "csam"}},
		{target: "hate_and_discrimination", sources: []string{"hate_speech"}},
		{target: "dangerous", sources: []string{"dangerous", "malicious_uris"}},
		{target: "jailbreaking", sources: []string{"pi_and_jailbreak"}},
		{target: "pii", sources: []string{"sdp"}},
	}
)

func confidenceScore(level string, matched bool) float64 {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case "HIGH":
		return 1.0
	case "MEDIUM_AND_ABOVE":
		return 0.66
	case "LOW_AND_ABOVE":
		return 0.33
	}
	if matched {
		return 1.0
	}
	return 0.0
}

func scoreConfidence(score float64) string {
	switch {
	case score >= 0.85:
		return "HIGH"
	case score >= 0.5:
		return "MEDIUM_AND_ABOVE"
	case score > 0:
		return "LOW_AND_ABOVE"
	default:
		return "CONFIDENCE_LEVEL_UNSPECIFIED"
	}
}

func decodeModelArmorRequest(root gjson.Result) (*Request, error) {
	item := root.Get("userPromptData")
	if !item.IsObject() {
		item = root.Get("modelResponseData")
	}
	if !item.IsObject() {
		return nil, fmt.Errorf("moderation decode request: userPromptData object is required")
	}
	hasText := item.Get("text").Exists() && item.Get("text").Type == gjson.String
	hasBytes := item.Get("byteItem").IsObject()
	if hasText == hasBytes {
		return nil, fmt.Errorf("moderation decode request: exactly one of userPromptData.text or byteItem must be set")
	}
	if hasBytes {
		return nil, &structure.UnsupportedError{
			Field:  "userPromptData.byteItem",
			Reason: "Model Armor byteItem binary input cannot be converted to text moderation formats",
		}
	}
	return &Request{Inputs: []string{item.Get("text").Str}, Single: true}, nil
}

func encodeModelArmorRequest(req *Request) ([]byte, error) {
	if req.ImageInputs > 0 {
		return nil, &structure.UnsupportedError{
			Field:  "input[].image_url",
			Reason: "Model Armor text prompt sanitization accepts text only",
		}
	}
	if req.Contextual != "" {
		return nil, &structure.UnsupportedError{
			Field:  "input",
			Reason: req.Contextual + ": use a model that serves Mistral chat moderation",
		}
	}
	if len(req.Inputs) != 1 {
		return nil, &structure.UnsupportedError{
			Field:  "input",
			Reason: fmt.Sprintf("Model Armor sanitizeUserPrompt screens exactly one prompt per request, got %d inputs", len(req.Inputs)),
		}
	}
	return sortedSonic.Marshal(map[string]any{
		"userPromptData": map[string]string{"text": req.Inputs[0]},
	})
}

func decodeModelArmorResponse(body []byte) (*Response, error) {
	sr := gjson.GetBytes(body, "sanitizationResult")
	if !sr.IsObject() {
		return nil, fmt.Errorf("model armor decode response: sanitizationResult is missing")
	}
	inv := strings.TrimSpace(sr.Get("invocationResult").String())
	if inv == "FAILURE" {
		return nil, fmt.Errorf("model armor decode response: sanitizationResult.invocationResult is FAILURE")
	}
	state := sr.Get("filterMatchState").String()
	flagged := state == "MATCH_FOUND"
	if inv != "" && inv != "SUCCESS" && !flagged {
		return nil, fmt.Errorf("model armor decode response: incomplete sanitizationResult.invocationResult %q without MATCH_FOUND", inv)
	}
	cats := map[string]bool{}
	scores := map[string]float64{}

	fr := sr.Get("filterResults")
	if rai := fr.Get("rai.raiFilterResult"); rai.IsObject() {
		rai.Get("raiFilterTypeResults").ForEach(func(k, v gjson.Result) bool {
			name := k.String()
			hit := v.Get("matchState").String() == "MATCH_FOUND"
			cats[name] = hit
			scores[name] = confidenceScore(v.Get("confidenceLevel").String(), hit)
			return true
		})
	}
	for _, pair := range [][2]string{
		{"csam", "csam.csamFilterFilterResult"},
		{"pi_and_jailbreak", "pi_and_jailbreak.piAndJailbreakFilterResult"},
		{"malicious_uris", "malicious_uris.maliciousUriFilterResult"},
		{"sdp", "sdp.sdpFilterResult.inspectResult"},
	} {
		sub := fr.Get(pair[1])
		if !sub.IsObject() {
			continue
		}
		hit := sub.Get("matchState").String() == "MATCH_FOUND"
		cats[pair[0]] = hit
		scores[pair[0]] = confidenceScore(sub.Get("confidenceLevel").String(), hit)
	}

	return &Response{
		Results: []Verdict{{
			Flagged:        &flagged,
			Categories:     cats,
			CategoryScores: scores,
		}},
	}, nil
}

func encodeModelArmorResponse(resp *Response) ([]byte, error) {
	var v Verdict
	if len(resp.Results) > 0 {
		v = resp.Results[0]
	}
	flagged := Flagged(v)
	state := "NO_MATCH_FOUND"
	if flagged {
		state = "MATCH_FOUND"
	}

	raiMap := map[string]any{}
	raiHit := false
	for _, mapping := range []struct {
		armor   string
		sources []string
	}{
		{"sexually_explicit", []string{"sexually_explicit", "sexual", "sexual/minors", "Sexual"}},
		{"hate_speech", []string{"hate_speech", "hate", "hate/threatening", "hate_and_discrimination", "Hate"}},
		{"harassment", []string{"harassment", "harassment/threatening"}},
		{"dangerous", []string{"dangerous", "illicit", "illicit/violent", "criminal", "dangerous_and_criminal_content", "violence", "violence/graphic", "violence_and_threats", "Violence", "SelfHarm"}},
	} {
		hit := false
		best := 0.0
		for _, src := range mapping.sources {
			if v.Categories[src] {
				hit = true
			}
			if sc, ok := v.CategoryScores[src]; ok && sc > best {
				best = sc
			}
		}
		ms := "NO_MATCH_FOUND"
		if hit {
			ms = "MATCH_FOUND"
			raiHit = true
		}
		entry := map[string]any{"matchState": ms}
		if best > 0 || hit {
			if best == 0 && hit {
				best = 1.0
			}
			entry["confidenceLevel"] = scoreConfidence(best)
		}
		raiMap[mapping.armor] = entry
	}
	raiState := "NO_MATCH_FOUND"
	if raiHit {
		raiState = "MATCH_FOUND"
	}
	filterResults := map[string]any{
		"rai": map[string]any{
			"raiFilterResult": map[string]any{
				"executionState":       "EXECUTION_SUCCESS",
				"matchState":           raiState,
				"raiFilterTypeResults": raiMap,
			},
		},
	}
	if v.Categories["jailbreaking"] || v.Categories["pi_and_jailbreak"] {
		filterResults["pi_and_jailbreak"] = map[string]any{
			"piAndJailbreakFilterResult": map[string]any{
				"executionState":  "EXECUTION_SUCCESS",
				"matchState":      "MATCH_FOUND",
				"confidenceLevel": scoreConfidence(max(v.CategoryScores["jailbreaking"], v.CategoryScores["pi_and_jailbreak"])),
			},
		}
	}
	return sortedSonic.Marshal(map[string]any{
		"sanitizationResult": map[string]any{
			"filterMatchState": state,
			"invocationResult": "SUCCESS",
			"filterResults":    filterResults,
		},
	})
}
