// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol/tracebuild"
)

type locatedPair struct {
	turn1Idx          int
	turn2Idx          int
	mode              string
	commonPrefixBytes int
	adapter           endpointAdapter
}

type analyzedExchange struct {
	index           int
	valid           bool
	rejectReason    string
	adapter         endpointAdapter
	doc             *jsondoc.Doc
	entries         jsondoc.Value
	hasP1           bool
	hasP2           bool
	entriesHasP1    bool
	p1EntryIdx      int
	p2EntryIdx      int
	suffixAfterP1   int
	suffixAfterP2   int
	hasModelAfterP1 bool
	hasModelAfterP2 bool
	respID          string
	prevID          string
}

func locateMainPair(in InferInput) (locatedPair, *Report, error) {
	report := &Report{
		Turn1Index: -1,
		Turn2Index: -1,
		Exchanges:  make([]ExchangeReport, len(in.Exchanges)),
	}
	for i, ex := range in.Exchanges {
		report.Exchanges[i] = ExchangeReport{
			Index:      i,
			EndpointID: ex.EndpointID,
			Method:     ex.Method,
			Path:       ex.Path,
			Role:       RoleAuxiliary,
		}
	}

	if in.Prompt1 == "" || in.Prompt2 == "" {
		for i := range report.Exchanges {
			report.Exchanges[i].Reason = "empty_prompt"
		}
		return locatedPair{}, report, newError(ErrCodeTurnPairNotFound, "", "prompt1 and prompt2 must be non-empty")
	}
	if in.Prompt1 == in.Prompt2 {
		for i := range report.Exchanges {
			report.Exchanges[i].Reason = "duplicate_prompts"
		}
		return locatedPair{}, report, newError(ErrCodeTurnPairNotFound, "", "prompt1 and prompt2 must be distinct")
	}
	if len(in.Exchanges) < 2 {
		for i := range report.Exchanges {
			report.Exchanges[i].Reason = "insufficient_exchanges"
		}
		return locatedPair{}, report, newError(ErrCodeTurnPairNotFound, "", "at least two exchanges are required")
	}

	analyzed := make([]analyzedExchange, len(in.Exchanges))
	for i, ex := range in.Exchanges {
		a := analyzeExchange(i, ex, in.Prompt1, in.Prompt2)
		analyzed[i] = a
		if !a.valid {
			report.Exchanges[i].Reason = a.rejectReason
		}
	}

	var best locatedPair
	bestFound := false
	bestSuffixMatch := false
	bestBodyLCP := -1

	t1Candidates := make([]bool, len(analyzed))
	t2Candidates := make([]bool, len(analyzed))

	for i := 0; i < len(analyzed); i++ {
		a1 := analyzed[i]
		if !a1.valid || !a1.hasP1 || a1.hasP2 || a1.hasModelAfterP1 {
			continue
		}
		t1Candidates[i] = true
		for j := i + 1; j < len(analyzed); j++ {
			a2 := analyzed[j]
			if !a2.valid || a2.adapter.EndpointID() != a1.adapter.EndpointID() || a2.hasModelAfterP2 {
				continue
			}
			var mode string
			switch {
			case a2.hasP2 && a2.prevID != "" && a1.respID != "" && a2.prevID == a1.respID && !a2.entriesHasP1:
				mode = ModeContinuation
			case a2.hasP1 && a2.hasP2:
				mode = ModeHistory
			default:
				continue
			}
			t2Candidates[j] = true

			suffixMatch := mode == ModeContinuation ||
				(!a1.entries.IsArray() && !a2.entries.IsArray()) ||
				(a1.entries.IsArray() && a2.entries.IsArray() && a1.p1EntryIdx >= 0 && a2.p2EntryIdx >= 0 && a1.suffixAfterP1 == a2.suffixAfterP2)
			prefixBytes := entriesCommonPrefixBytes(a1.entries, a2.entries)
			bodyLCP := commonPrefixLen(in.Exchanges[i].Body, in.Exchanges[j].Body)

			better := !bestFound ||
				(suffixMatch && !bestSuffixMatch) ||
				(suffixMatch == bestSuffixMatch && prefixBytes > best.commonPrefixBytes) ||
				(suffixMatch == bestSuffixMatch && prefixBytes == best.commonPrefixBytes && bodyLCP > bestBodyLCP)
			if better {
				bestFound = true
				bestSuffixMatch = suffixMatch
				bestBodyLCP = bodyLCP
				best = locatedPair{
					turn1Idx:          i,
					turn2Idx:          j,
					mode:              mode,
					commonPrefixBytes: prefixBytes,
					adapter:           a1.adapter,
				}
			}
		}
	}

	if !bestFound {
		for i, a := range analyzed {
			if !a.valid {
				continue
			}
			switch {
			case !a.hasP1 && !a.hasP2:
				report.Exchanges[i].Reason = "contains_neither_prompt"
			case a.hasP1 && !a.hasP2:
				report.Exchanges[i].Reason = "no_matching_turn_2_candidate"
			case a.hasP2 && !a.hasP1:
				if a.adapter.ContinuationField() != "" && a.prevID != "" {
					report.Exchanges[i].Reason = "continuation_id_did_not_match_any_turn_1_response"
				} else {
					report.Exchanges[i].Reason = "contains_prompt2_without_prompt1_or_matching_continuation_id"
				}
			case a.hasP1 && a.hasP2:
				report.Exchanges[i].Reason = "no_preceding_turn_1_candidate"
			}
		}
		return locatedPair{}, report, newError(ErrCodeTurnPairNotFound, "", "no valid turn 1 / turn 2 conversation pair found")
	}

	report.Turn1Index = best.turn1Idx
	report.Turn2Index = best.turn2Idx
	report.Mode = best.mode
	report.CommonPrefixBytes = best.commonPrefixBytes

	for i, a := range analyzed {
		switch {
		case i == best.turn1Idx:
			report.Exchanges[i].Role = RoleTurn1
			report.Exchanges[i].Reason = "selected_turn_1"
			report.Exchanges[i].CommonPrefixBytes = best.commonPrefixBytes
		case i == best.turn2Idx:
			report.Exchanges[i].Role = RoleTurn2
			report.Exchanges[i].Reason = "selected_turn_2"
			report.Exchanges[i].CommonPrefixBytes = best.commonPrefixBytes
		case !a.valid:
			// Keep already populated rejectReason.
		case !a.hasP1 && !a.hasP2:
			report.Exchanges[i].Reason = "contains_neither_prompt"
		case a.hasModelAfterP1 && !a.hasP2, a.hasModelAfterP2:
			report.Exchanges[i].Reason = "post_turn_side_channel"
		case t1Candidates[i] || t2Candidates[i]:
			report.Exchanges[i].Reason = "lower_common_prefix_bytes"
		case a.hasP2 && !a.hasP1:
			report.Exchanges[i].Reason = "continuation_id_mismatch"
		default:
			report.Exchanges[i].Reason = "unpaired_auxiliary"
		}
	}

	return best, report, nil
}

func analyzeExchange(index int, ex Exchange, prompt1, prompt2 string) analyzedExchange {
	a := analyzedExchange{index: index}
	adapter, ok := adapterForEndpoint(ex.EndpointID)
	if !ok {
		a.rejectReason = "unsupported_endpoint"
		return a
	}
	a.adapter = adapter
	if ex.Response.StatusCode != 0 && (ex.Response.StatusCode < 200 || ex.Response.StatusCode >= 300) {
		a.rejectReason = fmt.Sprintf("non_2xx_response_%d", ex.Response.StatusCode)
		return a
	}
	doc, err := jsondoc.New(ex.Body)
	if err != nil || !doc.Root().IsObject() {
		a.rejectReason = "invalid_json_body"
		return a
	}
	entries := doc.Root().Get(adapter.EntriesKey())
	if !entries.Exists() {
		a.rejectReason = "missing_conversation_entries"
		return a
	}
	a.doc = doc
	a.entries = entries
	a.p1EntryIdx = -1
	a.p2EntryIdx = -1
	a.hasP1, a.hasP2 = scanDocPrompts(doc.Root(), prompt1, prompt2)
	a.entriesHasP1 = valueContainsDecoded(entries, prompt1)
	if entries.IsArray() {
		elems := collectElements(entries)
		a.p1EntryIdx = findEntryContaining(elems, prompt1)
		a.p2EntryIdx = findEntryContaining(elems, prompt2)
		if a.p1EntryIdx >= 0 {
			a.suffixAfterP1 = len(elems) - 1 - a.p1EntryIdx
			for k := a.p1EntryIdx + 1; k < len(elems); k++ {
				if adapter.IsModelOutputEntry(elems[k]) {
					a.hasModelAfterP1 = true
					break
				}
			}
		}
		if a.p2EntryIdx >= 0 {
			a.suffixAfterP2 = len(elems) - 1 - a.p2EntryIdx
			for k := a.p2EntryIdx + 1; k < len(elems); k++ {
				if adapter.IsModelOutputEntry(elems[k]) {
					a.hasModelAfterP2 = true
					break
				}
			}
		}
	}
	if contField := adapter.ContinuationField(); contField != "" {
		a.prevID = doc.Root().Get(contField).Str()
		if merged, err := parseMergedResponseDoc(adapter, ex.Response); err == nil && merged != nil {
			a.respID = adapter.ExtractResponseID(merged)
		}
	}
	a.valid = true
	return a
}

func scanDocPrompts(v jsondoc.Value, p1, p2 string) (has1, has2 bool) {
	switch v.Kind() {
	case jsondoc.String:
		s := v.Str()
		if strings.Contains(s, p1) {
			has1 = true
		}
		if strings.Contains(s, p2) {
			has2 = true
		}
	case jsondoc.Object:
		for _, child := range v.Members() {
			c1, c2 := scanDocPrompts(child, p1, p2)
			has1 = has1 || c1
			has2 = has2 || c2
			if has1 && has2 {
				return true, true
			}
		}
	case jsondoc.Array:
		for child := range v.Elements() {
			c1, c2 := scanDocPrompts(child, p1, p2)
			has1 = has1 || c1
			has2 = has2 || c2
			if has1 && has2 {
				return true, true
			}
		}
	}
	return has1, has2
}

func entriesCommonPrefixBytes(e1, e2 jsondoc.Value) int {
	raw1, raw2 := e1.Raw(), e2.Raw()
	best := commonPrefixLen(raw1, raw2)
	s1, changed1 := stripDecorFromValue(e1)
	s2, changed2 := stripDecorFromValue(e2)
	if changed1 || changed2 {
		if stripped := commonPrefixLen(s1, s2); stripped > best {
			best = stripped
		}
	}
	return best
}

func commonPrefixLen(a, b []byte) int {
	n := min(len(a), len(b))
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

// parseMergedResponseDoc normalizes either a non-streaming JSON response or a
// streaming (SSE / JSON-array stream) response into a single jsondoc.Doc via
// tracebuild.MergeStream.
func parseMergedResponseDoc(adapter endpointAdapter, resp Response) (*jsondoc.Doc, error) {
	var merged []byte
	switch {
	case len(resp.Frames) > 0:
		b, err := tracebuild.MergeStream(adapter.TraceProtocol(), resp.Frames)
		if err != nil {
			return nil, fmt.Errorf("merge stream frames: %w", err)
		}
		merged = b
	case len(resp.Body) > 0:
		trimmed := bytes.TrimSpace(resp.Body)
		isSSE := strings.Contains(strings.ToLower(resp.ContentType), "text/event-stream")
		isJSONObject := len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed)
		if isSSE || !isJSONObject {
			b, err := tracebuild.MergeStream(adapter.TraceProtocol(), resp.Body)
			if err != nil {
				return nil, fmt.Errorf("merge stream body: %w", err)
			}
			merged = b
		} else {
			merged = resp.Body
		}
	default:
		return nil, newError(ErrCodeOutputShapeUnexplained, "", "empty response body")
	}
	doc, err := jsondoc.New(merged)
	if err != nil {
		return nil, fmt.Errorf("parse merged response JSON: %w", err)
	}
	return doc, nil
}
