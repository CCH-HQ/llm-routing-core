// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Auditor defines the interface for auditor.
type Auditor interface {
	AuditLossy(path, reason string)
	AuditTransformed(path, reason string)
}

type DecodeAudit struct {
	UnknownFields []UnknownField
	Presence      []PresenceFact

	DecodeLossy []AuditEntry
}

type UnknownField struct {
	WirePath string
	WireName string
	Value    json.RawMessage
}

type PresenceFact struct {
	Mapping  string
	WirePath string
	Kind     string
}

func (a *DecodeAudit) recordUnknownFields(body []byte, known map[string]bool) {
	gjson.ParseBytes(body).ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		if known[name] {
			return true
		}
		a.UnknownFields = append(a.UnknownFields, UnknownField{
			WirePath: "$." + name,
			WireName: name,
			Value:    json.RawMessage(value.Raw),
		})
		return true
	})
}

func (a *DecodeAudit) markPresent(body []byte, mapping, path string) {
	value := gjson.GetBytes(body, path)
	if !value.Exists() {
		return
	}
	fact := PresenceFact{Mapping: mapping, WirePath: "$." + path, Kind: structure.PresenceKind([]byte(value.Raw))}
	for _, existing := range a.Presence {
		if existing == fact {
			return
		}
	}
	a.Presence = append(a.Presence, fact)
}

type AuditRecorder struct {
	Entries []AuditEntry
}

type AuditEntry struct {
	Kind     string
	WirePath string
	Reason   string
}

const (
	AuditLossy       = "lossy"
	AuditTransformed = "transformed"
)

// AuditLossy handles audit lossy.
func (r *AuditRecorder) AuditLossy(path, reason string) {
	r.Entries = append(r.Entries, AuditEntry{Kind: AuditLossy, WirePath: path, Reason: reason})
}

// AuditTransformed handles audit transformed.
func (r *AuditRecorder) AuditTransformed(path, reason string) {
	r.Entries = append(r.Entries, AuditEntry{Kind: AuditTransformed, WirePath: path, Reason: reason})
}
