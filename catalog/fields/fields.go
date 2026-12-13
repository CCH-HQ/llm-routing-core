// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package fields provides fields primitives.
package fields

import (
	"sort"
	"strings"

	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
)

// Key handles key.
func Key(endpoint string, surface fieldsgen.FieldSurface, path string) string {
	return endpoint + ":" + string(surface) + ":" + path
}

// Lookup handles lookup.
func Lookup(endpoint string, surface fieldsgen.FieldSurface, path string) (*fieldsgen.Field, bool, error) {
	cat, err := fieldsgen.Load()
	if err != nil {
		return nil, false, err
	}
	i, ok := cat.Index[Key(endpoint, surface, path)]
	if !ok {
		return nil, false, nil
	}
	return &cat.Fields[i], true, nil
}

// Of handles of.
func Of(endpoint string, surface fieldsgen.FieldSurface) ([]*fieldsgen.Field, error) {
	cat, err := fieldsgen.Load()
	if err != nil {
		return nil, err
	}
	prefix := endpoint + ":"
	if surface != "" {
		prefix += string(surface) + ":"
	}
	start := sort.Search(len(cat.Fields), func(i int) bool { return cat.Fields[i].Key >= prefix })
	var out []*fieldsgen.Field
	for i := start; i < len(cat.Fields) && strings.HasPrefix(cat.Fields[i].Key, prefix); i++ {
		out = append(out, &cat.Fields[i])
	}
	return out, nil
}

// Sensitivity handles sensitivity.
func Sensitivity(endpoint string, surface fieldsgen.FieldSurface, path string) (fieldsgen.FieldSensitivity, error) {
	cat, err := fieldsgen.Load()
	if err != nil {
		return "", err
	}
	i, ok := cat.Index[Key(endpoint, surface, path)]
	if !ok {
		return fieldsgen.FieldSensitivityInternal, nil
	}
	return cat.Fields[i].Sensitivity, nil
}

// SemanticField handles semantic field.
func SemanticField(id string) (*fieldsgen.SemanticField, bool) {
	i, ok := fieldsgen.SemanticFieldIndex[id]
	if !ok {
		return nil, false
	}
	return &fieldsgen.SemanticFields[i], true
}
