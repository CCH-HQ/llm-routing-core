// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const (
	googleVertexDiscoveryBeta = "aiplatform.googleapis.com/$discovery/rest?version=v1beta1 (Vertex AI PredictionService v1beta1) "
	googleVertexInferenceDoc  = "https://cloud.google.com/vertex-ai/generative-ai/docs/model-reference/inference"
	googleVertexCountDoc      = "https://cloud.google.com/vertex-ai/generative-ai/docs/model-reference/count-tokens"
	googleVertexPaygoDoc      = "https://cloud.google.com/vertex-ai/generative-ai/docs/provisioned-throughput/flex-paygo"
	googleGenAIPythonSDK      = "googleapis/python-genai google/genai/models.py"
)

var (
	googleVertexGCOnly    = []string{GeminiGenerateContentVertex}
	googleVertexCountOnly = []string{GeminiCountTokensVertex}
	googleVertexAll       = []string{GeminiGenerateContentVertex, GeminiCountTokensVertex}
)

var googleVertexGCFields = map[string]string{
	"CountTokensRequest":     "contents generationConfig instances model systemInstruction tools",
	"GenerateContentRequest": "cachedContent contents generationConfig labels modelArmorConfig outputConfig safetySettings systemInstruction toolConfig tools",
	"Content":                "parts role",
	"Part":                   "codeExecutionResult executableCode fileData functionCall functionResponse inlineData mediaProcessing mediaResolution text thought thoughtSignature videoMetadata",
	"Blob":                   "data displayName mimeType",
	"FileData":               "displayName fileUri mimeType",
	"FunctionCall":           "args id name partialArgs willContinue",
	"FunctionResponse":       "id name parts response scheduling",
	"Tool":                   "codeExecution computerUse enterpriseWebSearch exaAiSearch functionDeclarations googleMaps googleSearch googleSearchRetrieval parallelAiSearch retrieval urlContext",
	"FunctionDeclaration":    "behavior description name parameters parametersJsonSchema response responseJsonSchema",
	"ToolConfig":             "functionCallingConfig retrievalConfig",
	"FunctionCallingConfig":  "allowedFunctionNames mode streamFunctionCallArguments",
	"GenerationConfig":       "audioTimestamp candidateCount enableAffectiveDialog frequencyPenalty imageConfig logprobs maxOutputTokens mediaResolution modelConfig presencePenalty responseFormat responseJsonSchema responseLogprobs responseMimeType responseModalities responseSchema routingConfig seed speechConfig stopSequences temperature thinkingConfig topK topP",
	"ThinkingConfig":         "includeThoughts thinkingBudget thinkingLevel",
	"SafetySetting":          "category method threshold",
	"VideoMetadata":          "endOffset fps startOffset",
}

func googleVertexRules() []Rule {
	vertexSafetyCategories := []string{
		"HARM_CATEGORY_UNSPECIFIED",
		"HARM_CATEGORY_HATE_SPEECH",
		"HARM_CATEGORY_DANGEROUS_CONTENT",
		"HARM_CATEGORY_HARASSMENT",
		"HARM_CATEGORY_SEXUALLY_EXPLICIT",
		"HARM_CATEGORY_CIVIC_INTEGRITY",
		"HARM_CATEGORY_JAILBREAK",
		"HARM_CATEGORY_IMAGE_HATE",
		"HARM_CATEGORY_IMAGE_DANGEROUS_CONTENT",
		"HARM_CATEGORY_IMAGE_HARASSMENT",
		"HARM_CATEGORY_IMAGE_SEXUALLY_EXPLICIT",
	}
	safetyThresholds := []string{
		"HARM_BLOCK_THRESHOLD_UNSPECIFIED", "BLOCK_LOW_AND_ABOVE", "BLOCK_MEDIUM_AND_ABOVE", "BLOCK_ONLY_HIGH", "BLOCK_NONE", "OFF",
	}
	safetyMethods := []string{"HARM_BLOCK_METHOD_UNSPECIFIED", "SEVERITY", "PROBABILITY"}

	return []Rule{

		googleRule("google.vertex.known_fields",
			googleVertexDiscoveryBeta+"#/schemas/GoogleCloudAiplatformV1beta1GenerateContentRequest/properties 与 CountTokensRequest/properties",
			"GenerateContentRequest has no model, store, or serviceTier; Part has no toolCall, toolResponse, or partMetadata; Tool has no fileSearch or mcpServers; ToolConfig has no includeServerSideToolInvocations.",
			googleVertexAll,
			func(req Request) error {
				schema := "GenerateContentRequest"
				if req.Endpoint == GeminiCountTokensVertex {
					schema = "CountTokensRequest"
				}
				return googleKnownFields(googleVertexGCFields, schema, "", req.Body)
			},
			[]string{`{"contents":[{"role":"user","parts":[{"text":"describe the brass lamp"}]}]}`},
			[]string{
				`{"model":"models/gemini-2.5-pro","contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
				`{"store":true,"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
				`{"serviceTier":"flex","contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
				`{"contents":[{"role":"user","parts":[{"text":"lamp"}]}],"toolConfig":{"includeServerSideToolInvocations":true}}`,
				`{"contents":[{"role":"user","parts":[{"text":"lamp"}]}],"tools":[{"fileSearch":{}}]}`,
				`{"contents":[{"role":"model","parts":[{"toolCall":{"toolType":"GOOGLE_SEARCH_WEB","id":"s1"}}]}]}`,
			}),

		googleGCRule("google.generate_content.no_vertex_only_fields",
			googleGenAIPythonSDK+" (_GenerateContentConfig_to_mldev, _Tool_to_mldev, _SafetySetting_to_mldev)",
			"modelArmorConfig, outputConfig, safetySettings[].method, generationConfig.audioTimestamp, generationConfig.routingConfig, streamFunctionCallArguments, tools[].retrieval, tools[].enterpriseWebSearch, and gs:// fileData.fileUri are not supported in Gemini Developer API.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				for _, f := range []string{"modelArmorConfig", "outputConfig"} {
					if googleSet(googleField(root, f)) {
						return fmt.Errorf("%s is Vertex-only and cannot be sent to Gemini Developer API", f)
					}
				}
				gc := googleField(root, "generationConfig")
				for _, f := range []string{"audioTimestamp", "routingConfig", "modelConfig"} {
					if googleSet(googleField(gc, f)) {
						return fmt.Errorf("generationConfig.%s is Vertex-only", f)
					}
				}
				if ic := googleField(gc, "imageConfig"); ic.IsObject() {
					for _, f := range []string{"personGeneration", "prominentPeople", "outputMimeType", "outputCompressionQuality", "imageOutputOptions"} {
						if googleSet(googleField(ic, f)) {
							return fmt.Errorf("generationConfig.imageConfig.%s is Vertex-only", f)
						}
					}
				}
				if googleSet(googlePath(root, "toolConfig", "functionCallingConfig", "streamFunctionCallArguments")) {
					return errors.New("toolConfig.functionCallingConfig.streamFunctionCallArguments is Vertex-only")
				}
				for i, s := range googleArray(googleField(root, "safetySettings")) {
					if googleSet(googleField(s, "method")) {
						return fmt.Errorf("safetySettings[%d].method is Vertex-only", i)
					}
				}
				for i, t := range googleArray(googleField(root, "tools")) {
					for _, k := range []string{"retrieval", "enterpriseWebSearch", "parallelAiSearch", "exaAiSearch"} {
						if googleSet(googleField(t, k)) {
							return fmt.Errorf("tools[%d].%s is Vertex-only", i, k)
						}
					}
				}
				for i, c := range googleContents(root) {
					for j, p := range googleArray(googleField(c, "parts")) {
						uri := googlePath(p, "fileData", "fileUri").String()
						if strings.HasPrefix(strings.TrimSpace(uri), "gs://") {
							return fmt.Errorf("contents[%d].parts[%d].fileData.fileUri = %q uses gs:// on Gemini Developer API", i, j, uri)
						}
					}
				}
				return nil
			},
			[]string{`{"contents":[{"role":"user","parts":[{"text":"warm porcelain teapot"}]}]}`},
			[]string{
				`{"modelArmorConfig":{"promptTemplateName":"projects/p/locations/us/templates/t"},"contents":[{"role":"user","parts":[{"text":"teapot"}]}]}`,
				`{"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH","method":"PROBABILITY"}],"contents":[{"role":"user","parts":[{"text":"teapot"}]}]}`,
				`{"tools":[{"enterpriseWebSearch":{}}],"contents":[{"role":"user","parts":[{"text":"teapot"}]}]}`,
				`{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"image/png","fileUri":"gs://bucket/teapot.png"}}]}]}`,
			}),

		googleRule("google.vertex.contents_required",
			googleVertexDiscoveryBeta+"#/schemas/GoogleCloudAiplatformV1beta1GenerateContentRequest/properties/contents/description",
			"Required. The content of the current conversation with the model.",
			googleVertexGCOnly,
			func(req Request) error {
				if len(googleContents(req.Body)) == 0 {
					return errors.New("contents is missing or empty")
				}
				return nil
			},
			[]string{`{"contents":[{"role":"user","parts":[{"text":"describe the brass lamp"}]}]}`},
			[]string{`{"generationConfig":{"temperature":0.4}}`, `{"contents":[]}`}),

		googleRule("google.vertex.content_role_required",
			googleVertexCountDoc+" 与 "+googleVertexInferenceDoc,
			"The role in a conversation associated with the content. Specifying a role is required even in singleturn use cases. Must be either 'user' or 'model'.",
			googleVertexAll,
			func(req Request) error {
				for i, c := range googleContents(req.Body) {
					r := googleField(c, "role")
					if r.Type != gjson.String || (r.Str != "user" && r.Str != "model") {
						return fmt.Errorf("contents[%d].role = %q, Vertex AI requires 'user' or 'model' on every Content", i, r.String())
					}
				}
				return nil
			},
			[]string{`{"contents":[{"role":"user","parts":[{"text":"single turn with explicit role"}]}]}`},
			[]string{
				`{"contents":[{"parts":[{"text":"missing role on Vertex"}]}]}`,
				`{"contents":[{"role":"","parts":[{"text":"blank role on Vertex"}]}]}`,
				`{"contents":[{"role":"assistant","parts":[{"text":"wrong role name"}]}]}`,
			}),

		googleRule("google.vertex.turn_alternation_and_parts",
			googleVertexInferenceDoc+" 与 "+googleThoughtSigGuide,
			"Multi-turn contents alternate between user and model; every Content has non-empty parts; parallel function responses match function calls.",
			googleVertexAll,
			func(req Request) error {
				contents := googleContents(req.Body)
				for i, c := range contents {
					parts := googleArray(googleField(c, "parts"))
					if len(parts) == 0 {
						return fmt.Errorf("contents[%d].parts is missing or empty", i)
					}
					if i > 0 && googleField(contents[i-1], "role").String() == googleField(c, "role").String() {
						return fmt.Errorf("contents[%d].role repeats %q without alternating", i, googleField(c, "role").String())
					}
					for j, p := range parts {
						if p.Get("text").Exists() && p.Get("text").String() == "" && googleField(p, "thoughtSignature").String() == "" {
							return fmt.Errorf("contents[%d].parts[%d] has empty text and no thoughtSignature", i, j)
						}
					}
				}
				if err := googleFunctionResponseIDs(req.Body, req); err != nil {
					return err
				}
				return googleCurrentTurnSignatures(req.Body, req)
			},
			[]string{`{"contents":[{"role":"user","parts":[{"text":"hi"}]},{"role":"model","parts":[{"text":"hello"}]}]}`},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"a"}]},{"role":"user","parts":[{"text":"b"}]}]}`,
				`{"contents":[{"role":"user","parts":[]}]}`,
			}),

		googleRule("google.vertex.file_data_mime_type_required",
			googleVertexInferenceDoc+" 与 "+googleVertexDiscoveryBeta+"#/schemas/GoogleCloudAiplatformV1beta1FileData/properties/mimeType",
			"When specifying a fileURI, you must also specify the media type (mimeType) of the file. Required. The IANA standard MIME type of the source data.",
			googleVertexAll,
			func(req Request) error {
				for i, c := range googleContents(req.Body) {
					for j, p := range googleArray(googleField(c, "parts")) {
						fd := googleField(p, "fileData")
						if !googleSet(fd) {
							continue
						}
						mt := googleField(fd, "mimeType")
						if mt.Type != gjson.String || mt.Str == "" || !strings.Contains(mt.Str, "/") || strings.HasSuffix(mt.Str, "/*") {
							return fmt.Errorf("contents[%d].parts[%d].fileData.mimeType = %q, Vertex AI requires a concrete IANA MIME type", i, j, mt.String())
						}
						uri := googleField(fd, "fileUri").String()
						if uri == "" {
							return fmt.Errorf("contents[%d].parts[%d].fileData.fileUri is empty", i, j)
						}
						if strings.HasPrefix(uri, "files/") || (strings.Contains(strings.ToLower(uri), "generativelanguage.googleapis.com/") && strings.Contains(uri, "/files/")) {
							return fmt.Errorf("contents[%d].parts[%d].fileData.fileUri = %q uses Gemini Developer Files API on Vertex AI", i, j, uri)
						}
					}
				}
				return nil
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"image/png","fileUri":"gs://bucket/lamp.png"}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"video/mp4","fileUri":"https://www.youtube.com/watch?v=dQw4w9WgXcQ"}}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://example.com/lamp.png"}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"image/*","fileUri":"https://example.com/lamp.png"}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"application/pdf","fileUri":"https://generativelanguage.googleapis.com/v1beta/files/abc123"}}]}]}`,
			}),

		googleRule("google.vertex.model_armor_safety_exclusive",
			googleVertexDiscoveryBeta+"#/schemas/GoogleCloudAiplatformV1beta1GenerateContentRequest/properties/modelArmorConfig/description",
			"Optional. Settings for prompt and response sanitization using the Model Armor service. If supplied, safety_settings must not be supplied.",
			googleVertexGCOnly,
			func(req Request) error {
				if googleSet(googleField(req.Body, "modelArmorConfig")) && googleSet(googleField(req.Body, "safetySettings")) {
					return errors.New("modelArmorConfig and safetySettings are mutually exclusive on Vertex AI")
				}
				return nil
			},
			[]string{
				`{"modelArmorConfig":{"promptTemplateName":"projects/p/locations/us-central1/templates/t1"},"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
				`{"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}],"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
			},
			[]string{
				`{"modelArmorConfig":{"promptTemplateName":"projects/p/locations/us-central1/templates/t1"},"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}],"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
			}),

		googleRule("google.vertex.safety_settings",
			googleVertexDiscoveryBeta+"#/schemas/GoogleCloudAiplatformV1beta1SafetySetting/properties/{category,threshold,method}",
			"SafetySetting category ∈ Vertex HarmCategory (includes HARM_CATEGORY_IMAGE_*, excludes legacy DEROGATORY/TOXICITY/VIOLENCE/SEXUAL/MEDICAL/DANGEROUS); method ∈ HARM_BLOCK_METHOD_UNSPECIFIED, SEVERITY, PROBABILITY.",
			googleVertexGCOnly,
			func(req Request) error {
				var seen []string
				for i, s := range googleArray(googleField(req.Body, "safetySettings")) {
					c, th := googleField(s, "category"), googleField(s, "threshold")
					if !googleSet(c) || !googleSet(th) {
						return fmt.Errorf("safetySettings[%d] needs category and threshold", i)
					}
					if err := googleEnum(fmt.Sprintf("safetySettings[%d].category", i), c, vertexSafetyCategories); err != nil {
						return err
					}
					if err := googleEnum(fmt.Sprintf("safetySettings[%d].threshold", i), th, safetyThresholds); err != nil {
						return err
					}
					if m := googleField(s, "method"); googleSet(m) {
						if err := googleEnum(fmt.Sprintf("safetySettings[%d].method", i), m, safetyMethods); err != nil {
							return err
						}
					}
					if slices.Contains(seen, c.String()) {
						return fmt.Errorf("safetySettings[%d] repeats category %s", i, c.String())
					}
					seen = append(seen, c.String())
				}
				return nil
			},
			[]string{`{"safetySettings":[{"category":"HARM_CATEGORY_IMAGE_HATE","threshold":"BLOCK_ONLY_HIGH","method":"SEVERITY"}],"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`},
			[]string{
				`{"safetySettings":[{"category":"HARM_CATEGORY_DEROGATORY","threshold":"BLOCK_ONLY_HIGH"}],"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
				`{"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH","method":"UNKNOWN"}],"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
			}),

		googleRule("google.vertex.generation_config_limits",
			googleVertexDiscoveryBeta+"#/schemas/GoogleCloudAiplatformV1beta1GenerationConfig 与 ThinkingConfig",
			"seed is int32; stopSequences has at most 5 items; thinkingLevel ∈ THINKING_LEVEL_UNSPECIFIED, MINIMAL, LOW, MEDIUM, HIGH (no XHIGH); responseSchema is not combined with responseMimeType text/plain or responseJsonSchema.",
			googleVertexAll,
			func(req Request) error {
				gc := googleField(req.Body, "generationConfig")
				if !googleSet(gc) {
					return nil
				}
				if seed := googleField(gc, "seed"); googleSet(seed) && !googleInt32(seed) {
					return fmt.Errorf("generationConfig.seed = %s is not an int32", seed.Raw)
				}
				if stops := googleArray(googleField(gc, "stopSequences")); len(stops) > 5 {
					return fmt.Errorf("generationConfig.stopSequences has %d items, maximum is 5", len(stops))
				}
				if tl := googlePath(gc, "thinkingConfig", "thinkingLevel"); googleSet(tl) {
					if err := googleEnum("generationConfig.thinkingConfig.thinkingLevel", tl, []string{"THINKING_LEVEL_UNSPECIFIED", "MINIMAL", "LOW", "MEDIUM", "HIGH"}); err != nil {
						return err
					}
				}
				if googleSet(googleField(gc, "responseSchema")) {
					if googleField(gc, "responseMimeType").String() == "text/plain" {
						return errors.New("generationConfig.responseSchema cannot be used with responseMimeType text/plain")
					}
					if googleSet(googleField(gc, "responseJsonSchema")) {
						return errors.New("generationConfig sets both responseSchema and responseJsonSchema")
					}
				}
				return nil
			},
			[]string{`{"generationConfig":{"seed":42,"stopSequences":["END"],"thinkingConfig":{"thinkingLevel":"HIGH"}},"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`},
			[]string{
				`{"generationConfig":{"seed":1099511627776},"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
				`{"generationConfig":{"stopSequences":["1","2","3","4","5","6"]},"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
				`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"XHIGH"}},"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
			}),

		googleRule("google.vertex.labels",
			googleVertexDiscoveryBeta+"#/schemas/GoogleCloudAiplatformV1beta1GenerateContentRequest/properties/labels/description",
			"The labels with user-defined metadata for the request. Label keys and values can be no longer than 63 characters (Unicode codepoints), can only contain lowercase letters, numeric characters, underscores and dashes. Label keys must start with a letter. Up to 64 labels.",
			googleVertexGCOnly,
			func(req Request) error {
				labels := googleField(req.Body, "labels")
				if !googleSet(labels) {
					return nil
				}
				if !labels.IsObject() {
					return errors.New("labels must be an object")
				}
				count := 0
				var err error
				labels.ForEach(func(k, v gjson.Result) bool {
					count++
					if count > 64 {
						err = errors.New("labels has more than 64 entries")
						return false
					}
					key := k.String()
					if key == "" || utf8.RuneCountInString(key) > 63 {
						err = fmt.Errorf("label key %q must be 1..63 characters", key)
						return false
					}
					for idx, r := range key {
						if (idx == 0 && !unicode.IsLower(r)) || (idx > 0 && !unicode.IsLower(r) && !unicode.IsDigit(r) && r != '_' && r != '-') {
							err = fmt.Errorf("label key %q violates Vertex AI label syntax", key)
							return false
						}
					}
					if v.Type != gjson.String || utf8.RuneCountInString(v.Str) > 63 {
						err = fmt.Errorf("label %q value must be a string of at most 63 characters", key)
						return false
					}
					for _, r := range v.Str {
						if !unicode.IsLower(r) && !unicode.IsDigit(r) && r != '_' && r != '-' {
							err = fmt.Errorf("label %q value %q violates Vertex AI label syntax", key, v.Str)
							return false
						}
					}
					return true
				})
				return err
			},
			[]string{`{"labels":{"env":"prod-1","cost_center":"ml_team"},"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`},
			[]string{
				`{"labels":{"Env":"prod"},"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
				`{"labels":{"1env":"prod"},"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
				`{"labels":{"env":"Prod Value"},"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`,
			}),

		{
			ID:        "google.vertex.service_tier_headers",
			Source:    googleVertexPaygoDoc,
			Quote:     "X-Vertex-AI-LLM-Request-Type: shared and X-Vertex-AI-LLM-Shared-Request-Type: flex | priority; serviceTier is not a field of Vertex GenerateContentRequest.",
			Endpoints: googleVertexGCOnly,
			Check: func(req Request) error {
				if googleSet(googleField(req.Body, "serviceTier")) {
					return errors.New("serviceTier must not appear in a Vertex AI request body")
				}
				shared := req.Header.Get("X-Vertex-AI-LLM-Shared-Request-Type")
				if shared == "" {
					return nil
				}
				if shared != "flex" && shared != "priority" {
					return fmt.Errorf("X-Vertex-AI-LLM-Shared-Request-Type = %q, want flex or priority", shared)
				}
				if got := req.Header.Get("X-Vertex-AI-LLM-Request-Type"); got != "shared" {
					return fmt.Errorf("X-Vertex-AI-LLM-Request-Type = %q when shared tier %q is set, want shared", got, shared)
				}
				return nil
			},
			Valid: []Example{
				{Body: `{"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`},
				{Header: map[string]string{"X-Vertex-AI-LLM-Request-Type": "shared", "X-Vertex-AI-LLM-Shared-Request-Type": "flex"}, Body: `{"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`},
			},
			Invalid: []Example{
				{Body: `{"serviceTier":"flex","contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`},
				{Header: map[string]string{"X-Vertex-AI-LLM-Shared-Request-Type": "flex"}, Body: `{"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`},
				{Header: map[string]string{"X-Vertex-AI-LLM-Request-Type": "shared", "X-Vertex-AI-LLM-Shared-Request-Type": "auto"}, Body: `{"contents":[{"role":"user","parts":[{"text":"lamp"}]}]}`},
			},
		},

		googleRule("google.vertex.count_tokens_flat",
			googleVertexDiscoveryBeta+"#/schemas/GoogleCloudAiplatformV1beta1CountTokensRequest/properties",
			"CountTokensRequest has top-level contents, systemInstruction, tools, generationConfig, instances, model; it has no generateContentRequest wrapper.",
			googleVertexCountOnly,
			func(req Request) error {
				if googleSet(googleField(req.Body, "generateContentRequest")) {
					return errors.New("vertex AI CountTokensRequest has no generateContentRequest field")
				}
				if len(googleContents(req.Body)) == 0 && !googleSet(googleField(req.Body, "instances")) {
					return errors.New("vertex AI CountTokensRequest requires contents or instances")
				}
				return nil
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"count the teapots"}]}],"systemInstruction":{"parts":[{"text":"be brief"}]}}`,
			},
			[]string{
				`{"generateContentRequest":{"model":"models/gemini-2.5-pro","contents":[{"role":"user","parts":[{"text":"count the teapots"}]}]}}`,
				`{"systemInstruction":{"parts":[{"text":"be brief"}]}}`,
			}),
	}
}
