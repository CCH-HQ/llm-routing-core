// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"

	"github.com/tidwall/gjson"
)

//go:embed field_notes.json
var fieldNotesJSON []byte

var (
	fieldNotesOnce  sync.Once
	fieldNotesIndex map[string][][3]string
	fieldNotesErr   error
)

func loadFieldNotes() (map[string][][3]string, error) {
	fieldNotesOnce.Do(func() {
		fieldNotesErr = json.Unmarshal(fieldNotesJSON, &fieldNotesIndex)
	})
	return fieldNotesIndex, fieldNotesErr
}

func rawFields(operationID string, in Input) ([]FieldNote, error) {
	index, err := loadFieldNotes()
	if err != nil {
		return nil, err
	}
	notes := index[operationID]
	out := make([]FieldNote, 0, len(notes))
	for _, n := range notes {
		note := FieldNote{Direction: n[0], WirePath: n[1], SemanticField: n[2]}
		body := in.Request
		if note.Direction == "response" {
			body = in.Response
		}
		if path, ok := gjsonPath(note.WirePath); ok && gjson.ValidBytes(body) {
			if v := gjson.GetBytes(body, path); v.Exists() {
				note.Value = previewRaw(v)
			}
		}
		out = append(out, note)
	}
	return out, nil
}

func gjsonPath(wirePath string) (string, bool) {
	rest, ok := strings.CutPrefix(wirePath, "$.")
	if !ok {
		return "", false
	}
	rest = strings.ReplaceAll(rest, "[]", ".#")
	return rest, rest != ""
}

func previewRaw(v gjson.Result) json.RawMessage {
	const limit = 2048
	if len(v.Raw) <= limit {
		return json.RawMessage(v.Raw)
	}
	encoded, err := json.Marshal(preview(v.Raw, limit) + " (truncated)")
	if err != nil {
		panic(err)
	}
	return encoded
}
