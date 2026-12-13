// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package formattest provides formattest primitives.
package formattest

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var engine = convert.NewDefault()

// Codec handles codec.
func Codec(t *testing.T, endpoint string) *convert.Codec {
	t.Helper()
	c, err := engine.CodecForEndpoint(endpoint)
	if err != nil {
		t.Fatalf("codec for %s: %v", endpoint, err)
	}
	return c
}

// Decode handles decode.
func Decode(t *testing.T, endpoint, model, body string) (*composite.Request, []structure.Warning) {
	t.Helper()
	return DecodeWire(t, endpoint, model, &structure.Wire{Body: []byte(body)})
}

// DecodeWire decodes wire from wire format.
func DecodeWire(t *testing.T, endpoint, model string, wire *structure.Wire) (*composite.Request, []structure.Warning) {
	t.Helper()
	c := Codec(t, endpoint)
	req, warnings, err := c.DecodeRequest(structure.Call{Model: model, Endpoint: endpoint, ClientCodec: c.ID()}, wire)
	if err != nil {
		t.Fatalf("decode %s: %v", endpoint, err)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("decoded %s request is not valid: %v", endpoint, err)
	}
	return req, warnings
}

// Encode handles encode.
func Encode(t *testing.T, endpoint, model, clientCodec string, req *composite.Request) (*structure.Wire, []structure.Warning, error) {
	t.Helper()
	c := Codec(t, endpoint)
	return c.EncodeRequest(structure.Call{Model: model, Endpoint: endpoint, ClientCodec: clientCodec}, req)
}

// MustEncode handles must encode.
func MustEncode(t *testing.T, endpoint, model, clientCodec string, req *composite.Request) (*structure.Wire, []structure.Warning) {
	t.Helper()
	wire, warnings, err := Encode(t, endpoint, model, clientCodec, req)
	if err != nil {
		t.Fatalf("encode %s: %v", endpoint, err)
	}
	return wire, warnings
}

// RoundTrip handles round trip.
func RoundTrip(t *testing.T, endpoint, model, body string) []byte {
	t.Helper()
	req, _ := Decode(t, endpoint, model, body)
	wire, _ := MustEncode(t, endpoint, model, Codec(t, endpoint).ID(), req)
	return wire.Body
}

// JSONEqual handles JSON equal.
func JSONEqual(t *testing.T, want, got string) {
	t.Helper()
	var w, g any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want is not JSON: %v", err)
	}
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("got is not JSON: %v\n%s", err, got)
	}
	wb, _ := json.Marshal(w)
	gb, _ := json.Marshal(g)
	if string(wb) != string(gb) {
		t.Fatalf("JSON differs\nwant: %s\n got: %s", wb, gb)
	}
}

// Features handles features.
func Features(warnings []structure.Warning) []string {
	out := make([]string, 0, len(warnings))
	for _, w := range warnings {
		out = append(out, w.Feature)
	}
	return out
}

func HasFeature(warnings []structure.Warning, feature string) bool {
	for _, w := range warnings {
		if w.Type == "unsupported" && w.Feature == feature {
			return true
		}
	}
	return false
}
