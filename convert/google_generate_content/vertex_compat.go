// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	vertexRequestTypeHeader       = "X-Vertex-AI-LLM-Request-Type"
	vertexSharedRequestTypeHeader = "X-Vertex-AI-LLM-Shared-Request-Type"
)

func IsVertexEndpoint(endpoint string) bool {
	return strings.HasSuffix(endpoint, "~vertex") || strings.Contains(endpoint, "~vertex_")
}

var (
	geminiOnlySafetyCategories = []string{
		"HARM_CATEGORY_DEROGATORY",
		"HARM_CATEGORY_TOXICITY",
		"HARM_CATEGORY_VIOLENCE",
		"HARM_CATEGORY_SEXUAL",
		"HARM_CATEGORY_MEDICAL",
		"HARM_CATEGORY_DANGEROUS",
	}
	vertexOnlySafetyCategories = []string{
		"HARM_CATEGORY_IMAGE_HATE",
		"HARM_CATEGORY_IMAGE_DANGEROUS_CONTENT",
		"HARM_CATEGORY_IMAGE_HARASSMENT",
		"HARM_CATEGORY_IMAGE_SEXUALLY_EXPLICIT",
	}
)

var uriExtensionMediaTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".heic": "image/heic",
	".heif": "image/heif",
	".gif":  "image/gif",
	".bmp":  "image/bmp",
	".tif":  "image/tiff",
	".tiff": "image/tiff",
	".avif": "image/avif",
	".pdf":  "application/pdf",
	".txt":  "text/plain",
	".csv":  "text/csv",
	".html": "text/html",
	".htm":  "text/html",
	".md":   "text/markdown",
	".mp3":  "audio/mp3",
	".wav":  "audio/wav",
	".aac":  "audio/aac",
	".ogg":  "audio/ogg",
	".flac": "audio/flac",
	".mp4":  "video/mp4",
	".mpeg": "video/mpeg",
	".mpg":  "video/mpeg",
	".mov":  "video/quicktime",
	".avi":  "video/x-msvideo",
	".flv":  "video/x-flv",
	".webm": "video/webm",
	".wmv":  "video/wmv",
	".3gp":  "video/3gpp",
}

func inferURIMediaType(rawURI string) string {
	u := strings.TrimSpace(rawURI)
	lower := strings.ToLower(u)
	if strings.HasPrefix(lower, "https://www.youtube.com/") || strings.HasPrefix(lower, "https://youtube.com/") ||
		strings.HasPrefix(lower, "https://youtu.be/") || strings.HasPrefix(lower, "https://m.youtube.com/") {
		return "video/mp4"
	}
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+len("://"):]
		slash := strings.IndexByte(rest, '/')
		if slash < 0 {
			return ""
		}
		u = rest[slash:]
	}
	name := u[strings.LastIndexByte(u, '/')+1:]
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return ""
	}
	return uriExtensionMediaTypes[strings.ToLower(name[dot:])]
}

func isGeminiFilesURI(uri string) bool {
	files, _ := structure.GoogleFileURI(uri)
	return files
}

func isVertexCachedContentName(name string) bool {
	// projects/{project}/locations/{location}/cachedContents/{id}
	parts := strings.Split(strings.TrimSpace(name), "/")
	return len(parts) == 6 && parts[0] == "projects" && parts[1] != "" &&
		parts[2] == "locations" && parts[3] != "" &&
		parts[4] == "cachedContents" && parts[5] != ""
}

func isGeminiCachedContentName(name string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(name), "cachedContents/")
	return ok && rest != "" && !strings.Contains(rest, "/")
}

func validVertexLabelKey(k string) bool {
	if k == "" || utf8.RuneCountInString(k) > 63 {
		return false
	}
	for i, r := range k {
		if i == 0 {
			if !unicode.IsLower(r) {
				return false
			}
			continue
		}
		if !unicode.IsLower(r) && !unicode.IsDigit(r) && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

func validVertexLabelValue(v string) bool {
	if utf8.RuneCountInString(v) > 63 {
		return false
	}
	for _, r := range v {
		if !unicode.IsLower(r) && !unicode.IsDigit(r) && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

func endpointOption(x *structure.Exchange, vertex bool, key string) gjson.Result {
	namespaces := []string{namespace, "googleVertex", "vertex"}
	if vertex {
		namespaces = []string{"googleVertex", "vertex", namespace}
	}
	for _, ns := range namespaces {
		if v := x.Canonical.Get("providerOptions." + ns + "." + key); v.Exists() && v.Type != gjson.Null {
			return v
		}
		if snake := toSnakeKey(key); snake != key {
			if v := x.Canonical.Get("providerOptions." + ns + "." + snake); v.Exists() && v.Type != gjson.Null {
				return v
			}
		}
	}
	return gjson.Result{}
}

func toSnakeKey(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ApplyEndpointOptions handles apply endpoint options.
func ApplyEndpointOptions(x *structure.Exchange) error {
	vertex := IsVertexEndpoint(x.Call.Endpoint)

	tier := strings.ToLower(strings.TrimSpace(endpointOption(x, vertex, "serviceTier").String()))
	if tier == "" {
		tier = strings.ToLower(strings.TrimSpace(x.Canonical.Get("ext.GatewayFacts.serviceTier").String()))
	}
	if tier != "" {
		if vertex {
			switch tier {
			case "flex", "priority":
				x.Wire.Header.Set(vertexRequestTypeHeader, "shared")
				x.Wire.Header.Set(vertexSharedRequestTypeHeader, tier)
			case "standard", "unspecified", "auto", "default":

			default:
				x.AuditLossy("serviceTier", fmt.Sprintf("Vertex AI does not support serviceTier %q; omitted", tier))
			}
		} else {
			switch tier {
			case "unspecified", "standard", "flex", "priority":
				if err := x.Wire.Set("serviceTier", tier); err != nil {
					return err
				}
			case "auto", "default":

			default:
				x.AuditLossy("serviceTier", fmt.Sprintf("Gemini Developer API does not support serviceTier %q; omitted", tier))
			}
		}
	}

	armor := endpointOption(x, vertex, "modelArmorConfig")
	if armor.Exists() {
		if !vertex {
			return &structure.UnsupportedError{
				Field:  "modelArmorConfig",
				Reason: "modelArmorConfig is only supported on Vertex AI",
			}
		}
		if err := x.Wire.SetRaw("modelArmorConfig", []byte(armor.Raw)); err != nil {
			return err
		}
	}
	if safety := endpointOption(x, vertex, "safetySettings"); safety.IsArray() {
		if vertex && armor.Exists() {
			x.AuditLossy("safetySettings", "Vertex AI forbids safetySettings when modelArmorConfig is set; safetySettings omitted")
		} else {
			filtered, err := filterSafetySettings(x, safety, vertex)
			if err != nil {
				return err
			}
			if len(filtered) > 0 {
				if err := x.Wire.Set("safetySettings", filtered); err != nil {
					return err
				}
			}
		}
	}

	if cc := endpointOption(x, vertex, "cachedContent"); cc.Type == gjson.String && cc.Str != "" {
		if vertex && !isVertexCachedContentName(cc.Str) {
			return &structure.UnsupportedError{
				Field:  "cachedContent",
				Reason: "Vertex AI cachedContent requires projects/{project}/locations/{location}/cachedContents/{id}",
			}
		}
		if !vertex && !isGeminiCachedContentName(cc.Str) {
			return &structure.UnsupportedError{
				Field:  "cachedContent",
				Reason: "Gemini Developer API cachedContent requires cachedContents/{id}",
			}
		}
		if err := x.Wire.Set("cachedContent", cc.Str); err != nil {
			return err
		}
	}

	if labels := endpointOption(x, vertex, "labels"); labels.IsObject() {
		cleaned := sanitizeLabels(x, labels, vertex)
		if len(cleaned) > 0 {
			if err := x.Wire.Set("labels", cleaned); err != nil {
				return err
			}
		}
	}

	if store := endpointOption(x, vertex, "store"); store.IsBool() {
		if vertex {
			x.AuditLossy("store", "Vertex AI GenerateContentRequest has no store field; omitted")
		} else if err := x.Wire.Set("store", store.Bool()); err != nil {
			return err
		}
	}
	if civic := endpointOption(x, vertex, "enableEnhancedCivicAnswers"); civic.IsBool() {
		if vertex {
			x.AuditLossy("generationConfig.enableEnhancedCivicAnswers", "Vertex AI GenerationConfig has no enableEnhancedCivicAnswers field; omitted")
		} else if err := x.Wire.Set("generationConfig.enableEnhancedCivicAnswers", civic.Bool()); err != nil {
			return err
		}
	}
	if outCfg := endpointOption(x, vertex, "outputConfig"); outCfg.IsObject() {
		if !vertex {
			x.AuditLossy("outputConfig", "Gemini Developer API GenerateContentRequest has no outputConfig field; omitted")
		} else if err := x.Wire.SetRaw("outputConfig", []byte(outCfg.Raw)); err != nil {
			return err
		}
	}
	if audioTS := endpointOption(x, vertex, "audioTimestamp"); audioTS.IsBool() {
		if !vertex {
			x.AuditLossy("generationConfig.audioTimestamp", "Gemini Developer API GenerationConfig has no audioTimestamp field; omitted")
		} else if err := x.Wire.Set("generationConfig.audioTimestamp", audioTS.Bool()); err != nil {
			return err
		}
	}
	if routingCfg := endpointOption(x, vertex, "routingConfig"); routingCfg.IsObject() {
		if !vertex {
			x.AuditLossy("generationConfig.routingConfig", "Gemini Developer API GenerationConfig has no routingConfig field; omitted")
		} else if err := x.Wire.SetRaw("generationConfig.routingConfig", []byte(routingCfg.Raw)); err != nil {
			return err
		}
	}
	if modelCfg := endpointOption(x, vertex, "modelConfig"); modelCfg.IsObject() {
		if !vertex {
			x.AuditLossy("generationConfig.modelConfig", "Gemini Developer API GenerationConfig has no modelConfig field; omitted")
		} else if err := x.Wire.SetRaw("generationConfig.modelConfig", []byte(modelCfg.Raw)); err != nil {
			return err
		}
	}
	if respMods := endpointOption(x, vertex, "responseModalities"); respMods.IsArray() && !x.Wire.Get("generationConfig.responseModalities").Exists() {
		if err := x.Wire.SetRaw("generationConfig.responseModalities", []byte(respMods.Raw)); err != nil {
			return err
		}
	}
	if !vertex && hasVideoResponseModality(x.Wire.Get("generationConfig.responseModalities")) {
		return &structure.UnsupportedError{
			Field:  "generationConfig.responseModalities",
			Reason: "VIDEO output modality is only supported on Vertex AI",
		}
	}
	return nil
}

func hasVideoResponseModality(arr gjson.Result) bool {
	if !arr.IsArray() {
		return false
	}
	for _, item := range arr.Array() {
		if strings.EqualFold(strings.TrimSpace(item.String()), "VIDEO") {
			return true
		}
	}
	return false
}

func filterSafetySettings(x *structure.Exchange, safety gjson.Result, vertex bool) ([]map[string]any, error) {
	var out []map[string]any
	for _, item := range safety.Array() {
		if !item.IsObject() {
			continue
		}
		cat := item.Get("category").String()
		thresh := item.Get("threshold").String()
		if cat == "" || thresh == "" {
			continue
		}
		if vertex && slices.Contains(geminiOnlySafetyCategories, cat) {
			x.AuditLossy("safetySettings.category", fmt.Sprintf("Vertex AI does not support legacy safety category %s; omitted", cat))
			continue
		}
		if !vertex && slices.Contains(vertexOnlySafetyCategories, cat) {
			x.AuditLossy("safetySettings.category", fmt.Sprintf("Gemini Developer API does not support Vertex image safety category %s; omitted", cat))
			continue
		}
		entry := map[string]any{"category": cat, "threshold": thresh}
		if method := item.Get("method").String(); method != "" {
			if vertex {
				entry["method"] = method
			} else {
				x.AuditLossy("safetySettings.method", "Gemini Developer API SafetySetting has no method field; omitted")
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

func sanitizeLabels(x *structure.Exchange, labels gjson.Result, vertex bool) map[string]string {
	out := map[string]string{}
	var keys []string
	labels.ForEach(func(k, v gjson.Result) bool {
		keys = append(keys, k.String())
		return true
	})
	slices.Sort(keys)
	dropped := 0
	for _, k := range keys {
		v := labels.Get(k).String()
		if vertex {
			if len(out) >= 64 || !validVertexLabelKey(k) || !validVertexLabelValue(v) {
				dropped++
				continue
			}
		}
		out[k] = v
	}
	if dropped > 0 {
		x.AuditLossy("labels", fmt.Sprintf("%d label entry/entries exceeded Vertex AI label constraints and were omitted", dropped))
	}
	return out
}

func trafficTypeToServiceTier(trafficType string) string {
	switch trafficType {
	case "ON_DEMAND":
		return "standard"
	case "ON_DEMAND_FLEX", "ON_DEMAND_OFFPEAK":
		return "flex"
	case "ON_DEMAND_PRIORITY":
		return "priority"
	case "PROVISIONED_THROUGHPUT":
		return "provisioned"
	default:
		return ""
	}
}

func FitsEndpoint(endpoint string, rawBody []byte) bool {
	if !gjson.ValidBytes(rawBody) {
		return true
	}
	normalized := CamelRequestKeys(rawBody)
	root := gjson.ParseBytes(normalized)
	vertex := IsVertexEndpoint(endpoint)
	if vertex || strings.HasSuffix(endpoint, "~v1") {
		for _, path := range discoveryOptions {
			if v := root.Get(path); v.Exists() && !discoveryOptionSupported(endpoint, path, v) {
				return false
			}
		}
		contents := append(root.Get("contents").Array(), root.Get("systemInstruction"))
		for _, c := range contents {
			for _, p := range c.Get("parts").Array() {
				if p.Get("audioTranscription").Exists() || p.Get("imageMetadata").Exists() {
					return false
				}
				if !vertex && displayName(p) != nil {
					return false
				}
				if vertex {
					for _, key := range []string{"audioMetadata", "documentMetadata", "spreadsheetMetadata", "videoMetadata.contentLayers"} {
						if p.Get(key).Exists() {
							return false
						}
					}
					for _, fp := range p.Get("functionResponse.parts").Array() {
						if len(mediaFields(fp)) > 0 {
							return false
						}
					}
				}
			}
		}
	}
	if vertex {
		return fitsVertexBody(root)
	}
	return fitsGeminiAPIBody(root)
}

func fitsVertexBody(root gjson.Result) bool {
	for _, forbidden := range []string{
		"model", "serviceTier", "service_tier", "store",
		"toolConfig.includeServerSideToolInvocations",
		"generationConfig.enableEnhancedCivicAnswers",
		"generationConfig._responseJsonSchema",
	} {
		if root.Get(forbidden).Exists() {
			return false
		}
	}
	if strings.EqualFold(root.Get("generationConfig.thinkingConfig.thinkingLevel").String(), "XHIGH") {
		return false
	}
	if cc := root.Get("cachedContent"); cc.Exists() && (cc.Type != gjson.String || !isVertexCachedContentName(cc.Str)) {
		return false
	}
	if (root.Get("modelArmorConfig").Exists() || root.Get("model_armor_config").Exists()) && root.Get("safetySettings").Exists() {
		return false
	}
	for _, s := range root.Get("safetySettings").Array() {
		if slices.Contains(geminiOnlySafetyCategories, s.Get("category").String()) {
			return false
		}
	}
	if labels := root.Get("labels"); labels.IsObject() {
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
	for _, t := range root.Get("tools").Array() {
		if t.Get("fileSearch").Exists() || t.Get("mcpServers").Exists() || t.Get("googleSearch.timeRangeFilter").Exists() {
			return false
		}
	}
	prevRole := ""
	for _, c := range root.Get("contents").Array() {
		role := c.Get("role").String()
		if role != "user" && role != "model" || role == prevRole {
			return false
		}
		prevRole = role
		for _, p := range c.Get("parts").Array() {
			if p.Get("toolCall").Exists() || p.Get("toolResponse").Exists() || p.Get("partMetadata").Exists() ||
				p.Get("functionResponse.willContinue").Exists() {
				return false
			}
			if fd := p.Get("fileData"); fd.Exists() {
				mt := fd.Get("mimeType").String()
				uri := fd.Get("fileUri").String()
				if mt == "" || strings.HasSuffix(mt, "/*") || isGeminiFilesURI(uri) {
					return false
				}
			}
		}
	}
	return true
}

func fitsGeminiAPIBody(root gjson.Result) bool {
	for _, forbidden := range []string{
		"modelArmorConfig", "model_armor_config",
		"outputConfig", "output_config",
		"generationConfig.audioTimestamp", "generationConfig.audio_timestamp",
		"generationConfig.routingConfig", "generationConfig.routing_config",
		"generationConfig.modelConfig", "generationConfig.model_config",
		"generationConfig.imageConfig.personGeneration", "generationConfig.imageConfig.person_generation",
		"generationConfig.imageConfig.prominentPeople", "generationConfig.imageConfig.prominent_people",
		"generationConfig.imageConfig.imageOutputOptions", "generationConfig.imageConfig.image_output_options",
		"generationConfig.imageConfig.outputMimeType", "generationConfig.imageConfig.output_mime_type",
		"generationConfig.imageConfig.outputCompressionQuality", "generationConfig.imageConfig.output_compression_quality",
		"toolConfig.functionCallingConfig.streamFunctionCallArguments",
		"toolConfig.functionCallingConfig.stream_function_call_arguments",
	} {
		if root.Get(forbidden).Exists() {
			return false
		}
	}
	if cc := root.Get("cachedContent"); cc.Exists() && (cc.Type != gjson.String || !isGeminiCachedContentName(cc.Str)) {
		return false
	}
	for _, modPath := range []string{
		"generationConfig.responseModalities", "generationConfig.response_modalities",
		"generation_config.responseModalities", "generation_config.response_modalities",
	} {
		if hasVideoResponseModality(root.Get(modPath)) {
			return false
		}
	}
	for _, s := range root.Get("safetySettings").Array() {
		if s.Get("method").Exists() || slices.Contains(vertexOnlySafetyCategories, s.Get("category").String()) {
			return false
		}
	}
	for _, t := range root.Get("tools").Array() {
		if t.Get("retrieval").Exists() || t.Get("enterpriseWebSearch").Exists() || t.Get("enterprise_web_search").Exists() ||
			t.Get("parallelAiSearch").Exists() || t.Get("parallel_ai_search").Exists() ||
			t.Get("exaAiSearch").Exists() || t.Get("exa_ai_search").Exists() ||
			t.Get("googleSearch.excludeDomains").Exists() || t.Get("googleSearch.exclude_domains").Exists() ||
			t.Get("googleSearch.blockingConfidence").Exists() || t.Get("googleSearch.blocking_confidence").Exists() ||
			t.Get("googleMaps.groundingTypes").Exists() || t.Get("googleMaps.grounding_types").Exists() {
			return false
		}
	}
	for _, c := range root.Get("contents").Array() {
		for _, p := range c.Get("parts").Array() {
			if p.Get("functionCall.partialArgs").Exists() || p.Get("functionCall.partial_args").Exists() ||
				p.Get("functionCall.willContinue").Exists() || p.Get("functionCall.will_continue").Exists() {
				return false
			}
			if uri := p.Get("fileData.fileUri").String(); strings.HasPrefix(strings.TrimSpace(uri), "gs://") {
				return false
			}
		}
	}
	return true
}
