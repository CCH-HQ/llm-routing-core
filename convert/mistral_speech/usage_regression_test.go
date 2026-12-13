// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistralspeech

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestStreamDoneUsage(t *testing.T) {
	cases := map[string]struct {
		usage string
		want  string
	}{
		"native usage is copied whole": {
			usage: `{"prompt_tokens":5,"completion_tokens":3,"total_tokens":9,"service_tier":"standard"}`,
			want:  `{"service_tier":"standard","prompt_tokens":5,"completion_tokens":3,"total_tokens":9}`,
		},
		"native usage without total_tokens keeps the computed total": {
			usage: `{"prompt_tokens":5,"completion_tokens":3}`,
			want:  `{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}`,
		},
		"prompt_tokens that is not a number keeps the counts read leniently": {
			usage: `{"prompt_tokens":{},"completion_tokens":3}`,
			want:  `{"prompt_tokens":0,"completion_tokens":3,"total_tokens":3}`,
		},
		"service_tier of the wrong type keeps the counts read leniently": {
			usage: `{"prompt_tokens":5,"completion_tokens":3,"service_tier":1}`,
			want:  `{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			frames, err := streamEncoder{}.Done(json.RawMessage(tc.usage))
			require.NoError(t, err)
			require.Len(t, frames, 1)
			require.JSONEq(t, tc.want, gjson.GetBytes(frames[0].Data, "usage").Raw)
		})
	}
}
