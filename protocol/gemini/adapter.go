// Package gemini provides gemini primitives.
package gemini

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/effortlevel"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/schemautil"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

type Adapter struct {
	endpoint string
}

func NewAdapter() *Adapter      { return &Adapter{} }
func (a *Adapter) Name() string { return "gemini" }
func (a *Adapter) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{Buffered: true, Streaming: true}
}

func (a *Adapter) isVertex() bool {
	return a != nil && googlegeneratecontent.IsVertexEndpoint(a.endpoint)
}

type geminiRequest struct {
	Contents          []geminiContent         `json:"contents"`
	Tools             []geminiTool            `json:"tools,omitempty"`
	ToolConfig        *geminiToolConfig       `json:"toolConfig,omitempty"`
	GenerationConfig  *geminiGenerationConfig `json:"generationConfig,omitempty"`
	SystemInstruction *geminiInstruction      `json:"systemInstruction,omitempty"`
	CachedContent     string                  `json:"cachedContent,omitempty"`
	ServiceTier       string                  `json:"serviceTier,omitempty"`
}

type geminiInstruction struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiContent struct {
	Role  string       `json:"role"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text             string                  `json:"text,omitempty"`
	Thought          bool                    `json:"thought,omitempty"`
	InlineData       *geminiBlob             `json:"inlineData,omitempty"`
	FileData         *geminiFileData         `json:"fileData,omitempty"`
	ImageMetadata    *geminiImageMetadata    `json:"imageMetadata,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

type geminiImageMetadata struct {
	ReferenceType string `json:"referenceType,omitempty"`
}

// UnmarshalJSON handles unmarshal JSON.
func (m *geminiImageMetadata) UnmarshalJSON(data []byte) error {
	type imageMetadataAlias struct {
		ReferenceType      string `json:"referenceType"`
		ReferenceTypeSnake string `json:"reference_type"`
	}
	var a imageMetadataAlias
	if err := sonic.Unmarshal(data, &a); err != nil {
		return err
	}
	m.ReferenceType = firstNonEmpty(a.ReferenceType, a.ReferenceTypeSnake)
	return nil
}

// UnmarshalJSON handles unmarshal JSON.
func (p *geminiPart) UnmarshalJSON(data []byte) error {

	type partAlias struct {
		Text string `json:"text"`
		// camelCase
		Thought          bool                    `json:"thought"`
		InlineData       *geminiBlob             `json:"inlineData"`
		FileData         *geminiFileData         `json:"fileData"`
		ImageMetadata    *geminiImageMetadata    `json:"imageMetadata"`
		FunctionCall     *geminiFunctionCall     `json:"functionCall"`
		FunctionResponse *geminiFunctionResponse `json:"functionResponse"`

		InlineDataSnake       *geminiBlob             `json:"inline_data"`
		FileDataSnake         *geminiFileData         `json:"file_data"`
		ImageMetadataSnake    *geminiImageMetadata    `json:"image_metadata"`
		FunctionCallSnake     *geminiFunctionCall     `json:"function_call"`
		FunctionResponseSnake *geminiFunctionResponse `json:"function_response"`
	}
	var a partAlias
	if err := sonic.Unmarshal(data, &a); err != nil {
		return err
	}
	p.Text = a.Text
	p.Thought = a.Thought
	p.InlineData = firstNonNilBlob(a.InlineData, a.InlineDataSnake)
	p.FileData = firstNonNilFileData(a.FileData, a.FileDataSnake)
	p.ImageMetadata = firstNonNilImageMetadata(a.ImageMetadata, a.ImageMetadataSnake)
	p.FunctionCall = firstNonNilFunctionCall(a.FunctionCall, a.FunctionCallSnake)
	p.FunctionResponse = firstNonNilFunctionResponse(a.FunctionResponse, a.FunctionResponseSnake)
	return nil
}

type geminiBlob struct {
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
}

// UnmarshalJSON handles unmarshal JSON.
func (b *geminiBlob) UnmarshalJSON(data []byte) error {
	type blobAlias struct {
		MimeType      string `json:"mimeType"`
		MimeTypeSnake string `json:"mime_type"`
		Data          string `json:"data"`
	}
	var a blobAlias
	if err := sonic.Unmarshal(data, &a); err != nil {
		return err
	}
	b.Data = structure.StdBase64(a.Data)
	b.MimeType = firstNonEmpty(a.MimeType, a.MimeTypeSnake)
	return nil
}

func firstNonNilBlob(values ...*geminiBlob) *geminiBlob {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

func firstNonNilFileData(values ...*geminiFileData) *geminiFileData {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

func firstNonNilImageMetadata(values ...*geminiImageMetadata) *geminiImageMetadata {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

func firstNonNilFunctionCall(values ...*geminiFunctionCall) *geminiFunctionCall {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

func firstNonNilFunctionResponse(values ...*geminiFunctionResponse) *geminiFunctionResponse {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

type geminiFileData struct {
	MimeType string `json:"mimeType,omitempty"`
	FileURI  string `json:"fileUri,omitempty"`
}

type geminiFunctionCall struct {
	ID   string         `json:"id,omitempty"`
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

type geminiFunctionResponse struct {
	ID       string         `json:"id,omitempty"`
	Name     string         `json:"name"`
	Response map[string]any `json:"response,omitempty"`

	Parts []geminiPart `json:"parts,omitempty"`
}

type geminiTool struct {
	FunctionDeclarations  []geminiFunctionDeclaration `json:"functionDeclarations,omitempty"`
	GoogleSearch          *geminiGoogleSearch         `json:"googleSearch,omitempty"`
	GoogleSearchRetrieval map[string]any              `json:"googleSearchRetrieval,omitempty"`
	URLContext            *geminiURLContext           `json:"urlContext,omitempty"`
}

type geminiURLContext struct{}

// UnmarshalJSON handles unmarshal JSON.
func (t *geminiTool) UnmarshalJSON(data []byte) error {
	type toolAlias struct {
		FunctionDeclarations       []geminiFunctionDeclaration `json:"functionDeclarations"`
		GoogleSearch               *geminiGoogleSearch         `json:"googleSearch"`
		GoogleSearchRetrieval      map[string]any              `json:"googleSearchRetrieval"`
		URLContext                 *geminiURLContext           `json:"urlContext"`
		FunctionDeclarationsSnake  []geminiFunctionDeclaration `json:"function_declarations"`
		GoogleSearchSnake          *geminiGoogleSearch         `json:"google_search"`
		GoogleSearchRetrievalSnake map[string]any              `json:"google_search_retrieval"`
		URLContextSnake            *geminiURLContext           `json:"url_context"`
	}
	var a toolAlias
	if err := sonic.Unmarshal(data, &a); err != nil {
		return err
	}
	t.FunctionDeclarations = a.FunctionDeclarations
	if len(t.FunctionDeclarations) == 0 {
		t.FunctionDeclarations = a.FunctionDeclarationsSnake
	}
	t.GoogleSearch = a.GoogleSearch
	if t.GoogleSearch == nil {
		t.GoogleSearch = a.GoogleSearchSnake
	}
	t.GoogleSearchRetrieval = a.GoogleSearchRetrieval
	if t.GoogleSearchRetrieval == nil {
		t.GoogleSearchRetrieval = a.GoogleSearchRetrievalSnake
	}
	t.URLContext = a.URLContext
	if t.URLContext == nil {
		t.URLContext = a.URLContextSnake
	}
	return nil
}

type geminiFunctionDeclaration struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`

	ParametersJSONSchema map[string]any `json:"parametersJsonSchema,omitempty"`
}

type geminiGoogleSearch struct {
	SearchTypes        map[string]any `json:"searchTypes,omitempty"`
	ExcludeDomains     []string       `json:"excludeDomains,omitempty"`
	BlockingConfidence string         `json:"blockingConfidence,omitempty"`
	TimeRangeFilter    map[string]any `json:"timeRangeFilter,omitempty"`
}

// UnmarshalJSON handles unmarshal JSON.
func (g *geminiGoogleSearch) UnmarshalJSON(data []byte) error {
	type googleSearchAlias struct {
		SearchTypes             map[string]any `json:"searchTypes"`
		ExcludeDomains          []string       `json:"excludeDomains"`
		BlockingConfidence      string         `json:"blockingConfidence"`
		TimeRangeFilter         map[string]any `json:"timeRangeFilter"`
		SearchTypesSnake        map[string]any `json:"search_types"`
		ExcludeDomainsSnake     []string       `json:"exclude_domains"`
		BlockingConfidenceSnake string         `json:"blocking_confidence"`
		TimeRangeFilterSnake    map[string]any `json:"time_range_filter"`
	}
	var a googleSearchAlias
	if err := sonic.Unmarshal(data, &a); err != nil {
		return err
	}
	g.SearchTypes = a.SearchTypes
	if g.SearchTypes == nil {
		g.SearchTypes = a.SearchTypesSnake
	}
	g.ExcludeDomains = a.ExcludeDomains
	if len(g.ExcludeDomains) == 0 {
		g.ExcludeDomains = a.ExcludeDomainsSnake
	}
	g.BlockingConfidence = firstNonEmpty(a.BlockingConfidence, a.BlockingConfidenceSnake)
	g.TimeRangeFilter = a.TimeRangeFilter
	if g.TimeRangeFilter == nil {
		g.TimeRangeFilter = a.TimeRangeFilterSnake
	}
	return nil
}

type geminiToolConfig struct {
	FunctionCallingConfig *geminiFunctionCallingConfig `json:"functionCallingConfig,omitempty"`
}

// UnmarshalJSON handles unmarshal JSON.
func (c *geminiToolConfig) UnmarshalJSON(data []byte) error {
	type toolConfigAlias struct {
		FunctionCallingConfig      *geminiFunctionCallingConfig `json:"functionCallingConfig"`
		FunctionCallingConfigSnake *geminiFunctionCallingConfig `json:"function_calling_config"`
	}
	var a toolConfigAlias
	if err := sonic.Unmarshal(data, &a); err != nil {
		return err
	}
	c.FunctionCallingConfig = a.FunctionCallingConfig
	if c.FunctionCallingConfig == nil {
		c.FunctionCallingConfig = a.FunctionCallingConfigSnake
	}
	return nil
}

type geminiFunctionCallingConfig struct {
	Mode string `json:"mode,omitempty"`

	AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
}

type geminiInt64 int64

// UnmarshalJSON accepts both JSON integers (20) and integral JSON floats (20.0),
// matching google-genai Python SDK wire encoding for topK.
func (v *geminiInt64) UnmarshalJSON(data []byte) error {
	var i int64
	if err := sonic.Unmarshal(data, &i); err == nil {
		*v = geminiInt64(i)
		return nil
	}
	var f float64
	if err := sonic.Unmarshal(data, &f); err != nil {
		return err
	}
	*v = geminiInt64(f)
	return nil
}

type geminiGenerationConfig struct {
	Temperature        *float64              `json:"temperature,omitempty"`
	TopP               *float64              `json:"topP,omitempty"`
	TopK               *geminiInt64          `json:"topK,omitempty"`
	Seed               *int64                `json:"seed,omitempty"`
	FrequencyPenalty   *float64              `json:"frequencyPenalty,omitempty"`
	PresencePenalty    *float64              `json:"presencePenalty,omitempty"`
	MaxOutputTokens    int                   `json:"maxOutputTokens,omitempty"`
	StopSequences      []string              `json:"stopSequences,omitempty"`
	MediaResolution    string                `json:"mediaResolution,omitempty"`
	ResponseMimeType   string                `json:"responseMimeType,omitempty"`
	ResponseSchema     map[string]any        `json:"responseSchema,omitempty"`
	ResponseJSONSchema map[string]any        `json:"responseJsonSchema,omitempty"`
	ResponseFormat     json.RawMessage       `json:"responseFormat,omitempty"`
	ResponseModalities []string              `json:"responseModalities,omitempty"`
	CandidateCount     *int                  `json:"candidateCount,omitempty"`
	ImageConfig        *geminiImageConfig    `json:"imageConfig,omitempty"`
	ThinkingConfig     *geminiThinkingConfig `json:"thinkingConfig,omitempty"`
}

type geminiThinkingConfig struct {
	ThinkingBudget  *int   `json:"thinkingBudget,omitempty"`
	ThinkingLevel   string `json:"thinkingLevel,omitempty"`
	IncludeThoughts *bool  `json:"includeThoughts,omitempty"`
}

type geminiResponse struct {
	Candidates     []geminiCandidate     `json:"candidates,omitempty"`
	PromptFeedback *geminiPromptFeedback `json:"promptFeedback,omitempty"`
	UsageMetadata  *geminiUsageMetadata  `json:"usageMetadata,omitempty"`

	ModelVersion string `json:"modelVersion,omitempty"`
}

type geminiPromptFeedback struct {
	BlockReason        string `json:"blockReason,omitempty"`
	BlockReasonMessage string `json:"blockReasonMessage,omitempty"`
}

type geminiCandidate struct {
	Content struct {
		Role  string       `json:"role"`
		Parts []geminiPart `json:"parts"`
	} `json:"content"`
	FinishReason      string                   `json:"finishReason,omitempty"`
	GroundingMetadata *geminiGroundingMetadata `json:"groundingMetadata,omitempty"`
	CitationMetadata  *geminiCitationMetadata  `json:"citationMetadata,omitempty"`
}

func (a *Adapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	path := headers.Get("X-Gateway-Request-Path")

	if req, handled, err := DispatchNonConversationRequest(a, body, headers); handled {
		return req, err
	}
	if strings.Contains(path, ":predict") {
		return a.decodeImagePredictRequest(body, path)
	}
	if strings.Contains(path, ":embedContent") || strings.Contains(path, ":batchEmbedContents") {
		return a.decodeEmbedContentRequest(body, path)
	}

	wireBody := body
	body = googlegeneratecontent.CamelRequestKeys(body)
	var raw geminiRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode gemini request: %w", err)
	}
	var probe map[string]json.RawMessage
	_ = sonic.Unmarshal(body, &probe)

	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          "conversation.gemini_generate_content.create",
		InboundSDKType:       "google",
		InboundRequestFormat: "Google Gemini",
		InboundEndpointType:  "conversation",
		InboundOperation:     "conversation.gemini_generate_content.create",
		Transport:            "http",
		ClientFormat:         canonical.FormatGemini,
		Model:                modelFromPath(path),
		Stream:               strings.Contains(path, "streamGenerateContent"),
		ServiceTier:          raw.ServiceTier,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	jsonfacts.ApplyDuplicateKeyFacts(req, wireBody)
	if raw.GenerationConfig != nil {
		req.MaxTokens = raw.GenerationConfig.MaxOutputTokens
		req.Temperature = raw.GenerationConfig.Temperature
		req.TopP = raw.GenerationConfig.TopP
		if raw.GenerationConfig.TopK != nil {
			topK := int64(*raw.GenerationConfig.TopK)
			req.TopK = &topK
		}
		req.Seed = raw.GenerationConfig.Seed
		req.FrequencyPenalty = raw.GenerationConfig.FrequencyPenalty
		req.PresencePenalty = raw.GenerationConfig.PresencePenalty
		req.Stop = raw.GenerationConfig.StopSequences
		req.ResponseFormat = decodeGeminiResponseFormat(raw.GenerationConfig)
		if raw.GenerationConfig.ThinkingConfig != nil {
			req.Reasoning = decodeGeminiThinkingConfig(raw.GenerationConfig.ThinkingConfig)
		}
	}
	if raw.SystemInstruction != nil {
		req.SystemPrompt = collectGeminiParts(raw.SystemInstruction.Parts)
		req.SystemInstruction = canonical.SystemInstruction{
			Blocks:         []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: req.SystemPrompt}},
			NativeCarrier:  "systemInstruction",
			SourceLocation: "$.systemInstruction",
		}
	}
	if strings.TrimSpace(raw.CachedContent) != "" {
		req.Cache.ResourceID = strings.TrimSpace(raw.CachedContent)
		req.MarkExtracted("cache.resource_id", "$.cachedContent")
	}

	for _, content := range raw.Contents {
		req.Messages = append(req.Messages, decodeGeminiContent(content))
	}
	if geminiGenerationConfigWantsImage(raw.GenerationConfig) && req.Image == nil {
		image, err := imageRequestFromGeminiConfig(req.Messages, raw.GenerationConfig)
		if err != nil {
			return nil, err
		}
		req.Image = image
	}
	if geminiResponseModalitiesWant(raw.GenerationConfig, "AUDIO") {

		req.OutputAudio = &canonical.OutputAudioConfig{
			Voice: gjson.GetBytes(body, "generationConfig.speechConfig.voiceConfig.prebuiltVoiceConfig.voiceName").String(),
		}
	}
	for _, tool := range raw.Tools {
		if tool.GoogleSearch != nil {
			req.Tools = append(req.Tools, canonical.Tool{
				Type:   "web_search_20250305",
				Name:   "web_search",
				Config: emptyMapAsNil(decodeGeminiGoogleSearchTool(tool.GoogleSearch)),
			})
		}
		if tool.GoogleSearchRetrieval != nil {
			req.Tools = append(req.Tools, canonical.Tool{
				Type:   "web_search_20250305",
				Name:   "web_search",
				Config: map[string]any{"source_type": "gemini_google_search_retrieval"},
			})
		}
		if tool.URLContext != nil {

			req.Tools = append(req.Tools, canonical.Tool{
				Type:   "web_fetch_20250910",
				Name:   "web_fetch",
				Config: map[string]any{"source_type": "gemini_url_context"},
			})
		}
		for _, decl := range tool.FunctionDeclarations {
			req.Tools = append(req.Tools, canonical.Tool{
				Name:        decl.Name,
				Description: decl.Description,
				Parameters:  schemautil.LowercaseTypes(decl.Parameters),
			})
		}
	}
	if toolConfig := raw.ToolConfig; toolConfig != nil && toolConfig.FunctionCallingConfig != nil {
		if mode := normalizeGeminiFunctionCallingMode(toolConfig.FunctionCallingConfig.Mode); mode != "" {
			req.ToolChoice = &canonical.ToolChoice{Type: mode}
		}
	}
	jsonfacts.MarkRequestMappings(req, probe, "$", []jsonfacts.RequestMapping{
		{Key: "contents", Mapping: "conversation.messages"},
		{Key: "tools", Mapping: "tool.definitions"},
		{Key: "toolConfig", Mapping: "tool.choice"},
		{Key: "systemInstruction", Mapping: "conversation.system_instruction"},
		{Key: "cachedContent", Mapping: "cache.resource_id"},
		{Key: "serviceTier", Mapping: "request.service_tier"},
	})
	if rawSystem, ok := probe["systemInstruction"]; ok {
		markGeminiSystemInstructionPresence(req, rawSystem)
	}
	if pathHasModelCarrier(path) {
		req.MarkExtracted("request.model.name", "$.path.model")
	}
	if rawCfg, ok := probe["generationConfig"]; ok {
		var cfg map[string]json.RawMessage
		if sonic.Unmarshal(rawCfg, &cfg) == nil {

			jsonfacts.MarkRequestMappings(req, cfg, "$.generationConfig", []jsonfacts.RequestMapping{
				{Key: "temperature", Mapping: "generation.temperature"},
				{Key: "topP", Mapping: "generation.top_p"},
				{Key: "maxOutputTokens", Mapping: "generation.max_output_tokens"},
				{Key: "stopSequences", Mapping: "generation.stop_sequences"},
				{Key: "responseMimeType", Mapping: "response.mime_type"},
				{Key: "responseSchema", Mapping: "response.schema"},
				{Key: "responseJsonSchema", Mapping: "response.schema"},
			})
			if rawThinking, ok := cfg["thinkingConfig"]; ok {
				var thinking map[string]json.RawMessage
				if sonic.Unmarshal(rawThinking, &thinking) == nil {
					jsonfacts.MarkRequestMappings(req, thinking, "$.generationConfig.thinkingConfig", []jsonfacts.RequestMapping{
						{Key: "thinkingBudget", Mapping: "reasoning.budget_tokens"},
						{Key: "thinkingLevel", Mapping: "reasoning.thinking_level"},
						{Key: "includeThoughts", Mapping: "reasoning.include_thoughts"},
					})
				}
			}
			jsonfacts.AddProviderScopedFields(req, jsonfacts.ProviderScopedSpecsFromProbeAt(cfg, "$.generationConfig", geminiGenerationProviderScopedMappings()))
		}
	}
	jsonfacts.AddProviderScopedFields(req, jsonfacts.ProviderScopedSpecsFromProbe(probe, geminiTopLevelProviderScopedMappings()))
	jsonfacts.AddUnknownFields(req, jsonfacts.UnknownSpecsFromProbe(probe, knownGeminiGenerateContentRequestKey))
	req.ProjectSystemInstruction()

	return req, nil
}

func (a *Adapter) shouldEncodeEmbeddingRequest(req *canonical.Request) bool {
	return req != nil && req.Embedding != nil
}

func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if a.shouldEncodeEmbeddingRequest(req) {
		return encodeGeminiEmbeddingRequest(req)
	}

	if req != nil && isGeminiImageOperation(req.OperationID) && req.Image != nil {
		return encodeGeminiImagePredictRequest(req)
	}
	if req != nil && strings.EqualFold(req.OperationID, "video.generate") && req.Video != nil {
		return encodeGeminiVeoRequest(req)
	}

	if req != nil && (req.TokenCount != nil || req.Operation == canonical.OperationCountTokens) {
		return encodeGeminiCountTokensRequest(req, a.isVertex())
	}
	raw := geminiRequest{}
	ensureGenCfg := func() *geminiGenerationConfig {
		if raw.GenerationConfig == nil {
			raw.GenerationConfig = &geminiGenerationConfig{}
		}
		return raw.GenerationConfig
	}
	if req.Temperature != nil || req.TopP != nil || req.TopK != nil || req.Seed != nil ||
		req.FrequencyPenalty != nil || req.PresencePenalty != nil || req.MaxTokens > 0 || len(req.Stop) > 0 {
		gc := ensureGenCfg()
		gc.Temperature = req.Temperature
		gc.TopP = req.TopP
		if req.TopK != nil {
			topK := geminiInt64(*req.TopK)
			gc.TopK = &topK
		}
		gc.Seed = req.Seed
		gc.FrequencyPenalty = req.FrequencyPenalty
		gc.PresencePenalty = req.PresencePenalty
		gc.MaxOutputTokens = req.MaxTokens
		gc.StopSequences = req.Stop
	}
	if req.ResponseFormat != nil {
		encodeGeminiResponseFormat(ensureGenCfg(), req.ResponseFormat)
	}
	if req.Reasoning != nil {
		ensureGenCfg().ThinkingConfig = encodeGeminiThinkingConfig(req)
	}
	if geminiWantsImageOutput(req) {
		gc := ensureGenCfg()
		if gc.Seed == nil && req.Image != nil && req.Image.Seed != nil {
			gc.Seed = req.Image.Seed
		}
		if req.Image != nil && req.Image.N != nil {
			gc.CandidateCount = req.Image.N
		}
		if mr, ok := stringFromAny(req.ProviderScopedFields["provider.google.media_resolution"]); ok {
			gc.MediaResolution = mr
		}
		if explicit := geminiExplicitResponseModalities(req); len(explicit) > 0 {
			gc.ResponseModalities = explicit
		} else if !geminiOmitDefaultResponseModalities(req) {
			gc.ResponseModalities = []string{"TEXT", "IMAGE"}
		}
		ic, rf, err := encodeGeminiImageOutputConfig(req.Image, a.isVertex())
		if err != nil {
			return nil, err
		}
		gc.ImageConfig = ic
		if len(rf) > 0 {
			gc.ResponseFormat = rf
		}
		recordGeminiImageLossy(req, a.isVertex())
	}

	systemText := strings.TrimSpace(req.SystemPrompt)
	if systemText == "" && len(req.SystemBlocks) > 0 {
		systemText = collectTextBlocks(req.SystemBlocks)
	}
	if systemText != "" {
		raw.SystemInstruction = &geminiInstruction{
			Role: "user",
			Parts: []geminiPart{
				{Text: systemText},
			},
		}
	}

	for _, msg := range req.Messages {
		if msg.Role == canonical.RoleSystem || (msg.Role == canonical.RoleSystemInstruction && msg.Synthetic) {
			continue
		}
		raw.Contents = append(raw.Contents, encodeGeminiMessage(msg))
	}
	if len(raw.Contents) == 0 && req.Image != nil {
		msg, err := messageFromImageRequest(req.Image)
		if err != nil {
			return nil, err
		}
		raw.Contents = append(raw.Contents, encodeGeminiMessage(msg))
	}
	raw.Tools = encodeGeminiTools(req.Tools)
	raw.ToolConfig = encodeGeminiToolConfig(req.ToolChoice)
	if !a.isVertex() && strings.TrimSpace(req.ServiceTier) != "" {
		raw.ServiceTier = strings.TrimSpace(req.ServiceTier)
	}

	data, err := jsonfacts.Encode.Marshal(raw)
	if err != nil {
		return nil, err
	}
	return applyGeminiPresenceRaw(req, data, a.isVertex())
}

func encodeGeminiTools(tools []canonical.Tool) []geminiTool {
	var out []geminiTool
	for _, tool := range tools {
		switch canonical.HostedToolKind(tool) {
		case canonical.ServerToolWebSearch:
			out = append(out, geminiTool{GoogleSearch: encodeGeminiGoogleSearchTool(tool)})
			continue
		case canonical.ServerToolWebFetch:
			out = append(out, geminiTool{URLContext: &geminiURLContext{}})
			continue
		}
		out = append(out, geminiTool{
			FunctionDeclarations: []geminiFunctionDeclaration{{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  schemautil.UppercaseTypes(tool.Parameters),
			}},
		})
	}
	return out
}

func encodeGeminiToolConfig(tc *canonical.ToolChoice) *geminiToolConfig {
	if tc != nil && strings.TrimSpace(tc.Type) != "" {
		return &geminiToolConfig{
			FunctionCallingConfig: &geminiFunctionCallingConfig{
				Mode: encodeGeminiFunctionCallingMode(tc.Type),
			},
		}
	}
	return nil
}

func (a *Adapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp != nil && resp.Resource.OperationID == operationTokenCountCreate {
		return encodeGeminiCountTokensResponse(resp, a.isVertex())
	}
	if resp != nil && isGeminiImageOperation(resp.Resource.OperationID) {
		return encodeGeminiImagePredictResponse(resp)
	}

	if resp != nil && strings.EqualFold(resp.Resource.OperationID, "video.generate") {
		return encodeGeminiVeoResponse(resp)
	}

	raw := geminiResponse{}
	candidate := geminiCandidate{}
	candidate.Content.Role = "model"
	candidate.FinishReason = encodeFinishReason(resp.StopReason)

	var textBlocks []canonical.ContentBlock
	for _, choice := range resp.Choices {
		textBlocks = append(textBlocks, choice.Message.Content...)
	}
	citations, err := encodeGeminiCitations(textBlocks)
	if err != nil {
		return nil, err
	}
	candidate.CitationMetadata = citations
	grounding, err := encodeGatewayGrounding(textBlocks)
	if err != nil {
		return nil, err
	}
	candidate.GroundingMetadata = grounding

	for _, choice := range resp.Choices {
		for _, block := range choice.Message.Content {
			switch block.Type {
			case canonical.ContentTypeText:
				candidate.Content.Parts = append(candidate.Content.Parts, geminiPart{Text: block.Text})
			case canonical.ContentTypeReasoning:
				text := block.Text
				if block.Reasoning != nil && block.Reasoning.Text != "" {
					text = block.Reasoning.Text
				}
				candidate.Content.Parts = append(candidate.Content.Parts, geminiPart{Text: text, Thought: true})
			case canonical.ContentTypeImage:
				if block.Image != nil {
					candidate.Content.Parts = append(candidate.Content.Parts, geminiPartFromMedia(block.Image.MediaType, block.Image.Data, block.Image.URL, "image/png"))
				}
			case canonical.ContentTypeToolCall:
				if block.ToolCall != nil {
					candidate.Content.Parts = append(candidate.Content.Parts, geminiPart{
						FunctionCall: &geminiFunctionCall{
							Name: block.ToolCall.Name,
							Args: decodeJSONMap(block.ToolCall.Arguments),
						},
					})
				}
			}
		}
	}
	raw.Candidates = append(raw.Candidates, candidate)
	raw.UsageMetadata = geminiUsageMetadataFrom(resp.Usage)
	return sonic.Marshal(raw)
}

func (a *Adapter) DecodeResponse(body []byte, _ http.Header) (*canonical.Response, error) {

	if resp, handled, err := DispatchNonConversationResponse(body); handled {
		return resp, err
	}
	var raw geminiResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode gemini response: %w", err)
	}
	if len(raw.Candidates) == 0 {

		if resp, ok := decodeGeminiCountTokensResponse(body); ok {
			return resp, nil
		}
		if raw.PromptFeedback != nil && raw.PromptFeedback.BlockReason != "" &&
			raw.PromptFeedback.BlockReason != "BLOCK_REASON_UNSPECIFIED" &&
			raw.PromptFeedback.BlockReason != "BLOCKED_REASON_UNSPECIFIED" {
			return nil, fmt.Errorf("gemini prompt blocked: %s", raw.PromptFeedback.BlockReason)
		}
		return nil, fmt.Errorf("gemini response contained no candidates")
	}

	resp := &canonical.Response{Usage: canonicalUsageFromGemini(raw.UsageMetadata, raw.Candidates)}

	resp.ID = syntheticResponseID(body)

	resp.Model = raw.ModelVersion
	resp.MarkExtracted("usage.input_tokens", "$.usageMetadata.promptTokenCount")
	resp.MarkExtracted("usage.output_tokens", "$.usageMetadata.candidatesTokenCount")
	resp.MarkExtracted("usage.total_tokens", "$.usageMetadata.totalTokenCount")
	resp.MarkExtracted("usage.cache_tokens", "$.usageMetadata.cachedContentTokenCount")
	resp.MarkExtracted("provider.response.id", "$.provider.synthetic_response_id")

	candidate := raw.Candidates[0]
	resp.StopReason = decodeFinishReason(candidate.FinishReason)
	message := decodeGeminiContent(geminiContent{
		Role:  candidate.Content.Role,
		Parts: candidate.Content.Parts,
	})
	annotateGeminiResponseImageLayers(&message)
	if err := attachGeminiCitations(&message, candidate.CitationMetadata); err != nil {
		return nil, err
	}

	if resp.StopReason == canonical.StopReasonEnd {
		for _, block := range message.Content {
			if block.Type == canonical.ContentTypeToolCall {
				resp.StopReason = canonical.StopReasonToolUse
				break
			}
		}
	}
	resp.Choices = []canonical.Choice{{Index: 0, Message: message}}
	return resp, nil
}

func (a *Adapter) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return a.decodeStreamFrame(eventType, data, newGeminiToolCallIDs())
}

func (a *Adapter) decodeStreamFrame(eventType string, data []byte, ids *geminiToolCallIDs) ([]*canonical.StreamEvent, error) {
	var raw geminiResponse
	if err := sonic.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode gemini stream event: %w", err)
	}

	evt := &canonical.StreamEvent{
		RawEventType: eventType,
		RawData:      data,
		Type:         canonical.StreamEventPing,

		Model: raw.ModelVersion,
	}
	if len(raw.Candidates) == 0 {
		if raw.PromptFeedback != nil && raw.PromptFeedback.BlockReason != "" {
			evt.Type = canonical.StreamEventError
			message := raw.PromptFeedback.BlockReasonMessage
			if message == "" {
				message = raw.PromptFeedback.BlockReason
			}
			evt.Error = &canonical.StreamError{
				Type:        "prompt_blocked",
				Message:     message,
				BlockReason: raw.PromptFeedback.BlockReason,
			}
			return []*canonical.StreamEvent{evt}, nil
		}

		if raw.UsageMetadata != nil {
			usage := canonicalUsageFromGemini(raw.UsageMetadata, nil)
			evt.Usage = &usage
			evt.UsageSemantics = canonical.StreamUsageCumulativeSnapshot
		}
		return []*canonical.StreamEvent{evt}, nil
	}

	return a.decodeStreamCandidate(eventType, data, raw, evt, ids)
}

func (a *Adapter) decodeStreamCandidate(eventType string, data []byte, raw geminiResponse, ping *canonical.StreamEvent, ids *geminiToolCallIDs) ([]*canonical.StreamEvent, error) {
	candidate := raw.Candidates[0]
	newEvent := func() *canonical.StreamEvent {
		e := &canonical.StreamEvent{
			RawEventType: eventType,
			RawData:      data,
			Type:         canonical.StreamEventDelta,
			Model:        raw.ModelVersion,
		}
		e.MarkExtracted("stream.event", "$.candidates")
		return e
	}
	events := make([]*canonical.StreamEvent, 0, len(candidate.Content.Parts)+1)
	lastKind := ""
	for _, part := range candidate.Content.Parts {
		switch {
		case part.Thought:
			if lastKind != "reasoning" {
				events = append(events, newEvent())
				lastKind = "reasoning"
			}
			e := events[len(events)-1]
			e.ReasoningDelta = append(e.ReasoningDelta, canonical.ContentBlock{Type: canonical.ContentTypeReasoning, Text: part.Text})
			e.SubEvents = append(e.SubEvents, canonical.StreamSubEvent{Type: "reasoning_delta", Index: e.Index})
			e.MarkExtracted("reasoning.delta", "$.candidates[].content.parts[].text")
		case part.Text != "":
			if lastKind != "text" {
				e := newEvent()
				e.Delta = &canonical.StreamDelta{}
				events = append(events, e)
				lastKind = "text"
			}
			e := events[len(events)-1]
			e.Delta.Text += part.Text
			e.ContentDelta = append(e.ContentDelta, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: part.Text})
			e.MarkExtracted("content.text", "$.candidates[].content.parts[].text")
		case part.FunctionCall != nil:
			args, _ := geminiSortedSonic.Marshal(part.FunctionCall.Args)
			tc := canonical.ToolCallDelta{
				ID:        ids.next(part.FunctionCall.Name, part.FunctionCall.ID),
				Name:      part.FunctionCall.Name,
				Arguments: string(args),
			}
			e := newEvent()
			e.Delta = &canonical.StreamDelta{ToolCall: &tc}
			e.ToolCallDelta = []canonical.ToolCallDelta{tc}
			e.MarkExtracted("tool.call.delta", "$.candidates[].content.parts[].functionCall")
			events = append(events, e)
			lastKind = "tool"
		case part.InlineData != nil && strings.HasPrefix(strings.ToLower(part.InlineData.MimeType), "image/"):

			if lastKind != "media" {
				events = append(events, newEvent())
				lastKind = "media"
			}
			e := events[len(events)-1]
			e.MediaDelta = append(e.MediaDelta, geminiImageBlock(part.InlineData))
			e.MarkExtracted("media.file", "$.candidates[].content.parts[].inlineData")
		}
	}

	var usage *canonical.Usage
	if u := canonicalUsageFromGemini(raw.UsageMetadata, nil); !u.IsZero() {
		usage = &u
	}
	usageDelta := canonicalUsageFromGemini(nil, raw.Candidates)
	attachUsage := func(e *canonical.StreamEvent) {
		e.Usage = usage
		e.UsageDelta = usageDelta
		if usage != nil {
			e.UsageSemantics = canonical.StreamUsageCumulativeSnapshot
		}
	}
	citations, err := streamCitationsFromGemini(candidate.CitationMetadata)
	if err != nil {
		return nil, err
	}
	if candidate.FinishReason != "" {
		done := newEvent()
		done.Type = canonical.StreamEventDone

		stop := decodeFinishReason(candidate.FinishReason)
		if stop == canonical.StopReasonEnd && ids.calls > 0 {
			stop = canonical.StopReasonToolUse
		}
		done.Delta = &canonical.StreamDelta{StopReason: stop}
		done.FinishReason = string(stop)
		events = append(events, done)
	}
	if len(events) == 0 {
		attachUsage(ping)
		ping.Citations = citations
		return []*canonical.StreamEvent{ping}, nil
	}
	attachUsage(events[len(events)-1])

	if len(citations) > 0 {
		target := events[len(events)-1]
		for _, evt := range events {
			if evt.Delta != nil && evt.Delta.Text != "" {
				target = evt
			}
		}
		target.Citations = citations
	}
	canonical.MarkRawFrameSiblings(events)
	return events, nil
}

type geminiToolCallIDs struct {
	counts map[string]int

	calls int
}

func newGeminiToolCallIDs() *geminiToolCallIDs {
	return &geminiToolCallIDs{counts: map[string]int{}}
}

func (g *geminiToolCallIDs) next(name, nativeID string) string {
	g.calls++
	if id := strings.TrimSpace(nativeID); id != "" {
		return id
	}
	n := g.counts[name]
	g.counts[name] = n + 1
	if n == 0 {
		return stableToolCallIDByName(name)
	}
	return stableToolCallIDByName(name) + "_" + strconv.Itoa(n)
}

type geminiStreamDecoder struct {
	adapter *Adapter
	ids     *geminiToolCallIDs
}

// NewStreamDecoder constructs and initializes a stream decoder.
func (a *Adapter) NewStreamDecoder() protocol.StreamEventDecoder {
	return &geminiStreamDecoder{adapter: a, ids: newGeminiToolCallIDs()}
}

func (d *geminiStreamDecoder) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return d.adapter.decodeStreamFrame(eventType, data, d.ids)
}

func (a *Adapter) EncodeStreamEvent(evt *canonical.StreamEvent) (string, []byte, error) {
	if evt.RawDataPassthroughAllowed(a.Name()) && evt.RawEventType == "" {
		return evt.RawEventType, evt.RawData, nil
	}

	switch evt.Type {
	case canonical.StreamEventPing:
		return "", nil, nil

	case canonical.StreamEventStart:

		return "", nil, nil

	case canonical.StreamEventError:
		data, err := encodeStreamError(evt.Error)
		return "", data, err

	case canonical.StreamEventDelta, canonical.StreamEventDone:
		raw := geminiResponse{}
		candidate := geminiCandidate{}
		candidate.Content.Role = "model"
		if evt.Delta != nil {
			if evt.Delta.Text != "" {
				candidate.Content.Parts = append(candidate.Content.Parts, geminiPart{Text: evt.Delta.Text})
			}
			if evt.Delta.ToolCall != nil {
				candidate.Content.Parts = append(candidate.Content.Parts, geminiPart{
					FunctionCall: &geminiFunctionCall{
						Name: evt.Delta.ToolCall.Name,
						Args: decodeJSONMap(evt.Delta.ToolCall.Arguments),
					},
				})
			}
			if evt.Delta.StopReason != "" {
				candidate.FinishReason = encodeFinishReason(evt.Delta.StopReason)
			}
		}
		for _, block := range evt.ReasoningDelta {
			candidate.Content.Parts = append(candidate.Content.Parts, geminiPart{Text: block.Text, Thought: true})
		}
		if evt.Type == canonical.StreamEventDone && candidate.FinishReason == "" {
			candidate.FinishReason = "STOP"
		}
		raw.Candidates = append(raw.Candidates, candidate)
		if evt.Usage != nil {
			raw.UsageMetadata = geminiUsageMetadataFrom(*evt.Usage)
		}
		data, err := sonic.Marshal(raw)
		return "", data, err

	default:
		return "", nil, routingerr.New(routingerr.KindNotImplemented, "unsupported gemini stream event")
	}
}

func (a *Adapter) EncodeStreamEvents(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	if evt == nil {
		return nil, nil
	}
	if evt.Type == canonical.StreamEventDone {
		eventName, data, err := a.EncodeStreamEvent(evt)
		if err != nil || data == nil {
			return nil, err
		}
		return []protocol.EncodedStreamEvent{{EventName: eventName, Data: data}}, nil
	}
	if evt.Type == canonical.StreamEventDelta && evt.Delta != nil && evt.Delta.StopReason != "" && evt.Delta.Text == "" && evt.Delta.ToolCall == nil && len(evt.ReasoningDelta) == 0 {
		done := *evt
		done.Type = canonical.StreamEventDone
		done.FinishReason = string(evt.Delta.StopReason)
		eventName, data, err := a.EncodeStreamEvent(&done)
		if err != nil || data == nil {
			return nil, err
		}
		return []protocol.EncodedStreamEvent{{EventName: eventName, Data: data}}, nil
	}
	eventName, data, err := a.EncodeStreamEvent(evt)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, nil
	}
	return []protocol.EncodedStreamEvent{{EventName: eventName, Data: data}}, nil
}

func markGeminiSystemInstructionPresence(req *canonical.Request, raw json.RawMessage) {
	var system struct {
		Parts []map[string]json.RawMessage `json:"parts"`
	}
	if sonic.Unmarshal(raw, &system) != nil {
		return
	}
	for _, part := range system.Parts {
		if rawText, ok := part["text"]; ok {
			req.MarkPresentRaw("conversation.system_instruction", "$.systemInstruction.parts[].text", rawText)
			return
		}
	}
}

func applyGeminiPresenceRaw(req *canonical.Request, data []byte, vertex bool) ([]byte, error) {
	if req == nil {
		return data, nil
	}
	var err error
	if req.Presence.ContainsKind("conversation.messages", canonical.PresenceKindEmptyArray) {
		data, err = sjson.SetRawBytes(data, "contents", []byte("[]"))
		if err != nil {
			return nil, err
		}
	}
	if req.Presence.ContainsKind("tool.definitions", canonical.PresenceKindEmptyArray) {
		data, err = sjson.SetRawBytes(data, "tools", []byte("[]"))
		if err != nil {
			return nil, err
		}
	}
	if req.Presence.ContainsKind("cache.resource_id", canonical.PresenceKindEmptyString) {
		data, err = sjson.SetBytes(data, "cachedContent", "")
		if err != nil {
			return nil, err
		}
	}
	if req.Presence.ContainsKind("conversation.system_instruction", canonical.PresenceKindEmptyString) {
		data, err = sjson.SetRawBytes(data, "systemInstruction", []byte(`{"parts":[{"text":""}]}`))
		if err != nil {
			return nil, err
		}
	}
	if !vertex && req.Presence.ContainsKind("request.service_tier", canonical.PresenceKindEmptyString) {
		data, err = sjson.SetBytes(data, "serviceTier", "")
		if err != nil {
			return nil, err
		}
	}
	if req.Presence.ContainsKind("generation.max_output_tokens", canonical.PresenceKindZero) {
		data, err = sjson.SetBytes(data, "generationConfig.maxOutputTokens", 0)
		if err != nil {
			return nil, err
		}
	}
	if req.Presence.ContainsKind("generation.stop_sequences", canonical.PresenceKindEmptyArray) {
		data, err = sjson.SetRawBytes(data, "generationConfig.stopSequences", []byte("[]"))
		if err != nil {
			return nil, err
		}
	}
	if req.Presence.ContainsKind("response.mime_type", canonical.PresenceKindEmptyString) {
		data, err = sjson.SetBytes(data, "generationConfig.responseMimeType", "")
		if err != nil {
			return nil, err
		}
	}
	if req.Presence.ContainsKind("response.schema", canonical.PresenceKindEmptyObject) {
		data, err = sjson.SetRawBytes(data, "generationConfig.responseSchema", []byte("{}"))
		if err != nil {
			return nil, err
		}
	}
	if req.Presence.ContainsKind("reasoning.budget_tokens", canonical.PresenceKindZero) {
		data, err = sjson.SetBytes(data, "generationConfig.thinkingConfig.thinkingBudget", 0)
		if err != nil {
			return nil, err
		}
	}
	if req.Presence.ContainsKind("reasoning.thinking_level", canonical.PresenceKindEmptyString) {
		data, err = sjson.SetBytes(data, "generationConfig.thinkingConfig.thinkingLevel", "")
		if err != nil {
			return nil, err
		}
	}
	if req.Presence.ContainsKind("reasoning.include_thoughts", canonical.PresenceKindFalse) {
		data, err = sjson.SetBytes(data, "generationConfig.thinkingConfig.includeThoughts", false)
		if err != nil {
			return nil, err
		}
	}
	return data, nil
}

var _ protocol.OnDemandRequestReader = (*Adapter)(nil)

// UnknownRequestMembers handles unknown request members.
func (a *Adapter) UnknownRequestMembers(body []byte) []string {
	return a.UnknownRequestDocMembers(protocol.DocRoot(googlegeneratecontent.CamelRequestKeys(body)))
}

func (a *Adapter) ReadsDocOnDemand(jsondoc.Value) bool { return true }

func knownGeminiGenerateContentRequestKey(key string) bool {
	switch key {
	case "contents", "tools", "toolConfig", "generationConfig", "systemInstruction", "safetySettings", "cachedContent", "cacheControl", "serviceTier":
		return true
	default:
		return false
	}
}

// ProviderScopedMappingNames handles provider scoped mapping names.
func (a *Adapter) ProviderScopedMappingNames() []string {
	return jsonfacts.MappingNames(geminiTopLevelProviderScopedMappings(), geminiGenerationProviderScopedMappings())
}

func geminiTopLevelProviderScopedMappings() map[string]string {
	return map[string]string{
		"safetySettings": "provider.google.safety_settings",
	}
}

func geminiGenerationProviderScopedMappings() map[string]string {
	return map[string]string{
		"candidateCount":             "provider.google.candidate_count",
		"enableEnhancedCivicAnswers": "provider.google.enable_enhanced_civic_answers",
		"frequencyPenalty":           "provider.google.frequency_penalty",
		"imageConfig":                "provider.google.image_config",
		"logprobs":                   "provider.google.logprobs",
		"mediaResolution":            "provider.google.media_resolution",
		"presencePenalty":            "provider.google.presence_penalty",
		"responseLogprobs":           "provider.google.response_logprobs",
		"responseModalities":         "provider.google.response_modalities",
		"seed":                       "provider.google.seed",
		"speechConfig":               "provider.google.speech_config",
		"topK":                       "provider.google.top_k",
	}
}

func normalizeGeminiFunctionCallingMode(mode string) string {
	switch strings.ToUpper(strings.TrimSpace(mode)) {
	case "AUTO":
		return "auto"
	case "ANY":
		return "any"
	case "NONE":
		return "none"
	default:
		return strings.ToLower(strings.TrimSpace(mode))
	}
}

func encodeGeminiFunctionCallingMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "auto":
		return "AUTO"
	case "any":
		return "ANY"
	case "none":
		return "NONE"
	default:
		return strings.ToUpper(strings.TrimSpace(mode))
	}
}

func (a *Adapter) OutboundPath(_ canonical.Operation) string        { return "/v1beta/models" }
func (a *Adapter) OutboundHeaders(_ *canonical.Request) http.Header { return http.Header{} }

func modelFromPath(path string) string {
	start := strings.Index(path, "/models/")
	if start < 0 {
		return ""
	}
	path = path[start+len("/models/"):]
	if idx := strings.Index(path, ":"); idx >= 0 {
		return path[:idx]
	}
	return path
}

func pathHasModelCarrier(path string) bool {
	return strings.Contains(path, "/models/")
}

func decodeGeminiContent(content geminiContent) canonical.Message {
	msg := canonical.Message{Role: decodeGeminiRole(content.Role)}

	callIDs := newGeminiToolCallIDs()
	resultIDs := newGeminiToolCallIDs()
	for _, part := range content.Parts {
		switch {
		case part.Thought:
			msg.Content = append(msg.Content, canonical.ContentBlock{
				Type: canonical.ContentTypeReasoning,
				Text: part.Text,
				Reasoning: &canonical.ReasoningContent{
					Text: part.Text,
				},
			})
		case part.Text != "":
			msg.Content = append(msg.Content, canonical.ContentBlock{
				Type: canonical.ContentTypeText,
				Text: part.Text,
			})
		case part.InlineData != nil:
			blk := canonicalBlockFromGeminiMedia(part.InlineData.MimeType, part.InlineData.Data, "")
			applyGeminiPartImageMetadata(&blk, part.ImageMetadata)
			msg.Content = append(msg.Content, blk)
		case part.FileData != nil:
			blk := canonicalBlockFromGeminiMedia(part.FileData.MimeType, "", part.FileData.FileURI)
			applyGeminiPartImageMetadata(&blk, part.ImageMetadata)
			msg.Content = append(msg.Content, blk)
		case part.FunctionCall != nil:
			args, _ := geminiSortedSonic.Marshal(part.FunctionCall.Args)
			argsStr := string(args)

			toolCallID := callIDs.next(part.FunctionCall.Name, part.FunctionCall.ID)
			msg.Content = append(msg.Content, canonical.ContentBlock{
				Type: canonical.ContentTypeToolCall,
				ToolCall: &canonical.ToolCall{
					ID:        toolCallID,
					Name:      part.FunctionCall.Name,
					Arguments: argsStr,
				},
			})
		case part.FunctionResponse != nil:
			payload, _ := geminiSortedSonic.Marshal(part.FunctionResponse.Response)

			toolCallID := resultIDs.next(part.FunctionResponse.Name, part.FunctionResponse.ID)

			parts := []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: string(payload)}}
			for _, media := range part.FunctionResponse.Parts {
				switch {
				case media.InlineData != nil:
					parts = append(parts, canonicalBlockFromGeminiMedia(media.InlineData.MimeType, media.InlineData.Data, ""))
				case media.FileData != nil:
					parts = append(parts, canonicalBlockFromGeminiMedia(media.FileData.MimeType, "", media.FileData.FileURI))
				}
			}
			msg.Content = append(msg.Content, canonical.ContentBlock{
				Type:       canonical.ContentTypeToolResult,
				ToolResult: canonical.NewToolResult(toolCallID, parts, "\n", false),
			})
		}
	}
	return msg
}

func encodeGeminiMessage(msg canonical.Message) geminiContent {
	content := geminiContent{Role: encodeGeminiRole(msg.Role)}
	for _, block := range msg.Content {
		switch block.Type {
		case canonical.ContentTypeToolCall:
			if block.ToolCall != nil {
				content.Parts = append(content.Parts, geminiPart{
					FunctionCall: &geminiFunctionCall{
						Name: block.ToolCall.Name,
						Args: decodeJSONMap(block.ToolCall.Arguments),
					},
				})
			}
		case canonical.ContentTypeToolResult:
			if block.ToolResult != nil {

				response := &geminiFunctionResponse{
					Name:     block.ToolResult.ToolCallID,
					Response: decodeJSONMap(block.ToolResult.Content),
				}
				for _, part := range block.ToolResult.Parts {
					switch {
					case part.Type == canonical.ContentTypeImage && part.Image != nil:
						response.Parts = append(response.Parts, geminiPartFromMedia(part.Image.MediaType, part.Image.Data, part.Image.URL, "image/png"))
					case part.Type == canonical.ContentTypeDocument && part.Document != nil:
						response.Parts = append(response.Parts, geminiPartFromMedia(part.Document.MediaType, part.Document.Data, firstNonEmpty(part.Document.URL, part.Document.FileID), "application/pdf"))
					}
				}
				content.Parts = append(content.Parts, geminiPart{FunctionResponse: response})
			}
		default:
			content.Parts = appendGeminiContentPart(content.Parts, block)
		}
	}
	return content
}

func appendGeminiContentPart(parts []geminiPart, block canonical.ContentBlock) []geminiPart {
	switch block.Type {
	case canonical.ContentTypeText:
		return append(parts, geminiPart{Text: block.Text})
	case canonical.ContentTypeReasoning:
		text := block.Text
		if block.Reasoning != nil && block.Reasoning.Text != "" {
			text = block.Reasoning.Text
		}
		return append(parts, geminiPart{Text: text, Thought: true})
	case canonical.ContentTypeImage:
		if block.Image != nil {
			p := geminiPartFromMedia(block.Image.MediaType, block.Image.Data, block.Image.URL, "image/png")
			if rt := strings.TrimSpace(block.Image.ReferenceType); rt != "" {
				p.ImageMetadata = &geminiImageMetadata{ReferenceType: strings.ToUpper(rt)}
			}
			return append(parts, p)
		}
	case canonical.ContentTypeDocument:
		if block.Document != nil {
			return append(parts, geminiPartFromMedia(block.Document.MediaType, block.Document.Data, firstNonEmpty(block.Document.URL, block.Document.FileID), "application/pdf"))
		}
	}
	return parts
}

func applyGeminiPartImageMetadata(blk *canonical.ContentBlock, meta *geminiImageMetadata) {
	if blk == nil || blk.Image == nil || meta == nil {
		return
	}
	if rt := strings.TrimSpace(meta.ReferenceType); rt != "" {
		blk.Image.ReferenceType = strings.ToUpper(rt)
	}
}

func annotateGeminiResponseImageLayers(msg *canonical.Message) {
	if msg == nil {
		return
	}
	rasterIdx := make([]int, 0, len(msg.Content))
	vectorIdx := make([]int, 0, len(msg.Content))
	for i := range msg.Content {
		blk := &msg.Content[i]
		if blk.Type != canonical.ContentTypeImage || blk.Image == nil {
			continue
		}
		baseMIME, _, _ := strings.Cut(blk.Image.MediaType, ";")
		if strings.EqualFold(strings.TrimSpace(baseMIME), "image/svg+xml") {
			vectorIdx = append(vectorIdx, i)
		} else {
			rasterIdx = append(rasterIdx, i)
		}
	}
	if len(rasterIdx) >= 2 && len(vectorIdx) == 0 {
		for z, idx := range rasterIdx {
			zCopy := z
			img := msg.Content[idx].Image
			img.ZIndex = &zCopy
			if z == 0 {
				img.LayerRole = "background"
			} else {
				img.LayerRole = "foreground"
			}
		}
	} else if len(vectorIdx) > 0 && len(rasterIdx) > 0 {
		for _, idx := range vectorIdx {
			msg.Content[idx].Image.LayerRole = "vector"
		}
		for _, idx := range rasterIdx {
			msg.Content[idx].Image.LayerRole = "preview"
		}
	}
}

func canonicalBlockFromGeminiMedia(mediaType string, data string, uri string) canonical.ContentBlock {
	mt := strings.TrimSpace(mediaType)
	if mt == "" || strings.HasPrefix(strings.ToLower(mt), "text/") {
		if data != "" && canonical.ImageMediaType("", data) == "image/svg+xml" {
			mt = "image/svg+xml"
		}
	}
	if strings.HasPrefix(strings.ToLower(mt), "image/") {
		return canonical.ContentBlock{
			Type: canonical.ContentTypeImage,
			Image: &canonical.ImageContent{
				Data:      data,
				URL:       uri,
				MediaType: mt,
			},
		}
	}
	return canonical.ContentBlock{
		Type: canonical.ContentTypeDocument,
		Document: &canonical.DocumentContent{
			Data:      data,
			URL:       uri,
			MediaType: mediaType,
		},
	}
}

func geminiPartFromMedia(mediaType string, data string, uri string, defaultMediaType string) geminiPart {
	mediaType = firstNonEmpty(mediaType, defaultMediaType)
	data = strings.TrimSpace(data)
	uri = strings.TrimSpace(uri)
	if parsedMediaType, parsedData, ok := splitGeminiDataURL(firstNonEmpty(data, uri)); ok {
		return geminiPart{InlineData: &geminiBlob{MimeType: firstNonEmpty(mediaType, parsedMediaType), Data: parsedData}}
	}
	if data != "" {
		return geminiPart{InlineData: &geminiBlob{MimeType: mediaType, Data: data}}
	}
	return geminiPart{FileData: &geminiFileData{MimeType: mediaType, FileURI: uri}}
}

func splitGeminiDataURL(value string) (string, string, bool) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "data:") {
		return "", "", false
	}
	head, data, ok := strings.Cut(strings.TrimPrefix(value, "data:"), ",")
	if !ok {
		return "", "", false
	}
	mediaType, _, _ := strings.Cut(head, ";")
	return mediaType, data, true
}

func intFromAny(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		i, err := v.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

func stringFromAny(value any) (string, bool) {
	if s, ok := value.(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s), true
	}
	return "", false
}

func decodeGeminiGoogleSearchTool(tool *geminiGoogleSearch) map[string]any {
	if tool == nil {
		return nil
	}
	config := map[string]any{"source_type": "gemini_google_search"}
	if len(tool.ExcludeDomains) > 0 {
		config["blocked_domains"] = append([]string(nil), tool.ExcludeDomains...)
	}
	if len(tool.SearchTypes) > 0 {
		config["search_types"] = cloneMap(tool.SearchTypes)
	}
	if strings.TrimSpace(tool.BlockingConfidence) != "" {
		config["blocking_confidence"] = tool.BlockingConfidence
	}
	if len(tool.TimeRangeFilter) > 0 {
		config["time_range_filter"] = cloneMap(tool.TimeRangeFilter)
	}
	return config
}

func encodeGeminiGoogleSearchTool(tool canonical.Tool) *geminiGoogleSearch {
	out := &geminiGoogleSearch{}
	if values := stringSliceFromConfig(tool.Config, "blocked_domains"); len(values) > 0 {
		out.ExcludeDomains = values
	}
	if searchTypes := mapFromConfig(tool.Config, "search_types"); len(searchTypes) > 0 {
		out.SearchTypes = searchTypes
	}
	if blocking := stringFromConfig(tool.Config, "blocking_confidence", ""); blocking != "" {
		out.BlockingConfidence = blocking
	}
	if timeRange := mapFromConfig(tool.Config, "time_range_filter"); len(timeRange) > 0 {
		out.TimeRangeFilter = timeRange
	}
	return out
}

func emptyMapAsNil(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	return in
}

func cloneMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func mapFromConfig(config map[string]any, key string) map[string]any {
	if value, ok := config[key].(map[string]any); ok {
		return cloneMap(value)
	}
	return nil
}

func stringFromConfig(config map[string]any, key string, fallback string) string {
	if value, ok := config[key].(string); ok && strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func stringSliceFromConfig(config map[string]any, key string) []string {
	if config == nil {
		return nil
	}
	switch value := config[key].(type) {
	case []string:
		return append([]string(nil), value...)
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func collectGeminiParts(parts []geminiPart) string {
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part.Text) != "" {
			values = append(values, part.Text)
		}
	}
	return strings.Join(values, "\n")
}

func collectTextBlocks(blocks []canonical.ContentBlock) string {
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == canonical.ContentTypeText && strings.TrimSpace(block.Text) != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func decodeGeminiRole(role string) canonical.Role {
	switch role {
	case "model":
		return canonical.RoleAssistant
	default:
		return canonical.RoleUser
	}
}

func encodeGeminiRole(role canonical.Role) string {
	switch role {
	case canonical.RoleAssistant:
		return "model"
	default:
		return "user"
	}
}

func decodeFinishReason(reason string) canonical.StopReason {
	switch reason {
	case "MAX_TOKENS":
		return canonical.StopReasonMaxTokens
	case "STOP_SEQUENCE":
		return canonical.StopReasonStop
	default:

		return canonical.StopReasonEnd
	}
}

func encodeFinishReason(reason canonical.StopReason) string {
	switch reason {
	case canonical.StopReasonMaxTokens:
		return "MAX_TOKENS"
	case canonical.StopReasonStop:
		return "STOP_SEQUENCE"
	default:

		return "STOP"
	}
}

func decodeJSONMap(raw string) map[string]any {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}
	}
	var out map[string]any
	if err := sonic.Unmarshal([]byte(raw), &out); err != nil {
		return map[string]any{"raw": raw}
	}
	return out
}

func decodeGeminiResponseFormat(cfg *geminiGenerationConfig) *canonical.ResponseFormat {
	if cfg == nil {
		return nil
	}
	schema := cfg.ResponseSchema
	if len(schema) == 0 {
		schema = cfg.ResponseJSONSchema
	}
	switch cfg.ResponseMimeType {
	case "application/json":
		rf := &canonical.ResponseFormat{Type: "json_object"}
		if len(schema) > 0 {
			rf.Type = "json_schema"
			rf.Schema = schema
		}
		return rf
	case "", "text/plain":
		if len(schema) == 0 {
			return nil
		}
		return &canonical.ResponseFormat{Type: "json_schema", Schema: schema}
	default:
		return &canonical.ResponseFormat{Type: cfg.ResponseMimeType, Schema: schema}
	}
}

func encodeGeminiResponseFormat(cfg *geminiGenerationConfig, rf *canonical.ResponseFormat) {
	if cfg == nil || rf == nil {
		return
	}
	switch rf.Type {
	case "json_object":
		cfg.ResponseMimeType = "application/json"
	case "json_schema":
		cfg.ResponseMimeType = "application/json"
		cfg.ResponseSchema = rf.Schema
	default:
		cfg.ResponseMimeType = "text/plain"
	}
}

func decodeGeminiThinkingConfig(cfg *geminiThinkingConfig) *canonical.ReasoningConfig {
	if cfg == nil {
		return nil
	}
	reasoning := &canonical.ReasoningConfig{
		ThinkingLevel:   cfg.ThinkingLevel,
		IncludeThoughts: cfg.IncludeThoughts,
	}
	if normalized := canonical.NormalizeEffort(cfg.ThinkingLevel); normalized != "" {
		reasoning.Effort = normalized
	}
	if cfg.ThinkingBudget != nil {
		budget := *cfg.ThinkingBudget
		reasoning.BudgetTokens = &budget
	}
	return reasoning
}

var geminiEfforts = effortlevel.GeminiGenerate()

func encodeGeminiThinkingConfig(req *canonical.Request) *geminiThinkingConfig {
	reasoning := req.Reasoning
	if reasoning == nil {
		return nil
	}
	const wirePath = "generationConfig.thinkingConfig"
	efforts := effortlevel.Available(geminiEfforts, req.ModelReasoningEfforts)
	rawThinkingLevel := strings.TrimSpace(reasoning.ThinkingLevel)
	requestedEffort := canonical.NormalizeEffort(reasoning.Effort)
	rawEffort, _ := effortlevel.Resolve(requestedEffort, efforts)
	req.AuditReasoningEffortResolved(wirePath, requestedEffort, rawEffort)

	if rawEffort == canonical.EffortNone {
		zero := 0
		return &geminiThinkingConfig{ThinkingBudget: &zero}
	}

	thinkingLevel := ""
	switch {
	case rawThinkingLevel != "":

		requestedLevel := canonical.NormalizeEffort(rawThinkingLevel)
		if normalized, ok := effortlevel.Resolve(requestedLevel, efforts); ok {
			if requestedEffort == "" {
				req.AuditReasoningEffortResolved(wirePath, requestedLevel, normalized)
			}
			thinkingLevel = effortToGeminiThinkingLevel(normalized)
		}
	case rawEffort != "":
		thinkingLevel = effortToGeminiThinkingLevel(rawEffort)
	}

	if thinkingLevel == "" && reasoning.BudgetTokens == nil && reasoning.IncludeThoughts == nil {
		return nil
	}
	out := &geminiThinkingConfig{
		ThinkingLevel:   thinkingLevel,
		IncludeThoughts: reasoning.IncludeThoughts,
	}
	if reasoning.BudgetTokens != nil {
		budget := *reasoning.BudgetTokens
		out.ThinkingBudget = &budget
	}
	return out
}

func effortToGeminiThinkingLevel(effort string) string {
	switch effort {
	case canonical.EffortMinimal:
		return "MINIMAL"
	case canonical.EffortLow:
		return "LOW"
	case canonical.EffortMedium:
		return "MEDIUM"
	case canonical.EffortHigh:
		return "HIGH"
	default:
		return ""
	}
}

func totalGeminiTokens(usage canonical.Usage) int {
	if usage.TotalTokens > 0 {
		return int(usage.TotalTokens)
	}
	return int(usage.InputTokens + usage.OutputTokens)
}

func stableToolCallIDByName(name string) string {
	h := sha256.New()
	h.Write([]byte("gemini_fc:"))
	h.Write([]byte(name))
	return "call_" + hex.EncodeToString(h.Sum(nil))[:16]
}

func syntheticResponseID(body []byte) string {
	h := sha256.New()
	h.Write([]byte("resp:"))
	h.Write(body)
	return "gen_" + hex.EncodeToString(h.Sum(nil))[:16]
}

func (a *Adapter) decodeEmbedContentRequest(body []byte, path string) (*canonical.Request, error) {
	var probe map[string]json.RawMessage
	if err := sonic.Unmarshal(body, &probe); err != nil {
		return nil, fmt.Errorf("decode gemini embed: %w", err)
	}
	model := strings.TrimPrefix(gjson.GetBytes(body, "model").Str, "models/")
	if model == "" {
		model = modelFromPath(path)
	}

	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          operationEmbeddingCreate,
		InboundSDKType:       "google",
		InboundRequestFormat: "Google Gemini Embed",
		InboundEndpointType:  "embedding",
		InboundOperation:     operationEmbeddingCreate,
		Transport:            "http",
		ClientFormat:         canonical.FormatGemini,
		Model:                model,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	if r, ok := probe["model"]; ok {
		req.MarkPresentRaw("request.model.name", "$.model", r)
	}
	codec, err := embedrerank.ForEndpoint(geminiEmbeddingEndpointForPath(path))
	if err != nil {
		return nil, err
	}
	if codec.Key == geminiBatchEmbeddingEndpoint {
		req.OperationID = operationEmbeddingBatchCreate
		req.InboundOperation = operationEmbeddingBatchCreate
	}
	if err := codec.DecodeRequest(body, req); err != nil {
		return nil, fmt.Errorf("decode gemini embed: %w", err)
	}
	return req, nil
}

const (
	operationEmbeddingCreate      = "embedding.create"
	operationEmbeddingBatchCreate = "embedding.batch_create"
	geminiEmbeddingEndpoint       = "google.embedding.create"
	geminiBatchEmbeddingEndpoint  = "google.embedding.batch_create"
	vertexEmbeddingEndpoint       = "google.embedding.create~vertex"
)

func geminiEmbeddingEndpointForPath(path string) string {
	switch {
	case strings.Contains(path, ":batchEmbedContents"):
		return geminiBatchEmbeddingEndpoint
	case strings.Contains(path, "/publishers/google/"):
		return vertexEmbeddingEndpoint
	}
	return geminiEmbeddingEndpoint
}

func encodeGeminiEmbeddingRequest(req *canonical.Request) ([]byte, error) {
	if req == nil || req.Embedding == nil {
		return nil, fmt.Errorf("gemini embed encode: missing Embedding subrequest")
	}
	key := geminiEmbeddingEndpoint
	if len(req.Embedding.Inputs) > 1 {
		key = geminiBatchEmbeddingEndpoint
	}
	codec, err := embedrerank.ForEndpoint(key)
	if err != nil {
		return nil, err
	}
	return codec.EncodeRequest(req)
}

// ForEndpoint handles for endpoint.
func (a *Adapter) ForEndpoint(key string) (protocol.Adapter, error) {
	bound, err := embedrerank.Bind(a, key)
	if err != nil || bound != a {
		return bound, err
	}
	return &Adapter{endpoint: strings.TrimSpace(key)}, nil
}
