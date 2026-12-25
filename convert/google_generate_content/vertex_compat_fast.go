// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"bytes"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

// FitsEndpointDoc reports whether the already-indexed JSON document fits endpoint
// without copying or rescanning large payload strings (such as base64 inlineData.data).
func FitsEndpointDoc(endpoint string, doc *jsondoc.Doc) bool {
	if doc == nil {
		return true
	}
	root := doc.Root()
	if !root.IsObject() {
		return fitsEndpointGJSON(endpoint, gjson.Parse(jsonview.Of(CamelRequestKeys(root.Raw()))))
	}
	return fitsEndpointDocRoot(endpoint, root)
}

func fitsEndpointBytesFast(endpoint string, rawBody []byte) bool {
	var f topGeminiFields
	ok := scanTopGeminiFields(rawBody, &f)
	if !ok {
		return fitsEndpointFallback(endpoint, rawBody)
	}
	if fitsGeminiFields(endpoint, &f) {
		return true
	}
	// Preserve exact gjson.ValidBytes(rawBody) -> true contract on invalid JSON.
	if !gjson.ValidBytes(rawBody) {
		return true
	}
	return false
}

func fitsEndpointFallback(endpoint string, rawBody []byte) bool {
	if !gjson.ValidBytes(rawBody) {
		return true
	}
	normalized := CamelRequestKeys(rawBody)
	return fitsEndpointGJSON(endpoint, gjson.Parse(jsonview.Of(normalized)))
}

type camelSnakeSpan struct {
	firstCamel []byte
	lastMerged []byte
	hasCamel   bool
	hasSnake   bool
	lastIsNull bool
	hasAny     bool
}

func (c *camelSnakeSpan) record(isSnake bool, val []byte) {
	if isSnake {
		c.hasSnake = true
	} else if !c.hasCamel {
		c.hasCamel = true
		c.firstCamel = val
	}
	isNull := len(val) == 4 && val[0] == 'n' && val[1] == 'u' && val[2] == 'l' && val[3] == 'l'
	if !c.hasAny || !isNull || c.lastIsNull {
		c.lastMerged = val
		c.lastIsNull = isNull
		c.hasAny = true
	}
}

func (c camelSnakeSpan) primary() []byte {
	if !c.hasAny {
		return nil
	}
	if c.hasSnake {
		return c.lastMerged
	}
	return c.firstCamel
}

func (c camelSnakeSpan) exists() bool {
	return c.hasAny
}

type topGeminiFields struct {
	model             []byte
	serviceTier       camelSnakeSpan
	store             []byte
	cacheControl      camelSnakeSpan
	generationConfig  camelSnakeSpan
	toolConfig        camelSnakeSpan
	cachedContent     camelSnakeSpan
	modelArmorConfig  camelSnakeSpan
	outputConfig      camelSnakeSpan
	safetySettings    camelSnakeSpan
	labels            []byte
	tools             []byte
	contents          []byte
	systemInstruction camelSnakeSpan
}

func scanTopGeminiFields(raw []byte, out *topGeminiFields) bool {
	return forEachJSONObjectMember(raw, func(kq []byte, esc bool, val []byte) bool {
		switch matchKey(kq, esc) {
		case "model":
			if out.model == nil {
				out.model = val
			}
		case "serviceTier":
			out.serviceTier.record(false, val)
		case "service_tier":
			out.serviceTier.record(true, val)
		case "store":
			if out.store == nil {
				out.store = val
			}
		case "cacheControl":
			out.cacheControl.record(false, val)
		case "cache_control":
			out.cacheControl.record(true, val)
		case "generationConfig":
			out.generationConfig.record(false, val)
		case "generation_config":
			out.generationConfig.record(true, val)
		case "toolConfig":
			out.toolConfig.record(false, val)
		case "tool_config":
			out.toolConfig.record(true, val)
		case "cachedContent":
			out.cachedContent.record(false, val)
		case "cached_content":
			out.cachedContent.record(true, val)
		case "modelArmorConfig":
			out.modelArmorConfig.record(false, val)
		case "model_armor_config":
			out.modelArmorConfig.record(true, val)
		case "outputConfig":
			out.outputConfig.record(false, val)
		case "output_config":
			out.outputConfig.record(true, val)
		case "safetySettings":
			out.safetySettings.record(false, val)
		case "safety_settings":
			out.safetySettings.record(true, val)
		case "labels":
			if out.labels == nil {
				out.labels = val
			}
		case "tools":
			if out.tools == nil {
				out.tools = val
			}
		case "contents":
			if out.contents == nil {
				out.contents = val
			}
		case "systemInstruction":
			out.systemInstruction.record(false, val)
		case "system_instruction":
			out.systemInstruction.record(true, val)
		}
		return true
	})
}

func fitsGeminiFields(endpoint string, f *topGeminiFields) bool {
	vertex := IsVertexEndpoint(endpoint)
	genCfg := gjsonOf(f.generationConfig.primary())
	toolCfg := gjsonOf(f.toolConfig.primary())
	cacheCtrl := gjsonOf(f.cacheControl.primary())

	if vertex || strings.HasSuffix(endpoint, "~v1") {
		if !fitsDiscoveryOptions(endpoint, vertex, cacheCtrl, genCfg) {
			return false
		}
		if !fitsContentPartsRestrictionsRaw(f.contents, vertex) {
			return false
		}
		if si := f.systemInstruction.primary(); len(si) > 0 {
			if !fitsSingleContentPartsRestrictionsRaw(si, vertex) {
				return false
			}
		}
	}

	if vertex {
		return fitsVertexFields(f, genCfg, toolCfg)
	}
	return fitsGeminiAPIFields(f, genCfg, toolCfg)
}

func fitsEndpointDocRoot(endpoint string, root jsondoc.Value) bool {
	vertex := IsVertexEndpoint(endpoint)
	genCfg := gjsonOf(docCamelOrSnake(root, "generationConfig", "generation_config").Raw())
	toolCfg := gjsonOf(docCamelOrSnake(root, "toolConfig", "tool_config").Raw())
	cacheCtrl := gjsonOf(docCamelOrSnake(root, "cacheControl", "cache_control").Raw())

	if vertex || strings.HasSuffix(endpoint, "~v1") {
		if !fitsDiscoveryOptions(endpoint, vertex, cacheCtrl, genCfg) {
			return false
		}
		if contents := root.Get("contents"); contents.Exists() {
			if !fitsContentPartsRestrictionsDoc(contents, vertex) {
				return false
			}
		}
		if si := docCamelOrSnake(root, "systemInstruction", "system_instruction"); si.Exists() {
			if !fitsSingleContentPartsRestrictionsDoc(si, vertex) {
				return false
			}
		}
	}

	if vertex {
		if root.Get("model").Exists() || root.Get("serviceTier").Exists() || root.Get("service_tier").Exists() || root.Get("store").Exists() {
			return false
		}
		if !fitsVertexSharedMeta(
			genCfg,
			toolCfg,
			docCamelOrSnake(root, "cachedContent", "cached_content").Raw(),
			root.Get("modelArmorConfig").Exists() || root.Get("model_armor_config").Exists(),
			docCamelOrSnake(root, "safetySettings", "safety_settings").Raw(),
			root.Get("labels").Raw(),
			root.Get("tools").Raw(),
		) {
			return false
		}
		return fitsVertexContentsDoc(root.Get("contents"))
	}

	if root.Get("modelArmorConfig").Exists() || root.Get("model_armor_config").Exists() ||
		root.Get("outputConfig").Exists() || root.Get("output_config").Exists() {
		return false
	}
	if !fitsGeminiAPISharedMeta(
		genCfg,
		toolCfg,
		docCamelOrSnake(root, "cachedContent", "cached_content").Raw(),
		docCamelOrSnake(root, "safetySettings", "safety_settings").Raw(),
		root.Get("tools").Raw(),
	) {
		return false
	}
	return fitsGeminiAPIContentsDoc(root.Get("contents"))
}

func docCamelOrSnake(obj jsondoc.Value, camel, snake string) jsondoc.Value {
	vc := obj.Get(camel)
	vs := obj.Get(snake)
	if !vs.Exists() {
		return vc
	}
	if !vc.Exists() {
		return vs
	}
	// Rare dual-alias case: apply exact keptMember precedence (last non-null wins).
	var span camelSnakeSpan
	forEachJSONObjectMember(obj.Raw(), func(kq []byte, esc bool, val []byte) bool {
		switch matchKey(kq, esc) {
		case camel:
			span.record(false, val)
		case snake:
			span.record(true, val)
		}
		return true
	})
	if best := span.primary(); len(best) > 0 {
		if len(vc.Raw()) > 0 && &best[0] == &vc.Raw()[0] {
			return vc
		}
		if len(vs.Raw()) > 0 && &best[0] == &vs.Raw()[0] {
			return vs
		}
		// Could be a later duplicate key not returned by obj.Get: wrap in lightweight doc.
		if sub, err := jsondoc.New(best); err == nil {
			return sub.Root()
		}
	}
	return vs
}

func gjsonCamelOrSnake(obj gjson.Result, camel, snake string) gjson.Result {
	vc := obj.Get(camel)
	vs := obj.Get(snake)
	if !vs.Exists() {
		return vc
	}
	if !vc.Exists() {
		return vs
	}
	// Rare dual-alias case on small metadata object: apply exact keptMember precedence.
	var span camelSnakeSpan
	forEachJSONObjectMember(jsonview.Bytes(obj.Raw), func(kq []byte, esc bool, val []byte) bool {
		switch matchKey(kq, esc) {
		case camel:
			span.record(false, val)
		case snake:
			span.record(true, val)
		}
		return true
	})
	return gjsonOf(span.primary())
}

func fitsDiscoveryOptions(endpoint string, vertex bool, cacheCtrl, genCfg gjson.Result) bool {
	if cacheCtrl.Exists() {
		if m := cacheCtrl.Get("mode"); m.Exists() && !discoveryOptionSupported(endpoint, "cacheControl.mode", m) {
			return false
		}
	}
	if !genCfg.Exists() {
		return true
	}
	if atc := gjsonCamelOrSnake(genCfg, "audioTranscriptionConfig", "audio_transcription_config"); atc.Exists() {
		if v := gjsonCamelOrSnake(atc, "sourceText", "source_text"); v.Exists() &&
			!discoveryOptionSupported(endpoint, "generationConfig.audioTranscriptionConfig.sourceText", v) {
			return false
		}
	}
	if ic := gjsonCamelOrSnake(genCfg, "imageConfig", "image_config"); ic.Exists() {
		if v := ic.Get("background"); v.Exists() && !discoveryOptionSupported(endpoint, "generationConfig.imageConfig.background", v) {
			return false
		}
		if v := ic.Get("task"); v.Exists() && !discoveryOptionSupported(endpoint, "generationConfig.imageConfig.task", v) {
			return false
		}
	}
	if rf := gjsonCamelOrSnake(genCfg, "responseFormat", "response_format"); rf.Exists() {
		if img := rf.Get("image"); img.Exists() {
			if v := gjsonCamelOrSnake(img, "mimeType", "mime_type"); v.Exists() &&
				!discoveryOptionSupported(endpoint, "generationConfig.responseFormat.image.mimeType", v) {
				return false
			}
		}
	}
	if sc := gjsonCamelOrSnake(genCfg, "speechConfig", "speech_config"); sc.Exists() {
		if v := gjsonCamelOrSnake(sc, "textNormalization", "text_normalization"); v.Exists() &&
			!discoveryOptionSupported(endpoint, "generationConfig.speechConfig.textNormalization", v) {
			return false
		}
	}
	return true
}

func fitsVertexFields(f *topGeminiFields, genCfg, toolCfg gjson.Result) bool {
	if len(f.model) > 0 || f.serviceTier.exists() || len(f.store) > 0 {
		return false
	}
	if !fitsVertexSharedMeta(
		genCfg,
		toolCfg,
		f.cachedContent.primary(),
		f.modelArmorConfig.exists(),
		f.safetySettings.primary(),
		f.labels,
		f.tools,
	) {
		return false
	}
	return fitsVertexContentsRaw(f.contents)
}

func fitsVertexSharedMeta(genCfg, toolCfg gjson.Result, cachedContentRaw []byte, hasModelArmor bool, safetySettingsRaw, labelsRaw, toolsRaw []byte) bool {
	if gjsonCamelOrSnake(toolCfg, "includeServerSideToolInvocations", "include_server_side_tool_invocations").Exists() {
		return false
	}
	if gjsonCamelOrSnake(genCfg, "enableEnhancedCivicAnswers", "enable_enhanced_civic_answers").Exists() ||
		genCfg.Get("_responseJsonSchema").Exists() {
		return false
	}
	if tc := gjsonCamelOrSnake(genCfg, "thinkingConfig", "thinking_config"); tc.Exists() {
		if strings.EqualFold(gjsonCamelOrSnake(tc, "thinkingLevel", "thinking_level").String(), "XHIGH") {
			return false
		}
	}
	if len(cachedContentRaw) > 0 {
		cc := gjsonOf(cachedContentRaw)
		if cc.Type != gjson.String || !isVertexCachedContentName(cc.Str) {
			return false
		}
	}
	if hasModelArmor && len(safetySettingsRaw) > 0 {
		return false
	}
	if len(safetySettingsRaw) > 0 {
		for _, s := range gjsonOf(safetySettingsRaw).Array() {
			if slices.Contains(geminiOnlySafetyCategories, s.Get("category").String()) {
				return false
			}
		}
	}
	if len(labelsRaw) > 0 {
		if labels := gjsonOf(labelsRaw); labels.IsObject() {
			count := 0
			ok := true
			labels.ForEach(func(k, v gjson.Result) bool {
				count++
				if count > 64 || !validVertexLabelKey(k.String()) || !validVertexLabelValue(v.String()) {
					ok = false
					return false
				}
				return true
			})
			if !ok {
				return false
			}
		}
	}
	if len(toolsRaw) > 0 {
		for _, t := range gjsonOf(toolsRaw).Array() {
			if gjsonCamelOrSnake(t, "fileSearch", "file_search").Exists() ||
				gjsonCamelOrSnake(t, "mcpServers", "mcp_servers").Exists() {
				return false
			}
			if gs := gjsonCamelOrSnake(t, "googleSearch", "google_search"); gs.Exists() &&
				gjsonCamelOrSnake(gs, "timeRangeFilter", "time_range_filter").Exists() {
				return false
			}
		}
	}
	return true
}

func fitsGeminiAPIFields(f *topGeminiFields, genCfg, toolCfg gjson.Result) bool {
	if f.modelArmorConfig.exists() || f.outputConfig.exists() {
		return false
	}
	if !fitsGeminiAPISharedMeta(
		genCfg,
		toolCfg,
		f.cachedContent.primary(),
		f.safetySettings.primary(),
		f.tools,
	) {
		return false
	}
	return fitsGeminiAPIContentsRaw(f.contents)
}

func fitsGeminiAPISharedMeta(genCfg, toolCfg gjson.Result, cachedContentRaw, safetySettingsRaw, toolsRaw []byte) bool {
	if genCfg.Exists() {
		if gjsonCamelOrSnake(genCfg, "audioTimestamp", "audio_timestamp").Exists() ||
			gjsonCamelOrSnake(genCfg, "routingConfig", "routing_config").Exists() ||
			gjsonCamelOrSnake(genCfg, "modelConfig", "model_config").Exists() {
			return false
		}
		if ic := gjsonCamelOrSnake(genCfg, "imageConfig", "image_config"); ic.Exists() {
			if gjsonCamelOrSnake(ic, "personGeneration", "person_generation").Exists() ||
				gjsonCamelOrSnake(ic, "prominentPeople", "prominent_people").Exists() ||
				gjsonCamelOrSnake(ic, "imageOutputOptions", "image_output_options").Exists() ||
				gjsonCamelOrSnake(ic, "outputMimeType", "output_mime_type").Exists() ||
				gjsonCamelOrSnake(ic, "outputCompressionQuality", "output_compression_quality").Exists() {
				return false
			}
		}
		if hasVideoResponseModality(gjsonCamelOrSnake(genCfg, "responseModalities", "response_modalities")) {
			return false
		}
	}
	if fcc := gjsonCamelOrSnake(toolCfg, "functionCallingConfig", "function_calling_config"); fcc.Exists() {
		if gjsonCamelOrSnake(fcc, "streamFunctionCallArguments", "stream_function_call_arguments").Exists() {
			return false
		}
	}
	if len(cachedContentRaw) > 0 {
		cc := gjsonOf(cachedContentRaw)
		if cc.Type != gjson.String || !isGeminiCachedContentName(cc.Str) {
			return false
		}
	}
	if len(safetySettingsRaw) > 0 {
		for _, s := range gjsonOf(safetySettingsRaw).Array() {
			if s.Get("method").Exists() || slices.Contains(vertexOnlySafetyCategories, s.Get("category").String()) {
				return false
			}
		}
	}
	if len(toolsRaw) > 0 {
		for _, t := range gjsonOf(toolsRaw).Array() {
			if t.Get("retrieval").Exists() ||
				gjsonCamelOrSnake(t, "enterpriseWebSearch", "enterprise_web_search").Exists() ||
				gjsonCamelOrSnake(t, "parallelAiSearch", "parallel_ai_search").Exists() ||
				gjsonCamelOrSnake(t, "exaAiSearch", "exa_ai_search").Exists() {
				return false
			}
			if gs := gjsonCamelOrSnake(t, "googleSearch", "google_search"); gs.Exists() {
				if gjsonCamelOrSnake(gs, "excludeDomains", "exclude_domains").Exists() ||
					gjsonCamelOrSnake(gs, "blockingConfidence", "blocking_confidence").Exists() {
					return false
				}
			}
			if gm := gjsonCamelOrSnake(t, "googleMaps", "google_maps"); gm.Exists() {
				if gjsonCamelOrSnake(gm, "groundingTypes", "grounding_types").Exists() {
					return false
				}
			}
		}
	}
	return true
}

func fitsContentPartsRestrictionsRaw(contentsRaw []byte, vertex bool) bool {
	if len(contentsRaw) == 0 {
		return true
	}
	fits := true
	_ = forEachGJSONArrayRaw(contentsRaw, func(c []byte) bool {
		if !fitsSingleContentPartsRestrictionsRaw(c, vertex) {
			fits = false
			return false
		}
		return true
	})
	return fits
}

func fitsSingleContentPartsRestrictionsRaw(c []byte, vertex bool) bool {
	if len(c) == 0 || c[0] != '{' {
		return true
	}
	var partsRaw []byte
	_ = forEachJSONObjectMember(c, func(kq []byte, esc bool, val []byte) bool {
		if matchKey(kq, esc) == "parts" && partsRaw == nil {
			partsRaw = val
			return false
		}
		return true
	})
	if len(partsRaw) == 0 {
		return true
	}
	fits := true
	_ = forEachGJSONArrayRaw(partsRaw, func(p []byte) bool {
		if !fitsPartRestrictionsRaw(p, vertex) {
			fits = false
			return false
		}
		return true
	})
	return fits
}

func fitsPartRestrictionsRaw(p []byte, vertex bool) bool {
	if len(p) == 0 || p[0] != '{' {
		return true
	}
	var inlineData, fileData, videoMeta, funcResp camelSnakeSpan
	fits := true
	_ = forEachJSONObjectMember(p, func(kq []byte, esc bool, val []byte) bool {
		switch matchKey(kq, esc) {
		case "audioTranscription", "audio_transcription", "imageMetadata", "image_metadata":
			fits = false
			return false
		case "audioMetadata", "audio_metadata", "documentMetadata", "document_metadata", "spreadsheetMetadata", "spreadsheet_metadata":
			if vertex {
				fits = false
				return false
			}
		case "inlineData":
			inlineData.record(false, val)
		case "inline_data":
			inlineData.record(true, val)
		case "fileData":
			fileData.record(false, val)
		case "file_data":
			fileData.record(true, val)
		case "videoMetadata":
			videoMeta.record(false, val)
		case "video_metadata":
			videoMeta.record(true, val)
		case "functionResponse":
			funcResp.record(false, val)
		case "function_response":
			funcResp.record(true, val)
		}
		return true
	})
	if !fits {
		return false
	}
	if !vertex {
		if hasDisplayNameStringRaw(inlineData.primary()) || hasDisplayNameStringRaw(fileData.primary()) {
			return false
		}
	} else {
		if vm := videoMeta.primary(); len(vm) > 0 && vm[0] == '{' {
			if gjsonCamelOrSnake(gjsonOf(vm), "contentLayers", "content_layers").Exists() {
				return false
			}
		}
		if fr := funcResp.primary(); len(fr) > 0 && fr[0] == '{' {
			var fpParts []byte
			_ = forEachJSONObjectMember(fr, func(kq []byte, esc bool, val []byte) bool {
				if matchKey(kq, esc) == "parts" && fpParts == nil {
					fpParts = val
					return false
				}
				return true
			})
			if len(fpParts) > 0 {
				_ = forEachGJSONArrayRaw(fpParts, func(fp []byte) bool {
					if partHasMediaFieldRaw(fp) {
						fits = false
						return false
					}
					return true
				})
				if !fits {
					return false
				}
			}
		}
	}
	return true
}

func hasDisplayNameStringRaw(objRaw []byte) bool {
	if len(objRaw) == 0 || objRaw[0] != '{' {
		return false
	}
	var dn camelSnakeSpan
	_ = forEachJSONObjectMember(objRaw, func(kq []byte, esc bool, val []byte) bool {
		switch matchKey(kq, esc) {
		case "displayName":
			dn.record(false, val)
		case "display_name":
			dn.record(true, val)
		}
		return true
	})
	v := dn.primary()
	return len(v) > 0 && v[0] == '"'
}

func partHasMediaFieldRaw(fp []byte) bool {
	if len(fp) == 0 || fp[0] != '{' {
		return false
	}
	found := false
	_ = forEachJSONObjectMember(fp, func(kq []byte, esc bool, val []byte) bool {
		switch matchKey(kq, esc) {
		case "audioMetadata", "audio_metadata",
			"audioTranscription", "audio_transcription",
			"documentMetadata", "document_metadata",
			"imageMetadata", "image_metadata",
			"mediaProcessing", "media_processing",
			"mediaResolution", "media_resolution",
			"spreadsheetMetadata", "spreadsheet_metadata",
			"videoMetadata", "video_metadata":
			found = true
			return false
		}
		return true
	})
	return found
}

func fitsVertexContentsRaw(contentsRaw []byte) bool {
	if len(contentsRaw) == 0 {
		return true
	}
	prevRole := ""
	fits := true
	_ = forEachGJSONArrayRaw(contentsRaw, func(c []byte) bool {
		var roleRaw, partsRaw []byte
		if len(c) > 0 && c[0] == '{' {
			_ = forEachJSONObjectMember(c, func(kq []byte, esc bool, val []byte) bool {
				switch matchKey(kq, esc) {
				case "role":
					if roleRaw == nil {
						roleRaw = val
					}
				case "parts":
					if partsRaw == nil {
						partsRaw = val
					}
				}
				return true
			})
		}
		role := gjsonOf(roleRaw).String()
		if (role != "user" && role != "model") || role == prevRole {
			fits = false
			return false
		}
		prevRole = role
		if len(partsRaw) > 0 {
			_ = forEachGJSONArrayRaw(partsRaw, func(p []byte) bool {
				if len(p) == 0 || p[0] != '{' {
					return true
				}
				var funcResp, fileData camelSnakeSpan
				_ = forEachJSONObjectMember(p, func(kq []byte, esc bool, val []byte) bool {
					switch matchKey(kq, esc) {
					case "toolCall", "tool_call", "toolResponse", "tool_response", "partMetadata", "part_metadata":
						fits = false
						return false
					case "functionResponse":
						funcResp.record(false, val)
					case "function_response":
						funcResp.record(true, val)
					case "fileData":
						fileData.record(false, val)
					case "file_data":
						fileData.record(true, val)
					}
					return true
				})
				if !fits {
					return false
				}
				if fr := funcResp.primary(); len(fr) > 0 && fr[0] == '{' {
					if objectHasCamelOrSnakeKey(fr, "willContinue", "will_continue") {
						fits = false
						return false
					}
				}
				if fd := fileData.primary(); len(fd) > 0 {
					fdRes := gjsonOf(fd)
					mt := gjsonCamelOrSnake(fdRes, "mimeType", "mime_type").String()
					uri := gjsonCamelOrSnake(fdRes, "fileUri", "file_uri").String()
					if mt == "" || strings.HasSuffix(mt, "/*") || isGeminiFilesURI(uri) {
						fits = false
						return false
					}
				}
				return true
			})
		}
		return fits
	})
	return fits
}

func fitsGeminiAPIContentsRaw(contentsRaw []byte) bool {
	if len(contentsRaw) == 0 {
		return true
	}
	fits := true
	_ = forEachGJSONArrayRaw(contentsRaw, func(c []byte) bool {
		if len(c) == 0 || c[0] != '{' {
			return true
		}
		var partsRaw []byte
		_ = forEachJSONObjectMember(c, func(kq []byte, esc bool, val []byte) bool {
			if matchKey(kq, esc) == "parts" && partsRaw == nil {
				partsRaw = val
				return false
			}
			return true
		})
		if len(partsRaw) == 0 {
			return true
		}
		_ = forEachGJSONArrayRaw(partsRaw, func(p []byte) bool {
			if len(p) == 0 || p[0] != '{' {
				return true
			}
			var funcCall, fileData camelSnakeSpan
			_ = forEachJSONObjectMember(p, func(kq []byte, esc bool, val []byte) bool {
				switch matchKey(kq, esc) {
				case "functionCall":
					funcCall.record(false, val)
				case "function_call":
					funcCall.record(true, val)
				case "fileData":
					fileData.record(false, val)
				case "file_data":
					fileData.record(true, val)
				}
				return true
			})
			if fc := funcCall.primary(); len(fc) > 0 && fc[0] == '{' {
				if objectHasCamelOrSnakeKey(fc, "partialArgs", "partial_args") ||
					objectHasCamelOrSnakeKey(fc, "willContinue", "will_continue") {
					fits = false
					return false
				}
			}
			if fd := fileData.primary(); len(fd) > 0 && fd[0] == '{' {
				uri := gjsonCamelOrSnake(gjsonOf(fd), "fileUri", "file_uri").String()
				if strings.HasPrefix(strings.TrimSpace(uri), "gs://") {
					fits = false
					return false
				}
			}
			return true
		})
		return fits
	})
	return fits
}

func fitsContentPartsRestrictionsDoc(contents jsondoc.Value, vertex bool) bool {
	if contents.IsArray() {
		for c := range contents.Elements() {
			if !fitsSingleContentPartsRestrictionsDoc(c, vertex) {
				return false
			}
		}
		return true
	}
	return fitsSingleContentPartsRestrictionsDoc(contents, vertex)
}

func fitsSingleContentPartsRestrictionsDoc(c jsondoc.Value, vertex bool) bool {
	if !c.IsObject() {
		return true
	}
	parts := c.Get("parts")
	if !parts.Exists() {
		return true
	}
	if parts.IsArray() {
		for p := range parts.Elements() {
			if !fitsPartRestrictionsDoc(p, vertex) {
				return false
			}
		}
		return true
	}
	return fitsPartRestrictionsDoc(parts, vertex)
}

func fitsPartRestrictionsDoc(p jsondoc.Value, vertex bool) bool {
	if !p.IsObject() {
		return true
	}
	if p.Get("audioTranscription").Exists() || p.Get("audio_transcription").Exists() ||
		p.Get("imageMetadata").Exists() || p.Get("image_metadata").Exists() {
		return false
	}
	if !vertex {
		if id := docCamelOrSnake(p, "inlineData", "inline_data"); id.IsObject() {
			if dn := docCamelOrSnake(id, "displayName", "display_name"); dn.Kind() == jsondoc.String {
				return false
			}
		}
		if fd := docCamelOrSnake(p, "fileData", "file_data"); fd.IsObject() {
			if dn := docCamelOrSnake(fd, "displayName", "display_name"); dn.Kind() == jsondoc.String {
				return false
			}
		}
		return true
	}
	if p.Get("audioMetadata").Exists() || p.Get("audio_metadata").Exists() ||
		p.Get("documentMetadata").Exists() || p.Get("document_metadata").Exists() ||
		p.Get("spreadsheetMetadata").Exists() || p.Get("spreadsheet_metadata").Exists() {
		return false
	}
	if vm := docCamelOrSnake(p, "videoMetadata", "video_metadata"); vm.IsObject() {
		if vm.Get("contentLayers").Exists() || vm.Get("content_layers").Exists() {
			return false
		}
	}
	if fr := docCamelOrSnake(p, "functionResponse", "function_response"); fr.IsObject() {
		if fpParts := fr.Get("parts"); fpParts.Exists() {
			checkFP := func(fp jsondoc.Value) bool {
				if !fp.IsObject() {
					return true
				}
				return !fp.Get("audioMetadata").Exists() && !fp.Get("audio_metadata").Exists() &&
					!fp.Get("audioTranscription").Exists() && !fp.Get("audio_transcription").Exists() &&
					!fp.Get("documentMetadata").Exists() && !fp.Get("document_metadata").Exists() &&
					!fp.Get("imageMetadata").Exists() && !fp.Get("image_metadata").Exists() &&
					!fp.Get("mediaProcessing").Exists() && !fp.Get("media_processing").Exists() &&
					!fp.Get("mediaResolution").Exists() && !fp.Get("media_resolution").Exists() &&
					!fp.Get("spreadsheetMetadata").Exists() && !fp.Get("spreadsheet_metadata").Exists() &&
					!fp.Get("videoMetadata").Exists() && !fp.Get("video_metadata").Exists()
			}
			if fpParts.IsArray() {
				for fp := range fpParts.Elements() {
					if !checkFP(fp) {
						return false
					}
				}
			} else if !checkFP(fpParts) {
				return false
			}
		}
	}
	return true
}

func fitsVertexContentsDoc(contents jsondoc.Value) bool {
	if !contents.Exists() || contents.Kind() == jsondoc.Null {
		return true
	}
	prevRole := ""
	checkContent := func(c jsondoc.Value) bool {
		role := ""
		if c.IsObject() {
			role = gjsonOf(c.Get("role").Raw()).String()
		}
		if (role != "user" && role != "model") || role == prevRole {
			return false
		}
		prevRole = role
		if !c.IsObject() {
			return true
		}
		parts := c.Get("parts")
		if !parts.Exists() || parts.Kind() == jsondoc.Null {
			return true
		}
		checkPart := func(p jsondoc.Value) bool {
			if !p.IsObject() {
				return true
			}
			if p.Get("toolCall").Exists() || p.Get("tool_call").Exists() ||
				p.Get("toolResponse").Exists() || p.Get("tool_response").Exists() ||
				p.Get("partMetadata").Exists() || p.Get("part_metadata").Exists() {
				return false
			}
			if fr := docCamelOrSnake(p, "functionResponse", "function_response"); fr.IsObject() {
				if fr.Get("willContinue").Exists() || fr.Get("will_continue").Exists() {
					return false
				}
			}
			if fd := docCamelOrSnake(p, "fileData", "file_data"); fd.Exists() {
				fdRes := gjsonOf(fd.Raw())
				mt := gjsonCamelOrSnake(fdRes, "mimeType", "mime_type").String()
				uri := gjsonCamelOrSnake(fdRes, "fileUri", "file_uri").String()
				if mt == "" || strings.HasSuffix(mt, "/*") || isGeminiFilesURI(uri) {
					return false
				}
			}
			return true
		}
		if parts.IsArray() {
			for p := range parts.Elements() {
				if !checkPart(p) {
					return false
				}
			}
		} else if !checkPart(parts) {
			return false
		}
		return true
	}
	if contents.IsArray() {
		for c := range contents.Elements() {
			if !checkContent(c) {
				return false
			}
		}
		return true
	}
	return checkContent(contents)
}

func fitsGeminiAPIContentsDoc(contents jsondoc.Value) bool {
	if !contents.Exists() || contents.Kind() == jsondoc.Null {
		return true
	}
	checkContent := func(c jsondoc.Value) bool {
		if !c.IsObject() {
			return true
		}
		parts := c.Get("parts")
		if !parts.Exists() || parts.Kind() == jsondoc.Null {
			return true
		}
		checkPart := func(p jsondoc.Value) bool {
			if !p.IsObject() {
				return true
			}
			if fc := docCamelOrSnake(p, "functionCall", "function_call"); fc.IsObject() {
				if fc.Get("partialArgs").Exists() || fc.Get("partial_args").Exists() ||
					fc.Get("willContinue").Exists() || fc.Get("will_continue").Exists() {
					return false
				}
			}
			if fd := docCamelOrSnake(p, "fileData", "file_data"); fd.IsObject() {
				uri := gjsonOf(docCamelOrSnake(fd, "fileUri", "file_uri").Raw()).String()
				if strings.HasPrefix(strings.TrimSpace(uri), "gs://") {
					return false
				}
			}
			return true
		}
		if parts.IsArray() {
			for p := range parts.Elements() {
				if !checkPart(p) {
					return false
				}
			}
		} else if !checkPart(parts) {
			return false
		}
		return true
	}
	if contents.IsArray() {
		for c := range contents.Elements() {
			if !checkContent(c) {
				return false
			}
		}
		return true
	}
	return checkContent(contents)
}

func objectHasCamelOrSnakeKey(objRaw []byte, camel, snake string) bool {
	found := false
	_ = forEachJSONObjectMember(objRaw, func(kq []byte, esc bool, _ []byte) bool {
		k := matchKey(kq, esc)
		if k == camel || k == snake {
			found = true
			return false
		}
		return true
	})
	return found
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

func forEachGJSONArrayRaw(raw []byte, fn func(elem []byte) bool) bool {
	if len(raw) == 0 {
		return true
	}
	if raw[0] == '[' {
		return forEachJSONArrayElement(raw, fn)
	}
	if len(raw) == 4 && raw[0] == 'n' && raw[1] == 'u' && raw[2] == 'l' && raw[3] == 'l' {
		return true
	}
	fn(raw)
	return true
}
