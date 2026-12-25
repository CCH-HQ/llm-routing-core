// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"bytes"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

// FitsEndpointDoc reports whether the already-indexed JSON document fits endpoint
// without copying or rescanning large payload strings (such as base64 image data).
func FitsEndpointDoc(endpoint string, doc *jsondoc.Doc) bool {
	l := narrowerEndpoints[endpoint]
	if l == nil {
		return true
	}
	if doc == nil {
		return FitsEndpoint(endpoint, nil)
	}
	root := doc.Root()
	if !root.IsObject() {
		return fitsEndpointGJSON(endpoint, gjson.Parse(jsonview.Of(root.Raw())))
	}
	img := endpointImageInput(endpoint)
	if l.vertexEnvelope {
		if root.Get("model").Exists() || gjsonOf(root.Get("anthropic_version").Raw()).String() == "" {
			return false
		}
	}
	if l.vertexCountTokensEnvelope {
		if gjsonOf(root.Get("anthropic_version").Raw()).String() == "" || strings.Contains(gjsonOf(root.Get("model").Raw()).String(), "@") {
			return false
		}
	}
	if l.noToolChoiceNone || l.noToolChoiceAny {
		if tc := root.Get("tool_choice"); tc.IsObject() {
			t := gjsonOf(tc.Get("type").Raw()).String()
			if (l.noToolChoiceNone && t == "none") || (l.noToolChoiceAny && t == "any") {
				return false
			}
		}
	}
	if tools := root.Get("tools"); tools.Exists() {
		if !l.fitsToolsGJSON(gjsonOf(tools.Raw())) {
			return false
		}
	}
	if msgs := root.Get("messages"); msgs.Exists() {
		if !msgs.IsArray() {
			return l.fitsMessagesGJSON(img, gjsonOf(msgs.Raw()))
		}
		for m := range msgs.Elements() {
			if !m.IsObject() {
				continue
			}
			if l.noMidTurnSystem && gjsonOf(m.Get("role").Raw()).String() == "system" {
				return false
			}
			content := m.Get("content")
			if !content.IsArray() {
				continue
			}
			for b := range content.Elements() {
				if !l.fitsBlockDoc(img, b) {
					return false
				}
			}
		}
	}
	return true
}

func (l *endpointLimits) fitsBlockDoc(img *catgen.ImageInputLimits, b jsondoc.Value) bool {
	if !b.IsObject() {
		return slices.Contains(l.contentBlocks, "")
	}
	kind := gjsonOf(b.Get("type").Raw()).String()
	if !slices.Contains(l.contentBlocks, kind) {
		return false
	}
	switch kind {
	case "image":
		return l.fitsImageLimitsDoc(img, b.Get("source"))
	case "document":
		if l.documentSourceTypes != nil {
			srcType := ""
			if src := b.Get("source"); src.IsObject() {
				srcType = gjsonOf(src.Get("type").Raw()).String()
			}
			if !slices.Contains(l.documentSourceTypes, srcType) {
				return false
			}
		}
	case "tool_result":
		content := b.Get("content")
		if !content.Exists() {
			return !l.toolResultContentRequired
		}
		if content.IsArray() {
			for nested := range content.Elements() {
				nestedKind := ""
				if nested.IsObject() {
					nestedKind = gjsonOf(nested.Get("type").Raw()).String()
				}
				if !slices.Contains(l.toolResultBlocks, nestedKind) {
					return false
				}
				if nestedKind == "image" && !l.fitsImageLimitsDoc(img, nested.Get("source")) {
					return false
				}
			}
		}
	}
	return true
}

func (l *endpointLimits) fitsImageLimitsDoc(img *catgen.ImageInputLimits, source jsondoc.Value) bool {
	if img == nil {
		return true
	}
	typ := ""
	mediaType := ""
	if source.IsObject() {
		typ = gjsonOf(source.Get("type").Raw()).String()
		if l.imageFormatsChecked && len(img.Formats) > 0 && typ == "base64" {
			mediaType = gjsonOf(source.Get("media_type").Raw()).String()
		}
	}
	if l.imageSourcesChecked && len(img.Sources) > 0 && !slices.Contains(img.Sources, catgen.ImageInputSource(typ)) {
		return false
	}
	return !l.imageFormatsChecked || len(img.Formats) == 0 || typ != "base64" || slices.Contains(img.Formats, mediaType)
}

func fitsEndpointBytesFast(endpoint string, l *endpointLimits, body []byte) bool {
	var modelRaw, anthVerRaw, toolChoiceRaw, toolsRaw, msgsRaw []byte
	ok := forEachJSONObjectMember(body, func(kq []byte, esc bool, val []byte) bool {
		switch matchKey(kq, esc) {
		case "model":
			if modelRaw == nil {
				modelRaw = val
			}
		case "anthropic_version":
			if anthVerRaw == nil {
				anthVerRaw = val
			}
		case "tool_choice":
			if toolChoiceRaw == nil {
				toolChoiceRaw = val
			}
		case "tools":
			if toolsRaw == nil {
				toolsRaw = val
			}
		case "messages":
			if msgsRaw == nil {
				msgsRaw = val
			}
		}
		return true
	})
	if !ok {
		return fitsEndpointGJSON(endpoint, gjson.Parse(jsonview.Of(body)))
	}
	img := endpointImageInput(endpoint)
	if l.vertexEnvelope {
		if len(modelRaw) > 0 || gjsonOf(anthVerRaw).String() == "" {
			return false
		}
	}
	if l.vertexCountTokensEnvelope {
		if gjsonOf(anthVerRaw).String() == "" || strings.Contains(gjsonOf(modelRaw).String(), "@") {
			return false
		}
	}
	if (l.noToolChoiceNone || l.noToolChoiceAny) && len(toolChoiceRaw) > 0 {
		t := gjsonOf(toolChoiceRaw).Get("type").String()
		if (l.noToolChoiceNone && t == "none") || (l.noToolChoiceAny && t == "any") {
			return false
		}
	}
	if len(toolsRaw) > 0 && !l.fitsToolsGJSON(gjsonOf(toolsRaw)) {
		return false
	}
	if len(msgsRaw) == 0 {
		return true
	}
	if msgsRaw[0] != '[' {
		return l.fitsMessagesGJSON(img, gjsonOf(msgsRaw))
	}
	fits := true
	ok = forEachJSONArrayElement(msgsRaw, func(m []byte) bool {
		if len(m) == 0 || m[0] != '{' {
			return true
		}
		var roleRaw, contentRaw []byte
		_ = forEachJSONObjectMember(m, func(kq []byte, esc bool, val []byte) bool {
			switch matchKey(kq, esc) {
			case "role":
				if roleRaw == nil {
					roleRaw = val
				}
			case "content":
				if contentRaw == nil {
					contentRaw = val
				}
			}
			return true
		})
		if l.noMidTurnSystem && gjsonOf(roleRaw).String() == "system" {
			fits = false
			return false
		}
		if len(contentRaw) == 0 || contentRaw[0] != '[' {
			return true
		}
		_ = forEachJSONArrayElement(contentRaw, func(b []byte) bool {
			if !l.fitsBlockRaw(img, b) {
				fits = false
				return false
			}
			return true
		})
		return fits
	})
	if !ok {
		return l.fitsMessagesGJSON(img, gjsonOf(msgsRaw))
	}
	return fits
}

func (l *endpointLimits) fitsBlockRaw(img *catgen.ImageInputLimits, b []byte) bool {
	if len(b) == 0 || b[0] != '{' {
		return slices.Contains(l.contentBlocks, "")
	}
	var typeRaw, sourceRaw, contentRaw []byte
	_ = forEachJSONObjectMember(b, func(kq []byte, esc bool, val []byte) bool {
		switch matchKey(kq, esc) {
		case "type":
			if typeRaw == nil {
				typeRaw = val
			}
		case "source":
			if sourceRaw == nil {
				sourceRaw = val
			}
		case "content":
			if contentRaw == nil {
				contentRaw = val
			}
		}
		return true
	})
	kind := gjsonOf(typeRaw).String()
	if !slices.Contains(l.contentBlocks, kind) {
		return false
	}
	switch kind {
	case "image":
		return l.fitsImageLimitsRaw(img, sourceRaw)
	case "document":
		if l.documentSourceTypes != nil {
			srcType := extractSmallFieldString(sourceRaw, "type")
			if !slices.Contains(l.documentSourceTypes, srcType) {
				return false
			}
		}
	case "tool_result":
		if len(contentRaw) == 0 {
			return !l.toolResultContentRequired
		}
		if contentRaw[0] == '[' {
			fits := true
			_ = forEachJSONArrayElement(contentRaw, func(nested []byte) bool {
				var nType, nSource []byte
				if len(nested) > 0 && nested[0] == '{' {
					_ = forEachJSONObjectMember(nested, func(kq []byte, esc bool, val []byte) bool {
						switch matchKey(kq, esc) {
						case "type":
							if nType == nil {
								nType = val
							}
						case "source":
							if nSource == nil {
								nSource = val
							}
						}
						return true
					})
				}
				nestedKind := gjsonOf(nType).String()
				if !slices.Contains(l.toolResultBlocks, nestedKind) {
					fits = false
					return false
				}
				if nestedKind == "image" && !l.fitsImageLimitsRaw(img, nSource) {
					fits = false
					return false
				}
				return true
			})
			return fits
		}
	}
	return true
}

func (l *endpointLimits) fitsImageLimitsRaw(img *catgen.ImageInputLimits, sourceRaw []byte) bool {
	if img == nil {
		return true
	}
	var typRaw, mediaTypeRaw []byte
	if len(sourceRaw) > 0 && sourceRaw[0] == '{' {
		_ = forEachJSONObjectMember(sourceRaw, func(kq []byte, esc bool, val []byte) bool {
			switch matchKey(kq, esc) {
			case "type":
				if typRaw == nil {
					typRaw = val
				}
			case "media_type":
				if mediaTypeRaw == nil {
					mediaTypeRaw = val
				}
			}
			return true
		})
	}
	typ := gjsonOf(typRaw).String()
	if l.imageSourcesChecked && len(img.Sources) > 0 && !slices.Contains(img.Sources, catgen.ImageInputSource(typ)) {
		return false
	}
	return !l.imageFormatsChecked || len(img.Formats) == 0 || typ != "base64" || slices.Contains(img.Formats, gjsonOf(mediaTypeRaw).String())
}

func extractSmallFieldString(objRaw []byte, field string) string {
	if len(objRaw) == 0 || objRaw[0] != '{' {
		return ""
	}
	var found []byte
	_ = forEachJSONObjectMember(objRaw, func(kq []byte, esc bool, val []byte) bool {
		if matchKey(kq, esc) == field && found == nil {
			found = val
			return false
		}
		return true
	})
	return gjsonOf(found).String()
}

func (l *endpointLimits) fitsToolsGJSON(tools gjson.Result) bool {
	fits := true
	tools.ForEach(func(_, t gjson.Result) bool {
		custom := t.Get("type").String()
		if custom != "" && custom != "custom" {
			for _, prefix := range l.unsupportedServerTools {
				if custom == prefix || strings.HasPrefix(custom, prefix+"_") {
					fits = false
					return false
				}
			}
			return true
		}
		if l.noStrictTools && t.Get("strict").Exists() {
			fits = false
			return false
		}
		reqField := t.Get("input_schema.required")
		fits = (!l.toolDescriptionRequired || t.Get("description").Exists()) &&
			(!l.toolPropertiesRequired || t.Get("input_schema.properties").Exists()) &&
			(!l.toolRequiredArray || !reqField.Exists() || reqField.IsArray())
		return fits
	})
	return fits
}

func (l *endpointLimits) fitsMessagesGJSON(img *catgen.ImageInputLimits, msgs gjson.Result) bool {
	fits := true
	msgs.ForEach(func(_, m gjson.Result) bool {
		if l.noMidTurnSystem && m.Get("role").String() == "system" {
			fits = false
			return false
		}
		content := m.Get("content")
		if !content.IsArray() {
			return true
		}
		content.ForEach(func(_, b gjson.Result) bool {
			fits = l.fitsBlock(img, b)
			return fits
		})
		return fits
	})
	return fits
}

func gjsonOf(raw []byte) gjson.Result {
	if len(raw) == 0 {
		return gjson.Result{}
	}
	return gjson.Parse(jsonview.Of(raw))
}

func isJSONSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func skipJSONSpace(raw []byte, i int) int {
	for i < len(raw) && isJSONSpace(raw[i]) {
		i++
	}
	return i
}

func fastSkipString(raw []byte, i int) (int, bool) {
	if i >= len(raw) || raw[i] != '"' {
		return 0, false
	}
	cur := i + 1
	for cur < len(raw) {
		q := bytes.IndexByte(raw[cur:], '"')
		if q < 0 {
			return 0, false
		}
		pos := cur + q
		bs := 0
		for p := pos - 1; p > i && raw[p] == '\\'; p-- {
			bs++
		}
		if bs&1 == 0 {
			return pos + 1, true
		}
		cur = pos + 1
	}
	return 0, false
}

func fastSkipValue(raw []byte, i int) (int, bool) {
	i = skipJSONSpace(raw, i)
	if i >= len(raw) {
		return 0, false
	}
	switch raw[i] {
	case '"':
		return fastSkipString(raw, i)
	case '{', '[':
		depth := 0
		for p := i; p < len(raw); {
			switch raw[p] {
			case '"':
				end, ok := fastSkipString(raw, p)
				if !ok {
					return 0, false
				}
				p = end
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return p + 1, true
				}
			}
			p++
		}
		return 0, false
	default:
		start := i
		for i < len(raw) {
			c := raw[i]
			if c == ',' || c == '}' || c == ']' || isJSONSpace(c) {
				break
			}
			i++
		}
		if i == start {
			return 0, false
		}
		return i, true
	}
}

func matchKey(keyQuoted []byte, escaped bool) string {
	if !escaped {
		return jsonview.Of(keyQuoted[1 : len(keyQuoted)-1])
	}
	return gjson.Parse(jsonview.Of(keyQuoted)).Str
}

func forEachJSONObjectMember(raw []byte, fn func(keyQuoted []byte, escaped bool, val []byte) bool) bool {
	i := skipJSONSpace(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return false
	}
	i = skipJSONSpace(raw, i+1)
	if i >= len(raw) {
		return false
	}
	if raw[i] == '}' {
		i = skipJSONSpace(raw, i+1)
		return i == len(raw)
	}
	for {
		if i >= len(raw) || raw[i] != '"' {
			return false
		}
		kStart := i
		kEnd, ok := fastSkipString(raw, i)
		if !ok {
			return false
		}
		keyQuoted := raw[kStart:kEnd]
		escaped := bytes.IndexByte(raw[kStart+1:kEnd-1], '\\') >= 0
		i = skipJSONSpace(raw, kEnd)
		if i >= len(raw) || raw[i] != ':' {
			return false
		}
		vStart := skipJSONSpace(raw, i+1)
		vEnd, ok := fastSkipValue(raw, vStart)
		if !ok {
			return false
		}
		if !fn(keyQuoted, escaped, raw[vStart:vEnd]) {
			return true
		}
		i = skipJSONSpace(raw, vEnd)
		if i >= len(raw) {
			return false
		}
		if raw[i] == '}' {
			i = skipJSONSpace(raw, i+1)
			return i == len(raw)
		}
		if raw[i] != ',' {
			return false
		}
		i = skipJSONSpace(raw, i+1)
	}
}

func forEachJSONArrayElement(raw []byte, fn func(elem []byte) bool) bool {
	i := skipJSONSpace(raw, 0)
	if i >= len(raw) || raw[i] != '[' {
		return false
	}
	i = skipJSONSpace(raw, i+1)
	if i >= len(raw) {
		return false
	}
	if raw[i] == ']' {
		i = skipJSONSpace(raw, i+1)
		return i == len(raw)
	}
	for {
		vStart := i
		vEnd, ok := fastSkipValue(raw, vStart)
		if !ok {
			return false
		}
		if !fn(raw[vStart:vEnd]) {
			return true
		}
		i = skipJSONSpace(raw, vEnd)
		if i >= len(raw) {
			return false
		}
		if raw[i] == ']' {
			i = skipJSONSpace(raw, i+1)
			return i == len(raw)
		}
		if raw[i] != ',' {
			return false
		}
		i = skipJSONSpace(raw, i+1)
	}
}
