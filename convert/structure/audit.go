// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"bytes"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	FeatureFieldAuditLossy       = "fieldAudit.lossy"
	FeatureFieldAuditTransformed = "fieldAudit.transformed"
)

// AuditLossy handles audit lossy.
func (x *Exchange) AuditLossy(path, reason string) {
	x.Warn(Warning{Type: "unsupported", Feature: FeatureFieldAuditLossy, Details: path, Message: reason})
}

// AuditTransformed handles audit transformed.
func (x *Exchange) AuditTransformed(path, reason string) {
	x.Warn(Warning{Type: "compatibility", Feature: FeatureFieldAuditTransformed, Details: path, Message: reason})
}

// Unsupported handles unsupported.
func (x *Exchange) Unsupported(feature, details string) {
	x.Warn(Warning{Type: "unsupported", Feature: feature, Details: details})
}

type UnprocessableError struct {
	Reason string
	Final  bool
}

func (e *UnprocessableError) Error() string { return e.Reason }

const (
	PresenceNull           = "null"
	PresenceFalse          = "false"
	PresenceTrue           = "true"
	PresenceZero           = "zero"
	PresenceNonZero        = "non_zero"
	PresenceEmptyString    = "empty_string"
	PresenceNonEmptyString = "non_empty_string"
	PresenceEmptyArray     = "empty_array"
	PresenceNonEmptyArray  = "non_empty_array"
	PresenceEmptyObject    = "empty_object"
	PresenceNonEmptyObject = "non_empty_object"
	PresencePresent        = "present"
)

// PresenceKind handles presence kind.
func PresenceKind(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || !gjson.ValidBytes(trimmed) {
		return PresencePresent
	}
	switch trimmed[0] {
	case 'n':
		return PresenceNull
	case 't':
		return PresenceTrue
	case 'f':
		return PresenceFalse
	case '"':
		if len(trimmed) == len(`""`) {
			return PresenceEmptyString
		}
		return PresenceNonEmptyString
	case '[':
		if gjson.GetBytes(trimmed, "#").Int() == 0 {
			return PresenceEmptyArray
		}
		return PresenceNonEmptyArray
	case '{':
		if gjson.GetBytes(trimmed, "@keys|#").Int() == 0 {
			return PresenceEmptyObject
		}
		return PresenceNonEmptyObject
	}
	switch strings.TrimSpace(string(trimmed)) {
	case "0", "0.0", "0.00", "-0", "-0.0":
		return PresenceZero
	}
	return PresenceNonZero
}
