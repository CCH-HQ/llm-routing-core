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

type twoSegKey struct {
	first  string
	second string
}

type endpointPathIndex struct {
	byFirstTwo  map[twoSegKey][]int
	byFirstOnly map[string][]int
	wildcard    []int
}

func templateLeadingSegments(t *catgen.PathTemplate) (first, second string, level int) {
	if t == nil || t.Pattern == nil {
		return "", "", 0
	}
	if len(t.Segments) == 0 {
		if t.Pattern.String() == "^/$" {
			return "", "", 1
		}
		return "", "", 0
	}
	s0 := &t.Segments[0]
	switch s0.Kind {
	case catgen.PathSegmentKindLiteral:
		first = s0.Literal
		if len(t.Segments) >= 2 {
			s1 := &t.Segments[1]
			switch s1.Kind {
			case catgen.PathSegmentKindLiteral:
				return first, s1.Literal, 2
			case catgen.PathSegmentKindResource:
				if len(s1.Resource) > 0 && s1.Resource[0] != "*" {
					if len(s1.Resource) == 1 {
						return first, s1.Resource[0] + s1.Suffix, 2
					}
					return first, s1.Resource[0], 2
				}
			}
		}
		return first, "", 1
	case catgen.PathSegmentKindResource:
		if len(s0.Resource) == 0 || s0.Resource[0] == "*" {
			return "", "", 0
		}
		if len(s0.Resource) == 1 {
			return s0.Resource[0] + s0.Suffix, "", 1
		}
		if s0.Resource[1] != "*" {
			if len(s0.Resource) == 2 {
				return s0.Resource[0], s0.Resource[1] + s0.Suffix, 2
			}
			return s0.Resource[0], s0.Resource[1], 2
		}
		return s0.Resource[0], "", 1
	default:
		return "", "", 0
	}
}

var detectPathIndex = sync.OnceValue(func() *endpointPathIndex {
	idx := &endpointPathIndex{
		byFirstTwo:  make(map[twoSegKey][]int, 256),
		byFirstOnly: make(map[string][]int, 32),
	}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		addedWildcard := false
		var oneKeys [2]string
		nOne := 0
		var twoKeys [2]twoSegKey
		nTwo := 0
		for _, tmpl := range []*catgen.PathTemplate{&ep.Template, ep.Streaming.StreamTemplate} {
			if tmpl == nil || tmpl.Pattern == nil {
				continue
			}
			first, second, level := templateLeadingSegments(tmpl)
			switch level {
			case 2:
				k := twoSegKey{first: first, second: second}
				dup := false
				for j := 0; j < nTwo; j++ {
					if twoKeys[j] == k {
						dup = true
						break
					}
				}
				if !dup {
					twoKeys[nTwo] = k
					nTwo++
				}
			case 1:
				dup := false
				for j := 0; j < nOne; j++ {
					if oneKeys[j] == first {
						dup = true
						break
					}
				}
				if !dup {
					oneKeys[nOne] = first
					nOne++
				}
			default:
				if !addedWildcard {
					idx.wildcard = append(idx.wildcard, i)
					addedWildcard = true
				}
			}
		}
		if addedWildcard {
			continue
		}
		for j := 0; j < nOne; j++ {
			k := oneKeys[j]
			idx.byFirstOnly[k] = append(idx.byFirstOnly[k], i)
		}
		for j := 0; j < nTwo; j++ {
			k := twoKeys[j]
			idx.byFirstTwo[k] = append(idx.byFirstTwo[k], i)
		}
	}
	return idx
})

func forEachCandidateEndpoint(path string, fn func(ep *catgen.Endpoint)) {
	idx := detectPathIndex()
	var b2, b1 []int
	if strings.HasPrefix(path, "/") {
		firstSeg, rest, hasSlash := strings.Cut(path[1:], "/")
		b1 = idx.byFirstOnly[firstSeg]
		if hasSlash {
			secondSeg, _, _ := strings.Cut(rest, "/")
			b2 = idx.byFirstTwo[twoSegKey{first: firstSeg, second: secondSeg}]
		}
	}
	bw := idx.wildcard
	i2, i1, iw := 0, 0, 0
	for i2 < len(b2) || i1 < len(b1) || iw < len(bw) {
		best := -1
		if i2 < len(b2) {
			best = b2[i2]
		}
		if i1 < len(b1) && (best < 0 || b1[i1] < best) {
			best = b1[i1]
		}
		if iw < len(bw) && (best < 0 || bw[iw] < best) {
			best = bw[iw]
		}
		if i2 < len(b2) && b2[i2] == best {
			i2++
		}
		if i1 < len(b1) && b1[i1] == best {
			i1++
		}
		if iw < len(bw) && bw[iw] == best {
			iw++
		}
		fn(&catgen.Endpoints[best])
	}
}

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
	forEachCandidateEndpoint(in.Path, func(ep *catgen.Endpoint) {
		vars, stream, ok := MatchEndpoint(ep, in.Path, in.Query)
		if !ok {
			return
		}
		pathHits = append(pathHits, ep.Key)
		methods[string(ep.Method)] = true
		if string(ep.Method) != method {
			return
		}
		methodOK = true
		if !EndpointAcceptsBody(ep, in.Body) {
			return
		}
		if !ep.Eligibility.ClientInbound {
			return
		}
		closedOnly = false
		if declaredFormat != "" && ep.Format != declaredFormat {
			formatSkipped = true
			return
		}
		best = append(best, rankedDetection{
			Detection: Detection{Endpoint: ep, PathVars: vars, StreamPath: stream},
			rank:      rankEndpoint(ep, in.Header),
		})
	})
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
	forEachCandidateEndpoint(path, func(ep *catgen.Endpoint) {
		if !ep.Eligibility.ClientInbound || string(ep.Method) != method || AdapterFor(ep) != adapter {
			return
		}
		if _, ok := matchTemplatePath(&ep.Template, path); !ok {
			if _, ok := matchTemplatePath(ep.Streaming.StreamTemplate, path); !ok {
				return
			}
		}
		ranked = append(ranked, rankedDetection{Detection: Detection{Endpoint: ep}, rank: rankEndpoint(ep, nil)})
	})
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
