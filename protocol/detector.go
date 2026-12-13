package protocol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/catalog/requestfacts"
	"github.com/CCH-HQ/llm-routing-core/headerclass"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

type DetectionInput struct {
	Method      string
	Path        string
	RawQuery    string
	Headers     http.Header
	ContentType string
	Body        []byte

	Doc                   *jsondoc.Doc
	GenericIngressAllowed bool

	MatchBodyFormat bool

	ChooseEndpoint func(choices []EndpointChoice) (int, bool)
}

type EndpointChoice struct {
	Endpoint *catgen.Endpoint

	Model string

	TaskID string
}

type DetectionResult struct {
	CatalogEndpointID string

	SDKType string

	RequestFormatName string
	EndpointType      string
	OperationID       string
	AdapterName       string
	Transport         string

	Stream          bool
	Method          string
	Path            string
	RawQuery        string
	ContentType     string
	BodyKind        string
	Score           float64
	Evidence        []DetectionEvidence
	Candidates      []DetectionCandidate
	Diagnostics     []DetectionDiagnostic
	ExtractedFacts  map[string]string
	PathParams      map[string]string
	Ambiguous       bool
	Unsupported     bool
	Conflict        bool
	BodyUsed        bool
	PathUsed        bool
	MethodUsed      bool
	QueryUsed       bool
	HeaderUsed      bool
	CatalogUsed     bool
	ContentTypeUsed bool

	AllowedMethods []string

	BodyFormatMatch *BodyFormatMatch
}

const (
	DiagnosticCatalogPathNotFound           = "unsupported.catalog_path_not_found"
	DiagnosticCatalogMethodMismatch         = "unsupported.catalog_method_mismatch"
	DiagnosticCatalogTransportMismatch      = "unsupported.catalog_transport_mismatch"
	DiagnosticCatalogBodyKindMismatch       = "unsupported.catalog_body_kind_mismatch"
	DiagnosticCatalogRequestFormatNotServed = "unsupported.catalog_request_format_not_served"
)

const DiagnosticFormatPathMismatch = "format_path_mismatch"

// UnsupportedDiagnostic handles unsupported diagnostic.
func (r DetectionResult) UnsupportedDiagnostic() (DetectionDiagnostic, bool) {
	if !r.Unsupported {
		return DetectionDiagnostic{}, false
	}
	for _, diagnostic := range r.Diagnostics {
		if strings.HasPrefix(diagnostic.Code, "unsupported.") {
			return diagnostic, true
		}
	}
	return DetectionDiagnostic{}, false
}

type DetectionEvidence struct {
	Source string
	Kind   string
	Detail string
	Score  float64
}

type DetectionCandidate struct {
	CatalogEndpointID string
	AdapterName       string
	SDKType           string
	RequestFormatName string
	EndpointType      string
	OperationID       string
	Score             float64
	Evidence          []DetectionEvidence
}

type DetectionDiagnostic struct {
	Code    string
	Message string
}

type detectorProfile struct {
	CatalogEndpointID string
	AdapterName       string
	SDKType           string
	RequestFormatName string
	EndpointType      string
	OperationID       string
	Transport         string
	BodyKind          string
	PathParams        map[string]string
}

type bodyWireHint struct {
	RequestFormat string

	SharedFormats []string
	EndpointType  string
	Score         float64
	Evidence      []DetectionEvidence
	Facts         map[string]string
	Strong        bool
	Weak          bool
}

func (h bodyWireHint) matches(profile detectorProfile) bool {
	if !h.Strong {
		return false
	}
	format := h.RequestFormat == profile.RequestFormatName || slices.Contains(h.SharedFormats, profile.RequestFormatName)
	return format && h.EndpointType == profile.EndpointType
}

var errDetectionUnsupported = errors.New("protocol detection unsupported")

// ErrDetectionConflict indicates detection conflict.
var ErrDetectionConflict = errors.New("protocol detection conflict")

// DetectRequest handles detect request.
func (r *Registry) DetectRequest(input DetectionInput) (DetectionResult, error) {
	result := DetectionResult{
		Method:         normalizeMethod(input.Method),
		Path:           normalizePath(input.Path),
		RawQuery:       input.RawQuery,
		ContentType:    normalizeContentType(input.ContentType, input.Headers),
		ExtractedFacts: map[string]string{},
		Transport:      catalog.TransportHTTP,
	}
	if result.Method == "" {
		result.Method = http.MethodPost
	}
	websocket := headerclass.IsWebSocketUpgrade(result.Method, input.Headers)
	if websocket {
		result.BodyKind = "none"
	} else {
		result.BodyKind = classifyBodyKind(result.ContentType, input.Body)
	}
	if (result.BodyKind == "non_json" || result.BodyKind == "binary") && isJSONObjectBody(input.Body) {

		result.Evidence = append(result.Evidence, DetectionEvidence{Source: "content_type", Kind: "json_body_mislabeled", Detail: result.ContentType, Score: 0.5})
		result.Diagnostics = append(result.Diagnostics, DetectionDiagnostic{
			Code:    "content_type_mislabeled_json",
			Message: fmt.Sprintf("body is a JSON object but Content-Type is %q", result.ContentType),
		})
		result.BodyKind = "json"
	}
	switch result.BodyKind {
	case "json":
		result.ContentTypeUsed = true
	case "multipart", "binary":
		result.ContentTypeUsed = true
		result.Evidence = append(result.Evidence, DetectionEvidence{Source: "content_type", Kind: result.BodyKind, Detail: result.ContentType, Score: 1})
	case "non_json":
		result.ContentTypeUsed = true
		result.Evidence = append(result.Evidence, DetectionEvidence{Source: "content_type", Kind: "non_json", Detail: result.ContentType, Score: 0.2})
	}

	var (
		bodyProbe bodyProbeFlags
		bodyHint  bodyWireHint
	)
	bodyIsJSON := result.BodyKind == "json"
	if bodyIsJSON {

		if input.Doc == nil {
			if idx := jsondoc.Scan(input.Body); idx.Valid() {
				input.Doc = jsondoc.NewIndexed(input.Body, idx)
			}
		}
		bodyProbe = scanBodyProbe(input.Doc)
		bodyHint = detectBodyWireHintFromProbe(bodyProbe)
	} else {
		bodyHint = detectBodyWireHint(input.Body)
	}
	if len(bodyHint.Evidence) > 0 {
		result.BodyUsed = true
		result.Evidence = append(result.Evidence, bodyHint.Evidence...)
		for key, value := range bodyHint.Facts {
			if value != "" {
				result.ExtractedFacts[key] = value
			}
		}
	}

	query, _ := url.ParseQuery(result.RawQuery)
	detectInput := catalog.DetectInput{
		Method: result.Method,
		Path:   result.Path,
		Query:  query,
		Header: input.Headers,
		Body:   catalogBodyKind(result.BodyKind, websocket),
		Choose: siblingChooser(input, query, bodyIsJSON),
	}
	detection, detectErr := catalog.Detect(detectInput)
	result.PathUsed = true
	result.MethodUsed = true
	result.CatalogUsed = true
	if len(query) > 0 {
		result.QueryUsed = true
		result.Evidence = append(result.Evidence, DetectionEvidence{Source: "query", Kind: "query_params", Detail: sortedQueryKeys(query), Score: 0.25})
	}
	if usesProtocolHeader(input.Headers) {
		result.HeaderUsed = true
		result.Evidence = append(result.Evidence, DetectionEvidence{Source: "header", Kind: "provider_protocol", Detail: "registered provider header", Score: 0.5})
	}
	if websocket {
		result.HeaderUsed = true
		result.Transport = catalog.TransportWebSocket
	}

	if detectErr != nil {
		var rejected *catalog.DetectError
		if !errors.As(detectErr, &rejected) {
			return result, detectErr
		}
		result.Unsupported = true
		for _, key := range rejected.Candidates {
			ep := catalog.MustEndpoint(key)
			result.Candidates = append(result.Candidates, candidateFromProfile(profileFor(ep, nil, result.BodyKind), 1, endpointEvidence(ep, result.Path)))
		}
		diagnostic := rejectionDiagnostic(rejected, result.Method, result.Path, result.BodyKind, websocket)
		result.Diagnostics = append(result.Diagnostics, diagnostic)
		if diagnostic.Code == DiagnosticCatalogMethodMismatch {
			result.AllowedMethods = rejected.AllowedMethods
		}
		return result, routingerr.Wrap(routingerr.KindInvalidParam, "unsupported protocol", errDetectionUnsupported)
	}

	ep := detection.Endpoint
	if input.MatchBodyFormat && bodyIsJSON {
		if matched, match, ok := rematchByBody(detectInput, ep, &bodyProbe); ok {
			detection, ep = matched, matched.Endpoint
			result.BodyFormatMatch = &match
			result.Path = bodyFormatPaths[match.Format]
			result.BodyUsed = true
			result.Evidence = append(result.Evidence, DetectionEvidence{Source: "body", Kind: "format_match", Detail: match.Evidence, Score: 10})
		}
	}
	profile := profileFor(ep, detection.PathVars, result.BodyKind)
	result.Evidence = append(result.Evidence, endpointEvidence(ep, result.Path)...)
	if ep.RequestBodyKind == catgen.EndpointRequestBodyKindMultipart ||
		ep.ResponseBodyKind == catgen.EndpointResponseBodyKindBinary {
		result.Evidence = append(result.Evidence, DetectionEvidence{Source: "content_type", Kind: string(ep.RequestBodyKind), Detail: result.ContentType, Score: 1})
	}
	if headers := requiredHeaderNames(ep); len(headers) > 0 && hasHeaders(input.Headers, headers) {
		result.HeaderUsed = true
		result.Evidence = append(result.Evidence, DetectionEvidence{Source: "header", Kind: "required_headers", Detail: strings.Join(headers, ","), Score: 0.75})
	}
	if pathModel := extractModelFromPath(result.Path); pathModel != "" {
		result.ExtractedFacts["request.model.name"] = pathModel
	}
	applyProfile(&result, profile, 1)
	result.Stream = ep.ResponseBodyKind == catgen.EndpointResponseBodyKindSSE ||
		ep.ResponseBodyKind == catgen.EndpointResponseBodyKindJsonl ||
		catalog.RequestStreams(detection, func(s *catgen.Streaming) bool {
			if s.FlagIn == catgen.StreamingFlagInHeader {
				return requestfacts.StreamFlag(s, gjson.Result{}, nil, input.Headers)
			}
			return bodyIsJSON && input.Doc != nil &&
				requestfacts.StreamFlag(s, catalog.NewDocOn(gjson.Parse(jsonfacts.BodyView(input.Body)), input.Doc.Root()), nil, nil)
		})
	result.Candidates = append(result.Candidates, candidateFromProfile(profile, 1, result.Evidence))

	conflict := ""
	switch match := result.BodyFormatMatch; {
	case match != nil:
		conflict = fmt.Sprintf(
			"request body is request_format=%s (evidence: %s) but the request path %s is catalog endpoint id=%s; handled as catalog endpoint id=%s operation=%s",
			match.Format,
			match.Evidence,
			match.RequestPath,
			match.PathEndpointID,
			profile.CatalogEndpointID,
			profile.OperationID,
		)
	case profile.EndpointType == "conversation" && bodyHint.Strong && !bodyHint.matches(profile):
		conflict = fmt.Sprintf(
			"strong body wire evidence request_format=%s endpoint_type=%s conflicts with catalog path endpoint id=%s request_format=%s endpoint_type=%s operation=%s",
			bodyHint.RequestFormat,
			bodyHint.EndpointType,
			profile.CatalogEndpointID,
			profile.RequestFormatName,
			profile.EndpointType,
			profile.OperationID,
		)
	}
	if conflict != "" {
		result.Conflict = true
		result.Diagnostics = append(result.Diagnostics, DetectionDiagnostic{Code: DiagnosticFormatPathMismatch, Message: conflict})
		if !input.GenericIngressAllowed {
			return result, routingerr.Wrap(routingerr.KindInvalidParam, "protocol body/path conflict", ErrDetectionConflict)
		}
	}
	return result, nil
}

func siblingChooser(input DetectionInput, query url.Values, bodyIsJSON bool) func([]catalog.Detection) (int, bool) {
	var body []byte
	var doc *jsondoc.Doc
	if bodyIsJSON {
		body, doc = input.Body, input.Doc
	}
	return func(siblings []catalog.Detection) (int, bool) {
		choices := make([]EndpointChoice, len(siblings))
		textMissing := make([]bool, len(siblings))
		for i, s := range siblings {
			choices[i] = EndpointChoice{Endpoint: s.Endpoint, TaskID: boundTaskID(s, query, input.Headers, body)}
			facts, err := requestfacts.Extract(context.Background(), requestfacts.Request{
				Endpoint: s.Endpoint, PathVars: s.PathVars, Query: query, Header: input.Headers, Body: body, Doc: doc,
			}, requestfacts.Options{})
			if err != nil {

				return 0, false
			}
			choices[i].Model = facts.Facts[catgen.RequestFeatureFeatureModel].String()
			textMissing[i] = speechTextMissing(s.Endpoint, facts.Facts)
		}
		if input.ChooseEndpoint != nil {
			if i, ok := input.ChooseEndpoint(choices); ok {
				return i, true
			}
		}
		for i := range siblings {
			if !textMissing[i] {
				return i, true
			}
		}
		return 0, false
	}
}

func speechTextMissing(ep *catgen.Endpoint, facts catalog.Facts) bool {
	for i := range ep.RequestFeatures {
		f := &ep.RequestFeatures[i]
		if f.Source != catgen.RequestFeatureSourceBody {
			continue
		}
		if _, ok := catalog.CharCount(f.Extract, ""); !ok {
			continue
		}
		if _, present := facts[f.Feature]; !present {
			return true
		}
	}
	return false
}

func boundTaskID(d catalog.Detection, query url.Values, header http.Header, body []byte) string {
	b := d.Endpoint.TaskBinding
	if b == nil {
		return ""
	}
	switch b.IDSource {
	case catgen.TaskBindingIDSourcePathParam:
		return d.PathVars[b.IDParam]
	case catgen.TaskBindingIDSourceQuery:
		return query.Get(b.IDParam)
	case catgen.TaskBindingIDSourceHeader:
		return header.Get(b.IDParam)
	case catgen.TaskBindingIDSourceBody:
		if b.IDPath != nil && len(body) > 0 {
			return gjson.GetBytes(body, b.IDPath.GJSON).String()
		}
	}
	return ""
}

func normalizeMethod(method string) string {
	return strings.ToUpper(strings.TrimSpace(method))
}

func normalizePath(p string) string {
	if p == "" {
		return "/"
	}
	clean := path.Clean("/" + strings.TrimPrefix(p, "/"))
	if clean == "." {
		return "/"
	}
	return strings.TrimSuffix(clean, "/")
}

func normalizeContentType(contentType string, headers http.Header) string {
	if contentType == "" && headers != nil {
		contentType = headers.Get("Content-Type")
	}
	contentType = strings.ToLower(strings.TrimSpace(contentType))
	if idx := strings.Index(contentType, ";"); idx >= 0 {
		return strings.TrimSpace(contentType[:idx])
	}
	return contentType
}

func classifyBodyKind(contentType string, body []byte) string {
	if strings.HasPrefix(contentType, "multipart/") {
		return "multipart"
	}
	if len(body) == 0 {
		return "none"
	}
	if contentType == "" || strings.Contains(contentType, "json") {
		if sonic.Valid(body) {
			return "json"
		}
		return "non_json"
	}
	if strings.HasPrefix(contentType, "text/") {
		return "non_json"
	}
	return "binary"
}

func catalogBodyKind(bodyKind string, websocket bool) catalog.BodyKind {
	if websocket {
		return catalog.BodyWebSocket
	}
	switch bodyKind {
	case "json":
		return catalog.BodyJSON
	case "multipart":
		return catalog.BodyMultipart
	case "none":
		return catalog.BodyNone
	default:
		return catalog.BodyBinary
	}
}

func isJSONObjectBody(body []byte) bool {
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '{' && sonic.Valid(trimmed)
}

func profileFor(ep *catgen.Endpoint, pathParams map[string]string, requestBodyKind string) detectorProfile {
	return detectorProfile{
		CatalogEndpointID: ep.Key,
		AdapterName:       catalog.AdapterFor(ep),
		SDKType:           ep.Provider,
		RequestFormatName: ep.Format,
		EndpointType:      ep.EndpointType,
		OperationID:       ep.Operation,
		Transport:         catalog.TransportOf(ep),
		BodyKind:          endpointBodyKind(ep, requestBodyKind),
		PathParams:        pathParams,
	}
}

func endpointBodyKind(ep *catgen.Endpoint, requestBodyKind string) string {
	switch {
	case ep.ResponseBodyKind == catgen.EndpointResponseBodyKindBinary && ep.RequestBodyKind == catgen.EndpointRequestBodyKindNone:
		return "binary"
	case ep.RequestBodyKind == catgen.EndpointRequestBodyKindWebsocket:
		return "none"
	case ep.RequestBodyKind == catgen.EndpointRequestBodyKindOptionalBinary:

		return "binary"
	case ep.RequestBodyKind == catgen.EndpointRequestBodyKindJSONOrMultipart,
		ep.RequestBodyKind == catgen.EndpointRequestBodyKindOptionalJSON:
		return requestBodyKind
	}
	return string(ep.RequestBodyKind)
}

func endpointEvidence(ep *catgen.Endpoint, requestPath string) []DetectionEvidence {
	return []DetectionEvidence{
		{Source: "path", Kind: "catalog_path", Detail: requestPath, Score: 1},
		{Source: "catalog", Kind: "physical_endpoint", Detail: ep.Key, Score: 1},
		{Source: "catalog", Kind: "endpoint_operation", Detail: ep.Operation, Score: 1},
		{Source: "catalog", Kind: "request_body_kind", Detail: string(ep.RequestBodyKind), Score: 0.5},
	}
}

func isWebSocketEndpoint(ep *catgen.Endpoint) bool {
	return catalog.TransportOf(ep) == catalog.TransportWebSocket
}

func rejectionDiagnostic(rejected *catalog.DetectError, method, requestPath, bodyKind string, websocket bool) DetectionDiagnostic {
	switch {
	case errors.Is(rejected.Err, catalog.ErrNoEndpoint):
		return DetectionDiagnostic{
			Code:    DiagnosticCatalogPathNotFound,
			Message: fmt.Sprintf("no Endpoint Catalog entry matched method=%s path=%s", method, requestPath),
		}
	case errors.Is(rejected.Err, catalog.ErrEndpointClosed):
		return DetectionDiagnostic{
			Code:    DiagnosticCatalogPathNotFound,
			Message: fmt.Sprintf("no Endpoint Catalog entry open to clients matched method=%s path=%s (endpoints: %s)", method, requestPath, strings.Join(rejected.Candidates, ", ")),
		}
	case errors.Is(rejected.Err, catalog.ErrRequestFormatNotServed):
		return DetectionDiagnostic{
			Code: DiagnosticCatalogRequestFormatNotServed,
			Message: fmt.Sprintf("the request format declared in the %s header is not served at method=%s path=%s (endpoints: %s)",
				catalog.RequestFormatHeader, method, requestPath, strings.Join(rejected.Candidates, ", ")),
		}
	case errors.Is(rejected.Err, catalog.ErrMethodNotAllowed):
		if clientOnlyEndpoints(rejected.Candidates) {
			return DetectionDiagnostic{
				Code:    DiagnosticCatalogPathNotFound,
				Message: fmt.Sprintf("no Endpoint Catalog entry matched method=%s path=%s", method, requestPath),
			}
		}
		return mismatchDiagnostic(DiagnosticCatalogMethodMismatch, "catalog path matched but HTTP method is unsupported for the operation",
			candidateEndpoints(rejected.Candidates, ""), method, requestPath, bodyKind, websocket)
	}
	endpoints := candidateEndpoints(rejected.Candidates, method)
	sameTransport := make([]*catgen.Endpoint, 0, len(endpoints))
	for _, ep := range endpoints {
		if isWebSocketEndpoint(ep) == websocket {
			sameTransport = append(sameTransport, ep)
		}
	}
	if len(sameTransport) == 0 {
		return mismatchDiagnostic(DiagnosticCatalogTransportMismatch, "catalog path matched but request transport is unsupported for the operation",
			endpoints, method, requestPath, bodyKind, websocket)
	}
	return mismatchDiagnostic(DiagnosticCatalogBodyKindMismatch, "catalog path matched but request body kind is unsupported for the operation",
		sameTransport, method, requestPath, bodyKind, websocket)
}

func candidateEndpoints(keys []string, method string) []*catgen.Endpoint {
	var endpoints, inbound []*catgen.Endpoint
	for _, key := range keys {
		ep := catalog.MustEndpoint(key)
		if method != "" && string(ep.Method) != method {
			continue
		}
		endpoints = append(endpoints, ep)
		if ep.Eligibility.ClientInbound {
			inbound = append(inbound, ep)
		}
	}
	if len(inbound) > 0 {
		return inbound
	}
	return endpoints
}

func clientOnlyEndpoints(keys []string) bool {
	for _, key := range keys {
		ep := catalog.MustEndpoint(key)
		if ep.Eligibility.ProviderOutbound || !ep.Eligibility.ClientInbound {
			return false
		}
	}
	return len(keys) > 0
}

func mismatchDiagnostic(code, message string, endpoints []*catgen.Endpoint, actualMethod, requestPath, actualBodyKind string, websocket bool) DetectionDiagnostic {
	actualTransport := catalog.TransportHTTP
	if websocket {
		actualTransport = catalog.TransportWebSocket
	}
	values := func(field func(*catgen.Endpoint) string) string {
		items := make([]string, 0, len(endpoints))
		for _, endpoint := range endpoints {
			items = append(items, field(endpoint))
		}
		slices.Sort(items)
		return strings.Join(slices.Compact(items), ",")
	}
	return DetectionDiagnostic{Code: code, Message: fmt.Sprintf("%s (catalog_path=%s request_path=%s expected_method=%s actual_method=%s expected_transport=%s actual_transport=%s expected_body_kind=%s actual_body_kind=%s endpoint_type=%s operation_id=%s candidate_endpoints=%s)",
		message,
		values(func(ep *catgen.Endpoint) string { return ep.Path }),
		requestPath,
		values(func(ep *catgen.Endpoint) string { return string(ep.Method) }),
		actualMethod,
		values(catalog.TransportOf),
		actualTransport,
		values(func(ep *catgen.Endpoint) string { return string(ep.RequestBodyKind) }),
		actualBodyKind,
		values(func(ep *catgen.Endpoint) string { return ep.EndpointType }),
		values(func(ep *catgen.Endpoint) string { return ep.Operation }),
		values(func(ep *catgen.Endpoint) string { return ep.Key }),
	)}
}

func requiredHeaderNames(ep *catgen.Endpoint) []string {
	var names []string
	for _, p := range ep.Parameters {
		if p.In == catgen.ParameterInHeader && p.Required && !p.HasDefault {
			names = append(names, p.Name)
		}
	}
	return names
}

func hasHeaders(headers http.Header, names []string) bool {
	for _, name := range names {
		if headers.Get(name) == "" {
			return false
		}
	}
	return true
}

type bodyProbeFlags struct {
	model string

	hasInput    bool
	hasContents bool
	hasPrompt   bool
	hasMessages bool
	hasSystem   bool

	hasOpenAIMarker bool

	hasEmbeddingMarker bool

	hasVideoMarker bool

	hasImageMarker bool

	hasMaxTokens bool

	hasSpeechMarker bool

	chatMark         string
	anthropicMark    string
	responsesMark    string
	interactionsMark string

	messages   jsondoc.Value
	tools      jsondoc.Value
	toolChoice jsondoc.Value
	input      jsondoc.Value
}

func scanBodyProbe(doc *jsondoc.Doc) bodyProbeFlags {
	var probe bodyProbeFlags
	if doc == nil {
		return probe
	}
	for key, value := range doc.Root().Members() {
		switch key {
		case "model":
			if value.Kind() == jsondoc.String {
				probe.model = strings.Clone(value.Str())
			}
		case "input":
			probe.hasInput = true
			probe.input = value
		case "contents":
			probe.hasContents = true
		case "prompt":
			probe.hasPrompt = true
		case "messages":
			probe.hasMessages = true
			probe.messages = value
		case "system":
			probe.hasSystem = true

		case "response_format",
			"max_completion_tokens",
			"tool_calls",
			"logprobs",
			"top_logprobs",
			"reasoning_effort",
			"prompt_cache_key",
			"prompt_cache_retention":
			probe.hasOpenAIMarker = true
		case "encoding_format", "dimensions":
			probe.hasEmbeddingMarker = true
		case "duration_seconds", "duration", "resolution", "fps", "aspect_ratio":
			probe.hasVideoMarker = true
		case "size", "quality", "style", "n", "background", "moderation",
			"output_format", "output_compression":
			probe.hasImageMarker = true
		}
		probe.markFormat(key, value)
	}
	return probe
}

func (p *bodyProbeFlags) markFormat(key string, value jsondoc.Value) {
	switch key {
	case "max_tokens":
		p.hasMaxTokens = true
	case "voice":
		p.hasSpeechMarker = true
	case "tools":
		p.tools = value
	case "tool_choice":
		p.toolChoice = value
	case "max_completion_tokens", "response_format", "stream_options", "functions", "function_call",
		"reasoning_effort", "logit_bias", "frequency_penalty", "presence_penalty", "logprobs",
		"modalities", "prediction", "web_search_options", "verbosity", "stop", "seed", "n", "user":
		if p.chatMark == "" {
			p.chatMark = key
		}
	case "system", "stop_sequences", "anthropic_version", "anthropic_beta", "mcp_servers", "output_config":
		if p.anthropicMark == "" {
			p.anthropicMark = key
		}
	case "instructions", "previous_response_id", "max_output_tokens", "reasoning", "text", "truncation",
		"include", "conversation", "max_tool_calls":
		if p.responsesMark == "" {
			p.responsesMark = key
		}
	case "system_instruction", "generation_config", "previous_interaction_id", "continuation_token", "agent", "response_modalities":
		if p.interactionsMark == "" {
			p.interactionsMark = key
		}
	}
}

func detectBodyWireHint(body []byte) bodyWireHint {
	hint := bodyWireHint{Facts: map[string]string{}}
	if len(body) == 0 {
		return hint
	}
	idx := jsondoc.Scan(body)
	if !idx.Valid() {
		hint.Evidence = []DetectionEvidence{{Source: "body", Kind: "invalid_json", Score: 0.1}}
		return hint
	}
	return detectBodyWireHintFromProbe(scanBodyProbe(jsondoc.NewIndexed(body, idx)))
}

func detectBodyWireHintFromProbe(probe bodyProbeFlags) bodyWireHint {
	hint := bodyWireHint{Facts: map[string]string{}}
	if probe.model != "" {
		hint.Facts["request.model.name"] = probe.model
	}

	if probe.hasInput {
		if probe.hasEmbeddingMarker {
			return strongBodyWireHint(hint.Facts, "openai_compatible", "embedding", "input+embedding_params", 10)
		}

		inputHint := strongBodyWireHint(hint.Facts, "openai_responses", "conversation", "input", 10)
		inputHint.SharedFormats = []string{"google_interactions", "dashscope_generation"}
		return inputHint
	}
	if probe.hasContents {
		return strongBodyWireHint(hint.Facts, "google_gemini", "conversation", "contents", 10)
	}
	if probe.hasPrompt {
		if probe.hasVideoMarker {
			return strongBodyWireHint(hint.Facts, "openai_compatible", "video", "prompt+video_params", 9)
		}
		if probe.hasImageMarker {
			return strongBodyWireHint(hint.Facts, "openai_compatible", "image", "prompt+image_params", 9)
		}
	}
	if probe.hasMessages && probe.hasSystem && !probe.hasOpenAIMarker {

		sysHint := strongBodyWireHint(hint.Facts, "anthropic_messages", "conversation", "messages+anthropic_system", 9)
		sysHint.SharedFormats = []string{"bedrock_converse"}
		return sysHint
	}
	if probe.hasMessages {
		if probe.hasOpenAIMarker {
			chatHint := strongBodyWireHint(hint.Facts, "openai_compatible", "conversation", "messages+openai_chat", 9)
			chatHint.SharedFormats = []string{"mistral", "cohere"}
			return chatHint
		}
		hint.Weak = true
		hint.Score = 0.5
		hint.Evidence = []DetectionEvidence{{Source: "body", Kind: "weak_single_field", Detail: "messages", Score: 0.5}}
	}
	return hint
}

func strongBodyWireHint(facts map[string]string, requestFormat, endpointType, detail string, score float64) bodyWireHint {
	return bodyWireHint{
		RequestFormat: requestFormat,
		EndpointType:  endpointType,
		Score:         score,
		Evidence:      []DetectionEvidence{{Source: "body", Kind: "strong_json", Detail: detail, Score: score}},
		Facts:         facts,
		Strong:        true,
	}
}

func candidateFromProfile(profile detectorProfile, score float64, evidence []DetectionEvidence) DetectionCandidate {
	return DetectionCandidate{
		CatalogEndpointID: profile.CatalogEndpointID,
		AdapterName:       profile.AdapterName,
		SDKType:           profile.SDKType,
		RequestFormatName: profile.RequestFormatName,
		EndpointType:      profile.EndpointType,
		OperationID:       profile.OperationID,
		Score:             score,
		Evidence:          evidence,
	}
}

func applyProfile(result *DetectionResult, profile detectorProfile, score float64) {
	result.CatalogEndpointID = profile.CatalogEndpointID
	result.AdapterName = profile.AdapterName
	result.SDKType = profile.SDKType
	result.RequestFormatName = profile.RequestFormatName
	result.EndpointType = profile.EndpointType
	result.OperationID = profile.OperationID
	if profile.Transport != "" {
		result.Transport = profile.Transport
	}
	if profile.BodyKind != "" {
		result.BodyKind = profile.BodyKind
	}
	if len(profile.PathParams) > 0 {
		result.PathParams = make(map[string]string, len(profile.PathParams))
		for name, value := range profile.PathParams {
			result.PathParams[name] = value
		}
	} else {
		result.PathParams = nil
	}
	result.Score = score
}

func extractModelFromPath(normalizedPath string) string {
	start := strings.Index(normalizedPath, "/models/")
	if start < 0 {
		return ""
	}
	rest := normalizedPath[start+len("/models/"):]
	if idx := strings.Index(rest, ":"); idx >= 0 {
		return rest[:idx]
	}
	return rest
}

func usesProtocolHeader(headers http.Header) bool {
	if headers == nil {
		return false
	}
	for _, name := range []string{"anthropic-version", "anthropic-beta", "x-goog-api-client", "openai-beta"} {
		if headers.Get(name) != "" {
			return true
		}
	}
	return false
}

func sortedQueryKeys(values url.Values) string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}
