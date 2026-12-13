// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

// HistoryItems converts an upstream model response (non-streaming JSON or
// streaming SSE / JSON-array frames) into the exact history item(s) expected by
// Template t for subsequent turns. In continuation mode
// (previous_response_id / previous_interaction_id), it returns a 1-element
// slice containing the JSON-encoded response ID string.
func HistoryItems(t *Template, resp Response) ([]json.RawMessage, error) {
	if t == nil {
		return nil, newError(ErrCodeOutputShapeUnexplained, "", "template is nil")
	}
	adapter, ok := adapterForEndpoint(t.EndpointID)
	if !ok {
		return nil, newError(ErrCodeOutputShapeUnexplained, "", "unsupported endpoint "+t.EndpointID)
	}
	mergedDoc, err := parseMergedResponseDoc(adapter, resp)
	if err != nil {
		return nil, err
	}

	if t.OutputShape.Mode == ModeContinuation {
		respID := adapter.ExtractResponseID(mergedDoc)
		if respID == "" {
			return nil, newError(ErrCodeOutputShapeUnexplained, "/id", "response missing continuation id")
		}
		return []json.RawMessage{json.RawMessage(marshalJSONString(respID))}, nil
	}

	respItems, err := adapter.ExtractResponseItems(mergedDoc)
	if err != nil {
		return nil, err
	}

	// Special case: role-based wrapper for Google Interactions where steps are
	// folded into a single {"role":"model","content":...} item.
	if len(t.OutputShape.Items) == 1 && t.OutputShape.Items[0].RoleBasedWrapper {
		folded, err := foldInteractionsStepsToRoleTurn(respItems)
		if err != nil {
			return nil, err
		}
		projected, err := projectHistoryItem(adapter, folded, t.OutputShape.Items[0])
		if err != nil {
			return nil, err
		}
		return []json.RawMessage{json.RawMessage(projected)}, nil
	}

	shapeByType := make(map[string]OutputItemShape, len(t.OutputShape.Items))
	for _, s := range t.OutputShape.Items {
		shapeByType[s.SourceType] = s
	}

	var out []json.RawMessage
	for _, rItem := range respItems {
		shape, keep := shapeByType[rItem.SourceType]
		if !keep {
			continue
		}
		projected, err := projectHistoryItem(adapter, rItem, shape)
		if err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(projected))
	}
	return out, nil
}

func inferOutputShape(
	adapter endpointAdapter,
	mode string,
	turn1Resp Response,
	modelRegion alignedModelRegion,
	entriesPtr string,
) (OutputShapeSpec, error) {
	mergedDoc, err := parseMergedResponseDoc(adapter, turn1Resp)
	if err != nil {
		return OutputShapeSpec{}, err
	}

	if mode == ModeContinuation {
		respID := adapter.ExtractResponseID(mergedDoc)
		if respID == "" {
			return OutputShapeSpec{}, newError(
				ErrCodeOutputShapeUnexplained, "/id",
				"turn 1 response missing id required for continuation mode",
			)
		}
		return OutputShapeSpec{
			Mode:              ModeContinuation,
			ContinuationField: adapter.ContinuationField(),
		}, nil
	}

	respItems, err := adapter.ExtractResponseItems(mergedDoc)
	if err != nil {
		return OutputShapeSpec{}, err
	}

	if len(modelRegion.entries) == 0 {
		if len(respItems) == 0 {
			return OutputShapeSpec{Mode: ModeHistory}, nil
		}
		return OutputShapeSpec{}, newError(
			ErrCodeOutputShapeUnexplained, entriesPtr,
			"turn 2 contains no model output entries for non-empty turn 1 response",
		)
	}

	// Interactions clients sometimes fold response steps into a single role-based
	// object {"role":"model","content":...}.
	if adapter.EndpointID() == EndpointGoogleInteractions &&
		len(modelRegion.entries) == 1 &&
		modelRegion.entries[0].IsObject() &&
		modelRegion.entries[0].Get("role").Exists() &&
		!modelRegion.entries[0].Get("type").Exists() {
		folded, err := foldInteractionsStepsToRoleTurn(respItems)
		if err != nil {
			return OutputShapeSpec{}, err
		}
		itemPtr := joinIndexPointer(entriesPtr, modelRegion.startIndex)
		shape, err := matchOutputItem(adapter, folded, modelRegion.entries[0], itemPtr)
		if err != nil {
			return OutputShapeSpec{}, err
		}
		shape.RoleBasedWrapper = true
		return OutputShapeSpec{Mode: ModeHistory, Items: []OutputItemShape{shape}}, nil
	}

	// Align each entry in modelRegion.entries in order against respItems
	// (allowing respItems to be dropped, e.g. client drops reasoning items).
	var shapes []OutputItemShape
	seenTypes := make(map[string]int) // sourceType -> index in shapes
	rPos := 0

	for idx, entry := range modelRegion.entries {
		itemPtr := joinIndexPointer(entriesPtr, modelRegion.startIndex+idx)
		if !entry.IsObject() {
			return OutputShapeSpec{}, newError(
				ErrCodeOutputShapeUnexplained, itemPtr,
				"model output entry is not a JSON object",
			)
		}

		// Strip cache_control before comparing against response.
		strippedBytes, _ := stripDecorFromValue(entry)
		strippedDoc, err := jsondoc.New(strippedBytes)
		if err != nil {
			return OutputShapeSpec{}, err
		}
		cleanEntry := strippedDoc.Root()

		matchedIdx := -1
		var matchedShape OutputItemShape
		var firstErr error
		for cand := rPos; cand < len(respItems); cand++ {
			if !compatibleOutputItemType(adapter, respItems[cand], cleanEntry) {
				continue
			}
			s, err := matchOutputItem(adapter, respItems[cand], cleanEntry, itemPtr)
			if err == nil {
				matchedIdx = cand
				matchedShape = s
				break
			}
			if firstErr == nil {
				firstErr = err
			}
		}
		if matchedIdx < 0 {
			if firstErr != nil {
				return OutputShapeSpec{}, firstErr
			}
			return OutputShapeSpec{}, newError(
				ErrCodeOutputShapeUnexplained, itemPtr,
				"model output entry cannot be explained by turn 1 response",
			)
		}
		rPos = matchedIdx + 1
		if existingIdx, seen := seenTypes[matchedShape.SourceType]; seen {
			shapes[existingIdx] = mergeOutputItemShapes(shapes[existingIdx], matchedShape)
		} else {
			seenTypes[matchedShape.SourceType] = len(shapes)
			shapes = append(shapes, matchedShape)
		}
	}

	return OutputShapeSpec{
		Mode:  ModeHistory,
		Items: shapes,
	}, nil
}

func compatibleOutputItemType(adapter endpointAdapter, rItem respHistoryItem, entry jsondoc.Value) bool {
	eType := entry.Get("type").Str()
	if eType == "" && entry.Get("role").Exists() {
		if adapter.EndpointID() == EndpointGeminiGenerate {
			eType = "content"
		} else {
			eType = "message"
		}
	}
	return eType == rItem.SourceType || (rItem.SourceType == "content" && eType == "")
}

func matchOutputItem(
	adapter endpointAdapter,
	rItem respHistoryItem,
	entry jsondoc.Value,
	itemPtr string,
) (OutputItemShape, error) {
	contentKey := adapter.ContentKey()
	shape := OutputItemShape{
		SourceType: rItem.SourceType,
		ContentKey: contentKey,
	}

	rMembers := objectMemberMap(rItem.Value)
	eMembers := objectMemberMap(entry)

	for _, k := range eMembers.order {
		ev := eMembers.values[k]
		rv, hasR := rMembers.values[k]
		fieldPtr := joinPointer(itemPtr, k)

		if k == contentKey {
			if !hasR {
				if adapter.AllowConstantOutputField(rItem.SourceType, "", k, ev) {
					if shape.ConstantFields == nil {
						shape.ConstantFields = make(map[string]string)
					}
					shape.ConstantFields[k] = string(ev.Raw())
					shape.Fields = append(shape.Fields, k)
					continue
				}
				return OutputItemShape{}, newError(
					ErrCodeOutputShapeUnexplained, fieldPtr,
					fmt.Sprintf("model output field %q not present in response", k),
				)
			}
			if err := matchOutputContent(adapter, rItem.SourceType, rv, ev, fieldPtr, &shape); err != nil {
				return OutputItemShape{}, err
			}
			shape.Fields = append(shape.Fields, k)
			continue
		}

		if hasR && jsonValueEqual(rv.Raw(), ev.Raw()) {
			shape.Fields = append(shape.Fields, k)
			if k == "reasoning_content" || k == "reasoning" || k == "encrypted_content" {
				shape.KeepThinking = true
			}
			if k == "signature" || k == "encrypted_content" {
				shape.KeepSignature = true
			}
			continue
		}

		if !hasR {
			if src, ok := copiedReasoningField(k, ev, rMembers); ok {
				if shape.CopiedFields == nil {
					shape.CopiedFields = make(map[string]string)
				}
				shape.CopiedFields[k] = src
				shape.Fields = append(shape.Fields, k)
				shape.KeepThinking = true
				continue
			}
		}

		if !hasR && adapter.AllowConstantOutputField(rItem.SourceType, "", k, ev) {
			if shape.ConstantFields == nil {
				shape.ConstantFields = make(map[string]string)
			}
			shape.ConstantFields[k] = string(ev.Raw())
			shape.Fields = append(shape.Fields, k)
			continue
		}

		if hasR {
			return outputShapeMismatchError(fieldPtr, k)
		}
		return OutputItemShape{}, newError(
			ErrCodeOutputShapeUnexplained, fieldPtr,
			fmt.Sprintf("model output field %q cannot be explained by response", k),
		)
	}

	return shape, nil
}

// reasoningFieldNames are the names OpenAI-compatible APIs and clients use for
// the model's reasoning text on a chat message.
var reasoningFieldNames = []string{"reasoning_content", "reasoning", "reasoning_text"}

// copiedReasoningField reports the response field a history reasoning field
// copies: the history field and the response field are both reasoning field
// names and hold the same value.
func copiedReasoningField(field string, value jsondoc.Value, rMembers orderedMembers) (string, bool) {
	if !slices.Contains(reasoningFieldNames, field) {
		return "", false
	}
	for _, src := range reasoningFieldNames {
		if src == field {
			continue
		}
		if rv, ok := rMembers.values[src]; ok && jsonValueEqual(rv.Raw(), value.Raw()) {
			return src, true
		}
	}
	return "", false
}

func outputShapeMismatchError(fieldPtr, field string) (OutputItemShape, error) {
	return OutputItemShape{}, newError(
		ErrCodeOutputShapeUnexplained, fieldPtr,
		fmt.Sprintf("model output field %q value does not match turn 1 response", field),
	)
}

func matchOutputContent(
	adapter endpointAdapter,
	itemType string,
	rContent, eContent jsondoc.Value,
	contentPtr string,
	shape *OutputItemShape,
) error {
	// Case 1: Both strings.
	if rContent.IsString() && eContent.IsString() {
		if rContent.Str() != eContent.Str() {
			return newError(ErrCodeOutputShapeUnexplained, contentPtr, "model output string content does not match response")
		}
		shape.ContentAsString = true
		return nil
	}

	// Case 2: Response has block array, Turn 2 collapsed to plain string.
	if rContent.IsArray() && eContent.IsString() {
		joined := joinResponseTextBlocks(adapter, rContent)
		if joined != eContent.Str() {
			return newError(ErrCodeOutputShapeUnexplained, contentPtr, "model output string content does not match concatenated response text")
		}
		shape.ContentAsString = true
		return nil
	}

	// Case 3: Response has plain string, Turn 2 wrapped in content-block array.
	if rContent.IsString() && eContent.IsArray() {
		blocks := collectElements(eContent)
		if len(blocks) != 1 || !blocks[0].IsObject() {
			return newError(ErrCodeOutputShapeUnexplained, contentPtr, "model output block array does not match string response")
		}
		txt, textKey, ok := adapter.ExtractTextFromBlock(blocks[0])
		if !ok || txt != rContent.Str() {
			return newError(ErrCodeOutputShapeUnexplained, joinIndexPointer(contentPtr, 0), "model output wrapped text block does not match string response")
		}
		bs := OutputBlockShape{
			SourceType: blocks[0].Get("type").Str(),
		}
		eMembers := objectMemberMap(blocks[0])
		for _, k := range eMembers.order {
			v := eMembers.values[k]
			if k == textKey {
				bs.Fields = append(bs.Fields, k)
				continue
			}
			if k == "type" {
				if bs.ConstantFields == nil {
					bs.ConstantFields = make(map[string]string)
				}
				bs.ConstantFields[k] = string(v.Raw())
				bs.Fields = append(bs.Fields, k)
				continue
			}
			if !adapter.AllowConstantOutputField(itemType, bs.SourceType, k, v) {
				return newError(ErrCodeOutputShapeUnexplained, joinPointer(joinIndexPointer(contentPtr, 0), k), fmt.Sprintf("unexplained field %q on wrapped model output block", k))
			}
			if bs.ConstantFields == nil {
				bs.ConstantFields = make(map[string]string)
			}
			bs.ConstantFields[k] = string(v.Raw())
			bs.Fields = append(bs.Fields, k)
		}
		shape.ContentFromStr = true
		shape.WrapBlockType = bs.SourceType
		shape.WrapTextKey = textKey
		shape.BlockShapes = []OutputBlockShape{bs}
		return nil
	}

	// Case 4: Both arrays of blocks/parts.
	if rContent.IsArray() && eContent.IsArray() {
		rBlocks := collectElements(rContent)
		eBlocks := collectElements(eContent)
		rPos := 0
		seenBlockTypes := make(map[string]int)
		for bi, eb := range eBlocks {
			blockPtr := joinIndexPointer(contentPtr, bi)
			if !eb.IsObject() {
				return newError(ErrCodeOutputShapeUnexplained, blockPtr, "model output block is not an object")
			}
			matchedIdx := -1
			var matchedBlockShape OutputBlockShape
			var firstErr error
			for cand := rPos; cand < len(rBlocks); cand++ {
				rb := rBlocks[cand]
				if !rb.IsObject() {
					continue
				}
				rType := blockSourceType(adapter, rb)
				eType := blockSourceType(adapter, eb)
				if !compatibleBlockType(rType, eType) {
					continue
				}
				bs, err := matchOutputBlock(adapter, itemType, rType, rb, eb, blockPtr)
				if err == nil {
					matchedIdx = cand
					matchedBlockShape = bs
					break
				}
				if firstErr == nil {
					firstErr = err
				}
			}
			if matchedIdx < 0 {
				if firstErr != nil {
					return firstErr
				}
				return newError(ErrCodeOutputShapeUnexplained, blockPtr, "model output block cannot be explained by response")
			}
			rPos = matchedIdx + 1
			if matchedBlockShape.SourceType == "thinking" || matchedBlockShape.SourceType == "thought" || matchedBlockShape.SourceType == "redacted_thinking" {
				shape.KeepThinking = true
			}
			for _, f := range matchedBlockShape.Fields {
				if f == "signature" || f == "thoughtSignature" {
					shape.KeepSignature = true
				}
			}
			if existingIdx, seen := seenBlockTypes[matchedBlockShape.SourceType]; seen {
				shape.BlockShapes[existingIdx] = mergeOutputBlockShapes(shape.BlockShapes[existingIdx], matchedBlockShape)
			} else {
				seenBlockTypes[matchedBlockShape.SourceType] = len(shape.BlockShapes)
				shape.BlockShapes = append(shape.BlockShapes, matchedBlockShape)
			}
		}
		return nil
	}

	return newError(ErrCodeOutputShapeUnexplained, contentPtr, "incompatible model output content types")
}

func blockSourceType(adapter endpointAdapter, block jsondoc.Value) string {
	if adapter.EndpointID() == EndpointGeminiGenerate {
		if b, ok := block.Get("thought").Bool(); ok && b {
			return "thought"
		}
		if block.Get("functionCall").Exists() {
			return "functionCall"
		}
		return "text"
	}
	if typ := block.Get("type").Str(); typ != "" {
		return typ
	}
	return "text"
}

func compatibleBlockType(rType, eType string) bool {
	if rType == eType {
		return true
	}
	if (rType == "output_text" && eType == "text") || (rType == "text" && eType == "output_text") {
		return true
	}
	return false
}

func matchOutputBlock(
	adapter endpointAdapter,
	itemType, rType string,
	rb, eb jsondoc.Value,
	blockPtr string,
) (OutputBlockShape, error) {
	bs := OutputBlockShape{SourceType: rType}
	rMembers := objectMemberMap(rb)
	eMembers := objectMemberMap(eb)

	for _, k := range eMembers.order {
		ev := eMembers.values[k]
		rv, hasR := rMembers.values[k]
		fieldPtr := joinPointer(blockPtr, k)

		if hasR && jsonValueEqual(rv.Raw(), ev.Raw()) {
			bs.Fields = append(bs.Fields, k)
			continue
		}
		if k == "type" && hasR && compatibleBlockType(rv.Str(), ev.Str()) {
			bs.Fields = append(bs.Fields, k)
			bs.TypeOverride = ev.Str()
			continue
		}
		if !hasR && adapter.AllowConstantOutputField(itemType, rType, k, ev) {
			if bs.ConstantFields == nil {
				bs.ConstantFields = make(map[string]string)
			}
			bs.ConstantFields[k] = string(ev.Raw())
			bs.Fields = append(bs.Fields, k)
			continue
		}
		if hasR {
			return OutputBlockShape{}, newError(
				ErrCodeOutputShapeUnexplained, fieldPtr,
				fmt.Sprintf("model output block field %q does not match response", k),
			)
		}
		return OutputBlockShape{}, newError(
			ErrCodeOutputShapeUnexplained, fieldPtr,
			fmt.Sprintf("model output block field %q cannot be explained by response", k),
		)
	}
	return bs, nil
}

func joinResponseTextBlocks(adapter endpointAdapter, arr jsondoc.Value) string {
	var b strings.Builder
	for elem := range arr.Elements() {
		if txt, _, ok := adapter.ExtractTextFromBlock(elem); ok {
			b.WriteString(txt)
		}
	}
	return b.String()
}

func projectHistoryItem(adapter endpointAdapter, rItem respHistoryItem, shape OutputItemShape) ([]byte, error) {
	rMembers := objectMemberMap(rItem.Value)
	var fields []orderedKV
	for _, k := range shape.Fields {
		if k == shape.ContentKey && shape.ContentKey != "" {
			if constRaw, isConst := shape.ConstantFields[k]; isConst {
				fields = append(fields, orderedKV{Key: k, Raw: []byte(constRaw)})
				continue
			}
			rv, hasR := rMembers.values[k]
			if !hasR {
				continue
			}
			projectedContent, err := projectOutputContent(adapter, rv, shape)
			if err != nil {
				return nil, err
			}
			fields = append(fields, orderedKV{Key: k, Raw: projectedContent})
			continue
		}
		if rv, hasR := rMembers.values[k]; hasR {
			fields = append(fields, orderedKV{Key: k, Raw: rv.Raw()})
			continue
		}
		if src, copied := shape.CopiedFields[k]; copied {
			if rv, hasR := rMembers.values[src]; hasR {
				fields = append(fields, orderedKV{Key: k, Raw: rv.Raw()})
			}
			continue
		}
		if constRaw, isConst := shape.ConstantFields[k]; isConst {
			fields = append(fields, orderedKV{Key: k, Raw: []byte(constRaw)})
		}
	}
	return marshalOrderedObject(fields), nil
}

func projectOutputContent(adapter endpointAdapter, rContent jsondoc.Value, shape OutputItemShape) ([]byte, error) {
	if shape.ContentAsString {
		if rContent.IsString() {
			return rContent.Raw(), nil
		}
		if rContent.IsArray() {
			return marshalJSONString(joinResponseTextBlocks(adapter, rContent)), nil
		}
		return rContent.Raw(), nil
	}
	if shape.ContentFromStr && rContent.IsString() {
		textKey := shape.WrapTextKey
		if textKey == "" {
			textKey = "text"
		}
		if len(shape.BlockShapes) > 0 && len(shape.BlockShapes[0].Fields) > 0 {
			bs := shape.BlockShapes[0]
			var fields []orderedKV
			for _, k := range bs.Fields {
				if k == textKey {
					fields = append(fields, orderedKV{Key: k, Raw: rContent.Raw()})
					continue
				}
				if constRaw, ok := bs.ConstantFields[k]; ok {
					fields = append(fields, orderedKV{Key: k, Raw: []byte(constRaw)})
				}
			}
			return marshalRawArray([][]byte{marshalOrderedObject(fields)}), nil
		}
		blockType := shape.WrapBlockType
		if blockType == "" {
			blockType = "text"
		}
		blk := marshalOrderedObject([]orderedKV{
			{Key: "type", Raw: marshalJSONString(blockType)},
			{Key: textKey, Raw: rContent.Raw()},
		})
		return marshalRawArray([][]byte{blk}), nil
	}
	if !rContent.IsArray() {
		return rContent.Raw(), nil
	}

	blockShapeByType := make(map[string]OutputBlockShape, len(shape.BlockShapes))
	for _, bs := range shape.BlockShapes {
		blockShapeByType[bs.SourceType] = bs
	}

	var outBlocks [][]byte
	for rb := range rContent.Elements() {
		if !rb.IsObject() {
			continue
		}
		srcType := blockSourceType(adapter, rb)
		bs, keep := blockShapeByType[srcType]
		if !keep {
			continue
		}
		rMembers := objectMemberMap(rb)
		var fields []orderedKV
		for _, k := range bs.Fields {
			if k == "type" && bs.TypeOverride != "" {
				fields = append(fields, orderedKV{Key: k, Raw: marshalJSONString(bs.TypeOverride)})
				continue
			}
			if rv, hasR := rMembers.values[k]; hasR {
				fields = append(fields, orderedKV{Key: k, Raw: rv.Raw()})
				continue
			}
			if constRaw, isConst := bs.ConstantFields[k]; isConst {
				fields = append(fields, orderedKV{Key: k, Raw: []byte(constRaw)})
			}
		}
		outBlocks = append(outBlocks, marshalOrderedObject(fields))
	}
	return marshalRawArray(outBlocks), nil
}

func foldInteractionsStepsToRoleTurn(items []respHistoryItem) (respHistoryItem, error) {
	var contentBlocks [][]byte
	for _, it := range items {
		if it.SourceType == "model_output" {
			c := it.Value.Get("content")
			if c.IsArray() {
				for blk := range c.Elements() {
					contentBlocks = append(contentBlocks, blk.Raw())
				}
			}
		}
	}
	raw := marshalOrderedObject([]orderedKV{
		{Key: "role", Raw: marshalJSONString("model")},
		{Key: "content", Raw: marshalRawArray(contentBlocks)},
	})
	doc, err := jsondoc.New(raw)
	if err != nil {
		return respHistoryItem{}, err
	}
	return respHistoryItem{
		SourceType: "message",
		Raw:        raw,
		Value:      doc.Root(),
	}, nil
}

func mergeOutputItemShapes(a, b OutputItemShape) OutputItemShape {
	seen := make(map[string]bool, len(a.Fields))
	for _, f := range a.Fields {
		seen[f] = true
	}
	for _, f := range b.Fields {
		if !seen[f] {
			seen[f] = true
			a.Fields = append(a.Fields, f)
		}
	}
	if len(b.ConstantFields) > 0 {
		if a.ConstantFields == nil {
			a.ConstantFields = make(map[string]string)
		}
		for k, v := range b.ConstantFields {
			a.ConstantFields[k] = v
		}
	}
	if len(b.CopiedFields) > 0 {
		if a.CopiedFields == nil {
			a.CopiedFields = make(map[string]string)
		}
		for k, v := range b.CopiedFields {
			a.CopiedFields[k] = v
		}
	}
	if len(b.BlockShapes) > 0 {
		idxByType := make(map[string]int, len(a.BlockShapes))
		for i, bs := range a.BlockShapes {
			idxByType[bs.SourceType] = i
		}
		for _, bs := range b.BlockShapes {
			if idx, ok := idxByType[bs.SourceType]; ok {
				a.BlockShapes[idx] = mergeOutputBlockShapes(a.BlockShapes[idx], bs)
			} else {
				idxByType[bs.SourceType] = len(a.BlockShapes)
				a.BlockShapes = append(a.BlockShapes, bs)
			}
		}
	}
	a.KeepThinking = a.KeepThinking || b.KeepThinking
	a.KeepSignature = a.KeepSignature || b.KeepSignature
	return a
}

func mergeOutputBlockShapes(a, b OutputBlockShape) OutputBlockShape {
	seen := make(map[string]bool, len(a.Fields))
	for _, f := range a.Fields {
		seen[f] = true
	}
	for _, f := range b.Fields {
		if !seen[f] {
			seen[f] = true
			a.Fields = append(a.Fields, f)
		}
	}
	if len(b.ConstantFields) > 0 {
		if a.ConstantFields == nil {
			a.ConstantFields = make(map[string]string)
		}
		for k, v := range b.ConstantFields {
			a.ConstantFields[k] = v
		}
	}
	if a.TypeOverride == "" && b.TypeOverride != "" {
		a.TypeOverride = b.TypeOverride
	}
	return a
}
