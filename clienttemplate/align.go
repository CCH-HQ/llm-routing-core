// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

type alignedModelRegion struct {
	startIndex int
	entries    []jsondoc.Value
}

func alignConversation(
	adapter endpointAdapter,
	doc1, doc2 *jsondoc.Doc,
	prompt1, prompt2, mode string,
) (ConversationSpec, []DecorationRule, alignedModelRegion, error) {
	entriesKey := adapter.EntriesKey()
	entriesPtr := "/" + escapePointerToken(entriesKey)
	contentKey := adapter.ContentKey()

	e1 := doc1.Root().Get(entriesKey)
	e2 := doc2.Root().Get(entriesKey)
	if !e1.Exists() || !e2.Exists() {
		return ConversationSpec{}, nil, alignedModelRegion{}, newError(
			ErrCodeTurnFormUnexplained, entriesPtr, "missing conversation entries field",
		)
	}

	// Top-level string input (supported by Responses / Interactions in continuation mode).
	if e1.IsString() && e2.IsString() {
		return alignStringEntries(entriesPtr, e1, e2, prompt1, prompt2, mode)
	}
	if !e1.IsArray() || !e2.IsArray() {
		return ConversationSpec{}, nil, alignedModelRegion{}, newError(
			ErrCodeTurnFormUnexplained, entriesPtr, "incompatible conversation entries types between turn 1 and turn 2",
		)
	}

	elems1 := collectElements(e1)
	elems2 := collectElements(e2)

	u1 := findEntryContaining(elems1, prompt1)
	if u1 < 0 {
		return ConversationSpec{}, nil, alignedModelRegion{}, newError(
			ErrCodeTurnPairNotFound, entriesPtr, "turn 1 conversation entries do not contain prompt1",
		)
	}

	decorRules := inferDecorationRules(e1, e2, contentKey, mode)

	t1CurForm, err := buildUserTurnForm(elems1[u1], prompt1)
	if err != nil {
		return ConversationSpec{}, nil, alignedModelRegion{}, err
	}

	singleRepeat, err := inferSingleRepeat(elems1[u1], t1CurForm, prompt1)
	if err != nil {
		return ConversationSpec{}, nil, alignedModelRegion{}, err
	}

	if mode == ModeContinuation {
		u2 := findEntryContaining(elems2, prompt2)
		if u2 < 0 {
			return ConversationSpec{}, nil, alignedModelRegion{}, newError(
				ErrCodeTurnPairNotFound, entriesPtr, "turn 2 conversation entries do not contain prompt2",
			)
		}
		t2CurForm, err := buildUserTurnForm(elems2[u2], prompt2)
		if err != nil {
			return ConversationSpec{}, nil, alignedModelRegion{}, err
		}
		conv := ConversationSpec{
			EntriesPointer:   entriesPtr,
			PrefixItems:      rawStrings(elems1[:u1]),
			Turn1Current:     t1CurForm,
			Turn1History:     t1CurForm,
			Turn2Current:     t2CurForm,
			Turn2History:     t2CurForm,
			SuffixItems:      rawStrings(elems1[u1+1:]),
			Turn2PrefixItems: rawStrings(elems2[:u2]),
			Turn2SuffixItems: rawStrings(elems2[u2+1:]),
			SingleRepeat:     singleRepeat,
		}
		return conv, decorRules, alignedModelRegion{}, nil
	}

	// Full-history mode:
	// Turn 1: [prefix1 (0..u1-1), turn1Cur (u1), suffix1 (u1+1..len1-1)]
	// Turn 2: [prefix2 (0..u1-1), turn1Hist (u1), modelOutput..., betweenFixed..., turn2Cur (u2), suffix2 (u2+1..len2-1)]
	if len(elems2) <= u1 {
		return ConversationSpec{}, nil, alignedModelRegion{}, newError(
			ErrCodeTurnFormUnexplained, entriesPtr, "turn 2 has fewer conversation entries than turn 1 prefix",
		)
	}

	// 1. Validate prefix fixed items match (modulo cache_control decoration).
	for k := 0; k < u1; k++ {
		if diffPtr, detail, ok := diffIgnoringDecor(elems1[k], elems2[k], joinIndexPointer(entriesPtr, k)); !ok {
			return ConversationSpec{}, nil, alignedModelRegion{}, newError(
				ErrCodeTurnFormUnexplained, diffPtr, "prefix fixed entry changed unexpectedly: "+detail,
			)
		}
	}

	// 2. Locate Turn 1 history entry at index u1 in Turn 2 and validate transition.
	if !valueContainsDecoded(elems2[u1], prompt1) {
		return ConversationSpec{}, nil, alignedModelRegion{}, newError(
			ErrCodeTurnFormUnexplained, joinIndexPointer(entriesPtr, u1),
			"turn 2 entry at turn 1 position does not contain prompt1",
		)
	}
	t1HistForm, err := buildUserTurnForm(elems2[u1], prompt1)
	if err != nil {
		return ConversationSpec{}, nil, alignedModelRegion{}, err
	}

	trans, err := inferUserTurnTransition(adapter, elems1[u1], elems2[u1], prompt1, joinIndexPointer(entriesPtr, u1))
	if err != nil {
		return ConversationSpec{}, nil, alignedModelRegion{}, err
	}

	// 3. Locate Turn 2 current user entry after u1.
	u2 := -1
	for k := u1 + 1; k < len(elems2); k++ {
		if valueContainsDecoded(elems2[k], prompt2) {
			u2 = k
			break
		}
	}
	if u2 < 0 {
		return ConversationSpec{}, nil, alignedModelRegion{}, newError(
			ErrCodeTurnPairNotFound, entriesPtr, "turn 2 conversation entries after turn 1 do not contain prompt2",
		)
	}

	t2CurForm, err := buildUserTurnForm(elems2[u2], prompt2)
	if err != nil {
		return ConversationSpec{}, nil, alignedModelRegion{}, err
	}

	// 4. Derive Turn 2 history form by applying the Turn 1 current -> history transition.
	t2HistForm, err := deriveTurn2HistoryForm(adapter, elems2[u2], t2CurForm, prompt2, trans, joinIndexPointer(entriesPtr, u2))
	if err != nil {
		return ConversationSpec{}, nil, alignedModelRegion{}, err
	}

	// 5. Validate suffix fixed items after turn1Cur vs after turn2Cur.
	suffix1 := elems1[u1+1:]
	suffix2 := elems2[u2+1:]
	if len(suffix1) != len(suffix2) {
		return ConversationSpec{}, nil, alignedModelRegion{}, newError(
			ErrCodeTurnFormUnexplained, entriesPtr,
			fmt.Sprintf("suffix fixed entry count changed between turn 1 (%d) and turn 2 (%d)", len(suffix1), len(suffix2)),
		)
	}
	for k := range suffix1 {
		if diffPtr, detail, ok := diffIgnoringDecor(suffix1[k], suffix2[k], joinIndexPointer(entriesPtr, u2+1+k)); !ok {
			return ConversationSpec{}, nil, alignedModelRegion{}, newError(
				ErrCodeTurnFormUnexplained, diffPtr, "suffix fixed entry changed unexpectedly: "+detail,
			)
		}
	}

	// 6. Split middle region elems2[u1+1 : u2] into optional leading afterUserItems
	// (fixed non-model items emitted after each user turn and retained in history
	// before the model reply, e.g. OpenClaw runtime context), modelOutputRegion,
	// and trailing betweenFixed items.
	middle := elems2[u1+1 : u2]
	modelStart := 0
	for modelStart < len(middle) && !adapter.IsModelOutputEntry(middle[modelStart]) {
		modelStart++
	}
	afterUserItems := rawStrings(middle[:modelStart])
	modelEnd := modelStart
	for modelEnd < len(middle) && adapter.IsModelOutputEntry(middle[modelEnd]) {
		modelEnd++
	}
	modelRegion := alignedModelRegion{
		startIndex: u1 + 1 + modelStart,
		entries:    middle[modelStart:modelEnd],
	}
	betweenItems := rawStrings(middle[modelEnd:])

	conv := ConversationSpec{
		EntriesPointer: entriesPtr,
		PrefixItems:    rawStrings(elems1[:u1]),
		Turn1Current:   t1CurForm,
		Turn1History:   t1HistForm,
		AfterUserItems: afterUserItems,
		BetweenItems:   betweenItems,
		Turn2Current:   t2CurForm,
		Turn2History:   t2HistForm,
		SuffixItems:    rawStrings(suffix2),
		SingleRepeat:   singleRepeat,
	}
	return conv, decorRules, modelRegion, nil
}

func alignStringEntries(entriesPtr string, e1, e2 jsondoc.Value, prompt1, prompt2, mode string) (ConversationSpec, []DecorationRule, alignedModelRegion, error) {
	if mode != ModeContinuation {
		return ConversationSpec{}, nil, alignedModelRegion{}, newError(
			ErrCodeTurnFormUnexplained, entriesPtr, "string conversation entries are only supported in continuation mode",
		)
	}
	s1 := e1.Str()
	s2 := e2.Str()
	if !strings.Contains(s1, prompt1) || !strings.Contains(s2, prompt2) {
		return ConversationSpec{}, nil, alignedModelRegion{}, newError(
			ErrCodeTurnPairNotFound, entriesPtr, "string conversation entries do not contain expected prompts",
		)
	}
	t1Form := UserTurnForm{
		Raw: string(e1.Raw()),
		Slots: []PromptSlot{{
			RelativePointer: "",
			Parts:           strings.Split(s1, prompt1),
		}},
	}
	t2Form := UserTurnForm{
		Raw: string(e2.Raw()),
		Slots: []PromptSlot{{
			RelativePointer: "",
			Parts:           strings.Split(s2, prompt2),
		}},
	}
	return ConversationSpec{
		EntriesPointer:  entriesPtr,
		EntriesIsString: true,
		Turn1Current:    t1Form,
		Turn1History:    t1Form,
		Turn2Current:    t2Form,
		Turn2History:    t2Form,
		SingleRepeat: SingleRepeatSpec{
			Mode: "string_join",
		},
	}, nil, alignedModelRegion{}, nil
}

func collectElements(arr jsondoc.Value) []jsondoc.Value {
	out := make([]jsondoc.Value, 0, arr.Len())
	for elem := range arr.Elements() {
		out = append(out, elem)
	}
	return out
}

func rawStrings(vals []jsondoc.Value) []string {
	if len(vals) == 0 {
		return nil
	}
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = string(v.Raw())
	}
	return out
}

func findEntryContaining(elems []jsondoc.Value, prompt string) int {
	for i, el := range elems {
		if valueContainsDecoded(el, prompt) {
			return i
		}
	}
	return -1
}

func valueContainsDecoded(v jsondoc.Value, needle string) bool {
	switch v.Kind() {
	case jsondoc.String:
		return strings.Contains(v.Str(), needle)
	case jsondoc.Object:
		for _, child := range v.Members() {
			if valueContainsDecoded(child, needle) {
				return true
			}
		}
	case jsondoc.Array:
		for child := range v.Elements() {
			if valueContainsDecoded(child, needle) {
				return true
			}
		}
	}
	return false
}

func buildUserTurnForm(entry jsondoc.Value, prompt string) (UserTurnForm, error) {
	var slots []PromptSlot
	collectPromptSlots(entry, "", prompt, &slots)
	if len(slots) == 0 {
		return UserTurnForm{}, newError(ErrCodeTurnFormUnexplained, "", "user turn entry has no prompt occurrences")
	}
	return UserTurnForm{
		Raw:   string(entry.Raw()),
		Slots: slots,
	}, nil
}

func collectPromptSlots(v jsondoc.Value, relPtr, prompt string, out *[]PromptSlot) {
	switch v.Kind() {
	case jsondoc.String:
		s := v.Str()
		if strings.Contains(s, prompt) {
			*out = append(*out, PromptSlot{
				RelativePointer: relPtr,
				Parts:           strings.Split(s, prompt),
			})
		}
	case jsondoc.Object:
		for k, child := range v.Members() {
			collectPromptSlots(child, joinPointer(relPtr, k), prompt, out)
		}
	case jsondoc.Array:
		i := 0
		for child := range v.Elements() {
			collectPromptSlots(child, joinIndexPointer(relPtr, i), prompt, out)
			i++
		}
	}
}

// inferSingleRepeat locates the innermost array element containing the user
// input placeholder inside Turn 1's user turn entry.
func inferSingleRepeat(entry jsondoc.Value, form UserTurnForm, prompt1 string) (SingleRepeatSpec, error) {
	if len(form.Slots) == 0 {
		return SingleRepeatSpec{Mode: "entries_array"}, nil
	}
	tokens := splitPointer(form.Slots[0].RelativePointer)
	// Walk down from entry to find the deepest array step along the path to the
	// user input placeholder.
	cur := entry
	deepestArrPtr := ""
	deepestElemIdx := -1
	var curPtr string
	for _, tok := range tokens {
		switch cur.Kind() {
		case jsondoc.Object:
			cur = cur.Get(tok)
			curPtr = joinPointer(curPtr, tok)
		case jsondoc.Array:
			idx, err := strconv.Atoi(tok)
			if err != nil {
				break
			}
			deepestArrPtr = curPtr
			deepestElemIdx = idx
			cur = cur.Index(idx)
			curPtr = joinIndexPointer(curPtr, idx)
		}
	}
	if deepestElemIdx < 0 {
		// No nested array inside the entry; the innermost array is the top-level
		// conversation entries array itself (e.g. {"role":"user","content":"<P1>"}).
		stripped, _, err := stripDecorFromRaw([]byte(form.Raw))
		if err != nil {
			return SingleRepeatSpec{}, err
		}
		strippedDoc, err := jsondoc.New(stripped)
		if err != nil {
			return SingleRepeatSpec{}, err
		}
		var elemSlots []PromptSlot
		collectPromptSlots(strippedDoc.Root(), "", prompt1, &elemSlots)
		return SingleRepeatSpec{
			Mode:            "entries_array",
			ElementTemplate: string(stripped),
			ElementSlots:    elemSlots,
		}, nil
	}

	arrVal, ok := lookupPointer(entry, deepestArrPtr)
	if !ok || !arrVal.IsArray() {
		return SingleRepeatSpec{Mode: "entries_array"}, nil
	}
	elem := arrVal.Index(deepestElemIdx)
	stripped, _ := stripDecorFromValue(elem)
	strippedDoc, err := jsondoc.New(stripped)
	if err != nil {
		return SingleRepeatSpec{}, err
	}
	var elemSlots []PromptSlot
	collectPromptSlots(strippedDoc.Root(), "", prompt1, &elemSlots)
	return SingleRepeatSpec{
		Mode:            "content_array",
		ArrayPointer:    deepestArrPtr,
		ElementIndex:    deepestElemIdx,
		ElementTemplate: string(stripped),
		ElementSlots:    elemSlots,
	}, nil
}

// --- Turn 1 current -> history transition validation and Turn 2 derivation ---

type turnTransitionKind string

const (
	turnTransNone           turnTransitionKind = "none"
	turnTransStringToBlocks turnTransitionKind = "string_to_blocks"
	turnTransBlocksToString turnTransitionKind = "blocks_to_string"
	turnTransBlockDiff      turnTransitionKind = "block_diff"
)

type userTurnTransition struct {
	kind turnTransitionKind

	// For string_to_blocks:
	promptBlockRaw    string
	promptBlockSlot   PromptSlot
	addedBeforePrompt []string
	addedAfterPrompt  []string

	// For block_diff:
	removedBeforePrompt []string
	removedAfterPrompt  []string
}

func inferUserTurnTransition(
	adapter endpointAdapter,
	curVal, histVal jsondoc.Value,
	prompt1, basePtr string,
) (userTurnTransition, error) {
	// Strip cache_control decorations from both forms before structural diff.
	curStrippedBytes, _ := stripDecorFromValue(curVal)
	histStrippedBytes, _ := stripDecorFromValue(histVal)

	curDoc, err := jsondoc.New(curStrippedBytes)
	if err != nil {
		return userTurnTransition{}, err
	}
	histDoc, err := jsondoc.New(histStrippedBytes)
	if err != nil {
		return userTurnTransition{}, err
	}
	cur := curDoc.Root()
	hist := histDoc.Root()

	if jsonValueEqual(curStrippedBytes, histStrippedBytes) {
		return userTurnTransition{kind: turnTransNone}, nil
	}

	if !cur.IsObject() || !hist.IsObject() {
		diffPtr, detail := firstJSONDiffPointer(curStrippedBytes, histStrippedBytes)
		return userTurnTransition{}, newError(
			ErrCodeTurnFormUnexplained, basePtr+diffPtr,
			"turn 1 user entry changed incompatibly between turn 1 and turn 2: "+detail,
		)
	}

	contentKey := adapter.ContentKey()

	// Check every key other than contentKey: must be identical!
	curMembers := objectMemberMap(cur)
	histMembers := objectMemberMap(hist)
	for _, k := range curMembers.order {
		if k == contentKey {
			continue
		}
		hv, ok := histMembers.values[k]
		if !ok {
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, joinPointer(basePtr, k),
				fmt.Sprintf("field %q removed from user turn in history", k),
			)
		}
		if !jsonValueEqual(curMembers.values[k].Raw(), hv.Raw()) {
			subPtr, detail := firstJSONDiffPointer(curMembers.values[k].Raw(), hv.Raw())
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, joinPointer(basePtr, k)+subPtr,
				fmt.Sprintf("field %q changed in user turn history: %s", k, detail),
			)
		}
	}
	for _, k := range histMembers.order {
		if k == contentKey {
			continue
		}
		if _, ok := curMembers.values[k]; !ok {
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, joinPointer(basePtr, k),
				fmt.Sprintf("unexpected field %q added to user turn in history", k),
			)
		}
	}

	c1, ok1 := curMembers.values[contentKey]
	c2, ok2 := histMembers.values[contentKey]
	contentPtr := joinPointer(basePtr, contentKey)
	if !ok1 || !ok2 {
		return userTurnTransition{}, newError(
			ErrCodeTurnFormUnexplained, contentPtr,
			fmt.Sprintf("content field %q missing in one of the user turn forms", contentKey),
		)
	}

	// Subcase A: both strings.
	if c1.IsString() && c2.IsString() {
		if c1.Str() != c2.Str() {
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, contentPtr,
				"user turn string content changed unexpectedly in history",
			)
		}
		return userTurnTransition{kind: turnTransNone}, nil
	}

	// Subcase B: string -> content-block array equivalence.
	if c1.IsString() && c2.IsArray() {
		blocks2 := collectElements(c2)
		pIdx := findSinglePromptBlockIndex(blocks2, prompt1)
		if pIdx < 0 {
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, contentPtr,
				"string-to-blocks transition does not contain a unique prompt text block",
			)
		}
		txt, _, ok := adapter.ExtractTextFromBlock(blocks2[pIdx])
		if !ok || txt != c1.Str() {
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, joinIndexPointer(contentPtr, pIdx),
				"string-to-blocks transition text does not match turn 1 string content",
			)
		}
		var slots []PromptSlot
		collectPromptSlots(blocks2[pIdx], "", prompt1, &slots)
		if len(slots) != 1 {
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, joinIndexPointer(contentPtr, pIdx),
				"unexpected prompt slot structure in string-to-blocks transition",
			)
		}
		return userTurnTransition{
			kind:              turnTransStringToBlocks,
			promptBlockRaw:    string(blocks2[pIdx].Raw()),
			promptBlockSlot:   slots[0],
			addedBeforePrompt: rawStrings(blocks2[:pIdx]),
			addedAfterPrompt:  rawStrings(blocks2[pIdx+1:]),
		}, nil
	}

	// Subcase C: content-block array -> string equivalence.
	if c1.IsArray() && c2.IsString() {
		blocks1 := collectElements(c1)
		pIdx := findSinglePromptBlockIndex(blocks1, prompt1)
		if pIdx < 0 {
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, contentPtr,
				"blocks-to-string transition does not contain a unique prompt text block",
			)
		}
		txt, _, ok := adapter.ExtractTextFromBlock(blocks1[pIdx])
		if !ok || txt != c2.Str() {
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, contentPtr,
				"blocks-to-string transition string does not match turn 1 prompt block text",
			)
		}
		return userTurnTransition{
			kind:                turnTransBlocksToString,
			removedBeforePrompt: rawStrings(blocks1[:pIdx]),
			removedAfterPrompt:  rawStrings(blocks1[pIdx+1:]),
		}, nil
	}

	// Subcase D: both content-block arrays -> prompt block must match, other
	// blocks may only have constant block additions/removals.
	if c1.IsArray() && c2.IsArray() {
		blocks1 := collectElements(c1)
		blocks2 := collectElements(c2)
		pIdx1 := findSinglePromptBlockIndex(blocks1, prompt1)
		pIdx2 := findSinglePromptBlockIndex(blocks2, prompt1)
		if pIdx1 < 0 || pIdx2 < 0 {
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, contentPtr,
				"content block arrays do not have matching single prompt block",
			)
		}
		if !jsonValueEqual(blocks1[pIdx1].Raw(), blocks2[pIdx2].Raw()) {
			subPtr, detail := firstJSONDiffPointer(blocks1[pIdx1].Raw(), blocks2[pIdx2].Raw())
			return userTurnTransition{}, newError(
				ErrCodeTurnFormUnexplained, joinIndexPointer(contentPtr, pIdx2)+subPtr,
				"prompt content block changed unexpectedly in history: "+detail,
			)
		}
		removedBefore, addedBefore := diffConstantBlocks(blocks1[:pIdx1], blocks2[:pIdx2])
		removedAfter, addedAfter := diffConstantBlocks(blocks1[pIdx1+1:], blocks2[pIdx2+1:])
		if len(removedBefore) == 0 && len(addedBefore) == 0 && len(removedAfter) == 0 && len(addedAfter) == 0 {
			return userTurnTransition{kind: turnTransNone}, nil
		}
		return userTurnTransition{
			kind:                turnTransBlockDiff,
			removedBeforePrompt: removedBefore,
			addedBeforePrompt:   addedBefore,
			removedAfterPrompt:  removedAfter,
			addedAfterPrompt:    addedAfter,
		}, nil
	}

	return userTurnTransition{}, newError(
		ErrCodeTurnFormUnexplained, contentPtr,
		"incompatible content field types between turn 1 current and history forms",
	)
}

func findSinglePromptBlockIndex(blocks []jsondoc.Value, prompt string) int {
	found := -1
	for i, b := range blocks {
		if valueContainsDecoded(b, prompt) {
			if found >= 0 {
				return -1
			}
			found = i
		}
	}
	return found
}

// diffConstantBlocks computes constant blocks removed from before and added in
// after using LCS matching on JSON value equality.
func diffConstantBlocks(before, after []jsondoc.Value) (removed, added []string) {
	n, m := len(before), len(after)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if jsonValueEqual(before[i].Raw(), after[j].Raw()) {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	i, j := 0, 0
	for i < n && j < m {
		if jsonValueEqual(before[i].Raw(), after[j].Raw()) {
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			removed = append(removed, string(before[i].Raw()))
			i++
		} else {
			added = append(added, string(after[j].Raw()))
			j++
		}
	}
	for ; i < n; i++ {
		removed = append(removed, string(before[i].Raw()))
	}
	for ; j < m; j++ {
		added = append(added, string(after[j].Raw()))
	}
	return removed, added
}

func deriveTurn2HistoryForm(
	adapter endpointAdapter,
	t2CurVal jsondoc.Value,
	t2CurForm UserTurnForm,
	prompt2 string,
	trans userTurnTransition,
	basePtr string,
) (UserTurnForm, error) {
	strippedBytes, _ := stripDecorFromValue(t2CurVal)
	if trans.kind == turnTransNone {
		doc, err := jsondoc.New(strippedBytes)
		if err != nil {
			return UserTurnForm{}, err
		}
		return buildUserTurnForm(doc.Root(), prompt2)
	}

	doc, err := jsondoc.New(strippedBytes)
	if err != nil {
		return UserTurnForm{}, err
	}
	root := doc.Root()
	contentKey := adapter.ContentKey()
	content := root.Get(contentKey)

	switch trans.kind {
	case turnTransStringToBlocks:
		if content.IsString() {
			renderedBlock, err := splicePromptIntoBlock([]byte(trans.promptBlockRaw), trans.promptBlockSlot, content.Str())
			if err != nil {
				return UserTurnForm{}, err
			}
			var arr [][]byte
			for _, b := range trans.addedBeforePrompt {
				arr = append(arr, []byte(b))
			}
			arr = append(arr, renderedBlock)
			for _, b := range trans.addedAfterPrompt {
				arr = append(arr, []byte(b))
			}
			newRaw := setObjectMember(root, contentKey, marshalRawArray(arr))
			newDoc, err := jsondoc.New(newRaw)
			if err != nil {
				return UserTurnForm{}, err
			}
			return buildUserTurnForm(newDoc.Root(), prompt2)
		}
		// Already block array: fall through to returning stripped current form.
		return buildUserTurnForm(root, prompt2)

	case turnTransBlocksToString:
		if content.IsArray() {
			blocks := collectElements(content)
			pIdx := findSinglePromptBlockIndex(blocks, prompt2)
			if pIdx >= 0 {
				if txt, _, ok := adapter.ExtractTextFromBlock(blocks[pIdx]); ok {
					newRaw := setObjectMember(root, contentKey, marshalJSONString(txt))
					newDoc, err := jsondoc.New(newRaw)
					if err != nil {
						return UserTurnForm{}, err
					}
					return buildUserTurnForm(newDoc.Root(), prompt2)
				}
			}
		}
		return buildUserTurnForm(root, prompt2)

	case turnTransBlockDiff:
		if !content.IsArray() {
			return t2CurForm, nil
		}
		blocks := collectElements(content)
		pIdx := findSinglePromptBlockIndex(blocks, prompt2)
		if pIdx < 0 {
			return UserTurnForm{}, newError(
				ErrCodeTurnFormUnexplained, joinPointer(basePtr, contentKey),
				"cannot derive turn 2 history form: prompt block not uniquely located",
			)
		}
		before := filterRemovedBlocks(blocks[:pIdx], trans.removedBeforePrompt)
		for _, added := range trans.addedBeforePrompt {
			before = append(before, []byte(added))
		}
		after := filterRemovedBlocks(blocks[pIdx+1:], trans.removedAfterPrompt)
		for _, added := range trans.addedAfterPrompt {
			after = append(after, []byte(added))
		}
		var arr [][]byte
		arr = append(arr, before...)
		arr = append(arr, blocks[pIdx].Raw())
		arr = append(arr, after...)
		newRaw := setObjectMember(root, contentKey, marshalRawArray(arr))
		newDoc, err := jsondoc.New(newRaw)
		if err != nil {
			return UserTurnForm{}, err
		}
		return buildUserTurnForm(newDoc.Root(), prompt2)
	}

	return t2CurForm, nil
}

func splicePromptIntoBlock(blockRaw []byte, slot PromptSlot, fullText string) ([]byte, error) {
	doc, err := jsondoc.New(blockRaw)
	if err != nil {
		return nil, err
	}
	target, ok := lookupPointer(doc.Root(), slot.RelativePointer)
	if !ok {
		return nil, newError(ErrCodeTurnFormUnexplained, slot.RelativePointer, "prompt block text field missing")
	}
	start, end := target.Span()
	return spliceSingleSpan(doc, start, end, marshalJSONString(fullText))
}

func filterRemovedBlocks(blocks []jsondoc.Value, toRemove []string) [][]byte {
	remCounts := make(map[int]bool, len(toRemove))
	var out [][]byte
	for _, b := range blocks {
		matched := false
		for ri, r := range toRemove {
			if remCounts[ri] {
				continue
			}
			if jsonValueEqual(b.Raw(), []byte(r)) {
				remCounts[ri] = true
				matched = true
				break
			}
		}
		if !matched {
			out = append(out, b.Raw())
		}
	}
	return out
}

func marshalRawArray(elems [][]byte) []byte {
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, el := range elems {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(el)
	}
	buf.WriteByte(']')
	return buf.Bytes()
}

func diffIgnoringDecor(a, b jsondoc.Value, basePtr string) (string, string, bool) {
	sa, _ := stripDecorFromValue(a)
	sb, _ := stripDecorFromValue(b)
	if jsonValueEqual(sa, sb) {
		return "", "", true
	}
	subPtr, detail := firstJSONDiffPointer(sa, sb)
	return basePtr + subPtr, detail, false
}

type orderedMembers struct {
	order  []string
	values map[string]jsondoc.Value
}

func objectMemberMap(obj jsondoc.Value) orderedMembers {
	out := orderedMembers{values: make(map[string]jsondoc.Value)}
	for k, v := range obj.Members() {
		if _, seen := out.values[k]; !seen {
			out.order = append(out.order, k)
		}
		out.values[k] = v
	}
	return out
}
