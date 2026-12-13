// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package contract provides contract primitives.
package contract

import (
	"bytes"
	"fmt"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/CCH-HQ/llm-routing-core/catalog/fields/gen/contracts"
)

type Surface string

const (
	SurfaceResponse Surface = "response"
	SurfaceStream   Surface = "stream"
	SurfaceJSONL    Surface = "jsonl"
)

var (
	mu       sync.Mutex
	compiled = map[string]*jsonschema.Schema{}
)

func key(endpoint string, surface Surface) string {
	return endpoint + ":" + string(surface)
}

// Has handles has.
func Has(endpoint string, surface Surface) (bool, error) {
	docs, err := contracts.Load()
	if err != nil {
		return false, err
	}
	_, ok := docs[key(endpoint, surface)]
	return ok, nil
}

// Keys handles keys.
func Keys() ([]string, error) {
	docs, err := contracts.Load()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(docs))
	for k := range docs {
		out = append(out, k)
	}
	return out, nil
}

// Schema handles schema.
func Schema(endpoint string, surface Surface) (*jsonschema.Schema, error) {
	k := key(endpoint, surface)
	mu.Lock()
	defer mu.Unlock()
	if s, ok := compiled[k]; ok {
		return s, nil
	}
	docs, err := contracts.Load()
	if err != nil {
		return nil, err
	}
	raw, ok := docs[k]
	if !ok {
		return nil, fmt.Errorf("contract: no client contract for %s", k)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("contract: decode %s: %w", k, err)
	}
	url := "https://spec.cchp.dev/contracts/" + k + ".json"
	c := jsonschema.NewCompiler()
	if err := c.AddResource(url, doc); err != nil {
		return nil, fmt.Errorf("contract: add %s: %w", k, err)
	}
	s, err := c.Compile(url)
	if err != nil {
		return nil, fmt.Errorf("contract: compile %s: %w", k, err)
	}
	compiled[k] = s
	return s, nil
}

// Validate validates validate invariants.
func Validate(endpoint string, surface Surface, doc []byte) error {
	s, err := Schema(endpoint, surface)
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return fmt.Errorf("contract: %s:%s: body is not JSON: %w", endpoint, surface, err)
	}
	return s.Validate(inst)
}
