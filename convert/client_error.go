// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"fmt"
	"slices"
)

type ClientError struct {
	Message string
	Type    string
	Code    string
}

type GatewayCodeStyle int

const (
	GatewayCodeNone GatewayCodeStyle = iota
	GatewayCodeString
	GatewayCodeInteger
	GatewayCodeGoogleRPC
)

type ErrorEnvelope struct {
	encode func(statusCode int, clientError ClientError) ([]byte, error)

	GatewayCode GatewayCodeStyle
}

// Encode handles encode.
func (e ErrorEnvelope) Encode(statusCode int, clientError ClientError) ([]byte, error) {
	if err := CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	return e.encode(statusCode, clientError)
}

// CheckErrorStatus handles check error status.
func CheckErrorStatus(statusCode int) error {
	if statusCode < 400 || statusCode > 599 {
		return fmt.Errorf("convert: error status %d is outside 400..599", statusCode)
	}
	return nil
}

var (
	openAIEnvelope    = ErrorEnvelope{encode: encodeOpenAIError, GatewayCode: GatewayCodeString}
	anthropicEnvelope = ErrorEnvelope{encode: encodeAnthropicError, GatewayCode: GatewayCodeInteger}
)

var errorEnvelopes = map[string]ErrorEnvelope{
	"openai_compatible":              openAIEnvelope,
	"azure_inference":                openAIEnvelope,
	"openai_responses":               openAIEnvelope,
	"openai_admin":                   openAIEnvelope,
	"openai_realtime":                openAIEnvelope,
	"openai_live":                    openAIEnvelope,
	"dashscope_inference":            openAIEnvelope,
	"mistral_realtime_transcription": openAIEnvelope,
	"elevenlabs_stream_input":        openAIEnvelope,
	"minimax_t2a_ws":                 openAIEnvelope,
	"volcspeech_sauc":                openAIEnvelope,
	"volcspeech_tts":                 openAIEnvelope,
	"xai":                            openAIEnvelope,
	"zhipu":                          {encode: encodeZhipuError},
	"qianfan":                        {encode: encodeQianfanError},
	"anthropic_messages":             anthropicEnvelope,
	"anthropic_managed_agents":       anthropicEnvelope,
	"anthropic_skills":               anthropicEnvelope,
	"google_gemini":                  {encode: encodeGoogleError, GatewayCode: GatewayCodeGoogleRPC},
	"google_gemini_live":             {encode: encodeGoogleError},
	"google_interactions":            {encode: encodeInteractionsError},
	"google_cloud_stt":               {encode: encodeGoogleError, GatewayCode: GatewayCodeGoogleRPC},
	"google_cloud_tts":               {encode: encodeGoogleError, GatewayCode: GatewayCodeGoogleRPC},
	"google_discovery_engine":        {encode: encodeGoogleError, GatewayCode: GatewayCodeGoogleRPC},
	"google_model_armor":             {encode: encodeGoogleError, GatewayCode: GatewayCodeGoogleRPC},
	"bedrock_converse":               {encode: encodeBedrockConverseError},
	"polly":                          {encode: encodeBedrockConverseError},
	"mistral":                        {encode: encodeMistralError},
	"typesafe":                       {encode: encodeTypeSafeError},
	"cloudflare":                     {encode: encodeCloudflareError},
	"cohere":                         {encode: encodeMessageError},
	"elevenlabs":                     {encode: encodeElevenLabsError},
	"deepgram":                       {encode: encodeDeepgramError},
	"assemblyai":                     {encode: encodeAssemblyAIError},
	"volcspeech":                     {encode: encodeVolcSpeechError},
	"jina":                           {encode: encodeDetailError},
	"voyage":                         {encode: encodeDetailError},
	"dashscope":                      {encode: encodeDashScopeError},
	"aliyun_yike":                    {encode: encodeAliyunPOPError},
	"dashscope_generation":           {encode: encodeDashScopeGenerationError},
	"ark":                            {encode: encodeArkError},
	"tei":                            {encode: encodeTEIError},
	"fal":                            {encode: encodeFalError},
	"kling":                          {encode: encodeKlingError},
	"minimax":                        {encode: encodeMiniMaxError},
	"replicate":                      {encode: encodeReplicateError},
	"runway":                         {encode: encodeRunwayError},
	"stability":                      {encode: encodeStabilityError},
	"luma":                           {encode: encodeDetailError},
	"tripo":                          {encode: encodeTripoError},
	"meshy":                          {encode: encodeMessageError},
	"hunyuan3d":                      {encode: encodeTencentCloudError},
	"hunyuan_chat":                   {encode: encodeHunyuanChatError},
	"rodin":                          {encode: encodeRodinError},
	"siliconflow":                    {encode: encodeSiliconFlowError},
	"infiniai":                       {encode: encodeInfiniAIError},
	"ollama":                         {encode: encodeRodinError},
	"azure_content_safety":           {encode: encodeAzureContentSafetyError},
}

// ErrorEnvelopeFor handles error envelope for.
func ErrorEnvelopeFor(format string) (ErrorEnvelope, bool) {
	envelope, ok := errorEnvelopes[format]
	return envelope, ok
}

// ErrorEnvelopeFormats handles error envelope formats.
func ErrorEnvelopeFormats() []string {
	formats := make([]string, 0, len(errorEnvelopes))
	for format := range errorEnvelopes {
		formats = append(formats, format)
	}
	slices.Sort(formats)
	return formats
}

// EncodeClientError encodes client error into wire format.
func EncodeClientError(format string, statusCode int, clientError ClientError) ([]byte, error) {
	envelope, ok := errorEnvelopes[format]
	if !ok {
		return nil, fmt.Errorf("convert: format %q has no client error envelope", format)
	}
	return envelope.Encode(statusCode, clientError)
}
