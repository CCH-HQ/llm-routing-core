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

type compiledSchema struct {
	once   sync.Once
	schema *jsonschema.Schema
	err    error
}

var (
	compiledSchemas sync.Map
	compileMu       sync.Mutex
	sharedCompiler  = jsonschema.NewCompiler()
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
	v, ok := compiledSchemas.Load(k)
	if !ok {
		v, _ = compiledSchemas.LoadOrStore(k, &compiledSchema{})
	}
	entry := v.(*compiledSchema)
	entry.once.Do(func() {
		docs, err := contracts.Load()
		if err != nil {
			entry.err = err
			return
		}
		raw, ok := docs[k]
		if !ok {
			entry.err = fmt.Errorf("contract: no client contract for %s", k)
			return
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if err != nil {
			entry.err = fmt.Errorf("contract: decode %s: %w", k, err)
			return
		}
		url := "https://spec.cchp.dev/contracts/" + k + ".json"
		compileMu.Lock()
		defer compileMu.Unlock()
		if err := sharedCompiler.AddResource(url, doc); err != nil {
			entry.err = fmt.Errorf("contract: add %s: %w", k, err)
			return
		}
		s, err := sharedCompiler.Compile(url)
		if err != nil {
			entry.err = fmt.Errorf("contract: compile %s: %w", k, err)
			return
		}
		entry.schema = s
	})
	if entry.err != nil {
		compiledSchemas.CompareAndDelete(k, entry)
	}
	return entry.schema, entry.err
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
