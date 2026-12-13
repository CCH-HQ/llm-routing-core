// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"encoding/json"

	"github.com/tidwall/gjson"
)

// EmbeddingMedia reads the media selection fields of a Discovery Content.Part.
// Keep these separate from the payload so edits to text, bytes or URI survive.
func EmbeddingMedia(part gjson.Result) (json.RawMessage, error) {
	fields := mediaFields(part)
	if name := displayName(part); name != nil {
		fields["displayName"] = *name
	}
	if len(fields) == 0 {
		return nil, nil
	}
	return json.Marshal(fields)
}

// ApplyEmbeddingMedia accepts only media fields from the canonical part.
func ApplyEmbeddingMedia(part map[string]any, raw json.RawMessage) {
	meta := gjson.ParseBytes(raw)
	for key, value := range mediaFields(meta) {
		part[key] = value
	}
	if name := meta.Get("displayName"); name.Type == gjson.String {
		for _, key := range []string{"fileData", "inlineData"} {
			if blob, ok := part[key].(map[string]any); ok {
				blob["displayName"] = name.Str
			}
		}
	}
}

// V1EmbeddingMediaSupported checks the top-level Part extensions specific to v1beta.
func V1EmbeddingMediaSupported(raw json.RawMessage) bool {
	media := gjson.ParseBytes(raw)
	return !media.Get("audioTranscription").Exists() && !media.Get("imageMetadata").Exists() && !media.Get("displayName").Exists()
}
