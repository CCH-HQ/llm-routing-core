// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package voicemap provides voicemap primitives.
package voicemap

const DefaultKey = "*"

type Table map[string]map[string]string

var (
	openAIFeminineVoices  = []string{"alloy", "coral", "nova", "sage", "shimmer"}
	openAIMasculineVoices = []string{"ash", "ballad", "echo", "fable", "onyx", "verse"}
)

// Default handles default.
func Default() Table {
	targets := map[string][2]string{
		"elevenlabs":    {"21m00Tcm4TlvDq8ikWAM", "pNInz6obpgDQGcFmaJgB"},
		"minimax":       {"female-shaonv", "male-qn-qingse"},
		"xai":           {"eve", "rex"},
		"google_gemini": {"Kore", "Charon"},
		"polly":         {"Joanna", "Matthew"},
	}
	table := Table{}
	openAI := map[string]string{DefaultKey: "alloy"}
	for format, voices := range targets {
		group := map[string]string{DefaultKey: voices[0]}
		for _, voice := range openAIFeminineVoices {
			group[voice] = voices[0]
		}
		for _, voice := range openAIMasculineVoices {
			group[voice] = voices[1]
		}
		table[format] = group
		openAI[voices[0]] = "nova"
		openAI[voices[1]] = "onyx"
	}
	table["openai_compatible"] = openAI
	return table
}

// Map handles map.
func Map(table Table, targetFormat, voice string) (string, bool) {
	group := table[targetFormat]
	if voice == "" {
		mapped, ok := group[DefaultKey]
		return mapped, ok && mapped != ""
	}
	mapped, ok := group[voice]
	if !ok || mapped == "" || mapped == voice {
		return voice, false
	}
	return mapped, true
}

// AsJSONValue handles as JSON value.
func (t Table) AsJSONValue() map[string]any {
	out := make(map[string]any, len(t))
	for format, group := range t {
		members := make(map[string]any, len(group))
		for from, to := range group {
			members[from] = to
		}
		out[format] = members
	}
	return out
}

// Clone handles clone.
func (t Table) Clone() Table {
	if t == nil {
		return nil
	}
	out := make(Table, len(t))
	for format, group := range t {
		members := make(map[string]string, len(group))
		for from, to := range group {
			members[from] = to
		}
		out[format] = members
	}
	return out
}
