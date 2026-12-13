// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package protocoltest provides protocoltest primitives.
package protocoltest

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type Direction string

const (
	DirDecodeRequest    Direction = "decode_request"
	DirEncodeRequest    Direction = "encode_request"
	DirRequestRoundTrip Direction = "request_round_trip"
	DirDecodeResponse   Direction = "decode_response"
	DirEncodeResponse   Direction = "encode_response"
	DirDecodeStream     Direction = "decode_stream"
	DirEncodeStream     Direction = "encode_stream"
	DirCrossRequest     Direction = "cross_request"
)

type ConversionCase struct {
	Name string

	Protocol string

	TargetProtocol string

	Endpoint       string
	TargetEndpoint string

	Direction Direction

	Field string

	SourceRef string

	KnownGap string

	Skip string

	WireBody string

	WireHeaders http.Header

	EventType string

	NewRequest func() *canonical.Request

	NewResponse func() *canonical.Response

	NewStreamEvent func() *canonical.StreamEvent

	WantErr bool

	CheckRequest func(t *testing.T, req *canonical.Request)

	CheckJSON func(t *testing.T, body []byte)

	CheckResponse func(t *testing.T, resp *canonical.Response)

	CheckEvents func(t *testing.T, events []*canonical.StreamEvent)

	CheckEncodedEvent func(t *testing.T, eventName string, data []byte)
}

// All handles all.
func All() []ConversionCase {
	var out []ConversionCase
	out = append(out, anthropicCases()...)
	out = append(out, openAICompatCases()...)
	out = append(out, openAIResponsesCases()...)
	out = append(out, geminiCases()...)
	out = append(out, geminiLiveCases()...)
	out = append(out, interactionsCases()...)
	out = append(out, typeSafeCases()...)
	out = append(out, cloudflareCases()...)
	out = append(out, mistralCases()...)
	out = append(out, modelArmorCases()...)
	out = append(out, azureContentSafetyCases()...)
	out = append(out, cnCloudCases()...)
	out = append(out, embedRerankCases()...)
	out = append(out, imageGenCases()...)
	out = append(out, taskFormatCases()...)
	out = append(out, audioVendorCases()...)
	out = append(out, crossProtocolCases()...)
	out = append(out, embedRerankCrossCases()...)
	out = append(out, imageGenCrossCases()...)
	out = append(out, bedrockConverseCases()...)
	out = append(out, ollamaCases()...)
	return out
}

var knownProtocols = map[string]bool{
	"anthropic":               true,
	"openaicompat":            true,
	"openairesponses":         true,
	"gemini":                  true,
	"google_gemini_live":      true,
	"typesafe":                true,
	"cloudflare":              true,
	"mistral":                 true,
	"ark":                     true,
	"cohere":                  true,
	"dashscope":               true,
	"deepgram":                true,
	"elevenlabs":              true,
	"fal":                     true,
	"hunyuan3d":               true,
	"jina":                    true,
	"kling":                   true,
	"luma":                    true,
	"meshy":                   true,
	"minimax":                 true,
	"replicate":               true,
	"rodin":                   true,
	"runway":                  true,
	"stability":               true,
	"tei":                     true,
	"tripo":                   true,
	"voyage":                  true,
	"volcspeech":              true,
	"assemblyai":              true,
	"google_cloud_stt":        true,
	"google_cloud_tts":        true,
	"google_discovery_engine": true,
	"google_model_armor":      true,
	"zhipu":                   true,
	"qianfan":                 true,
	"azure_content_safety":    true,
	"dashscope_generation":    true,
	"hunyuan_chat":            true,
	"siliconflow":             true,
	"infiniai":                true,

	"google_interactions": true,
	"bedrock_converse":    true,
	"polly":               true,
	"ollama":              true,
	"aliyun_yike":         true,
}

// Validate validates validate invariants.
func Validate(cases []ConversionCase) error {
	seen := make(map[string]bool, len(cases))
	for i, c := range cases {
		if c.Name == "" {
			return fmt.Errorf("case[%d]: empty Name", i)
		}
		if seen[c.Name] {
			return fmt.Errorf("case %q: duplicate Name", c.Name)
		}
		seen[c.Name] = true
		if !knownProtocols[c.Protocol] {
			return fmt.Errorf("case %q: unknown Protocol %q", c.Name, c.Protocol)
		}
		if c.SourceRef == "" {
			return fmt.Errorf("case %q: SourceRef required (research §x.y or file.go:line)", c.Name)
		}
		if c.Skip != "" {
			continue
		}
		if err := validateShape(c); err != nil {
			return fmt.Errorf("case %q: %w", c.Name, err)
		}
	}
	return nil
}

func validateShape(c ConversionCase) error {
	switch c.Direction {
	case DirDecodeRequest:
		if c.WireBody == "" {
			return fmt.Errorf("direction %s requires WireBody", c.Direction)
		}
		if !c.WantErr && c.CheckRequest == nil {
			return fmt.Errorf("direction %s requires CheckRequest when WantErr is false", c.Direction)
		}
	case DirEncodeRequest:
		if c.NewRequest == nil {
			return fmt.Errorf("direction %s requires NewRequest", c.Direction)
		}
		if !c.WantErr && c.CheckJSON == nil {
			return fmt.Errorf("direction %s requires CheckJSON when WantErr is false", c.Direction)
		}
	case DirRequestRoundTrip:
		if c.WireBody == "" {
			return fmt.Errorf("direction %s requires WireBody", c.Direction)
		}
		if !c.WantErr && c.CheckJSON == nil && c.CheckRequest == nil {
			return fmt.Errorf("direction %s requires CheckJSON or CheckRequest when WantErr is false", c.Direction)
		}
	case DirDecodeResponse:
		if c.WireBody == "" {
			return fmt.Errorf("direction %s requires WireBody", c.Direction)
		}
		if !c.WantErr && c.CheckResponse == nil {
			return fmt.Errorf("direction %s requires CheckResponse when WantErr is false", c.Direction)
		}
	case DirEncodeResponse:
		if c.NewResponse == nil {
			return fmt.Errorf("direction %s requires NewResponse", c.Direction)
		}
		if !c.WantErr && c.CheckJSON == nil {
			return fmt.Errorf("direction %s requires CheckJSON when WantErr is false", c.Direction)
		}
	case DirDecodeStream:
		if c.WireBody == "" {
			return fmt.Errorf("direction %s requires WireBody", c.Direction)
		}
		if !c.WantErr && c.CheckEvents == nil {
			return fmt.Errorf("direction %s requires CheckEvents when WantErr is false", c.Direction)
		}
	case DirEncodeStream:
		if c.NewStreamEvent == nil {
			return fmt.Errorf("direction %s requires NewStreamEvent", c.Direction)
		}
		if !c.WantErr && c.CheckEncodedEvent == nil {
			return fmt.Errorf("direction %s requires CheckEncodedEvent when WantErr is false", c.Direction)
		}
	case DirCrossRequest:
		if c.WireBody == "" || c.TargetProtocol == "" {
			return fmt.Errorf("direction %s requires WireBody and TargetProtocol", c.Direction)
		}
		if !knownProtocols[c.TargetProtocol] {
			return fmt.Errorf("unknown TargetProtocol %q", c.TargetProtocol)
		}
		if !c.WantErr && c.CheckJSON == nil && c.CheckRequest == nil {
			return fmt.Errorf("direction %s requires CheckJSON or CheckRequest when WantErr is false", c.Direction)
		}
	default:
		return fmt.Errorf("unknown Direction %q", c.Direction)
	}
	return nil
}
