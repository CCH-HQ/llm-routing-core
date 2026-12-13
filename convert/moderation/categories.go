// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package moderation

import "math"

var openAICategories = []string{
	"harassment", "harassment/threatening", "hate", "hate/threatening", "illicit", "illicit/violent",
	"self-harm", "self-harm/instructions", "self-harm/intent", "sexual", "sexual/minors", "violence", "violence/graphic",
}

type categoryMapping struct {
	target  string
	sources []string
}

var openAIFromMistral = []categoryMapping{
	{target: "hate", sources: []string{"hate_and_discrimination", "Hate"}},
	{target: "violence", sources: []string{"violence_and_threats", "Violence"}},
	{target: "illicit", sources: []string{"dangerous_and_criminal_content", "dangerous", "criminal"}},
	{target: "self-harm", sources: []string{"selfharm", "SelfHarm"}},
	{target: "sexual", sources: []string{"sexual", "Sexual"}},
}

var mistralFromOpenAI = []categoryMapping{
	{target: "sexual", sources: []string{"sexual", "sexual/minors", "Sexual"}},
	{target: "hate_and_discrimination", sources: []string{"hate", "hate/threatening", "Hate"}},
	{target: "violence_and_threats", sources: []string{"violence", "violence/graphic", "harassment/threatening", "hate/threatening", "Violence"}},
	{target: "selfharm", sources: []string{"self-harm", "self-harm/intent", "self-harm/instructions", "SelfHarm"}},
	{target: "criminal", sources: []string{"illicit", "illicit/violent"}},
	{target: "dangerous_and_criminal_content", sources: []string{"illicit", "illicit/violent"}},
}

type AzureCategoryAnalysis struct {
	Category string `json:"category"`
	Severity int    `json:"severity"`
}

var azureFromOther = []categoryMapping{
	{target: "Hate", sources: []string{"Hate", "hate", "hate/threatening", "hate_and_discrimination", "hate_speech"}},
	{target: "SelfHarm", sources: []string{"SelfHarm", "self-harm", "self-harm/intent", "self-harm/instructions", "selfharm"}},
	{target: "Sexual", sources: []string{"Sexual", "sexual", "sexual/minors", "sexually_explicit", "csam"}},
	{target: "Violence", sources: []string{"Violence", "violence", "violence/graphic", "harassment/threatening", "hate/threatening", "violence_and_threats", "dangerous"}},
}

func mapCategories[V any](upstream map[string]V, mappings []categoryMapping, combine func(a, b V) V, extra int) map[string]V {
	out := make(map[string]V, len(upstream)+extra)
	for name, value := range upstream {
		out[name] = value
	}
	for _, mapping := range mappings {
		var merged V
		found, own := false, false
		for _, source := range mapping.sources {
			value, ok := upstream[source]
			if !ok {
				continue
			}
			own = own || source == mapping.target
			if found {
				merged = combine(merged, value)
			} else {
				merged, found = value, true
			}
		}
		if !found {
			continue
		}
		if _, exists := upstream[mapping.target]; exists && !own {
			continue
		}
		out[mapping.target] = merged
	}
	return out
}

func anyHit(a, b bool) bool { return a || b }

func highestScore(a, b float64) float64 { return max(a, b) }

// OpenAIVerdict handles open ai verdict.
func OpenAIVerdict(verdict Verdict) (map[string]bool, map[string]float64, map[string][]string) {
	categories := mapCategories(mapCategories(verdict.Categories, openAIFromMistral, anyHit, len(openAICategories)), openAIFromModelArmor, anyHit, len(openAICategories))
	scores := mapCategories(mapCategories(verdict.CategoryScores, openAIFromMistral, highestScore, len(openAICategories)), openAIFromModelArmor, highestScore, len(openAICategories))
	applied := make(map[string][]string, len(verdict.CategoryAppliedInputTypes)+len(openAICategories))
	for name, types := range verdict.CategoryAppliedInputTypes {
		applied[name] = types
	}
	for _, name := range openAICategories {
		_, hasCategory := categories[name]
		_, hasScore := scores[name]
		if !hasCategory {
			categories[name] = false
		}
		if !hasScore {
			scores[name] = 0
		}
		if _, ok := applied[name]; ok {
			continue
		}
		if hasCategory || hasScore {
			applied[name] = []string{"text"}
		} else {
			applied[name] = []string{}
		}
	}
	return categories, scores, applied
}

// MistralVerdict handles mistral verdict.
func MistralVerdict(verdict Verdict) (map[string]bool, map[string]float64) {
	return mapCategories(mapCategories(verdict.Categories, mistralFromOpenAI, anyHit, len(mistralFromOpenAI)), mistralFromModelArmor, anyHit, len(mistralFromModelArmor)),
		mapCategories(mapCategories(verdict.CategoryScores, mistralFromOpenAI, highestScore, len(mistralFromOpenAI)), mistralFromModelArmor, highestScore, len(mistralFromModelArmor))
}

// AzureContentSafetyVerdict handles azure content safety verdict.
func AzureContentSafetyVerdict(verdict Verdict) []AzureCategoryAnalysis {
	out := make([]AzureCategoryAnalysis, 0, len(azureFromOther))
	for _, m := range azureFromOther {
		if rawScore, native := verdict.CategoryScores[m.target]; native {
			sev := int(math.Round(rawScore * 6))
			sev = max(0, min(6, sev))
			if hit, hasHit := verdict.Categories[m.target]; hasHit {
				if hit && sev < 2 {
					sev = 2
				} else if !hit && sev >= 2 {
					sev = 0
				}
			}
			out = append(out, AzureCategoryAnalysis{Category: m.target, Severity: sev})
			continue
		}
		var maxScore float64
		hasScore, anyFlagged, hasCategory := false, false, false
		for _, src := range m.sources {
			if s, ok := verdict.CategoryScores[src]; ok {
				if !hasScore || s > maxScore {
					maxScore = s
				}
				hasScore = true
			}
			if c, ok := verdict.Categories[src]; ok {
				anyFlagged = anyFlagged || c
				hasCategory = true
			}
		}
		sev := 0
		if hasScore {
			clamped := max(0, min(1, maxScore))
			sev = int(math.Round(clamped*3)) * 2
		}
		if hasCategory {
			if anyFlagged && sev < 2 {
				sev = 2
			} else if !anyFlagged {
				sev = 0
			}
		}
		out = append(out, AzureCategoryAnalysis{Category: m.target, Severity: sev})
	}
	return out
}
