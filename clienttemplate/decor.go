// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"bytes"
	"fmt"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

const decorationField = "cache_control"

type decorOccurrence struct {
	entryIndex int
	blockIndex int // -1 if directly on the entry object
	blockLen   int
	valueRaw   string
}

type decorTarget struct {
	entryIndex int
	blockIndex int
}

// stripDecorFromValue recursively removes cache_control members from v while
// preserving key order and exact raw bytes of untouched values.
func stripDecorFromValue(v jsondoc.Value) ([]byte, bool) {
	switch v.Kind() {
	case jsondoc.Object:
		var fields []orderedKV
		changed := false
		for k, child := range v.Members() {
			if k == decorationField {
				changed = true
				continue
			}
			childBytes, childChanged := stripDecorFromValue(child)
			if childChanged {
				changed = true
			}
			fields = append(fields, orderedKV{Key: k, Raw: childBytes})
		}
		if !changed {
			return v.Raw(), false
		}
		return marshalOrderedObject(fields), true
	case jsondoc.Array:
		var elems [][]byte
		changed := false
		for elem := range v.Elements() {
			elemBytes, elemChanged := stripDecorFromValue(elem)
			if elemChanged {
				changed = true
			}
			elems = append(elems, elemBytes)
		}
		if !changed {
			return v.Raw(), false
		}
		var buf bytes.Buffer
		buf.WriteByte('[')
		for i, e := range elems {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.Write(e)
		}
		buf.WriteByte(']')
		return buf.Bytes(), true
	default:
		return v.Raw(), false
	}
}

func stripDecorFromRaw(raw []byte) ([]byte, bool, error) {
	doc, err := jsondoc.New(raw)
	if err != nil {
		return nil, false, err
	}
	out, changed := stripDecorFromValue(doc.Root())
	return out, changed, nil
}

func findDecorationsInEntries(entries jsondoc.Value, contentKey string) []decorOccurrence {
	if !entries.IsArray() {
		return nil
	}
	var out []decorOccurrence
	ei := 0
	for entry := range entries.Elements() {
		if entry.IsObject() {
			if cc := entry.Get(decorationField); cc.Exists() {
				out = append(out, decorOccurrence{
					entryIndex: ei,
					blockIndex: -1,
					valueRaw:   string(cc.Raw()),
				})
			}
			content := entry.Get(contentKey)
			if content.IsArray() {
				n := content.Len()
				bi := 0
				for block := range content.Elements() {
					if block.IsObject() {
						if cc := block.Get(decorationField); cc.Exists() {
							out = append(out, decorOccurrence{
								entryIndex: ei,
								blockIndex: bi,
								blockLen:   n,
								valueRaw:   string(cc.Raw()),
							})
						}
					}
					bi++
				}
			}
		}
		ei++
	}
	return out
}

// inferDecorationRules classifies cache_control occurrences inside the
// conversation entries array into "fixed" and "from_end" placement rules.
func inferDecorationRules(e1, e2 jsondoc.Value, contentKey, mode string) []DecorationRule {
	if !e1.IsArray() || !e2.IsArray() {
		return nil
	}
	d1 := findDecorationsInEntries(e1, contentKey)
	d2 := findDecorationsInEntries(e2, contentKey)
	if len(d1) == 0 && len(d2) == 0 {
		return nil
	}
	len1 := e1.Len()
	len2 := e2.Len()

	d1Map := make(map[decorTarget]decorOccurrence, len(d1))
	for _, occ := range d1 {
		d1Map[decorTarget{occ.entryIndex, occ.blockIndex}] = occ
	}

	e1BlockLens := entryBlockLens(e1, contentKey)

	var rules []DecorationRule
	coveredD1 := make(map[decorTarget]bool, len(d1))

	if mode == ModeContinuation {
		// In continuation mode Turn 2 does not include Turn 1's entries, so
		// classify Turn 2 decorations directly as from_end (relative to Turn 2
		// entries) and mark Turn-1-only differences if needed.
		for _, occ := range d2 {
			blockOff := -1
			if occ.blockIndex >= 0 {
				blockOff = occ.blockLen - 1 - occ.blockIndex
			}
			rule := DecorationRule{
				Kind:               "from_end",
				Field:              decorationField,
				EntryOffsetFromEnd: len2 - 1 - occ.entryIndex,
				BlockOffsetFromEnd: blockOff,
				ContentKey:         contentKey,
				ValueRaw:           occ.valueRaw,
				MinTurn:            1,
			}
			t1Target, ok := resolveRuleOnLens(rule, len1, e1BlockLens)
			if ok {
				if match1, exists := d1Map[t1Target]; exists && jsonValueEqual([]byte(match1.valueRaw), []byte(occ.valueRaw)) {
					coveredD1[t1Target] = true
				} else {
					rule.MinTurn = 2
				}
			}
			rules = append(rules, rule)
		}
	} else {
		for _, occ := range d2 {
			target := decorTarget{occ.entryIndex, occ.blockIndex}
			if match1, exists := d1Map[target]; exists && jsonValueEqual([]byte(match1.valueRaw), []byte(occ.valueRaw)) {
				rules = append(rules, DecorationRule{
					Kind:       "fixed",
					Field:      decorationField,
					EntryIndex: occ.entryIndex,
					BlockIndex: occ.blockIndex,
					ContentKey: contentKey,
					ValueRaw:   occ.valueRaw,
					MinTurn:    1,
				})
				coveredD1[target] = true
				continue
			}

			blockOff := -1
			if occ.blockIndex >= 0 {
				blockOff = occ.blockLen - 1 - occ.blockIndex
			}
			rule := DecorationRule{
				Kind:               "from_end",
				Field:              decorationField,
				EntryOffsetFromEnd: len2 - 1 - occ.entryIndex,
				BlockOffsetFromEnd: blockOff,
				ContentKey:         contentKey,
				ValueRaw:           occ.valueRaw,
				MinTurn:            1,
			}
			if t1Target, ok := resolveRuleOnLens(rule, len1, e1BlockLens); ok {
				if match1, exists := d1Map[t1Target]; exists && jsonValueEqual([]byte(match1.valueRaw), []byte(occ.valueRaw)) {
					coveredD1[t1Target] = true
				} else {
					rule.MinTurn = 2
				}
			}
			rules = append(rules, rule)
		}
	}

	for _, occ := range d1 {
		target := decorTarget{occ.entryIndex, occ.blockIndex}
		if coveredD1[target] {
			continue
		}
		rules = append(rules, DecorationRule{
			Kind:       "fixed",
			Field:      decorationField,
			EntryIndex: occ.entryIndex,
			BlockIndex: occ.blockIndex,
			ContentKey: contentKey,
			ValueRaw:   occ.valueRaw,
			OnlyTurn:   1,
		})
	}

	return rules
}

func entryBlockLens(entries jsondoc.Value, contentKey string) []int {
	lens := make([]int, 0, entries.Len())
	for entry := range entries.Elements() {
		if entry.IsObject() {
			c := entry.Get(contentKey)
			if c.IsArray() {
				lens = append(lens, c.Len())
				continue
			}
		}
		lens = append(lens, -1)
	}
	return lens
}

func resolveRuleOnLens(rule DecorationRule, entryCount int, blockLens []int) (decorTarget, bool) {
	var ei int
	switch rule.Kind {
	case "fixed":
		ei = rule.EntryIndex
	case "from_end":
		ei = entryCount - 1 - rule.EntryOffsetFromEnd
	default:
		return decorTarget{}, false
	}
	if ei < 0 || ei >= entryCount {
		return decorTarget{}, false
	}
	if rule.Kind == "fixed" {
		if rule.BlockIndex < 0 {
			return decorTarget{ei, -1}, true
		}
		if blockLens[ei] <= rule.BlockIndex {
			return decorTarget{}, false
		}
		return decorTarget{ei, rule.BlockIndex}, true
	}
	if rule.BlockOffsetFromEnd < 0 {
		return decorTarget{ei, -1}, true
	}
	if blockLens[ei] <= 0 {
		return decorTarget{}, false
	}
	bi := blockLens[ei] - 1 - rule.BlockOffsetFromEnd
	if bi < 0 || bi >= blockLens[ei] {
		return decorTarget{}, false
	}
	return decorTarget{ei, bi}, true
}

func applyDecorationsToEntries(rawEntries [][]byte, rules []DecorationRule, turn int, contentKey string) ([][]byte, error) {
	if len(rules) == 0 {
		return rawEntries, nil
	}
	out := make([][]byte, len(rawEntries))
	blockLens := make([]int, len(rawEntries))
	for i, raw := range rawEntries {
		stripped, _, err := stripDecorFromRaw(raw)
		if err != nil {
			return nil, fmt.Errorf("strip decoration on entry %d: %w", i, err)
		}
		out[i] = stripped
		doc, err := jsondoc.New(stripped)
		if err != nil {
			return nil, err
		}
		if doc.Root().IsObject() && doc.Root().Get(contentKey).IsArray() {
			blockLens[i] = doc.Root().Get(contentKey).Len()
		} else {
			blockLens[i] = -1
		}
	}

	applied := make(map[decorTarget]bool)
	for _, rule := range rules {
		if rule.OnlyTurn > 0 && turn != rule.OnlyTurn {
			continue
		}
		if rule.MinTurn > 0 && turn < rule.MinTurn {
			continue
		}
		target, ok := resolveRuleOnLens(rule, len(out), blockLens)
		if !ok || applied[target] {
			continue
		}
		applied[target] = true

		updated, err := setDecorationOnEntry(out[target.entryIndex], contentKey, target.blockIndex, rule.Field, []byte(rule.ValueRaw))
		if err != nil {
			return nil, err
		}
		out[target.entryIndex] = updated
	}
	return out, nil
}

func setDecorationOnEntry(entryRaw []byte, contentKey string, blockIndex int, field string, valRaw []byte) ([]byte, error) {
	doc, err := jsondoc.New(entryRaw)
	if err != nil || !doc.Root().IsObject() {
		return entryRaw, err
	}
	if blockIndex < 0 {
		return setObjectMember(doc.Root(), field, valRaw), nil
	}
	content := doc.Root().Get(contentKey)
	if !content.IsArray() || blockIndex >= content.Len() {
		return entryRaw, nil
	}
	targetBlock := content.Index(blockIndex)
	if !targetBlock.IsObject() {
		return entryRaw, nil
	}
	newBlock := setObjectMember(targetBlock, field, valRaw)
	start, end := targetBlock.Span()
	return spliceSingleSpan(doc, start, end, newBlock)
}

func setObjectMember(obj jsondoc.Value, key string, valRaw []byte) []byte {
	var fields []orderedKV
	replaced := false
	for k, v := range obj.Members() {
		if k == key {
			fields = append(fields, orderedKV{Key: k, Raw: valRaw})
			replaced = true
			continue
		}
		fields = append(fields, orderedKV{Key: k, Raw: v.Raw()})
	}
	if !replaced {
		fields = append(fields, orderedKV{Key: key, Raw: valRaw})
	}
	return marshalOrderedObject(fields)
}
