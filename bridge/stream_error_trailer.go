// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

var _ protocol.StreamErrorTrailer = (*Adapter)(nil)

// StreamErrorTrailer handles stream error trailer.
func (a *Adapter) StreamErrorTrailer(data []byte) []byte {
	codec, err := a.bound()
	if err != nil || codec.ID() != "google_generate_content" || !gjson.GetBytes(data, "error").IsObject() {
		return nil
	}
	var line bytes.Buffer
	if err := json.Compact(&line, data); err != nil {
		return nil
	}
	line.WriteString("\n\n")
	return line.Bytes()
}
