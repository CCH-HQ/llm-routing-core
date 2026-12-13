// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

type BodyKind string

const (
	BodyNone      BodyKind = "none"
	BodyJSON      BodyKind = "json"
	BodyMultipart BodyKind = "multipart"
	BodyBinary    BodyKind = "binary"
	BodyWebSocket BodyKind = "websocket"
)

// ClassifyRequestBody handles classify request body.
func ClassifyRequestBody(contentType string, hasBody, websocket bool) BodyKind {
	if websocket {
		return BodyWebSocket
	}
	mediaType := ""
	if contentType != "" {
		if mt, _, err := mime.ParseMediaType(contentType); err == nil {
			mediaType = strings.ToLower(mt)
		} else {
			mediaType = strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
		}
	}
	if strings.HasPrefix(mediaType, "multipart/") {
		return BodyMultipart
	}
	if !hasBody {
		return BodyNone
	}
	if mediaType == "" || strings.Contains(mediaType, "json") || strings.HasPrefix(mediaType, "text/") ||
		mediaType == "application/x-www-form-urlencoded" {
		return BodyJSON
	}
	return BodyBinary
}

func BodyKindCompatible(kind catgen.EndpointRequestBodyKind, body BodyKind) bool {
	switch kind {
	case catgen.EndpointRequestBodyKindNone:
		return body == BodyNone
	case catgen.EndpointRequestBodyKindJSON:
		return body == BodyJSON
	case catgen.EndpointRequestBodyKindOptionalJSON:
		return body == BodyJSON || body == BodyNone
	case catgen.EndpointRequestBodyKindJSONOrMultipart:
		return body == BodyJSON || body == BodyMultipart
	case catgen.EndpointRequestBodyKindMultipart:
		return body == BodyMultipart
	case catgen.EndpointRequestBodyKindBinary:
		return body == BodyBinary || body == BodyJSON
	case catgen.EndpointRequestBodyKindOptionalBinary:
		return body == BodyBinary || body == BodyJSON || body == BodyNone
	case catgen.EndpointRequestBodyKindWebsocket:
		return body == BodyWebSocket
	}
	return false
}

func EndpointAcceptsBody(ep *catgen.Endpoint, body BodyKind) bool {
	if TransportOf(ep) == TransportWebSocket {
		return body == BodyWebSocket
	}
	return BodyKindCompatible(ep.RequestBodyKind, body)
}

type DetectInput struct {
	Method string

	Path   string
	Query  url.Values
	Header http.Header
	Body   BodyKind

	Choose func(siblings []Detection) (int, bool)
}

type Detection struct {
	Endpoint *catgen.Endpoint

	PathVars map[string]string

	StreamPath bool
}

var (
	// ErrNoEndpoint indicates no endpoint.
	ErrNoEndpoint = errors.New("catalog: no endpoint matches the request path")
	// ErrMethodNotAllowed indicates method not allowed.
	ErrMethodNotAllowed = errors.New("catalog: method not allowed for the request path")
	// ErrBodyKindMismatch indicates body kind mismatch.
	ErrBodyKindMismatch = errors.New("catalog: request body kind does not match the endpoint")
	// ErrEndpointClosed indicates endpoint closed.
	ErrEndpointClosed = errors.New("catalog: endpoint is not open to clients")
	// ErrRequestFormatNotServed indicates request format not served.
	ErrRequestFormatNotServed = errors.New("catalog: the declared request format is not served at the request path")
)

type DetectError struct {
	Err            error
	AllowedMethods []string
	Candidates     []string
}

func (e *DetectError) Error() string {
	if len(e.Candidates) == 0 {
		return e.Err.Error()
	}
	return fmt.Sprintf("%v (candidates: %s)", e.Err, strings.Join(e.Candidates, ", "))
}

func (e *DetectError) Unwrap() error { return e.Err }

const RequestFormatHeader = "X-CCHP-Request-Format"

// Detect handles detect.
func Detect(in DetectInput) (Detection, error) {
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = http.MethodPost
	}
	declaredFormat := ""
	if in.Header != nil {
		declaredFormat = NormalizeFormat(in.Header.Get(RequestFormatHeader))
	}
	var (
		best          []rankedDetection
		pathHits      []string
		methods       = map[string]bool{}
		methodOK      bool
		closedOnly    = true
		formatSkipped bool
	)
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		vars, stream, ok := MatchEndpoint(ep, in.Path, in.Query)
		if !ok {
			continue
		}
		pathHits = append(pathHits, ep.Key)
		methods[string(ep.Method)] = true
		if string(ep.Method) != method {
			continue
		}
		methodOK = true
		if !EndpointAcceptsBody(ep, in.Body) {
			continue
		}
		if !ep.Eligibility.ClientInbound {
			continue
		}
		closedOnly = false
		if declaredFormat != "" && ep.Format != declaredFormat {
			formatSkipped = true
			continue
		}
		best = append(best, rankedDetection{
			Detection: Detection{Endpoint: ep, PathVars: vars, StreamPath: stream},
			rank:      rankEndpoint(ep, in.Header),
		})
	}
	if len(best) == 0 {
		switch {
		case len(pathHits) == 0:
			return Detection{}, &DetectError{Err: ErrNoEndpoint}
		case formatSkipped:
			return Detection{}, &DetectError{Err: ErrRequestFormatNotServed, Candidates: pathHits}
		case !methodOK:
			return Detection{}, &DetectError{Err: ErrMethodNotAllowed, AllowedMethods: sortedKeys(methods), Candidates: pathHits}
		case closedOnly && bodyMatchesAny(pathHits, method, in.Body):
			return Detection{}, &DetectError{Err: ErrEndpointClosed, Candidates: pathHits}
		default:
			return Detection{}, &DetectError{Err: ErrBodyKindMismatch, Candidates: pathHits}
		}
	}
	sort.SliceStable(best, func(i, j int) bool { return best[i].rank.less(best[j].rank) })
	if in.Choose != nil {
		if siblings := pathSiblings(best); len(siblings) > 1 {
			if i, ok := in.Choose(siblings); ok && i >= 0 && i < len(siblings) {
				return siblings[i], nil
			}
		}
	}
	return best[0].Detection, nil
}

// ResolveRecordedInbound resolves recorded inbound.
func ResolveRecordedInbound(method, path, adapter string) (*catgen.Endpoint, bool) {
	candidates := RecordedInboundCandidates(method, path, adapter)
	if len(candidates) == 0 {
		return nil, false
	}
	return candidates[0], true
}

// RecordedInboundCandidates handles recorded inbound candidates.
func RecordedInboundCandidates(method, path, adapter string) []*catgen.Endpoint {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" || path == "" || adapter == "" {
		return nil
	}
	var ranked []rankedDetection
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ClientInbound || string(ep.Method) != method || AdapterFor(ep) != adapter {
			continue
		}
		if _, ok := matchTemplatePath(&ep.Template, path); !ok {
			if _, ok := matchTemplatePath(ep.Streaming.StreamTemplate, path); !ok {
				continue
			}
		}
		ranked = append(ranked, rankedDetection{Detection: Detection{Endpoint: ep}, rank: rankEndpoint(ep, nil)})
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].rank.less(ranked[j].rank) })
	out := make([]*catgen.Endpoint, len(ranked))
	for i, r := range ranked {
		out[i] = r.Endpoint
	}
	return out
}

func pathSiblings(ranked []rankedDetection) []Detection {
	first := ranked[0].Endpoint
	var out []Detection
	for _, r := range ranked {
		ep := r.Endpoint
		if ep.Provider == first.Provider && ep.Method == first.Method && ep.Template.Pattern.String() == first.Template.Pattern.String() {
			out = append(out, r.Detection)
		}
	}
	return out
}

func bodyMatchesAny(keys []string, method string, body BodyKind) bool {
	for _, key := range keys {
		ep := MustEndpoint(key)
		if string(ep.Method) == method && EndpointAcceptsBody(ep, body) {
			return true
		}
	}
	return false
}

type rankedDetection struct {
	Detection
	rank endpointRank
}

type endpointRank struct {
	headersSatisfied bool
	requiredHeaders  int
	nativeFormat     bool

	credentialPresent bool
	established       bool
	pathParams        int
	key               string
}

func (a endpointRank) less(b endpointRank) bool {
	if a.nativeFormat != b.nativeFormat {
		return a.nativeFormat
	}
	if a.headersSatisfied != b.headersSatisfied {
		return a.headersSatisfied
	}
	if a.requiredHeaders != b.requiredHeaders {
		return a.requiredHeaders > b.requiredHeaders
	}
	if a.credentialPresent != b.credentialPresent {
		return a.credentialPresent
	}
	if a.established != b.established {
		return a.established
	}
	if a.pathParams != b.pathParams {
		return a.pathParams < b.pathParams
	}
	return a.key < b.key
}

func credentialHeaderPresent(ep *catgen.Endpoint, header http.Header) bool {
	name := ep.Credential.HeaderName
	if header == nil || name == "" || strings.EqualFold(name, "Authorization") {
		return false
	}
	return header.Get(name) != ""
}

var establishedEndpoints = sync.OnceValue(func() map[string]bool {
	out := make(map[string]bool, len(catgen.LegacyEndpointIDs))
	for i := range catgen.LegacyEndpointIDs {
		entry := &catgen.LegacyEndpointIDs[i]
		switch entry.Status {
		case catgen.LegacyIDStatusRemoved:
		case catgen.LegacyIDStatusUnchanged:
			out[entry.Old] = true
		default:
			out[entry.New] = true
		}
	}
	return out
})

func rankEndpoint(ep *catgen.Endpoint, header http.Header) endpointRank {
	r := endpointRank{
		headersSatisfied:  true,
		key:               ep.Key,
		nativeFormat:      strings.HasPrefix(ep.Format, ep.Provider),
		credentialPresent: credentialHeaderPresent(ep, header),
		established:       establishedEndpoints()[ep.Key],
	}
	for _, p := range ep.Parameters {
		if p.In == catgen.ParameterInPath {
			r.pathParams++
		}
		if p.In != catgen.ParameterInHeader || !p.Required || p.HasDefault {
			continue
		}
		r.requiredHeaders++
		if header == nil || header.Get(p.Name) == "" {
			r.headersSatisfied = false
		}
	}
	return r
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func RequestStreams(d Detection, flag func(*catgen.Streaming) bool) bool {
	s := &d.Endpoint.Streaming
	switch s.Mode {
	case catgen.StreamingModeAlways:
		return true
	case catgen.StreamingModePath:
		return d.StreamPath
	case catgen.StreamingModeBodyFlag:
		return flag(s)
	}
	return false
}
