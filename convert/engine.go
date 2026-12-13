// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
	catalog "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type Engine struct {
	reg    *structure.Registry
	codecs map[string]*Codec
}

type Codec struct {
	reg      *structure.Registry
	gen      *rulesgen.Codec
	kind     composite.ModelKind
	request  []*rulesgen.Mapping
	response []*rulesgen.Mapping
	stream   []*rulesgen.Mapping
}

// New handles new.
func New(reg *structure.Registry) *Engine {
	e := &Engine{reg: reg, codecs: map[string]*Codec{}}
	for i := range rulesgen.Codecs {
		g := &rulesgen.Codecs[i]
		e.codecs[g.ID] = &Codec{reg: reg, gen: g, kind: composite.ModelKind(g.ModelKind)}
	}
	for i := range rulesgen.Mappings {
		m := &rulesgen.Mappings[i]
		c, ok := e.codecs[m.Codec]
		if !ok {
			panic("convert: mapping " + m.Key + " references unknown codec " + m.Codec)
		}
		switch m.Surface {
		case rulesgen.MappingSurfaceRequest:
			c.request = append(c.request, m)
		case rulesgen.MappingSurfaceResponse:
			c.response = append(c.response, m)
		case rulesgen.MappingSurfaceStream:
			c.stream = append(c.stream, m)
		}
	}
	return e
}

// Codec handles codec.
func (e *Engine) Codec(id string) (*Codec, error) {
	c, ok := e.codecs[id]
	if !ok {
		return nil, fmt.Errorf("convert: unknown codec %q", id)
	}
	return c, nil
}

// CodecForEndpoint handles codec for endpoint.
func (e *Engine) CodecForEndpoint(endpoint string) (*Codec, error) {
	for i := range rulesgen.Codecs {
		if slices.Contains(rulesgen.Codecs[i].Endpoints, endpoint) {
			return e.codecs[rulesgen.Codecs[i].ID], nil
		}
	}
	return nil, fmt.Errorf("convert: no codec serves endpoint %q", endpoint)
}

var defaultEngine = sync.OnceValue(NewDefault)

// Default handles default.
func Default() *Engine { return defaultEngine() }

// RequestCodec handles request codec.
func (e *Engine) RequestCodec(endpoint string) (*Codec, error) {
	idx, ok := catalog.EndpointIndex[endpoint]
	if !ok {
		return nil, fmt.Errorf("convert: endpoint %q is not in the catalog", endpoint)
	}
	id := catalog.Endpoints[idx].Codec
	if id == "" {
		return nil, fmt.Errorf("convert: endpoint %q has no conversion format", endpoint)
	}
	c, err := e.Codec(id)
	if err != nil {
		return nil, err
	}
	if len(c.request) == 0 {
		return nil, fmt.Errorf("convert: format %s has no request rules", id)
	}
	funcs, err := c.StructureFuncs(structure.EncodeUpstreamRequest)
	if err != nil {
		return nil, err
	}
	for _, name := range funcs {
		if _, ok := c.reg.LookupFunc(name); !ok {
			return nil, fmt.Errorf("convert: format %s: structure function %s is not registered", id, name)
		}
	}
	return c, nil
}

// ID handles ID.
func (c *Codec) ID() string { return c.gen.ID }

// Kind handles kind.
func (c *Codec) Kind() composite.ModelKind { return c.kind }

// Info handles info.
func (c *Codec) Info() *rulesgen.Codec { return c.gen }

// StreamOutputReader handles stream output reader.
func (c *Codec) StreamOutputReader() (structure.StreamOutputReader, bool) {
	return c.reg.LookupOutputReader(c.gen.ID)
}

// StructureFuncs handles structure funcs.
func (c *Codec) StructureFuncs(dir structure.Direction) ([]string, error) {
	var out []string
	for _, m := range c.mappings(dir) {
		r, err := ruleFor(m, dir)
		if err != nil {
			return nil, err
		}
		collectGoFuncs(r, &out)
	}
	return out, nil
}

func collectGoFuncs(r *rulesgen.Rule, out *[]string) {
	if r == nil {
		return
	}
	if r.Kind == rulesgen.RuleKindStructure && !slices.Contains(*out, r.GoFunc) {
		*out = append(*out, r.GoFunc)
	}
	for i := range r.Branches {
		collectGoFuncs(&r.Branches[i].Then, out)
	}
	collectGoFuncs(r.Otherwise, out)
}

func (c *Codec) mappings(dir structure.Direction) []*rulesgen.Mapping {
	switch dir {
	case structure.DecodeClientRequest, structure.EncodeUpstreamRequest:
		return c.request
	case structure.DecodeUpstreamResponse, structure.EncodeClientResponse:
		return c.response
	}
	return c.stream
}

func newWire(body []byte, header http.Header) *structure.Wire {
	if header == nil {
		header = http.Header{}
	}
	return &structure.Wire{Body: body, Header: header, Query: url.Values{}, PathParams: map[string]string{}}
}

func normalizeWire(w *structure.Wire) {
	if w.Header == nil {
		w.Header = http.Header{}
	}
	if w.Query == nil {
		w.Query = url.Values{}
	}
	if w.PathParams == nil {
		w.PathParams = map[string]string{}
	}
}

func firstNonSpace(b []byte) byte {
	for _, c := range b {
		switch c {
		case ' ', '\t', '\n', '\r':
		default:
			return c
		}
	}
	return 0
}

func (c *Codec) run(dir structure.Direction, call structure.Call, canonical *structure.Doc, wire *structure.Wire) ([]structure.Warning, error) {
	normalizeWire(wire)

	if !dir.ToWire() && wire.Form == nil && wire.Binary == nil && !c.gen.WholeBody {
		if len(wire.Body) == 0 {
			wire.Body = []byte("{}")
		}

		if !gjson.ValidBytes(wire.Body) || firstNonSpace(wire.Body) != '{' {
			return nil, fmt.Errorf("convert: %s: body is not a JSON object", c.gen.ID)
		}
	}

	if c.kind == composite.KindLanguage && wire.Form == nil && wire.Binary == nil && !wire.ObjectEnabled() {
		wire.EnableObject()
		defer wire.DisableObject()
	}
	x := &structure.Exchange{Direction: dir, Call: call, Canonical: canonical, Wire: wire}
	a := &applier{dir: dir, call: call, canonical: canonical, wire: wire, warnings: &x.Warnings, root: payloadType(c.kind, dir)}
	for _, m := range c.mappings(dir) {
		if err := a.applyMapping(m); err != nil {
			return nil, err
		}
	}
	for _, name := range a.pending {
		f, ok := c.reg.LookupFunc(name)
		if !ok {
			return nil, fmt.Errorf("convert: codec %s: structure function %s is not registered", c.gen.ID, name)
		}
		if err := f(x); err != nil {
			return nil, fmt.Errorf("convert: %s: %w", name, err)
		}
	}
	if c.kind == composite.KindLanguage && (dir == structure.DecodeClientRequest || dir == structure.EncodeUpstreamRequest) {
		if err := xaiRequestGuidelines(x, c.gen.ID); err != nil {
			return nil, err
		}
	}
	return x.Warnings, nil
}

// xaiGuidelineCodecs are the codecs that read the two xAI conversation formats. xAI shares their paths with OpenAI,
// so a client request read as the OpenAI endpoint can still carry xAI guidelines.
var xaiGuidelineCodecs = map[string]bool{"openai_chat": true, "openai_responses": true, "xai_responses": true}

// Both xAI conversation formats use the same policy. Other endpoints cannot
// enforce it, including other providers that share the OpenAI Chat codec.
func xaiRequestGuidelines(x *structure.Exchange, codec string) error {
	native := x.Call.Endpoint == "xai.conversation.chat_completions.create" || x.Call.Endpoint == "xai.conversation.responses.create"
	const path = "providerOptions.xai.guidelines"
	if x.Direction == structure.DecodeClientRequest {
		if guidelines := x.Wire.Get("guidelines"); xaiGuidelineCodecs[codec] && guidelines.IsArray() {
			return x.Canonical.SetRaw(path, []byte(guidelines.Raw))
		}
		return nil
	}
	if guidelines := x.Canonical.Get(path); guidelines.IsArray() {
		if native {
			return x.Wire.SetRaw("guidelines", []byte(guidelines.Raw))
		}
		if len(guidelines.Array()) != 0 {
			return &structure.UnsupportedError{Field: "guidelines", Reason: "the destination cannot enforce xAI guidelines"}
		}
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func (c *Codec) DecodeRequest(call structure.Call, wire *structure.Wire) (*composite.Request, []structure.Warning, error) {

	if normalize, ok := c.reg.LookupRequestKeys(c.gen.ID); ok && wire.Form == nil && wire.Binary == nil {
		wire.Body = normalize(wire.Bytes())
	}
	doc := &structure.Doc{JSON: []byte("{}")}
	warnings, err := c.run(structure.DecodeClientRequest, call, doc, wire)
	if err != nil {
		return nil, nil, err
	}

	if c.kind == composite.KindImage || c.kind == composite.KindVideo {
		if !doc.Get("providerOptions").Exists() {
			if err := doc.SetRaw("providerOptions", []byte("{}")); err != nil {
				return nil, nil, err
			}
		}
		if !doc.Get("n").Exists() {
			if err := doc.Set("n", 1); err != nil {
				return nil, nil, err
			}
		}
	}
	canonicalJSON, err := wholeIntegers(payloadType(c.kind, structure.DecodeClientRequest), doc.JSON)
	if err != nil {
		return nil, nil, fmt.Errorf("convert: %s: %w", c.gen.ID, err)
	}
	req, err := composite.DecodeRequest(c.kind, call.Model, canonicalJSON)
	if err != nil {
		return nil, nil, fmt.Errorf("convert: %s: decode canonical request: %w", c.gen.ID, err)
	}

	if prompt, ok := doc.TypedPrompt(); ok && req.Language != nil {
		req.Language.Prompt = prompt
	}
	return req, warnings, nil
}

// EncodeRequest encodes request into wire format.
func (c *Codec) EncodeRequest(call structure.Call, req *composite.Request) (*structure.Wire, []structure.Warning, error) {
	if req.Kind != c.kind {
		return nil, nil, fmt.Errorf("convert: %s: request kind %s does not match codec kind %s", c.gen.ID, req.Kind, c.kind)
	}
	if err := c.admit(call, req); err != nil {
		return nil, nil, err
	}
	doc, err := requestDoc(req)
	if err != nil {
		return nil, nil, err
	}
	wire := newWire([]byte("{}"), nil)

	if c.kind == composite.KindLanguage {
		wire.EnableObject()
		defer wire.DisableObject()
	}
	warnings, err := c.run(structure.EncodeUpstreamRequest, call, doc, wire)
	if err != nil {
		return nil, nil, err
	}
	if c.gen.WholeBody {
		if err := dropCallerModel(call.Endpoint, wire); err != nil {
			return nil, nil, err
		}
	}
	if call.Streaming {
		if err := c.selectStreaming(call, wire); err != nil {
			return nil, nil, err
		}
	}
	if call.WriteModel && call.Model != "" {
		if err := wire.Set("model", call.Model); err != nil {
			return nil, nil, err
		}
	}
	if fin, ok := c.reg.LookupRequestFinalizer(c.gen.ID); ok {
		fx := &structure.Exchange{Direction: structure.EncodeUpstreamRequest, Call: call, Canonical: doc, Wire: wire}
		if err := fin(fx); err != nil {
			return nil, nil, err
		}
		warnings = append(warnings, fx.Warnings...)
	}
	if call.Endpoint == "azure_inference.conversation.chat_completions.create" {
		if mct := wire.Get("max_completion_tokens"); mct.Exists() {
			if !wire.Get("max_tokens").Exists() {
				if err := wire.SetRaw("max_tokens", []byte(mct.Raw)); err != nil {
					return nil, nil, err
				}
			}
			if err := wire.Delete("max_completion_tokens"); err != nil {
				return nil, nil, err
			}
		}
	}

	wire.DisableObject()
	warnings = append(warnings, closeWire(call.Endpoint, fieldsgen.FieldSurfaceRequest, wire)...)
	return wire, warnings, nil
}

func requestDoc(req *composite.Request) (*structure.Doc, error) {
	if req.Language == nil || req.Language.Prompt == nil {
		payload, err := req.MarshalPayload()
		if err != nil {
			return nil, err
		}
		return &structure.Doc{JSON: payload}, nil
	}
	lang := *req.Language
	lang.Prompt = nil
	shallow := *req
	shallow.Language = &lang
	payload, err := shallow.MarshalPayload()
	if err != nil {
		return nil, err
	}
	doc := &structure.Doc{JSON: payload}
	if err := doc.SetPrompt(req.Language.Prompt); err != nil {
		return nil, err
	}
	return doc, nil
}

func dropCallerModel(endpoint string, wire *structure.Wire) error {
	idx, ok := catalog.EndpointIndex[endpoint]
	if !ok || wire.Form != nil {
		return nil
	}
	for _, rewrite := range catalog.Endpoints[idx].InPlaceRewrites {
		if rewrite.ID != catalog.InPlaceRewriteIDModelRedirect || rewrite.Target != catalog.InPlaceRewriteTargetBody || rewrite.Path == nil {
			continue
		}
		if wire.Get(rewrite.Path.GJSON).Exists() {
			if err := wire.Delete(rewrite.Path.GJSON); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Codec) selectStreaming(call structure.Call, wire *structure.Wire) error {
	idx, ok := catalog.EndpointIndex[call.Endpoint]
	if !ok {
		return fmt.Errorf("convert: %s: streaming request needs a catalog endpoint, got %q", c.gen.ID, call.Endpoint)
	}
	s := catalog.Endpoints[idx].Streaming
	switch s.Mode {
	case catalog.StreamingModeBodyFlag:
		value := []byte("true")
		if len(s.FlagEquals) > 0 && string(s.FlagEquals) != "null" {
			value = s.FlagEquals
		}
		switch s.FlagIn {
		case catalog.StreamingFlagInForm:
			if wire.Form == nil {
				return fmt.Errorf("convert: %s: endpoint %s selects streaming by a form field but the request has no form", c.gen.ID, call.Endpoint)
			}

			if _, ok := wire.Form.Value(s.FlagPath.Path); !ok {
				wire.Form.Add(s.FlagPath.Path, gjson.ParseBytes(value).String())
			}
		case catalog.StreamingFlagInHeader:

			wire.Header.Set(s.FlagPath.Path, gjson.ParseBytes(value).String())
		default:
			if wire.Form != nil && catalog.Endpoints[idx].RequestBodyKind == catalog.EndpointRequestBodyKindJSONOrMultipart {

				if _, ok := wire.Form.Value(s.FlagPath.Path); !ok {
					wire.Form.Add(s.FlagPath.Path, gjson.ParseBytes(value).String())
				}
			} else if err := wire.SetRaw(s.FlagPath.GJSON, value); err != nil {
				return err
			}
		}
	case catalog.StreamingModePath, catalog.StreamingModeAlways:
	default:
		return fmt.Errorf("convert: %s: endpoint %s does not stream (mode %s)", c.gen.ID, call.Endpoint, s.Mode)
	}
	if f := streamOptions[c.gen.ID]; f != nil && (c.gen.ID != "openai_chat" || endpointDeclaresStreamOption(&catalog.Endpoints[idx], "stream_options.include_usage")) {
		return f(wire)
	}
	return nil
}

func endpointDeclaresStreamOption(ep *catalog.Endpoint, want string) bool {
	for _, r := range ep.InPlaceRewrites {
		if r.ID != catalog.InPlaceRewriteIDUpstreamStream {
			continue
		}
		for _, p := range r.Paths {
			if p.Path == want {
				return true
			}
		}
	}
	return false
}

// DecodeResponse decodes response from wire format.
func (c *Codec) DecodeResponse(call structure.Call, wire *structure.Wire) (*composite.Response, []structure.Warning, error) {
	doc := &structure.Doc{JSON: []byte("{}")}
	warnings, err := c.run(structure.DecodeUpstreamResponse, call, doc, wire)
	if err != nil {
		return nil, nil, err
	}
	resp, err := composite.DecodeResponse(c.kind, doc.JSON)
	if err != nil {
		return nil, nil, fmt.Errorf("convert: %s: decode canonical response: %w", c.gen.ID, err)
	}

	if content, ok := doc.TypedContent(); ok && resp.Language != nil {
		resp.Language.Content = content
	}
	return resp, warnings, nil
}

// EncodeResponse encodes response into wire format.
func (c *Codec) EncodeResponse(call structure.Call, resp *composite.Response) (*structure.Wire, []structure.Warning, error) {
	if resp.Kind != c.kind {
		return nil, nil, fmt.Errorf("convert: %s: response kind %s does not match codec kind %s", c.gen.ID, resp.Kind, c.kind)
	}
	doc, err := responseDoc(resp)
	if err != nil {
		return nil, nil, err
	}
	wire := newWire([]byte("{}"), nil)
	warnings, err := c.run(structure.EncodeClientResponse, call, doc, wire)
	if err != nil {
		return nil, nil, err
	}

	warnings = append(warnings, closeWire(call.Endpoint, fieldsgen.FieldSurfaceResponse, wire)...)
	return wire, warnings, nil
}

func responseDoc(resp *composite.Response) (*structure.Doc, error) {
	if resp.Language == nil || resp.Language.Content == nil {
		payload, err := resp.MarshalPayload()
		if err != nil {
			return nil, err
		}
		return &structure.Doc{JSON: payload}, nil
	}
	lang := *resp.Language
	lang.Content = nil
	shallow := *resp
	shallow.Language = &lang
	payload, err := shallow.MarshalPayload()
	if err != nil {
		return nil, err
	}
	doc := &structure.Doc{JSON: payload}

	if err := doc.SetContent(resp.Language.Content); err != nil {
		return nil, err
	}
	return doc, nil
}

const CodeConversionUnsupported = structure.CodeConversionUnsupported

type UnsupportedError = structure.UnsupportedError

func (c *Codec) admit(call structure.Call, req *composite.Request) error {
	if err := admitMistralAudioOptions(c.gen.ID, req); err != nil {
		return err
	}
	if err := admitOpenAIResponsesOnly(call, c.gen.ID, req); err != nil {
		return err
	}
	if call.ClientCodec == "" || call.ClientCodec == c.gen.ID {
		return nil
	}
	if req.Kind == composite.KindVideo && req.Video != nil {
		return mediaformat.ForeignInputFile(req.Video.ProviderOptions, c.gen.ProviderNamespace)
	}
	if req.Kind != composite.KindLanguage || req.Language == nil {
		return nil
	}
	x := req.Language.Ext
	if x == nil || x.MultiChoiceRequest == nil || x.MultiChoiceRequest.N <= 1 {
		return nil
	}
	field := clientWireField(call.ClientCodec, "ext.MultiChoiceRequest.n")
	if x.MultiChoiceRequest.WireField != nil && *x.MultiChoiceRequest.WireField != "" {
		field = *x.MultiChoiceRequest.WireField
	}
	return &UnsupportedError{Field: field, Reason: "multiple candidates cannot be converted across formats"}
}

func clientWireField(codec, canonicalPath string) string {
	idx, ok := rulesgen.MappingIndex[codec+".request."+canonicalPath]
	if !ok {
		return canonicalPath
	}
	m := &rulesgen.Mappings[idx]
	r := m.Inverse
	if r == nil {
		r = &m.Rule
	}
	if r.Wire != nil {
		return r.Wire.Path
	}
	return canonicalPath
}
