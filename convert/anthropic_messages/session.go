// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"strings"

	"github.com/tidwall/gjson"
)

// SessionIDFromUserID handles session ID from user ID.
func SessionIDFromUserID(userID string) string {
	raw := strings.TrimSpace(userID)
	if raw == "" || !gjson.Valid(raw) {
		return ""
	}
	inner := gjson.Parse(raw)
	if !inner.IsObject() {
		return ""
	}
	var sessionID gjson.Result
	inner.ForEach(func(key, value gjson.Result) bool {
		if key.Str == "session_id" {
			sessionID = value
		}
		return true
	})
	if sessionID.Type != gjson.String {
		return ""
	}
	return strings.TrimSpace(sessionID.Str)
}
