// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package vendorformat

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

// StructuredDetail handles structured detail.
func StructuredDetail(message string) ([]byte, bool) {
	text := strings.TrimSpace(message)
	if text == "" || !gjson.Valid(text) {
		return nil, false
	}
	parsed := gjson.Parse(text)
	switch {
	case parsed.IsObject() && parsed.Get("detail").Exists():
		return []byte(text), true
	case parsed.IsArray():
		body, err := json.Marshal(map[string]json.RawMessage{"detail": json.RawMessage(text)})
		if err != nil {
			return nil, false
		}
		return body, true
	}
	return nil, false
}

// EncodeDetailError encodes detail error into wire format.
func EncodeDetailError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	if body, ok := StructuredDetail(clientError.Message); ok {
		return body, nil
	}
	return json.Marshal(map[string]string{"detail": clientError.Message})
}
