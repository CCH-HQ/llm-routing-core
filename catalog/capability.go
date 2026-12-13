// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/CCH-HQ/llm-routing-core/catalog/fields"
	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

const (
	CapabilityStream           = "stream"
	CapabilityWebsocket        = "websocket"
	CapabilityRealtime         = "realtime"
	CapabilityTools            = "tools"
	CapabilityImage            = "image"
	CapabilityAudio            = "audio"
	CapabilityAudioOutput      = "audio_output"
	CapabilityVideo            = "video"
	CapabilityReasoning        = "reasoning"
	CapabilityCache            = "cache"
	CapabilityMedia            = "media"
	CapabilityResponseSchema   = "response_schema"
	CapabilityMultipart        = "multipart"
	CapabilityBinary           = "binary"
	CapabilityFile             = "file"
	CapabilityWebSearch        = "web_search"
	CapabilityWebFetch         = "web_fetch"
	CapabilityEncryptedHistory = "encrypted_history"
)

var routingCapabilities = []string{
	CapabilityStream, CapabilityWebsocket, CapabilityRealtime, CapabilityTools, CapabilityImage,
	CapabilityAudio, CapabilityAudioOutput, CapabilityVideo, CapabilityReasoning, CapabilityCache, CapabilityMedia,
	CapabilityResponseSchema, CapabilityMultipart, CapabilityBinary, CapabilityFile,
	CapabilityWebSearch, CapabilityWebFetch, CapabilityEncryptedHistory,
}

func IsDegradableCapability(capability string) bool {
	return capability == CapabilityWebSearch || capability == CapabilityWebFetch
}

func IsStrippedByConversionCapability(capability string) bool {
	return capability == CapabilityEncryptedHistory
}

const (
	responsesFormat          = "openai_responses"
	conversationEndpointType = "conversation"
	imageEndpointType        = "image"
	audioEndpointType        = "audio"
)

func StreamSynthesizable(inboundEndpointType, outboundEndpointType, outboundEndpointID string) bool {
	image := outboundEndpointType == imageEndpointType &&
		(inboundEndpointType == conversationEndpointType || inboundEndpointType == imageEndpointType)
	audio := outboundEndpointType == audioEndpointType && inboundEndpointType == audioEndpointType
	if !image && !audio {
		return false
	}
	outbound, ok := EndpointByID(outboundEndpointID)
	if !ok || outbound == nil || outbound.AsyncTask != nil {
		return false
	}

	return image || (outbound.Codec != "" && (outbound.Operation == speechOperation || outbound.Operation == transcribeOperation))
}

// ReadsBufferedSSE reports whether reads buffered SSE.
func ReadsBufferedSSE(ep *catgen.Endpoint) bool {
	return ep != nil && ep.Codec != "" && containsValue(ep.ContentSignal.Body.TextContentTypes, "text/event-stream")
}

func StreamAnsweredByTaskWait(inboundOperation, outboundEndpointID string) bool {
	if inboundOperation != transcribeOperation && inboundOperation != speechOperation {
		return false
	}
	outbound, ok := EndpointByID(outboundEndpointID)
	return ok && outbound != nil && outbound.Operation == inboundOperation && outbound.AsyncTask != nil && outbound.Codec != ""
}

const (
	transcribeOperation = "audio.transcribe"
	speechOperation     = "audio.speech"
)

func OutboundCarriesEncryptedHistory(requestFormat, endpointType string) bool {
	return NormalizeFormat(requestFormat) == responsesFormat && endpointType == conversationEndpointType
}

func EndpointCarriesAudioOutput(ep *catgen.Endpoint) bool {
	return ep != nil && slices.Contains(ep.OperationCapabilities, catgen.OperationCapabilityAudioOutput)
}

// RoutingCapabilities handles routing capabilities.
func RoutingCapabilities() []string {
	return append([]string(nil), routingCapabilities...)
}

func IsAdminConfigurableCapability(capability string) bool {
	switch capability {
	case CapabilityStream, CapabilityWebsocket:
		return false
	}
	for _, known := range routingCapabilities {
		if known == capability {
			return true
		}
	}
	return false
}

// AdminConfigurableCapabilities handles admin configurable capabilities.
func AdminConfigurableCapabilities() []string {
	out := make([]string, 0, len(routingCapabilities))
	for _, capability := range routingCapabilities {
		if IsAdminConfigurableCapability(capability) {
			out = append(out, capability)
		}
	}
	return out
}

type Capabilities struct {
	SupportsStream         bool
	SupportsWebsocket      bool
	SupportsRealtime       bool
	SupportsTools          bool
	SupportsImage          bool
	SupportsAudio          bool
	SupportsAudioOutput    bool
	SupportsVideo          bool
	SupportsReasoning      bool
	SupportsCache          bool
	SupportsMedia          bool
	SupportsResponseSchema bool
	SupportsMultipart      bool
	SupportsBinary         bool
	SupportsFile           bool

	SupportsWebSearch bool
	SupportsWebFetch  bool

	SupportsEncryptedHistory bool
}

func (c Capabilities) Supports(capability string) bool {
	switch capability {
	case CapabilityStream:
		return c.SupportsStream
	case CapabilityWebsocket:
		return c.SupportsWebsocket
	case CapabilityRealtime:
		return c.SupportsRealtime
	case CapabilityTools:
		return c.SupportsTools
	case CapabilityImage:
		return c.SupportsImage
	case CapabilityAudio:
		return c.SupportsAudio
	case CapabilityAudioOutput:
		return c.SupportsAudioOutput
	case CapabilityVideo:
		return c.SupportsVideo
	case CapabilityReasoning:
		return c.SupportsReasoning
	case CapabilityCache:
		return c.SupportsCache
	case CapabilityMedia:
		return c.SupportsMedia
	case CapabilityResponseSchema:
		return c.SupportsResponseSchema
	case CapabilityMultipart:
		return c.SupportsMultipart
	case CapabilityBinary:
		return c.SupportsBinary
	case CapabilityFile:
		return c.SupportsFile
	case CapabilityWebSearch:
		return c.SupportsWebSearch
	case CapabilityWebFetch:
		return c.SupportsWebFetch
	case CapabilityEncryptedHistory:
		return c.SupportsEncryptedHistory
	}
	return false
}

// Names handles names.
func (c Capabilities) Names() []string {
	out := make([]string, 0, len(routingCapabilities))
	for _, capability := range routingCapabilities {
		if c.Supports(capability) {
			out = append(out, capability)
		}
	}
	return out
}

// Union handles union.
func (c Capabilities) Union(o Capabilities) Capabilities {
	return Capabilities{
		SupportsStream:           c.SupportsStream || o.SupportsStream,
		SupportsWebsocket:        c.SupportsWebsocket || o.SupportsWebsocket,
		SupportsRealtime:         c.SupportsRealtime || o.SupportsRealtime,
		SupportsTools:            c.SupportsTools || o.SupportsTools,
		SupportsImage:            c.SupportsImage || o.SupportsImage,
		SupportsAudio:            c.SupportsAudio || o.SupportsAudio,
		SupportsAudioOutput:      c.SupportsAudioOutput || o.SupportsAudioOutput,
		SupportsVideo:            c.SupportsVideo || o.SupportsVideo,
		SupportsReasoning:        c.SupportsReasoning || o.SupportsReasoning,
		SupportsCache:            c.SupportsCache || o.SupportsCache,
		SupportsMedia:            c.SupportsMedia || o.SupportsMedia,
		SupportsResponseSchema:   c.SupportsResponseSchema || o.SupportsResponseSchema,
		SupportsMultipart:        c.SupportsMultipart || o.SupportsMultipart,
		SupportsBinary:           c.SupportsBinary || o.SupportsBinary,
		SupportsFile:             c.SupportsFile || o.SupportsFile,
		SupportsWebSearch:        c.SupportsWebSearch || o.SupportsWebSearch,
		SupportsWebFetch:         c.SupportsWebFetch || o.SupportsWebFetch,
		SupportsEncryptedHistory: c.SupportsEncryptedHistory || o.SupportsEncryptedHistory,
	}
}

type fieldFacts struct {
	caps              Capabilities
	conversationState bool
}

const conversationStateSemanticField = "session.previous_response_id"

var loadFieldFacts = sync.OnceValues(func() (map[string]fieldFacts, error) {
	cat, err := fieldsgen.Load()
	if err != nil {
		return nil, fmt.Errorf("catalog: load field catalog: %w", err)
	}
	out := map[string]fieldFacts{}
	for i := range cat.Fields {
		f := &cat.Fields[i]
		if f.SemanticField == "" {
			continue
		}
		sf, ok := fields.SemanticField(f.SemanticField)
		if !ok {
			return nil, fmt.Errorf("catalog: field %s references unknown semantic field %q", f.Key, f.SemanticField)
		}
		facts := out[f.Endpoint]
		for _, capability := range semanticFieldCapabilities(sf) {
			facts.caps.set(capability)
		}
		if sf.ID == conversationStateSemanticField && (f.Surface == fieldsgen.FieldSurfaceRequest || f.Surface == fieldsgen.FieldSurfacePath) {
			facts.conversationState = true
		}
		out[f.Endpoint] = facts
	}
	return out, nil
})

func semanticFieldCapabilities(sf *fieldsgen.SemanticField) []string {
	switch sf.Family {
	case "tools_tool_calls":
		switch sf.ID {
		case "tool.web_search":
			return []string{CapabilityTools, CapabilityWebSearch}
		case "tool.web_fetch":
			return []string{CapabilityTools, CapabilityWebFetch}
		}
		return []string{CapabilityTools}
	case "reasoning_config", "reasoning_content":
		return []string{CapabilityReasoning}
	case "response_format_schema":
		return []string{CapabilityResponseSchema}
	case "session_cache":
		if strings.HasPrefix(sf.ID, "cache.") {
			return []string{CapabilityCache}
		}
	case "media_files":
		return []string{CapabilityMedia, CapabilityFile}
	}
	return nil
}

func (c *Capabilities) set(capability string) {
	switch capability {
	case CapabilityStream:
		c.SupportsStream = true
	case CapabilityWebsocket:
		c.SupportsWebsocket = true
	case CapabilityRealtime:
		c.SupportsRealtime = true
	case CapabilityTools:
		c.SupportsTools = true
	case CapabilityImage:
		c.SupportsImage = true
	case CapabilityAudio:
		c.SupportsAudio = true
	case CapabilityAudioOutput:
		c.SupportsAudioOutput = true
	case CapabilityVideo:
		c.SupportsVideo = true
	case CapabilityReasoning:
		c.SupportsReasoning = true
	case CapabilityCache:
		c.SupportsCache = true
	case CapabilityMedia:
		c.SupportsMedia = true
	case CapabilityResponseSchema:
		c.SupportsResponseSchema = true
	case CapabilityMultipart:
		c.SupportsMultipart = true
	case CapabilityBinary:
		c.SupportsBinary = true
	case CapabilityFile:
		c.SupportsFile = true
	case CapabilityWebSearch:
		c.SupportsWebSearch = true
	case CapabilityWebFetch:
		c.SupportsWebFetch = true
	case CapabilityEncryptedHistory:
		c.SupportsEncryptedHistory = true
	default:
		panic(fmt.Sprintf("catalog: unknown routing capability %q", capability))
	}
}

// ProjectCapabilities handles project capabilities.
func ProjectCapabilities(r Resolved) (Capabilities, error) {
	if !r.Endpoint.Runtime.Supported {
		return Capabilities{}, nil
	}
	facts, err := loadFieldFacts()
	if err != nil {
		return Capabilities{}, err
	}
	caps := facts[r.Endpoint.Key].caps
	caps.SupportsStream = r.SupportsStream
	caps.SupportsWebsocket = r.SupportsWebsocket
	caps.SupportsEncryptedHistory = OutboundCarriesEncryptedHistory(r.RequestFormat(), r.Operation.EndpointType)
	for _, c := range r.Endpoint.OperationCapabilities {
		switch c {
		case catgen.OperationCapabilityImage:
			caps.SupportsImage, caps.SupportsMedia = true, true
		case catgen.OperationCapabilityAudio:
			caps.SupportsAudio, caps.SupportsMedia = true, true
		case catgen.OperationCapabilityAudioOutput:
			caps.SupportsAudioOutput = true
		case catgen.OperationCapabilityVideo:
			caps.SupportsVideo, caps.SupportsMedia = true, true
		case catgen.OperationCapabilityRealtime:
			caps.SupportsRealtime = true
		case catgen.OperationCapabilityCache:
			caps.SupportsCache = true
		case catgen.OperationCapabilityFile:
			caps.SupportsFile, caps.SupportsMedia = true, true
		default:
			return Capabilities{}, fmt.Errorf("catalog: endpoint %s carries unknown operation capability %q", r.Endpoint.Key, c)
		}
	}
	if r.Operation.RequiresFileOrBinary {
		caps.SupportsFile = true
	}
	switch r.Endpoint.RequestBodyKind {
	case catgen.EndpointRequestBodyKindMultipart, catgen.EndpointRequestBodyKindJSONOrMultipart:
		caps.SupportsMultipart = true
	case catgen.EndpointRequestBodyKindBinary, catgen.EndpointRequestBodyKindOptionalBinary:
		caps.SupportsBinary = true
	}
	if r.Endpoint.ResponseBodyKind == catgen.EndpointResponseBodyKindBinary {
		caps.SupportsBinary = true
		if r.Endpoint.RequestBodyKind == catgen.EndpointRequestBodyKindNone {

			caps.SupportsFile = true
		}
	}
	return caps, nil
}

// EndpointHoldsConversationState handles endpoint holds conversation state.
func EndpointHoldsConversationState(id string) (bool, error) {
	r, err := ResolveOutbound(id)
	if err != nil {
		return false, err
	}
	return HoldsConversationState(r.Endpoint)
}

// HoldsConversationState handles holds conversation state.
func HoldsConversationState(ep *catgen.Endpoint) (bool, error) {
	facts, err := loadFieldFacts()
	if err != nil {
		return false, err
	}
	return facts[ep.Key].conversationState, nil
}
