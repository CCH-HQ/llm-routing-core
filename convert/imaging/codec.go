// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"fmt"
	"mime"
	"net/http"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	FormatOpenAI      = "openai_compatible"
	FormatXAI         = "xai"
	FormatGemini      = "google_gemini"
	FormatArk         = "ark"
	FormatDashScope   = "dashscope"
	FormatFal         = "fal"
	FormatKling       = "kling"
	FormatMiniMax     = "minimax"
	FormatReplicate   = "replicate"
	FormatRunway      = "runway"
	FormatStability   = "stability"
	FormatSiliconFlow = "siliconflow"
	FormatAliyunYike  = "aliyun_yike"
)

const (
	ClientOpenAI          = "openai"
	ClientOpenAIResponses = "openai-responses"
	ClientAnthropic       = "anthropic"
	ClientGemini          = "gemini"
)

type codec interface {
	decodeRequest(ep *catgen.Endpoint, body []byte, header http.Header, req *Request) error

	encodeRequest(ep *catgen.Endpoint, req *Request, audit Auditor, wire *structure.Wire) error

	decodeResponse(ep *catgen.Endpoint, body []byte, header http.Header) (*Response, error)

	encodeResponse(ep *catgen.Endpoint, resp *Response) ([]byte, string, error)
}

var codecs = map[string]codec{
	FormatOpenAI:      openAICodec{},
	FormatXAI:         xaiCodec{},
	FormatGemini:      imagenCodec{},
	FormatArk:         arkCodec{},
	FormatDashScope:   dashScopeCodec{},
	FormatFal:         falCodec{},
	FormatKling:       klingCodec{},
	FormatMiniMax:     miniMaxCodec{},
	FormatReplicate:   replicateCodec{},
	FormatRunway:      runwayCodec{},
	FormatStability:   stabilityCodec{},
	FormatSiliconFlow: siliconFlowCodec{},
	FormatAliyunYike:  aliyunYikeCodec{},
}

func Handles(key string) bool {
	ep, ok := catalog.EndpointByID(key)
	if !ok || ep.EndpointType != "image" {
		return false
	}
	_, ok = codecs[ep.Format]
	return ok
}

// EndpointKeys handles endpoint keys.
func EndpointKeys() []string {
	var out []string
	for i := range catgen.Endpoints {
		if Handles(catgen.Endpoints[i].Key) {
			out = append(out, catgen.Endpoints[i].Key)
		}
	}
	return out
}

type Endpoint struct {
	Key   string
	ep    *catgen.Endpoint
	codec codec
}

// ForEndpoint handles for endpoint.
func ForEndpoint(key string) (*Endpoint, error) {
	ep, ok := catalog.EndpointByID(key)
	if !ok || !Handles(key) {
		return nil, fmt.Errorf("imaging: endpoint %q is not an image endpoint of a supported format", key)
	}
	return &Endpoint{Key: ep.Key, ep: ep, codec: codecs[ep.Format]}, nil
}

// Catalog handles catalog.
func (e *Endpoint) Catalog() *catgen.Endpoint { return e.ep }

// DecodeRequest decodes request from wire format.
func (e *Endpoint) DecodeRequest(body []byte, header http.Header, model string) (*Request, error) {
	if header == nil {
		header = http.Header{}
	}
	req := &Request{
		Model:        model,
		Operation:    e.ep.Operation,
		ClientFormat: ClientFormatOf(e.ep),
		Image:        &Params{},
	}

	if !multipartContent(header) || e.ep.Format == FormatGemini {
		if err := structure.CheckUTF8("request body", body); err != nil {
			return nil, err
		}
		switch e.ep.Format {
		case FormatOpenAI, FormatXAI, FormatGemini:
			if err := structure.CheckJSON("request body", body); err != nil {
				return nil, err
			}
		}
	}
	if err := e.codec.decodeRequest(e.ep, body, header, req); err != nil {
		return nil, err
	}
	return req, nil
}

// EncodeRequest encodes request into wire format.
func (e *Endpoint) EncodeRequest(req *Request, audit Auditor) (*structure.Wire, error) {
	if req == nil || req.Image == nil {
		return nil, unprocessable(fmt.Sprintf("%s endpoint %s accepts image requests only", e.ep.Format, e.Key))
	}
	wire := &structure.Wire{Header: http.Header{}}
	if err := e.codec.encodeRequest(e.ep, req, audit, wire); err != nil {
		return nil, err
	}
	return wire, nil
}

// DecodeResponse decodes response from wire format.
func (e *Endpoint) DecodeResponse(body []byte, header http.Header) (*Response, error) {
	if header == nil {
		header = http.Header{}
	}

	if !binaryContent(header) || e.ep.Format == FormatOpenAI || e.ep.Format == FormatXAI || e.ep.Format == FormatGemini {
		if err := structure.CheckUTF8("response body", body); err != nil {
			return nil, err
		}
	}
	resp, err := e.codec.decodeResponse(e.ep, body, header)
	if err != nil {
		return nil, err
	}
	if resp.Operation == "" {
		resp.Operation = e.ep.Operation
	}
	return resp, nil
}

// EncodeResponse encodes response into wire format.
func (e *Endpoint) EncodeResponse(resp *Response) ([]byte, string, error) {
	if resp == nil {
		return nil, "", fmt.Errorf("imaging: %s encode response: nil response", e.Key)
	}
	return e.codec.encodeResponse(e.ep, resp)
}

func multipartContent(header http.Header) bool {
	return strings.HasPrefix(strings.ToLower(header.Get("Content-Type")), "multipart/")
}

func binaryContent(header http.Header) bool {
	mediaType, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	return strings.HasPrefix(mediaType, "image/")
}

var clientFormats = map[string]string{
	"openai_compatible":        ClientOpenAI,
	"openai_admin":             ClientOpenAI,
	"openai_realtime":          ClientOpenAI,
	"openai_live":              ClientOpenAI,
	"dashscope_inference":      ClientOpenAI,
	"xai":                      ClientOpenAI,
	"openai_responses":         ClientOpenAIResponses,
	"anthropic_messages":       ClientAnthropic,
	"anthropic_managed_agents": ClientAnthropic,
	"anthropic_skills":         ClientAnthropic,
	"google_gemini":            ClientGemini,
	"google_gemini_live":       ClientGemini,
}

// ClientFormatOf handles client format of.
func ClientFormatOf(ep *catgen.Endpoint) string {
	return clientFormatOfKey(ep.Format)
}

func clientFormatOfKey(format string) string {
	if f, ok := clientFormats[format]; ok {
		return f
	}
	return format
}

var stabilityPathModels = map[string]string{
	"core":         "stable-image-core",
	"ultra":        "stable-image-ultra",
	"inpaint":      "stable-image-inpaint",
	"fast":         "stable-fast-upscale",
	"conservative": "stable-conservative-upscale",
	"creative":     "stable-creative-upscale",
}

// EndpointModel handles endpoint model.
func EndpointModel(ep *catgen.Endpoint) string {
	if ep.Format != FormatStability {
		return ""
	}
	path := strings.TrimRight(ep.Path, "/")
	return stabilityPathModels[path[strings.LastIndex(path, "/")+1:]]
}

// ResponseMediaType handles response media type.
func (e *Endpoint) ResponseMediaType(resp *Response) string {
	if resp == nil || e.ep.Format != FormatStability || resp.ResponseFormat != stabilityResponseFormatBinary {
		return ""
	}
	images := resp.Images()
	if len(images) == 0 || images[0].Data == "" {
		return ""
	}
	return firstNonEmpty(images[0].MediaType, "image/png")
}
