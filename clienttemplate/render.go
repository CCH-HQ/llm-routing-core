// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

type byteEdit struct {
	start int
	end   int
	data  []byte
}

// applyByteEdits splices disjoint JSON-value replacements directly onto doc's
// raw bytes using jsondoc.Index.Splice so untouched bytes remain verbatim and
// the resulting structural index is verified.
func applyByteEdits(doc *jsondoc.Doc, edits []byteEdit) ([]byte, *jsondoc.Index, error) {
	raw := doc.Bytes()
	if len(edits) == 0 {
		out := make([]byte, len(raw))
		copy(out, raw)
		return out, doc.Index(), nil
	}

	// Sort by start offset and filter out true byte-identical no-ops.
	sorted := make([]byteEdit, 0, len(edits))
	for _, e := range edits {
		if e.start < 0 || e.end < e.start || e.end > len(raw) {
			return nil, nil, fmt.Errorf("clienttemplate: invalid edit span [%d,%d) for doc of %d bytes", e.start, e.end, len(raw))
		}
		if bytes.Equal(raw[e.start:e.end], e.data) {
			continue
		}
		if !jsondoc.Scan(e.data).Valid() {
			return nil, nil, fmt.Errorf("clienttemplate: replacement bytes for span [%d,%d) are not valid JSON", e.start, e.end)
		}
		sorted = append(sorted, e)
	}
	if len(sorted) == 0 {
		out := make([]byte, len(raw))
		copy(out, raw)
		return out, doc.Index(), nil
	}

	slices.SortFunc(sorted, func(a, b byteEdit) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return a.end - b.end
	})

	for i := 1; i < len(sorted); i++ {
		if sorted[i].start < sorted[i-1].end {
			return nil, nil, fmt.Errorf("clienttemplate: overlapping splice edits [%d,%d) and [%d,%d)",
				sorted[i-1].start, sorted[i-1].end, sorted[i].start, sorted[i].end)
		}
	}

	var out bytes.Buffer
	out.Grow(len(raw))
	pieces := make([]jsondoc.Piece, 0, 2*len(sorted)+1)

	pos := 0
	for _, e := range sorted {
		if e.start > pos {
			pieces = append(pieces, jsondoc.Piece{From: pos, To: e.start, At: out.Len()})
			out.Write(raw[pos:e.start])
		}
		pieces = append(pieces, jsondoc.Piece{Data: e.data, At: out.Len()})
		out.Write(e.data)
		pos = e.end
	}
	if pos < len(raw) {
		pieces = append(pieces, jsondoc.Piece{From: pos, To: len(raw), At: out.Len()})
		out.Write(raw[pos:])
	}

	splicedIdx := doc.Index().Splice(pieces)
	if !splicedIdx.Valid() {
		return nil, nil, fmt.Errorf("clienttemplate: spliced JSON document is invalid")
	}
	return out.Bytes(), splicedIdx, nil
}

func spliceSingleSpan(doc *jsondoc.Doc, start, end int, data []byte) ([]byte, error) {
	out, _, err := applyByteEdits(doc, []byteEdit{{start: start, end: end, data: data}})
	return out, err
}

// Render instantiates Template t for the given RenderInput, splicing only the
// dynamic slots (model, user inputs, model outputs, decorations, identities,
// derived values) onto the recorded raw request bytes via jsondoc.Splice.
func Render(t *Template, in RenderInput) (*Rendered, error) {
	if t == nil {
		return nil, fmt.Errorf("clienttemplate: template is nil")
	}
	adapter, ok := adapterForEndpoint(t.EndpointID)
	if !ok {
		return nil, fmt.Errorf("clienttemplate: unsupported endpoint %q", t.EndpointID)
	}
	if len(in.Prompts) == 0 {
		return nil, fmt.Errorf("clienttemplate: at least one prompt is required")
	}

	delivery := in.Delivery
	if delivery == "" {
		delivery = DeliveryTurns
	}
	if delivery != DeliveryTurns && delivery != DeliverySingle {
		return nil, fmt.Errorf("clienttemplate: unsupported delivery mode %q", delivery)
	}

	singleWithHistory := delivery == DeliverySingle &&
		len(in.Prompts) > 1 &&
		len(in.History) == len(in.Prompts)-1 &&
		t.Mode == ModeHistory &&
		!t.Conversation.EntriesIsString

	turn := in.TurnIndex
	if turn <= 0 {
		if delivery == DeliverySingle && !singleWithHistory {
			turn = 1
		} else {
			turn = len(in.Prompts)
		}
	}
	if singleWithHistory && turn < len(in.Prompts) {
		turn = len(in.Prompts)
	}

	if delivery == DeliveryTurns {
		if t.Mode == ModeHistory {
			if in.TurnIndex > 0 && in.TurnIndex != len(in.Prompts) {
				return nil, fmt.Errorf("clienttemplate: history mode turnIndex %d must match len(prompts) %d", in.TurnIndex, len(in.Prompts))
			}
			if len(in.Prompts) > 1 && len(in.History) != len(in.Prompts)-1 {
				return nil, fmt.Errorf("clienttemplate: turns delivery with %d prompts requires %d history entries, got %d",
					len(in.Prompts), len(in.Prompts)-1, len(in.History))
			}
		} else if turn >= 2 && len(in.History) == 0 {
			return nil, fmt.Errorf("clienttemplate: continuation mode turn %d requires previous response id in history", turn)
		}
	}

	baseBodyStr := t.Turn1Body
	basePath := t.Path
	baseQuery := t.Query
	if (delivery == DeliveryTurns || singleWithHistory) && turn >= 2 && t.Turn2Body != "" {
		baseBodyStr = t.Turn2Body
		if t.Turn2Path != "" {
			basePath = t.Turn2Path
		}
		if t.Turn2Query != "" || t.Turn2Path != "" {
			baseQuery = t.Turn2Query
		}
	}

	doc, err := jsondoc.New([]byte(baseBodyStr))
	if err != nil {
		return nil, fmt.Errorf("clienttemplate: invalid template base body: %w", err)
	}

	idValues := resolveIdentityValues(t, in, turn)

	var edits []byteEdit

	// 1. Model replacement in body (when Model.Location == "body").
	if t.Model.Location == "body" && in.Model != "" && t.Model.JSONPointer != "" {
		if mv, found := lookupPointer(doc.Root(), t.Model.JSONPointer); found {
			if !mv.IsString() || mv.Str() != in.Model {
				start, end := mv.Span()
				edits = append(edits, byteEdit{
					start: start,
					end:   end,
					data:  marshalJSONString(in.Model),
				})
			}
		}
	}

	// 2. Continuation ID replacement in continuation mode (Turn 2+).
	if delivery == DeliveryTurns && turn >= 2 && t.Mode == ModeContinuation && t.ContinuationField != "" {
		if len(in.History) == 0 || len(in.History[len(in.History)-1]) == 0 {
			return nil, fmt.Errorf("clienttemplate: continuation mode turn %d requires previous response id in history", turn)
		}
		contPtr := "/" + escapePointerToken(t.ContinuationField)
		cv, found := lookupPointer(doc.Root(), contPtr)
		if !found {
			return nil, fmt.Errorf("clienttemplate: continuation field %s missing from base body", contPtr)
		}
		rawID := bytes.TrimSpace(in.History[len(in.History)-1][0])
		if len(rawID) == 0 {
			return nil, fmt.Errorf("clienttemplate: empty continuation id in history")
		}
		if rawID[0] != '"' {
			rawID = marshalJSONString(string(rawID))
		} else if !jsondoc.Scan(rawID).Valid() {
			return nil, fmt.Errorf("clienttemplate: invalid JSON continuation id in history")
		}
		start, end := cv.Span()
		edits = append(edits, byteEdit{start: start, end: end, data: rawID})
	}

	// 3. Conversation entries replacement.
	convEdits, err := buildConversationEdits(t, adapter, doc, in, delivery, singleWithHistory, turn)
	if err != nil {
		return nil, err
	}
	edits = append(edits, convEdits...)

	// 4. Extra prompt slots and identity slots in body (grouping edits that
	// target embedded JSON within the same outer body pointer!).
	bodySlotEdits, err := buildBodySlotEdits(t, doc, in, delivery, singleWithHistory, turn, idValues)
	if err != nil {
		return nil, err
	}
	edits = append(edits, bodySlotEdits...)

	// Apply all disjoint edits onto base body via jsondoc.Splice.
	renderedBody, _, err := applyByteEdits(doc, edits)
	if err != nil {
		return nil, err
	}

	// 5. Recompute derived values (e.g. Claude Code billing fingerprint) on the
	// rendered request body via jsondoc.Splice.
	renderedBody, err = applyDerivedRules(t, renderedBody, in.Prompts)
	if err != nil {
		return nil, err
	}

	// 6. Path model replacement (for Gemini).
	renderedPath := basePath
	if t.Model.Location == "path" && in.Model != "" {
		renderedPath = adapter.ReplaceModelPath(t.Model, basePath, in.Model)
	}

	// 7. Render headers preserving names, values, and multi-value order.
	renderedHeaders, err := renderHeaders(t, in, delivery, singleWithHistory, turn, idValues)
	if err != nil {
		return nil, err
	}

	return &Rendered{
		Method:  t.Method,
		Path:    renderedPath,
		Query:   baseQuery,
		Headers: renderedHeaders,
		Body:    renderedBody,
	}, nil
}

func buildConversationEdits(
	t *Template,
	adapter endpointAdapter,
	doc *jsondoc.Doc,
	in RenderInput,
	delivery string,
	singleWithHistory bool,
	turn int,
) ([]byteEdit, error) {
	conv := t.Conversation
	entriesVal, found := lookupPointer(doc.Root(), conv.EntriesPointer)
	if !found {
		return nil, fmt.Errorf("clienttemplate: conversation entries %s missing from template body", conv.EntriesPointer)
	}

	// String entries (e.g. Responses / Interactions with "input": "...").
	if conv.EntriesIsString {
		form := conv.Turn1Current
		prompt := in.Prompts[0]
		if delivery == DeliverySingle && len(in.Prompts) > 1 {
			prompt = strings.Join(in.Prompts, "\n\n")
		} else if delivery == DeliveryTurns && turn >= 2 {
			form = conv.Turn2Current
			prompt = in.Prompts[len(in.Prompts)-1]
		}
		if len(form.Slots) == 0 {
			return nil, nil
		}
		renderedStr := joinPromptParts(form.Slots[0].Parts, prompt)
		start, end := entriesVal.Span()
		return []byteEdit{{start: start, end: end, data: marshalJSONString(renderedStr)}}, nil
	}

	// Turn 1 in turns mode (or single delivery with 1 prompt): splice directly
	// into the prompt slot(s) of Turn 1's user entry so EVERY untouched byte
	// (including whitespace, indentation, key order, cache_control) stays
	// 100% byte-for-byte identical!
	if (delivery == DeliveryTurns && turn == 1) || (delivery == DeliverySingle && len(in.Prompts) == 1) {
		u1Idx := len(conv.PrefixItems)
		u1Val := entriesVal.Index(u1Idx)
		if !u1Val.Exists() {
			return nil, fmt.Errorf("clienttemplate: turn 1 user entry at index %d missing", u1Idx)
		}
		var edits []byteEdit
		for _, slot := range conv.Turn1Current.Slots {
			sv, ok := lookupPointer(u1Val, slot.RelativePointer)
			if !ok {
				return nil, fmt.Errorf("clienttemplate: turn 1 prompt slot %s missing", slot.RelativePointer)
			}
			newText := joinPromptParts(slot.Parts, in.Prompts[0])
			if sv.IsString() && sv.Str() == newText {
				continue // Preserve exact original raw bytes including escape style!
			}
			start, end := sv.Span()
			edits = append(edits, byteEdit{start: start, end: end, data: marshalJSONString(newText)})
		}
		return edits, nil
	}

	// DeliverySingle with multiple prompts and no synthetic history: repeat the
	// innermost array element containing the user-input placeholder in Turn 1!
	if delivery == DeliverySingle && !singleWithHistory {
		return buildSingleDeliveryMultiPromptEdits(t, adapter, entriesVal, in.Prompts)
	}

	// DeliveryTurns with Turn >= 2.
	var built [][]byte
	if t.Mode == ModeContinuation {
		for _, p := range conv.Turn2PrefixItems {
			built = append(built, []byte(p))
		}
		curBytes, err := renderUserTurnRaw(conv.Turn2Current, in.Prompts[len(in.Prompts)-1])
		if err != nil {
			return nil, err
		}
		built = append(built, curBytes)
		for _, s := range conv.Turn2SuffixItems {
			built = append(built, []byte(s))
		}
	} else {
		// Full-history mode:
		// Prefix + Turn1History(P1) + AfterUserItems +
		// for k=1..N-2: History[k-1] + BetweenItems + Turn2History(P_{k+1}) + AfterUserItems +
		// History[N-2] + BetweenItems + Turn2Current(P_N) + Suffix.
		for _, p := range conv.PrefixItems {
			built = append(built, []byte(p))
		}
		t1Hist, err := renderUserTurnRaw(conv.Turn1History, in.Prompts[0])
		if err != nil {
			return nil, err
		}
		built = append(built, t1Hist)
		for _, au := range conv.AfterUserItems {
			built = append(built, []byte(au))
		}

		n := len(in.Prompts)
		for k := 1; k < n-1; k++ {
			for j, hItem := range in.History[k-1] {
				if !jsondoc.Scan(hItem).Valid() {
					return nil, fmt.Errorf("clienttemplate: invalid JSON in history[%d][%d]", k-1, j)
				}
				built = append(built, hItem)
			}
			for _, bw := range conv.BetweenItems {
				built = append(built, []byte(bw))
			}
			tkHist, err := renderUserTurnRaw(conv.Turn2History, in.Prompts[k])
			if err != nil {
				return nil, err
			}
			built = append(built, tkHist)
			for _, au := range conv.AfterUserItems {
				built = append(built, []byte(au))
			}
		}
		for j, hItem := range in.History[n-2] {
			if !jsondoc.Scan(hItem).Valid() {
				return nil, fmt.Errorf("clienttemplate: invalid JSON in history[%d][%d]", n-2, j)
			}
			built = append(built, hItem)
		}
		for _, bw := range conv.BetweenItems {
			built = append(built, []byte(bw))
		}
		tNCur, err := renderUserTurnRaw(conv.Turn2Current, in.Prompts[n-1])
		if err != nil {
			return nil, err
		}
		built = append(built, tNCur)
		for _, s := range conv.SuffixItems {
			built = append(built, []byte(s))
		}
	}

	decorated, err := applyDecorationsToEntries(built, t.Decorations, turn, adapter.ContentKey())
	if err != nil {
		return nil, err
	}
	start, end := entriesVal.Span()
	return []byteEdit{{start: start, end: end, data: marshalRawArray(decorated)}}, nil
}

func buildSingleDeliveryMultiPromptEdits(
	t *Template,
	adapter endpointAdapter,
	entriesVal jsondoc.Value,
	prompts []string,
) ([]byteEdit, error) {
	conv := t.Conversation
	spec := conv.SingleRepeat
	var built [][]byte

	for _, p := range conv.PrefixItems {
		built = append(built, []byte(p))
	}

	switch spec.Mode {
	case "content_array":
		entryDoc, err := jsondoc.New([]byte(conv.Turn1Current.Raw))
		if err != nil {
			return nil, err
		}
		arrVal, ok := lookupPointer(entryDoc.Root(), spec.ArrayPointer)
		if !ok || !arrVal.IsArray() {
			return nil, fmt.Errorf("clienttemplate: single repeat array %s missing", spec.ArrayPointer)
		}
		var newElems [][]byte
		idx := 0
		for elem := range arrVal.Elements() {
			if idx == spec.ElementIndex {
				for _, p := range prompts {
					renderedElem, err := renderRawWithSlots([]byte(spec.ElementTemplate), spec.ElementSlots, p)
					if err != nil {
						return nil, err
					}
					newElems = append(newElems, renderedElem)
				}
			} else {
				newElems = append(newElems, elem.Raw())
			}
			idx++
		}
		aStart, aEnd := arrVal.Span()
		newEntry, err := spliceSingleSpan(entryDoc, aStart, aEnd, marshalRawArray(newElems))
		if err != nil {
			return nil, err
		}
		built = append(built, newEntry)

	case "entries_array":
		for _, p := range prompts {
			renderedEntry, err := renderRawWithSlots([]byte(spec.ElementTemplate), spec.ElementSlots, p)
			if err != nil {
				return nil, err
			}
			built = append(built, renderedEntry)
		}

	default:
		renderedEntry, err := renderUserTurnRaw(conv.Turn1Current, strings.Join(prompts, "\n\n"))
		if err != nil {
			return nil, err
		}
		built = append(built, renderedEntry)
	}

	for _, s := range conv.SuffixItems {
		built = append(built, []byte(s))
	}

	decorated, err := applyDecorationsToEntries(built, t.Decorations, 1, adapter.ContentKey())
	if err != nil {
		return nil, err
	}
	start, end := entriesVal.Span()
	return []byteEdit{{start: start, end: end, data: marshalRawArray(decorated)}}, nil
}

func renderUserTurnRaw(form UserTurnForm, prompt string) ([]byte, error) {
	return renderRawWithSlots([]byte(form.Raw), form.Slots, prompt)
}

func renderRawWithSlots(raw []byte, slots []PromptSlot, prompt string) ([]byte, error) {
	if len(slots) == 0 {
		return raw, nil
	}
	doc, err := jsondoc.New(raw)
	if err != nil {
		return nil, err
	}
	var edits []byteEdit
	for _, slot := range slots {
		sv, ok := lookupPointer(doc.Root(), slot.RelativePointer)
		if !ok {
			return nil, fmt.Errorf("clienttemplate: prompt slot %s not found", slot.RelativePointer)
		}
		newText := joinPromptParts(slot.Parts, prompt)
		if sv.IsString() && sv.Str() == newText {
			continue
		}
		start, end := sv.Span()
		edits = append(edits, byteEdit{start: start, end: end, data: marshalJSONString(newText)})
	}
	out, _, err := applyByteEdits(doc, edits)
	return out, err
}

func joinPromptParts(parts []string, prompt string) string {
	if len(parts) == 0 {
		return prompt
	}
	return strings.Join(parts, prompt)
}

type embeddedUpdate struct {
	path         []string
	value        string
	isJSONNumber bool
}

func buildBodySlotEdits(
	t *Template,
	doc *jsondoc.Doc,
	in RenderInput,
	delivery string,
	singleWithHistory bool,
	turn int,
	idValues map[string]string,
) ([]byteEdit, error) {
	var edits []byteEdit
	embedGroups := make(map[string][]embeddedUpdate) // outer body JSON Pointer -> nested updates
	var embedOrder []string

	addEmbed := func(outerPtr string, upd embeddedUpdate) {
		if _, seen := embedGroups[outerPtr]; !seen {
			embedOrder = append(embedOrder, outerPtr)
		}
		embedGroups[outerPtr] = append(embedGroups[outerPtr], upd)
	}

	// Extra prompt slots in body (e.g. metadata fields).
	for _, slot := range t.Conversation.ExtraPromptSlots {
		if slot.HeaderName != "" {
			continue
		}
		promptVal := promptForSlot(in.Prompts, delivery, singleWithHistory, slot.Scope)
		newText := joinPromptParts(slot.Parts, promptVal)
		if len(slot.EmbeddedPath) > 0 {
			addEmbed(slot.RelativePointer, embeddedUpdate{path: slot.EmbeddedPath, value: newText})
			continue
		}
		sv, found := lookupPointer(doc.Root(), slot.RelativePointer)
		if !found {
			continue
		}
		if sv.IsString() && sv.Str() == newText {
			continue
		}
		start, end := sv.Span()
		edits = append(edits, byteEdit{start: start, end: end, data: marshalJSONString(newText)})
	}

	// Identity slots in body.
	for _, slot := range t.Identities {
		if slot.Location != "body" || !slotActiveOnTurn(slot.Presence, turn) {
			continue
		}
		newVal, ok := idValues[slot.ID]
		if !ok {
			continue
		}
		if len(slot.EmbeddedPath) > 0 {
			addEmbed(slot.Pointer, embeddedUpdate{
				path:         slot.EmbeddedPath,
				value:        newVal,
				isJSONNumber: slot.IsJSONNumber,
			})
			continue
		}
		sv, found := lookupPointer(doc.Root(), slot.Pointer)
		if !found {
			continue
		}
		if slot.IsJSONNumber {
			if !isValidJSONNumber(newVal) {
				return nil, fmt.Errorf("clienttemplate: invalid numeric value %q for slot %s", newVal, slot.ID)
			}
			if string(sv.Raw()) == newVal {
				continue
			}
			start, end := sv.Span()
			edits = append(edits, byteEdit{start: start, end: end, data: []byte(newVal)})
			continue
		}
		if sv.IsString() && sv.Str() == newVal {
			continue
		}
		start, end := sv.Span()
		edits = append(edits, byteEdit{start: start, end: end, data: marshalJSONString(newVal)})
	}

	// Apply grouped embedded JSON updates inside outer body strings.
	for _, outerPtr := range embedOrder {
		sv, found := lookupPointer(doc.Root(), outerPtr)
		if !found || !sv.IsString() {
			continue
		}
		origInner := sv.Str()
		updatedInner, changed, err := applyEmbeddedUpdates(origInner, embedGroups[outerPtr])
		if err != nil {
			return nil, fmt.Errorf("clienttemplate: embedded JSON at %s: %w", outerPtr, err)
		}
		if !changed {
			continue
		}
		start, end := sv.Span()
		edits = append(edits, byteEdit{start: start, end: end, data: marshalJSONString(updatedInner)})
	}

	return edits, nil
}

func applyEmbeddedUpdates(rawJSON string, updates []embeddedUpdate) (string, bool, error) {
	doc, err := jsondoc.New([]byte(rawJSON))
	if err != nil {
		return "", false, err
	}
	var edits []byteEdit
	nested := make(map[string][]embeddedUpdate)
	var nestedOrder []string

	for _, upd := range updates {
		if len(upd.path) == 0 {
			continue
		}
		head := upd.path[0]
		if len(upd.path) > 1 {
			if _, seen := nested[head]; !seen {
				nestedOrder = append(nestedOrder, head)
			}
			nested[head] = append(nested[head], embeddedUpdate{
				path:         upd.path[1:],
				value:        upd.value,
				isJSONNumber: upd.isJSONNumber,
			})
			continue
		}
		sv, found := lookupPointer(doc.Root(), head)
		if !found {
			continue
		}
		if upd.isJSONNumber {
			if !isValidJSONNumber(upd.value) {
				return "", false, fmt.Errorf("invalid numeric value %q at %s", upd.value, head)
			}
			if string(sv.Raw()) == upd.value {
				continue
			}
			start, end := sv.Span()
			edits = append(edits, byteEdit{start: start, end: end, data: []byte(upd.value)})
			continue
		}
		if sv.IsString() && sv.Str() == upd.value {
			continue
		}
		start, end := sv.Span()
		edits = append(edits, byteEdit{start: start, end: end, data: marshalJSONString(upd.value)})
	}

	for _, head := range nestedOrder {
		sv, found := lookupPointer(doc.Root(), head)
		if !found || !sv.IsString() {
			continue
		}
		innerOut, changed, err := applyEmbeddedUpdates(sv.Str(), nested[head])
		if err != nil {
			return "", false, err
		}
		if !changed {
			continue
		}
		start, end := sv.Span()
		edits = append(edits, byteEdit{start: start, end: end, data: marshalJSONString(innerOut)})
	}

	if len(edits) == 0 {
		return rawJSON, false, nil
	}
	outBytes, _, err := applyByteEdits(doc, edits)
	if err != nil {
		return "", false, err
	}
	return string(outBytes), !bytes.Equal(outBytes, []byte(rawJSON)), nil
}

func renderHeaders(
	t *Template,
	in RenderInput,
	delivery string,
	singleWithHistory bool,
	turn int,
	idValues map[string]string,
) ([]HeaderField, error) {
	// Index header identity slots and header prompt slots by (lowerName, occ).
	type hUpdate struct {
		direct      bool
		directVal   string
		embedUpdate *embeddedUpdate
	}
	updatesByKey := make(map[headerKey][]hUpdate)

	for _, slot := range t.Conversation.ExtraPromptSlots {
		if slot.HeaderName == "" {
			continue
		}
		k := headerKey{lower: strings.ToLower(strings.TrimSpace(slot.HeaderName)), occ: slot.HeaderOcc}
		promptVal := promptForSlot(in.Prompts, delivery, singleWithHistory, slot.Scope)
		newText := joinPromptParts(slot.Parts, promptVal)
		if len(slot.EmbeddedPath) > 0 {
			updatesByKey[k] = append(updatesByKey[k], hUpdate{
				embedUpdate: &embeddedUpdate{path: slot.EmbeddedPath, value: newText},
			})
		} else {
			updatesByKey[k] = append(updatesByKey[k], hUpdate{direct: true, directVal: newText})
		}
	}

	for _, slot := range t.Identities {
		if slot.Location != "header" || !slotActiveOnTurn(slot.Presence, turn) {
			continue
		}
		newVal, ok := idValues[slot.ID]
		if !ok {
			continue
		}
		k := headerKey{lower: strings.ToLower(strings.TrimSpace(slot.HeaderName)), occ: slot.HeaderOcc}
		if len(slot.EmbeddedPath) > 0 {
			updatesByKey[k] = append(updatesByKey[k], hUpdate{
				embedUpdate: &embeddedUpdate{
					path:         slot.EmbeddedPath,
					value:        newVal,
					isJSONNumber: slot.IsJSONNumber,
				},
			})
		} else {
			updatesByKey[k] = append(updatesByKey[k], hUpdate{direct: true, directVal: newVal})
		}
	}

	out := make([]HeaderField, 0, len(t.Headers))
	for _, ht := range t.Headers {
		if !slotActiveOnTurn(ht.Presence, turn) {
			continue
		}
		val := ht.Turn1Value
		if turn >= 2 && ht.Presence != presenceTurn1Only {
			val = ht.Turn2Value
		}
		k := headerKey{lower: strings.ToLower(strings.TrimSpace(ht.Name)), occ: ht.Occurrence}
		if upds := updatesByKey[k]; len(upds) > 0 {
			var embeds []embeddedUpdate
			for _, u := range upds {
				if u.direct {
					val = u.directVal
				} else if u.embedUpdate != nil {
					embeds = append(embeds, *u.embedUpdate)
				}
			}
			if len(embeds) > 0 {
				updated, _, err := applyEmbeddedUpdates(val, embeds)
				if err != nil {
					return nil, fmt.Errorf("clienttemplate: embedded JSON in header %q: %w", ht.Name, err)
				}
				val = updated
			}
		}
		out = append(out, HeaderField{Name: ht.Name, Value: val})
	}
	return out, nil
}

func promptForSlot(prompts []string, delivery string, singleWithHistory bool, scope string) string {
	if len(prompts) == 0 {
		return ""
	}
	if delivery == DeliverySingle && !singleWithHistory && len(prompts) > 1 {
		if scope == "first" {
			return prompts[0]
		}
		return strings.Join(prompts, "\n")
	}
	if scope == "first" {
		return prompts[0]
	}
	return prompts[len(prompts)-1]
}

func slotActiveOnTurn(presence string, turn int) bool {
	switch presence {
	case presenceTurn1Only:
		return turn == 1
	case presenceTurn2Plus:
		return turn >= 2
	default:
		return true
	}
}

func isValidJSONNumber(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || trimmed != s {
		return false
	}
	doc, err := jsondoc.New([]byte(s))
	return err == nil && doc.Root().Kind() == jsondoc.Number
}
