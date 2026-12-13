// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"
)

func mergeDecoded(dst, src map[string]any) {
	for k, v := range src {
		if sub, ok := v.(map[string]any); ok {
			if cur, ok := dst[k].(map[string]any); ok {
				mergeDecoded(cur, sub)
				continue
			}
		}
		dst[k] = v
	}
}

func decodeObject(t *rapid.T, raw string) map[string]any {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return out
}

func snapshotTree(t *rapid.T, label string, depth int) map[string]jsonNode {
	keys := []string{"input_tokens", "output_tokens", "cache_creation", "server_tool_use", "a.b", "x"}
	out := map[string]jsonNode{}
	n := rapid.IntRange(0, 4).Draw(t, label+":n")
	for i := range n {
		k := rapid.SampledFrom(keys).Draw(t, fmt.Sprintf("%s:key%d", label, i))
		if depth > 0 && rapid.IntRange(0, 2).Draw(t, fmt.Sprintf("%s:nested%d", label, i)) == 0 {
			out[k] = snapshotTree(t, label+"."+k, depth-1)
			continue
		}
		if rapid.Bool().Draw(t, fmt.Sprintf("%s:text%d", label, i)) {
			out[k] = rapid.StringMatching(`[a-z]{0,4}`).Draw(t, fmt.Sprintf("%s:s%d", label, i))
		} else {
			out[k] = rapid.Int64Range(0, 1_000_000).Draw(t, fmt.Sprintf("%s:v%d", label, i))
		}
	}
	return out
}

func TestPropertyMergeObjectRawMatchesDecodedMerge(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		frames := rapid.IntRange(1, 4).Draw(rt, "frames")
		var raw string
		want := map[string]any{}
		for i := range frames {
			frame := renderJSON(rt, snapshotTree(rt, fmt.Sprintf("frame%d", i), 2), true, fmt.Sprintf("render%d", i))
			mergeDecoded(want, decodeObject(rt, frame))
			if raw == "" {
				raw = frame
				continue
			}
			raw = mergeObjectRaw(raw, gjson.Parse(frame))
			if !gjson.Valid(raw) {
				rt.Fatalf("merged snapshot is not JSON: %s", raw)
			}
		}
		if got := decodeObject(rt, raw); !reflect.DeepEqual(numbersAsRat(got), numbersAsRat(want)) {
			rt.Fatalf("merged snapshot %s\nwant %v", raw, want)
		}
	})
}

func numbersAsRat(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = numbersAsRat(item)
		}
		return out
	case json.Number:
		r, ok := numberOf(gjson.Parse(string(x)))
		if !ok {
			return string(x)
		}
		return r.RatString()
	}
	return v
}
