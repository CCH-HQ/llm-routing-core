// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package voicemap

import "testing"

func TestMap(t *testing.T) {
	table := Default()
	cases := []struct {
		format, voice, want string
		changed             bool
	}{
		{"elevenlabs", "alloy", "21m00Tcm4TlvDq8ikWAM", true},
		{"elevenlabs", "onyx", "pNInz6obpgDQGcFmaJgB", true},
		{"elevenlabs", "", "21m00Tcm4TlvDq8ikWAM", true},

		{"elevenlabs", "EXAVITQu4vr4xnSDxMaL", "EXAVITQu4vr4xnSDxMaL", false},
		{"minimax", "echo", "male-qn-qingse", true},
		{"xai", "nova", "eve", true},
		{"google_gemini", "ash", "Charon", true},
		{"google_gemini", "Kore", "Kore", false},
		{"polly", "alloy", "Joanna", true},
		{"polly", "onyx", "Matthew", true},
		{"polly", "", "Joanna", true},
		{"polly", "Ruth", "Ruth", false},
		{"openai_compatible", "rex", "onyx", true},
		{"openai_compatible", "21m00Tcm4TlvDq8ikWAM", "nova", true},
		{"openai_compatible", "Charon", "onyx", true},
		{"openai_compatible", "", "alloy", true},

		{"deepgram", "alloy", "alloy", false},
		{"deepgram", "", "", false},
	}
	for _, c := range cases {
		got, changed := Map(table, c.format, c.voice)
		if got != c.want || changed != c.changed {
			t.Fatalf("Map(%s, %q) = %q, %v; want %q, %v", c.format, c.voice, got, changed, c.want, c.changed)
		}
	}
}

func TestDefaultCoversEveryOpenAIVoice(t *testing.T) {
	table := Default()
	for _, format := range []string{"elevenlabs", "minimax", "xai", "google_gemini", "polly"} {
		for _, voice := range append(append([]string(nil), openAIFeminineVoices...), openAIMasculineVoices...) {
			if _, ok := table[format][voice]; !ok {
				t.Fatalf("%s has no voice for OpenAI %q", format, voice)
			}
		}
	}
	shape := table.AsJSONValue()
	if group, ok := shape["xai"].(map[string]any); !ok || group[DefaultKey] != "eve" {
		t.Fatalf("json value = %#v", shape["xai"])
	}
}

func TestCloneIsDeep(t *testing.T) {
	table := Default()
	clone := table.Clone()
	clone["xai"]["alloy"] = "mutated"
	if table["xai"]["alloy"] != "eve" {
		t.Fatal("clone shares the voice groups")
	}
	if Table(nil).Clone() != nil {
		t.Fatal("clone of nil is not nil")
	}
}
