// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"encoding/base64"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	googleDiscoveryBeta    = "spec/.cache/vendor/google/41220c563ee6fb4a14da5c80b514375f19b8fe4211fd2614781a2d20ab290616/discovery.json (generativelanguage v1beta, revision 20261209) "
	googleDiscoveryV1      = "spec/.cache/vendor/google_v1/86746d1d4bc86af758eb6aaf970bae0c8c3a1c9cc585e2f09105baa8bb169851/discovery.json (generativelanguage v1, revision 20261209) "
	googleDiscoveryBoth    = googleDiscoveryBeta + "与 " + googleDiscoveryV1
	googleInteractionsBeta = "https://ai.google.dev/static/api/interactions.openapi.json (Interactions API v1beta OpenAPI) "
	googleInteractionsV1   = "spec/.cache/vendor/google_interactions_v1/4f6a13e867ee447407099b01e2b03eb338553a89069e448b5f749727ba7127c2/interactions-v1.openapi.json (Interactions API v1 OpenAPI) "
	googleInteractionsBoth = googleInteractionsBeta + "与 " + googleInteractionsV1
	googleSDKChats         = "google.golang.org/genai@v1.75.0/chats.go:54-76 (validateContent)"
	googleSDKTypes         = "google.golang.org/genai@v1.75.0/types.go"
	googleThoughtSigGuide  = "https://ai.google.dev/gemini-api/docs/thought-signatures (generateContent 版本: https://aistudio.google.com/docs/thought-signatures.md?generate-content=true)"
	googleThinkingGuide    = "https://ai.google.dev/gemini-api/docs/thinking (generateContent 版本: https://aistudio.google.com/docs/thinking.md?generate-content=true)"
	googleFunctionGuide    = "https://ai.google.dev/gemini-api/docs/function-calling (generateContent 版本: https://aistudio.google.com/docs/function-calling.md?generate-content=true)"
	googleInteractionsDoc  = "https://ai.google.dev/gemini-api/docs/interactions#data-storage-retention"
)

var (
	googleGCAll     = []string{GeminiGenerateContent, GeminiGenerateContentV1, GeminiCountTokens, GeminiCountTokensV1}
	googleGCBeta    = []string{GeminiGenerateContent, GeminiCountTokens}
	googleGCV1      = []string{GeminiGenerateContentV1, GeminiCountTokensV1}
	googleGCOnly    = []string{GeminiGenerateContent, GeminiGenerateContentV1}
	googleCountOnly = []string{GeminiCountTokens, GeminiCountTokensV1}
	googleIxAll     = []string{GeminiInteractions, GeminiInteractionsV1}
	googleIxBeta    = []string{GeminiInteractions}
	googleIxV1      = []string{GeminiInteractionsV1}
)

func googleExamples(bodies []string) []Example {
	out := make([]Example, 0, len(bodies))
	for _, b := range bodies {
		out = append(out, Example{Body: b})
	}
	return out
}

func googleRule(id, source, quote string, endpoints []string, check func(Request) error, valid, invalid []string) Rule {
	return Rule{ID: id, Source: source, Quote: quote, Endpoints: endpoints, Check: check, Valid: googleExamples(valid), Invalid: googleExamples(invalid)}
}

func googleGCRule(id, source, quote string, endpoints []string, check func(root gjson.Result, req Request) error, valid, invalid []string) Rule {
	return googleRule(id, source, quote, endpoints, func(req Request) error {
		for _, root := range googleGCRoots(req) {
			if err := check(root, req); err != nil {
				return err
			}
		}
		return nil
	}, valid, invalid)
}

func googleGCRoots(req Request) []gjson.Result {
	roots := []gjson.Result{req.Body}
	if req.Endpoint == GeminiCountTokens || req.Endpoint == GeminiCountTokensV1 {
		if g := googleField(req.Body, "generateContentRequest"); g.IsObject() {
			roots = append(roots, g)
		}
	}
	return roots
}

func googleSnake(name string) string {
	var b strings.Builder
	for i, r := range name {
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

func googleCamel(name string) string {
	if strings.HasPrefix(name, "_") || !strings.Contains(name, "_") {
		return name
	}
	var b strings.Builder
	upper := false
	for _, r := range name {
		switch {
		case r == '_':
			upper = true
		case upper && r >= 'a' && r <= 'z':
			b.WriteRune(r - ('a' - 'A'))
			upper = false
		default:
			b.WriteRune(r)
			upper = false
		}
	}
	return b.String()
}

func googleField(obj gjson.Result, name string) gjson.Result {
	if !obj.IsObject() {
		return gjson.Result{}
	}
	if v := obj.Get(name); v.Exists() {
		return v
	}
	if snake := googleSnake(name); snake != name {
		return obj.Get(snake)
	}
	return gjson.Result{}
}

func googlePath(obj gjson.Result, names ...string) gjson.Result {
	for _, n := range names {
		obj = googleField(obj, n)
	}
	return obj
}

func googleSet(v gjson.Result) bool {
	return v.Exists() && v.Type != gjson.Null
}

func googleArray(v gjson.Result) []gjson.Result {
	if !v.IsArray() {
		return nil
	}
	return v.Array()
}

func googleContents(root gjson.Result) []gjson.Result {
	return googleArray(googleField(root, "contents"))
}

func googleEachPart(root gjson.Result, system bool, fn func(path string, part gjson.Result) error) error {
	for i, c := range googleContents(root) {
		for j, p := range googleArray(googleField(c, "parts")) {
			if err := fn(fmt.Sprintf("contents[%d].parts[%d]", i, j), p); err != nil {
				return err
			}
		}
	}
	if system {
		for j, p := range googleArray(googlePath(root, "systemInstruction", "parts")) {
			if err := fn(fmt.Sprintf("systemInstruction.parts[%d]", j), p); err != nil {
				return err
			}
		}
	}
	return nil
}

func googleEachDeclaration(root gjson.Result, fn func(path string, fd gjson.Result) error) error {
	for i, t := range googleArray(googleField(root, "tools")) {
		for j, fd := range googleArray(googleField(t, "functionDeclarations")) {
			if err := fn(fmt.Sprintf("tools[%d].functionDeclarations[%d]", i, j), fd); err != nil {
				return err
			}
		}
	}
	return nil
}

var googleModelInPath = regexp.MustCompile(`models/([^/:?]+)`)

func googleModel(req Request, root gjson.Result) string {
	if m := googleModelInPath.FindStringSubmatch(req.Path); m != nil {
		return strings.ToLower(m[1])
	}
	for _, v := range []gjson.Result{googleField(root, "model"), googleField(req.Body, "model")} {
		if v.Type == gjson.String && v.Str != "" {
			return strings.ToLower(strings.TrimPrefix(v.Str, "models/"))
		}
	}
	return ""
}

func googleBase64(s string) bool {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if _, err := enc.DecodeString(s); err == nil {
			return true
		}
	}
	return false
}

func googleInt32(v gjson.Result) bool {
	return v.Type == gjson.Number && v.Num == math.Trunc(v.Num) && v.Num >= math.MinInt32 && v.Num <= math.MaxInt32
}

func googleEnum(path string, v gjson.Result, values []string) error {
	if !googleSet(v) {
		return nil
	}
	if v.Type != gjson.String || !slices.Contains(values, v.Str) {
		return fmt.Errorf("%s = %s, want one of %v", path, v.Raw, values)
	}
	return nil
}

var googleMIMEPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]*/[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]*(\s*;.*)?$`)

var googleDataFields = []string{"text", "inlineData", "functionCall", "functionResponse", "fileData", "executableCode", "codeExecutionResult", "toolCall", "toolResponse"}

var googleFunctionNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.:-]{0,127}$`)

var (
	googleLabelKeyPattern   = regexp.MustCompile(`^[\p{Ll}\p{Lo}][\p{Ll}\p{Lo}\p{N}_-]{0,62}$`)
	googleLabelValuePattern = regexp.MustCompile(`^[\p{Ll}\p{Lo}\p{N}_-]{0,63}$`)
)

func googleLabels(labels gjson.Result) error {
	if !labels.IsObject() {
		return nil
	}
	var err error
	labels.ForEach(func(k, v gjson.Result) bool {
		switch {
		case !googleLabelKeyPattern.MatchString(k.String()):
			err = fmt.Errorf("labels key %q does not follow the label requirements", k.String())
		case v.Type != gjson.String || !googleLabelValuePattern.MatchString(v.Str):
			err = fmt.Errorf("labels[%q] = %s does not follow the label requirements", k.String(), v.Raw)
		}
		return err == nil
	})
	return err
}

var (
	googleSchemaFields = strings.Fields("anyOf default description enum example format items maxItems maxLength maxProperties maximum minItems minLength minProperties minimum nullable pattern properties propertyOrdering required title type")
	googleSchemaTypes  = []string{"TYPE_UNSPECIFIED", "STRING", "NUMBER", "INTEGER", "BOOLEAN", "ARRAY", "OBJECT", "NULL"}
)

func googleSchemaSubset(path string, s gjson.Result) error {
	if !s.IsObject() {
		return fmt.Errorf("%s must be a Schema object", path)
	}
	var err error
	s.ForEach(func(k, _ gjson.Result) bool {
		if !slices.Contains(googleSchemaFields, googleCamel(k.String())) {
			err = fmt.Errorf("%s.%s is not a Schema field", path, k.String())
		}
		return err == nil
	})
	if err != nil {
		return err
	}
	anyOf := googleField(s, "anyOf")
	if t := googleField(s, "type"); googleSet(t) {
		if t.Type != gjson.String || !slices.Contains(googleSchemaTypes, strings.ToUpper(t.Str)) {
			return fmt.Errorf("%s.type = %s is not a Schema type", path, t.Raw)
		}
	} else if !anyOf.IsArray() {
		return fmt.Errorf("%s.type is required", path)
	}
	if props := googleField(s, "properties"); props.IsObject() {
		props.ForEach(func(k, v gjson.Result) bool {
			err = googleSchemaSubset(path+".properties."+k.String(), v)
			return err == nil
		})
		if err != nil {
			return err
		}
	}
	if items := googleField(s, "items"); googleSet(items) {
		if err := googleSchemaSubset(path+".items", items); err != nil {
			return err
		}
	}
	for i, sub := range googleArray(anyOf) {
		if err := googleSchemaSubset(fmt.Sprintf("%s.anyOf[%d]", path, i), sub); err != nil {
			return err
		}
	}
	return nil
}

var googleJSONSchemaKeywords = strings.Fields("$id $defs $ref $anchor type format title description enum items prefixItems minItems maxItems minimum maximum anyOf oneOf properties additionalProperties required propertyOrdering")

func googleJSONSchemaSupported(path string, s gjson.Result) error {
	if !s.IsObject() {
		return nil
	}
	hasRef := false
	s.ForEach(func(k, _ gjson.Result) bool {
		hasRef = hasRef || k.String() == "$ref"
		return true
	})
	var err error
	s.ForEach(func(k, v gjson.Result) bool {
		name := k.String()
		switch {
		case !slices.Contains(googleJSONSchemaKeywords, name):
			err = fmt.Errorf("%s.%s is not a supported JSON Schema property", path, name)
		case hasRef && !strings.HasPrefix(name, "$"):
			err = fmt.Errorf("%s sets %s next to $ref", path, name)
		}
		if err != nil {
			return false
		}
		switch name {
		case "properties", "$defs":
			if v.IsObject() {
				v.ForEach(func(pk, pv gjson.Result) bool {
					err = googleJSONSchemaSupported(path+"."+name+"."+pk.String(), pv)
					return err == nil
				})
			}
		case "items", "additionalProperties":
			err = googleJSONSchemaSupported(path+"."+name, v)
		case "prefixItems", "anyOf", "oneOf":
			for i, sub := range googleArray(v) {
				if err = googleJSONSchemaSupported(fmt.Sprintf("%s.%s[%d]", path, name, i), sub); err != nil {
					break
				}
			}
		}
		return err == nil
	})
	return err
}

var googleGCChildren = map[string]map[string]string{
	"CountTokensRequest":     {"contents": "[]Content", "generateContentRequest": "GenerateContentRequest"},
	"GenerateContentRequest": {"contents": "[]Content", "systemInstruction": "Content", "tools": "[]Tool", "toolConfig": "ToolConfig", "generationConfig": "GenerationConfig", "safetySettings": "[]SafetySetting"},
	"Content":                {"parts": "[]Part"},
	"Part":                   {"inlineData": "Blob", "fileData": "FileData", "functionCall": "FunctionCall", "functionResponse": "FunctionResponse", "imageMetadata": "ImageMetadata", "videoMetadata": "VideoMetadata"},
	"Tool":                   {"functionDeclarations": "[]FunctionDeclaration"},
	"ToolConfig":             {"functionCallingConfig": "FunctionCallingConfig"},
	"GenerationConfig":       {"thinkingConfig": "ThinkingConfig"},
}

var (
	googleGCFieldsBeta = map[string]string{
		"CountTokensRequest":     "contents generateContentRequest",
		"GenerateContentRequest": "cacheControl cachedContent contents continuationToken generationConfig labels model safetySettings serviceTier store systemInstruction toolConfig tools",
		"Content":                "parts role",
		"Part":                   "audioMetadata audioTranscription codeExecutionResult documentMetadata executableCode fileData functionCall functionResponse imageMetadata inlineData mediaProcessing mediaResolution partMetadata speechMetadata spreadsheetMetadata text thought thoughtSignature toolCall toolResponse videoMetadata",
		"ImageMetadata":          "referenceType",
		"Blob":                   "data displayName mimeType",
		"FileData":               "displayName fileUri mimeType",
		"FunctionCall":           "args id name",
		"FunctionResponse":       "id name parts response scheduling willContinue",
		"Tool":                   "codeExecution computerUse fileSearch functionDeclarations googleMaps googleSearch googleSearchRetrieval mcpServers urlContext",
		"FunctionDeclaration":    "behavior description name parameters parametersJsonSchema response responseJsonSchema",
		"ToolConfig":             "functionCallingConfig includeServerSideToolInvocations retrievalConfig",
		"FunctionCallingConfig":  "allowedFunctionNames mode",
		"GenerationConfig":       "_responseJsonSchema audioTranscriptionConfig candidateCount enableAffectiveDialog enableEnhancedCivicAnswers frequencyPenalty imageConfig logprobs maxOutputTokens mediaResolution presencePenalty responseFormat responseJsonSchema responseLogprobs responseMimeType responseModalities responseSchema seed speechConfig stopSequences temperature thinkingConfig topK topP translationConfig",
		"ThinkingConfig":         "includeThoughts thinkingBudget thinkingLevel",
		"SafetySetting":          "category threshold",
		"VideoMetadata":          "contentLayers endOffset fps startOffset",
	}
	googleGCFieldsV1 = map[string]string{
		"CountTokensRequest":     "contents generateContentRequest",
		"GenerateContentRequest": "cacheControl contents continuationToken generationConfig model safetySettings serviceTier store systemInstruction toolConfig tools",
		"Content":                "parts role",
		"Part":                   "audioMetadata codeExecutionResult documentMetadata executableCode fileData functionCall functionResponse inlineData mediaProcessing mediaResolution partMetadata spreadsheetMetadata text thought thoughtSignature toolCall toolResponse videoMetadata",
		"Blob":                   "data mimeType",
		"FileData":               "fileUri mimeType",
		"FunctionCall":           "args id name",
		"FunctionResponse":       "id name parts response",
		"Tool":                   "codeExecution computerUse fileSearch functionDeclarations googleMaps googleSearch googleSearchRetrieval mcpServers urlContext",
		"FunctionDeclaration":    "description name parameters parametersJsonSchema response responseJsonSchema",
		"ToolConfig":             "functionCallingConfig includeServerSideToolInvocations retrievalConfig",
		"FunctionCallingConfig":  "allowedFunctionNames mode",
		"GenerationConfig":       "_responseJsonSchema candidateCount enableEnhancedCivicAnswers frequencyPenalty imageConfig logprobs maxOutputTokens mediaResolution presencePenalty responseFormat responseJsonSchema responseLogprobs responseMimeType responseModalities responseSchema seed stopSequences temperature thinkingConfig topK topP",
		"ThinkingConfig":         "includeThoughts thinkingBudget thinkingLevel",
		"SafetySetting":          "category threshold",
		"VideoMetadata":          "contentLayers endOffset fps startOffset",
	}
)

func googleKnownFields(fields map[string]string, schema, path string, v gjson.Result) error {
	if !v.IsObject() {
		return nil
	}
	known := strings.Fields(fields[schema])
	var err error
	v.ForEach(func(k, child gjson.Result) bool {
		name := googleCamel(k.String())
		p := name
		if path != "" {
			p = path + "." + name
		}
		if !slices.Contains(known, name) {
			err = fmt.Errorf("%s is not a field of %s", p, schema)
			return false
		}
		next := googleGCChildren[schema][name]
		switch {
		case next == "":
		case strings.HasPrefix(next, "[]"):
			for i, item := range googleArray(child) {
				if err = googleKnownFields(fields, next[2:], fmt.Sprintf("%s[%d]", p, i), item); err != nil {
					break
				}
			}
		default:
			err = googleKnownFields(fields, next, p, child)
		}
		return err == nil
	})
	return err
}

func googleGCRootSchema(endpoint string) string {
	if endpoint == GeminiCountTokens || endpoint == GeminiCountTokensV1 {
		return "CountTokensRequest"
	}
	return "GenerateContentRequest"
}

var (
	googleIxStepRequired = map[string][]string{
		"code_execution_call":    {"arguments", "id"},
		"code_execution_result":  {"call_id", "result"},
		"file_search_call":       {"id"},
		"file_search_result":     {"call_id"},
		"function_call":          {"arguments", "id", "name"},
		"function_result":        {"call_id", "result"},
		"google_maps_call":       {"id"},
		"google_maps_result":     {"call_id", "result"},
		"google_search_call":     {"arguments", "id"},
		"google_search_result":   {"call_id", "result"},
		"mcp_server_tool_call":   {"arguments", "id", "name", "server_name"},
		"mcp_server_tool_result": {"call_id", "result"},
		"model_output":           nil,
		"processing_call":        {"id"},
		"processing_result":      {"call_id"},
		"thought":                nil,
		"url_context_call":       {"arguments", "id"},
		"url_context_result":     {"call_id", "result"},
		"user_input":             nil,
	}
	googleIxContentTypes = []string{"text", "image", "audio", "document", "video"}
)

func googleIxIsStep(typ string) bool {
	_, ok := googleIxStepRequired[typ]
	return ok
}

func googleIxIsContent(typ string) bool {
	return slices.Contains(googleIxContentTypes, typ)
}

func googleIxSteps(body gjson.Result, fn func(path string, step gjson.Result) error) error {
	for i, it := range googleArray(body.Get("input")) {
		if googleIxIsStep(it.Get("type").String()) {
			if err := fn(fmt.Sprintf("input[%d]", i), it); err != nil {
				return err
			}
		}
	}
	return nil
}

func googleIxContents(body gjson.Result, fn func(path string, block gjson.Result) error) error {
	input := body.Get("input")
	if input.IsObject() {
		return fn("input", input)
	}
	for i, it := range googleArray(input) {
		typ := it.Get("type").String()
		key := ""
		switch typ {
		case "user_input", "model_output":
			key = "content"
		case "thought":
			key = "summary"
		case "function_result":
			key = "result"
		default:
			if googleIxIsContent(typ) {
				if err := fn(fmt.Sprintf("input[%d]", i), it); err != nil {
					return err
				}
			}
			continue
		}
		for j, b := range googleArray(it.Get(key)) {
			if err := fn(fmt.Sprintf("input[%d].%s[%d]", i, key, j), b); err != nil {
				return err
			}
		}
	}
	return nil
}

func googleIxClosed(path string, obj gjson.Result, allowed []string) error {
	if !obj.IsObject() {
		return nil
	}
	var err error
	obj.ForEach(func(k, _ gjson.Result) bool {
		if !slices.Contains(allowed, k.String()) {
			name := k.String()
			if path != "" {
				name = path + "." + name
			}
			err = fmt.Errorf("%s is not a request field of this API version", name)
		}
		return err == nil
	})
	return err
}

var (
	googleIxTopV1      = strings.Fields("model agent agent_config input generation_config system_instruction tools response_format previous_interaction_id service_tier safety_settings stream store background continuation_token")
	googleIxTopBeta    = append(slices.Clone(googleIxTopV1), "response_modalities", "response_mime_type", "environment", "webhook_config", "labels")
	googleIxConfigV1   = strings.Fields("seed stop_sequences tool_choice thinking_level thinking_summaries max_output_tokens video_config")
	googleIxConfigBeta = append(slices.Clone(googleIxConfigV1), "temperature", "top_p", "image_config", "transcription_config", "structured_speech_config")
)

var googleIxToolFields = map[string]string{
	"code_execution": "type",
	"computer_use":   "type environment excluded_predefined_functions enable_prompt_injection_detection disabled_safety_policies",
	"file_search":    "type file_search_store_names top_k metadata_filter",
	"function":       "type name description parameters",
	"google_maps":    "type enable_widget latitude longitude",
	"google_search":  "type search_types",
	"mcp_server":     "type name url headers allowed_tools",
	"url_context":    "type",
}

var (
	googleIxImageMIME     = strings.Fields("image/png image/jpeg image/webp image/heic image/heif image/gif image/bmp image/tiff")
	googleIxAudioMIME     = strings.Fields("audio/wav audio/mp3 audio/aiff audio/aac audio/ogg audio/flac audio/mpeg audio/m4a audio/l16 audio/opus audio/alaw audio/mulaw audio/webm")
	googleIxVideoMIMEBeta = strings.Fields("video/mp4 video/mpeg video/mpg video/mov video/avi video/x-flv video/webm video/wmv video/3gpp")
	googleIxVideoMIMEV1   = append(slices.Clone(googleIxVideoMIMEBeta), "video/jpeg2000")
	googleIxDocMIMEV1     = append(strings.Fields("application/pdf text/csv"),
		"application/vnd.openxmlformats-officedocument.presentationml.presentation", "application/vnd.ms-powerpoint",
		"application/vnd.oasis.opendocument.presentation", "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/msword", "application/vnd.openxmlformats-officedocument.wordprocessingml.template",
		"application/vnd.oasis.opendocument.text", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.ms-excel", "application/vnd.oasis.opendocument.spreadsheet")
	googleIxDocMIMEBeta = slices.Clone(googleIxDocMIMEV1)
)

func googleIxContentMIME(body gjson.Result, doc, video []string) error {
	byType := map[string][]string{"image": googleIxImageMIME, "audio": googleIxAudioMIME, "document": doc, "video": video}
	return googleIxContents(body, func(path string, b gjson.Result) error {
		values, ok := byType[b.Get("type").String()]
		if !ok {
			return nil
		}
		return googleEnum(path+".mime_type", b.Get("mime_type"), values)
	})
}
