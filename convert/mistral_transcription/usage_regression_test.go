// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistraltranscription

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestClientTranscriptUsage(t *testing.T) {
	cases := map[string]struct {
		usage string
		want  string
	}{
		"native usage is copied whole": {
			usage: `{"prompt_audio_seconds":7,"prompt_tokens":5,"completion_tokens":3,"total_tokens":8,"service_tier":"standard"}`,
			want:  `{"prompt_audio_seconds":7,"service_tier":"standard","prompt_tokens":5,"completion_tokens":3,"total_tokens":8}`,
		},
		"prompt_tokens that is not a number falls back to the duration": {
			usage: `{"prompt_tokens":{}}`,
			want:  `{"prompt_audio_seconds":4,"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}`,
		},
		"fractional prompt_audio_seconds keeps the token counts and reports the duration": {
			usage: `{"prompt_audio_seconds":3.2,"prompt_tokens":5,"completion_tokens":2}`,
			want:  `{"prompt_audio_seconds":4,"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}`,
		},
		"usage of another provider falls back to the duration": {
			usage: `{"type":"tokens","input_tokens":5,"output_tokens":3,"total_tokens":8}`,
			want:  `{"prompt_audio_seconds":4,"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			transcript := audioformat.Transcript{Text: "hi", Duration: structure.Ptr(3.2), Usage: json.RawMessage(tc.usage)}
			got, err := json.Marshal(clientTranscript("m", transcript).Usage)
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(got))

			frames, err := streamEncoder{model: "m"}.Done(transcript)
			require.NoError(t, err)
			require.Len(t, frames, 1)
			require.JSONEq(t, tc.want, gjson.GetBytes(frames[0].Data, "usage").Raw)
		})
	}
}
