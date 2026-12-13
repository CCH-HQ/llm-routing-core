package openaicompat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"mime"
	"net/http"
	"strings"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

const (
	operationEmbeddingCreate  = "embedding.create"
	operationModerationCreate = "moderation.create"
	operationAudioSpeech      = "audio.speech"
	operationAudioTranscribe  = "audio.transcribe"
	operationAudioTranslate   = "audio.translate"
	operationEvaluationCreate = vendorformat.OperationEvaluationCreate
)

var (
	_ protocol.OperationResponseDecoder     = (*Adapter)(nil)
	_ protocol.OperationResponseFactsReader = (*Adapter)(nil)
	_ protocol.ResponseMediaTyper           = (*Adapter)(nil)
)

// DecodeOperationResponse decodes operation response from wire format.
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	switch operationID {
	case operationEmbeddingCreate:
		return decodeOpenAIEmbeddingResponse(body)
	case operationModerationCreate:
		return decodeOpenAIModerationResponse(body)
	case operationAudioSpeech:
		return decodeOpenAISpeechResponse(body, headers), nil
	case operationAudioTranscribe, operationAudioTranslate:
		return decodeOpenAITranscriptionResponse(operationID, body, headers)
	case operationEvaluationCreate:
		return vendorformat.DecodeEvaluationResponse(canonical.EvaluationFormatDecisions, body)
	case operationImageGenerate, operationImageEdit, operationImageVariation:
		if _, ok := isXAIImageEndpoint(a.endpoint); ok {
			return decodeXAIImagesResponse(operationID, body)
		}
		return decodeOpenAIImagesResponse(operationID, body)
	case operationVideoGenerate, operationVideoGet:
		return decodeOpenAIVideoResponse(operationID, body)
	default:
		return a.DecodeResponse(body, headers)
	}
}

// ReadOperationResponseFacts handles read operation response facts.
func (a *Adapter) ReadOperationResponseFacts(operationID string, body []byte, headers http.Header) (*canonical.Response, bool, error) {
	switch operationID {
	case operationEmbeddingCreate:
		resp, err := readOpenAIEmbeddingFacts(body)
		return resp, true, err
	case operationModerationCreate:
		resp, err := readOpenAIModerationFacts(body)
		return resp, true, err
	case operationAudioSpeech:
		return &canonical.Response{Shallow: true, Resource: canonical.CanonicalResource{OperationID: operationID}}, true, nil
	case operationAudioTranscribe, operationAudioTranslate:
		resp, err := decodeOpenAITranscriptionResponse(operationID, body, headers)
		if err != nil {
			return nil, true, err
		}
		return shallowNonConversation(operationID, resp), true, nil
	case operationEvaluationCreate:
		resp, err := vendorformat.ReadEvaluationFacts(body)
		return resp, true, err
	case operationImageGenerate, operationImageEdit, operationImageVariation:
		return nil, false, nil
	default:
		return a.ReadResponseFacts(body, headers)
	}
}

// ResponseMediaType handles response media type.
func (a *Adapter) ResponseMediaType(resp *canonical.Response) string {
	if resp == nil {
		return ""
	}
	switch resp.Resource.OperationID {
	case operationAudioSpeech:
		if resp.Speech != nil {
			return resp.Speech.MediaType
		}
	case operationAudioTranscribe, operationAudioTranslate:
		if resp.Transcription != nil {
			return resp.Transcription.MediaType
		}
	}
	return ""
}

func encodeNonConversationResponse(resp *canonical.Response) ([]byte, bool, error) {
	switch resp.Resource.OperationID {
	case operationEmbeddingCreate:
		body, err := encodeOpenAIEmbeddingResponse(resp)
		return body, true, err
	case operationModerationCreate:
		body, err := encodeOpenAIModerationResponse(resp)
		return body, true, err
	case operationAudioSpeech:
		if resp.Speech == nil {
			return nil, true, fmt.Errorf("openai encode speech response: response has no audio")
		}
		return resp.Speech.Audio, true, nil
	case operationAudioTranscribe, operationAudioTranslate:
		body, err := encodeOpenAITranscriptionResponse(resp)
		return body, true, err
	case operationEvaluationCreate:

		body, err := vendorformat.EncodeEvaluationResponseAs(canonical.EvaluationFormatDecisions, resp)
		return body, true, err
	case operationVideoGenerate, operationVideoGet:
		body, err := encodeOpenAIVideoResponse(resp)
		return body, true, err
	default:
		return nil, false, nil
	}
}

var _ protocol.OperationRequestContent = (*Adapter)(nil)

// DecodeOperationRequestContent decodes operation request content from wire format.
func (a *Adapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	switch operationID {
	case operationEvaluationCreate:
		evaluation, _, err := vendorformat.DecodeEvaluationRequest(canonical.EvaluationFormatDecisions, body)
		if err != nil {
			return true, err
		}
		req.Evaluation = evaluation
		return true, nil
	case operationModerationCreate:
		moderation, _, err := vendorformat.DecodeModerationRequest(vendorformat.ModerationFormatOpenAI, body)
		if err != nil {
			return true, err
		}
		req.ModerationInput = moderation
		return true, nil
	}
	return false, nil
}

func encodeNonConversationRequest(req *canonical.Request) ([]byte, bool, error) {
	switch {
	case req.OperationID == operationEvaluationCreate && req.Evaluation != nil:
		body, err := vendorformat.EncodeEvaluationRequest(canonical.EvaluationFormatDecisions, req.Model, req.Evaluation)
		return body, true, err
	case req.OperationID == operationModerationCreate && req.ModerationInput != nil:
		body, err := vendorformat.EncodeModerationRequest(vendorformat.ModerationFormatOpenAI, req.Model, req.ModerationInput)
		if err == nil {
			vendorformat.ModerationMetadataAudit(req, vendorformat.ModerationFormatOpenAI)
		}
		return body, true, err
	}
	return nil, false, nil
}

func shallowNonConversation(operationID string, resp *canonical.Response) *canonical.Response {
	return &canonical.Response{
		Shallow:            true,
		ID:                 resp.ID,
		Model:              resp.Model,
		FinalModel:         resp.FinalModel,
		ProviderResponseID: resp.ProviderResponseID,
		Usage:              resp.Usage,
		Resource:           canonical.CanonicalResource{OperationID: operationID},
	}
}

func decodeOpenAIEmbeddingResponse(body []byte) (*canonical.Response, error) {
	resp, err := openAIEmbeddingCodec().DecodeResponse(body)
	if err != nil {
		return nil, err
	}
	resp.MarkExtracted("response.model.name", "$.model")
	resp.MarkExtracted("usage.input_tokens", "$.usage.prompt_tokens")
	return resp, nil
}

func readOpenAIEmbeddingFacts(body []byte) (*canonical.Response, error) {
	return openAIEmbeddingCodec().ReadFacts(body)
}

func encodeOpenAIEmbeddingResponse(resp *canonical.Response) ([]byte, error) {
	if resp.Embedding == nil {
		return nil, fmt.Errorf("openai encode embedding response: response has no embedding result")
	}
	return openAIEmbeddingCodec().EncodeResponse(resp)
}

func looksLikeOpenAIEmbeddingResponse(body []byte) bool {
	var probe struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	if sonic.Unmarshal(body, &probe) != nil || len(probe.Data) == 0 {
		return false
	}
	_, ok := probe.Data[0]["embedding"]
	return ok
}

type oaiModerationResponse struct {
	ID      string                `json:"id"`
	Model   string                `json:"model"`
	Results []oaiModerationResult `json:"results"`
	Usage   *oaiUsage             `json:"usage,omitempty"`
}

type oaiModerationDecoded struct {
	ID      string                              `json:"id"`
	Model   string                              `json:"model"`
	Results []vendorformat.ModerationResultWire `json:"results"`
	Usage   *oaiUsage                           `json:"usage,omitempty"`
}

type oaiModerationResult struct {
	Flagged                   *bool               `json:"flagged,omitempty"`
	Categories                map[string]bool     `json:"categories,omitempty"`
	CategoryScores            map[string]float64  `json:"category_scores,omitempty"`
	CategoryAppliedInputTypes map[string][]string `json:"category_applied_input_types,omitempty"`
}

type oaiModerationFactsResponse struct {
	ID      string            `json:"id"`
	Model   string            `json:"model"`
	Results []json.RawMessage `json:"results"`
	Usage   *oaiUsage         `json:"usage,omitempty"`
}

func decodeOpenAIModerationResponse(body []byte) (*canonical.Response, error) {

	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("openai moderation decode response: %w", err)
	}
	var raw oaiModerationDecoded
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("openai moderation decode response: %w", err)
	}
	result := &canonical.ModerationResult{Results: make([]canonical.ModerationVerdict, 0, len(raw.Results))}
	for _, item := range raw.Results {
		result.Results = append(result.Results, vendorformat.ModerationVerdictOf(item))
	}
	resp := &canonical.Response{
		ID:                 raw.ID,
		Model:              raw.Model,
		FinalModel:         raw.Model,
		ProviderResponseID: raw.ID,
		Usage:              canonicalUsageFromOAI(raw.Usage),
		Resource:           canonical.CanonicalResource{OperationID: operationModerationCreate},
		Moderation:         result,
	}
	resp.MarkExtracted("provider.response.id", "$.id")
	resp.MarkExtracted("response.model.name", "$.model")
	return resp, nil
}

func readOpenAIModerationFacts(body []byte) (*canonical.Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("openai moderation decode response: %w", err)
	}
	var raw oaiModerationFactsResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("openai moderation decode response: %w", err)
	}
	return &canonical.Response{
		Shallow:            true,
		ID:                 raw.ID,
		Model:              raw.Model,
		FinalModel:         raw.Model,
		ProviderResponseID: raw.ID,
		Usage:              canonicalUsageFromOAI(raw.Usage),
		Resource:           canonical.CanonicalResource{OperationID: operationModerationCreate},
	}, nil
}

func encodeOpenAIModerationResponse(resp *canonical.Response) ([]byte, error) {
	if resp.Moderation == nil {
		return nil, fmt.Errorf("openai encode moderation response: response has no moderation result")
	}
	out := oaiModerationResponse{
		ID:      resp.ID,
		Model:   resp.Model,
		Results: make([]oaiModerationResult, 0, len(resp.Moderation.Results)),
	}
	for _, verdict := range resp.Moderation.Results {

		flagged := vendorformat.ModerationFlagged(verdict)
		categories, scores, applied := vendorformat.OpenAIModerationVerdict(verdict)
		out.Results = append(out.Results, oaiModerationResult{
			Flagged:                   &flagged,
			Categories:                categories,
			CategoryScores:            scores,
			CategoryAppliedInputTypes: applied,
		})
	}
	if resp.Usage.InputTokens > 0 || resp.Usage.OutputTokens > 0 || resp.Usage.TotalTokens > 0 {
		out.Usage = &oaiUsage{
			PromptTokens:     int(resp.Usage.InputTokens),
			CompletionTokens: int(resp.Usage.OutputTokens),
			TotalTokens:      totalUsageTokens(resp.Usage),
		}
	}
	return sonic.Marshal(out)
}

func decodeOpenAISpeechResponse(body []byte, headers http.Header) *canonical.Response {
	return &canonical.Response{
		Resource: canonical.CanonicalResource{OperationID: operationAudioSpeech},
		Speech: &canonical.SpeechResult{
			Audio:     bytes.Clone(body),
			MediaType: headers.Get("Content-Type"),
		},
	}
}

type oaiTranscriptionUsage struct {
	Type              string                        `json:"type,omitempty"`
	InputTokens       int64                         `json:"input_tokens,omitempty"`
	InputTokenDetails *oaiTranscriptionInputDetails `json:"input_token_details,omitempty"`
	OutputTokens      int64                         `json:"output_tokens,omitempty"`
	TotalTokens       int64                         `json:"total_tokens,omitempty"`
	Seconds           *float64                      `json:"seconds,omitempty"`
}

type oaiTranscriptionInputDetails struct {
	TextTokens  int64 `json:"text_tokens"`
	AudioTokens int64 `json:"audio_tokens"`
}

const (
	transcriptionUsageTokens   = "tokens"
	transcriptionUsageDuration = "duration"
)

var transcriptionTypedKeys = []string{"text", "task", "language", "duration", "usage"}

func isJSONMediaType(contentType string, body []byte) bool {
	if strings.TrimSpace(contentType) == "" {
		trimmed := bytes.TrimSpace(body)
		return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed)
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = contentType
	}
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

func decodeOpenAITranscriptionResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	contentType := headers.Get("Content-Type")
	resp := &canonical.Response{Resource: canonical.CanonicalResource{OperationID: operationID}}
	if !isJSONMediaType(contentType, body) {
		resp.Transcription = &canonical.TranscriptionResult{MediaType: contentType, PlainText: true, Text: string(body)}
		return resp, nil
	}
	var fields map[string]json.RawMessage
	if err := sonic.Unmarshal(body, &fields); err != nil {
		return nil, fmt.Errorf("openai transcription decode response: %w", err)
	}
	var typed struct {
		Text     string                 `json:"text"`
		Task     string                 `json:"task"`
		Language string                 `json:"language"`
		Duration *float64               `json:"duration"`
		Usage    *oaiTranscriptionUsage `json:"usage"`
	}
	if err := sonic.Unmarshal(body, &typed); err != nil {
		return nil, fmt.Errorf("openai transcription decode response: %w", err)
	}
	result := &canonical.TranscriptionResult{
		MediaType: contentType,
		Text:      typed.Text,
		Task:      typed.Task,
		Language:  typed.Language,
		Duration:  typed.Duration,
	}
	for _, key := range transcriptionTypedKeys {
		delete(fields, key)
	}
	if len(fields) > 0 {
		result.Extras = fields
	}
	usage, usageType, err := transcriptionUsage(typed.Usage, typed.Duration)
	if err != nil {
		return nil, err
	}
	result.UsageType = usageType
	resp.Usage = usage
	resp.Transcription = result
	return resp, nil
}

func transcriptionUsage(usage *oaiTranscriptionUsage, duration *float64) (canonical.Usage, string, error) {
	switch {
	case usage == nil:
		if duration != nil {
			return canonical.Usage{AudioInputMillis: secondsToMillis(*duration)}, "", nil
		}
		return canonical.Usage{}, "", nil
	case usage.Type == transcriptionUsageTokens || (usage.Type == "" && usage.Seconds == nil):
		out := canonical.Usage{
			InputTokens:  usage.InputTokens,
			OutputTokens: usage.OutputTokens,
			TotalTokens:  usage.TotalTokens,
		}
		if usage.InputTokenDetails != nil {
			out.InputAudioTokens = usage.InputTokenDetails.AudioTokens
		}
		return out, transcriptionUsageTokens, nil
	case usage.Type == transcriptionUsageDuration || usage.Type == "":
		if usage.Seconds == nil {
			return canonical.Usage{}, "", fmt.Errorf("openai transcription decode response: duration usage has no seconds")
		}
		return canonical.Usage{AudioInputMillis: secondsToMillis(*usage.Seconds)}, transcriptionUsageDuration, nil
	default:
		return canonical.Usage{}, "", fmt.Errorf("openai transcription decode response: unsupported usage type %q", usage.Type)
	}
}

func secondsToMillis(seconds float64) int64 {
	return int64(math.Round(seconds * 1000))
}

func encodeOpenAITranscriptionResponse(resp *canonical.Response) ([]byte, error) {
	result := resp.Transcription
	if result == nil {
		return nil, fmt.Errorf("openai encode transcription response: response has no transcription result")
	}
	if result.PlainText {
		return []byte(result.Text), nil
	}
	out := make(map[string]any, len(result.Extras)+5)
	for key, value := range result.Extras {
		out[key] = value
	}
	out["text"] = result.Text
	if result.Task != "" {
		out["task"] = result.Task
	}
	if result.Language != "" {
		out["language"] = result.Language
	}
	if result.Duration != nil {
		out["duration"] = *result.Duration
	}
	switch result.UsageType {
	case transcriptionUsageTokens:
		out["usage"] = oaiTranscriptionUsage{
			Type:        transcriptionUsageTokens,
			InputTokens: resp.Usage.InputTokens,
			InputTokenDetails: &oaiTranscriptionInputDetails{
				TextTokens:  resp.Usage.InputTokens - resp.Usage.InputAudioTokens,
				AudioTokens: resp.Usage.InputAudioTokens,
			},
			OutputTokens: resp.Usage.OutputTokens,
			TotalTokens:  int64(totalUsageTokens(resp.Usage)),
		}
	case transcriptionUsageDuration:
		seconds := float64(resp.Usage.AudioInputMillis) / 1000
		out["usage"] = oaiTranscriptionUsage{Type: transcriptionUsageDuration, Seconds: &seconds}
	}
	return sonic.Marshal(out)
}
