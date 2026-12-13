// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

// ReplayCheck renders Turn 1 and Turn 2 from Template t using the recorded
// prompts, Turn 1 response, and recorded identity values. Turn 1's rendered
// body must be byte-for-byte identical to the original Turn 1 request body;
// Turn 2's rendered body must be JSON-value-identical to the original Turn 2
// request body. Any divergence fails with ErrCodeReplayMismatch and the first
// diverging JSON Pointer.
func ReplayCheck(t *Template, in InferInput) (*ReplayResult, error) {
	res := &ReplayResult{}
	if t == nil {
		res.DiffDetail = "template is nil"
		return res, newError(ErrCodeReplayMismatch, "", res.DiffDetail)
	}

	idx1, idx2 := t.RecordedTurn1Index, t.RecordedTurn2Index
	if idx1 < 0 || idx1 >= len(in.Exchanges) || idx2 < 0 || idx2 >= len(in.Exchanges) || idx1 == idx2 {
		loc, _, err := locateMainPair(in)
		if err != nil {
			res.DiffDetail = err.Error()
			return res, newError(ErrCodeReplayMismatch, "", res.DiffDetail)
		}
		idx1, idx2 = loc.turn1Idx, loc.turn2Idx
	}

	ex1 := in.Exchanges[idx1]
	ex2 := in.Exchanges[idx2]

	// Build recorded identity overrides for Turn 1 and Turn 2.
	ov1 := make(map[string]string, len(t.Identities))
	ov2 := make(map[string]string, len(t.Identities))
	for _, slot := range t.Identities {
		if slot.Presence != presenceTurn2Plus {
			ov1[slot.ID] = slot.RecordedTurn1
		}
		if slot.Presence != presenceTurn1Only {
			val2 := slot.RecordedTurn2
			if val2 == "" {
				val2 = slot.RecordedTurn1
			}
			ov2[slot.ID] = val2
		}
	}

	// --- Turn 1 replay ---
	r1, err := Render(t, RenderInput{
		Prompts:        []string{in.Prompt1},
		Delivery:       DeliveryTurns,
		OverrideValues: ov1,
	})
	if err != nil {
		res.DiffDetail = "render turn 1 failed: " + err.Error()
		return res, newError(ErrCodeReplayMismatch, "", res.DiffDetail)
	}

	res.Turn1PathMatch = r1.Method == ex1.Method && r1.Path == ex1.Path && r1.Query == ex1.Query
	expH1, _ := filterHeaders(ex1.Headers)
	res.Turn1HeadersMatch = headerFieldsEqual(r1.Headers, expH1)
	res.Turn1ByteExact = bytes.Equal(r1.Body, ex1.Body)

	if !res.Turn1ByteExact {
		diffPtr, detail := firstByteOrJSONDiffPointer(ex1.Body, r1.Body)
		res.FirstDiffPath = diffPtr
		res.DiffDetail = "turn 1 body is not byte-for-byte identical: " + detail
		return res, newError(ErrCodeReplayMismatch, diffPtr, res.DiffDetail)
	}
	if !res.Turn1PathMatch {
		res.FirstDiffPath = ""
		res.DiffDetail = fmt.Sprintf("turn 1 request target mismatch: got %s %s?%s, want %s %s?%s",
			r1.Method, r1.Path, r1.Query, ex1.Method, ex1.Path, ex1.Query)
		return res, newError(ErrCodeReplayMismatch, "", res.DiffDetail)
	}
	if !res.Turn1HeadersMatch {
		hName, detail := firstHeaderDiff(expH1, r1.Headers)
		res.FirstDiffPath = hName
		res.DiffDetail = "turn 1 headers mismatch: " + detail
		return res, newError(ErrCodeReplayMismatch, hName, res.DiffDetail)
	}

	// --- Turn 2 replay ---
	hist1, err := HistoryItems(t, ex1.Response)
	if err != nil {
		res.DiffDetail = "extract turn 1 history items failed: " + err.Error()
		return res, newError(ErrCodeReplayMismatch, "", res.DiffDetail)
	}

	r2, err := Render(t, RenderInput{
		Prompts:        []string{in.Prompt1, in.Prompt2},
		Delivery:       DeliveryTurns,
		History:        [][]json.RawMessage{hist1},
		OverrideValues: ov2,
	})
	if err != nil {
		res.DiffDetail = "render turn 2 failed: " + err.Error()
		return res, newError(ErrCodeReplayMismatch, "", res.DiffDetail)
	}

	res.Turn2PathMatch = r2.Method == ex2.Method && r2.Path == ex2.Path && r2.Query == ex2.Query
	expH2, _ := filterHeaders(ex2.Headers)
	res.Turn2HeadersMatch = headerFieldsMultiValueEqual(r2.Headers, expH2)
	res.Turn2JSONEqual = jsonValueEqual(ex2.Body, r2.Body)

	if !res.Turn2JSONEqual {
		diffPtr, detail := firstJSONDiffPointer(ex2.Body, r2.Body)
		res.FirstDiffPath = diffPtr
		res.DiffDetail = "turn 2 body JSON value mismatch: " + detail
		return res, newError(ErrCodeReplayMismatch, diffPtr, res.DiffDetail)
	}
	if !res.Turn2PathMatch {
		res.FirstDiffPath = ""
		res.DiffDetail = fmt.Sprintf("turn 2 request target mismatch: got %s %s?%s, want %s %s?%s",
			r2.Method, r2.Path, r2.Query, ex2.Method, ex2.Path, ex2.Query)
		return res, newError(ErrCodeReplayMismatch, "", res.DiffDetail)
	}
	if !res.Turn2HeadersMatch {
		hName, detail := firstHeaderDiff(expH2, r2.Headers)
		res.FirstDiffPath = hName
		res.DiffDetail = "turn 2 headers mismatch: " + detail
		return res, newError(ErrCodeReplayMismatch, hName, res.DiffDetail)
	}

	res.Passed = true
	return res, nil
}

func headerFieldsEqual(a, b []HeaderField) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Value != b[i].Value {
			return false
		}
	}
	return true
}

// headerFieldsMultiValueEqual verifies that a and b have the exact same set of
// header names, original name casings, values, and per-header multi-value order.
func headerFieldsMultiValueEqual(a, b []HeaderField) bool {
	if len(a) != len(b) {
		return false
	}
	group := func(hs []HeaderField) map[string][]HeaderField {
		m := make(map[string][]HeaderField, len(hs))
		for _, h := range hs {
			k := strings.ToLower(strings.TrimSpace(h.Name))
			m[k] = append(m[k], h)
		}
		return m
	}
	ga, gb := group(a), group(b)
	if len(ga) != len(gb) {
		return false
	}
	for k, va := range ga {
		vb, ok := gb[k]
		if !ok || !headerFieldsEqual(va, vb) {
			return false
		}
	}
	return true
}

func firstHeaderDiff(want, got []HeaderField) (string, string) {
	n := min(len(want), len(got))
	for i := 0; i < n; i++ {
		if want[i].Name != got[i].Name || want[i].Value != got[i].Value {
			return "header:" + want[i].Name, fmt.Sprintf("index %d: got %s=%q, want %s=%q",
				i, got[i].Name, got[i].Value, want[i].Name, want[i].Value)
		}
	}
	return "headers", fmt.Sprintf("header count got %d, want %d", len(got), len(want))
}

// --- Deep JSON-value equality and first diverging JSON Pointer ---

func jsonValueEqual(a, b []byte) bool {
	ptr, detail := firstJSONDiffPointer(a, b)
	return ptr == "" && detail == ""
}

func firstJSONDiffPointer(wantRaw, gotRaw []byte) (string, string) {
	docW, errW := jsondoc.New(wantRaw)
	docG, errG := jsondoc.New(gotRaw)
	if errW != nil || errG != nil {
		if bytes.Equal(wantRaw, gotRaw) {
			return "", ""
		}
		return "", "invalid JSON during comparison"
	}
	return diffJSONValues(docW.Root(), docG.Root(), "")
}

func diffJSONValues(w, g jsondoc.Value, ptr string) (string, string) {
	if w.Kind() != g.Kind() {
		return ptr, fmt.Sprintf("kind mismatch: want %d, got %d", w.Kind(), g.Kind())
	}
	switch w.Kind() {
	case jsondoc.Null, jsondoc.True, jsondoc.False, jsondoc.Missing:
		return "", ""
	case jsondoc.String:
		if w.Str() != g.Str() {
			return ptr, fmt.Sprintf("string mismatch: want %q, got %q", truncatePreview(w.Str()), truncatePreview(g.Str()))
		}
		return "", ""
	case jsondoc.Number:
		if !jsonNumberEqual(w.Raw(), g.Raw()) {
			return ptr, fmt.Sprintf("number mismatch: want %s, got %s", w.Raw(), g.Raw())
		}
		return "", ""
	case jsondoc.Array:
		wElems := collectElements(w)
		gElems := collectElements(g)
		n := min(len(wElems), len(gElems))
		for i := 0; i < n; i++ {
			if p, d := diffJSONValues(wElems[i], gElems[i], joinIndexPointer(ptr, i)); d != "" {
				return p, d
			}
		}
		if len(wElems) != len(gElems) {
			return joinIndexPointer(ptr, n), fmt.Sprintf("array length mismatch: want %d, got %d", len(wElems), len(gElems))
		}
		return "", ""
	case jsondoc.Object:
		wm := objectMemberMap(w)
		gm := objectMemberMap(g)
		for _, k := range wm.order {
			gv, ok := gm.values[k]
			if !ok {
				return joinPointer(ptr, k), fmt.Sprintf("missing key %q", k)
			}
			if p, d := diffJSONValues(wm.values[k], gv, joinPointer(ptr, k)); d != "" {
				return p, d
			}
		}
		for _, k := range gm.order {
			if _, ok := wm.values[k]; !ok {
				return joinPointer(ptr, k), fmt.Sprintf("unexpected extra key %q", k)
			}
		}
		return "", ""
	default:
		if !bytes.Equal(w.Raw(), g.Raw()) {
			return ptr, "raw value mismatch"
		}
		return "", ""
	}
}

func firstByteOrJSONDiffPointer(wantRaw, gotRaw []byte) (string, string) {
	if p, d := firstJSONDiffPointer(wantRaw, gotRaw); d != "" {
		return p, d
	}
	// JSON values are equal, so find the first byte offset that differed and
	// locate the deepest JSON Pointer containing that byte offset.
	off := commonPrefixLen(wantRaw, gotRaw)
	doc, err := jsondoc.New(wantRaw)
	if err != nil {
		return "", fmt.Sprintf("byte mismatch at offset %d", off)
	}
	ptr := deepestPointerForOffset(doc.Root(), off, "")
	return ptr, fmt.Sprintf("raw bytes differ at offset %d (formatting/key-order divergence)", off)
}

func deepestPointerForOffset(v jsondoc.Value, off int, ptr string) string {
	start, end := v.Span()
	if off < start || off >= end {
		return ptr
	}
	switch v.Kind() {
	case jsondoc.Object:
		for k, child := range v.Members() {
			cs, ce := child.Span()
			if off >= cs && off < ce {
				return deepestPointerForOffset(child, off, joinPointer(ptr, k))
			}
		}
	case jsondoc.Array:
		i := 0
		for child := range v.Elements() {
			cs, ce := child.Span()
			if off >= cs && off < ce {
				return deepestPointerForOffset(child, off, joinIndexPointer(ptr, i))
			}
			i++
		}
	}
	return ptr
}

func jsonNumberEqual(a, b []byte) bool {
	if bytes.Equal(a, b) {
		return true
	}
	ra, okA := new(big.Rat).SetString(strings.TrimSpace(string(a)))
	rb, okB := new(big.Rat).SetString(strings.TrimSpace(string(b)))
	if !okA || !okB {
		return false
	}
	return ra.Cmp(rb) == 0
}

func truncatePreview(s string) string {
	if len(s) <= 80 {
		return s
	}
	return s[:77] + "..."
}
