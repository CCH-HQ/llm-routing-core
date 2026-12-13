// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package structure provides wire-level JSON member, frame, warning, and call-context primitives for conversion codecs.
package structure

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
)

type Direction string

const (
	DecodeClientRequest    Direction = "decode_client_request"
	EncodeUpstreamRequest  Direction = "encode_upstream_request"
	DecodeUpstreamResponse Direction = "decode_upstream_response"
	EncodeClientResponse   Direction = "encode_client_response"
	DecodeUpstreamStream   Direction = "decode_upstream_stream"
	EncodeClientStream     Direction = "encode_client_stream"
)

func (d Direction) ToWire() bool {
	return d == EncodeUpstreamRequest || d == EncodeClientResponse || d == EncodeClientStream
}

func (d Direction) UsesInverse() bool {
	return d == DecodeClientRequest || d == EncodeClientResponse || d == EncodeClientStream
}

type Wire struct {
	Body []byte

	Header http.Header

	Query url.Values

	PathParams map[string]string

	Form *Form

	obj        *wireTree
	objEnabled bool

	members   []MemberSpan
	membersOf []byte

	Binary []byte
}

type Form struct {
	Fields []FormField
}

type FormField struct {
	Name  string
	Value string
	File  *FormFile
}

type FormFile struct {
	Filename  string
	MediaType string
	Data      []byte
}

// Add handles add.
func (f *Form) Add(name, value string) {
	f.Fields = append(f.Fields, FormField{Name: name, Value: value})
}

// AddFile handles add file.
func (f *Form) AddFile(name string, file FormFile) {
	f.Fields = append(f.Fields, FormField{Name: name, File: &file})
}

// Value handles value.
func (f *Form) Value(name string) (string, bool) {
	for _, fd := range f.Fields {
		if fd.Name == name && fd.File == nil {
			return fd.Value, true
		}
	}
	return "", false
}

// Values handles values.
func (f *Form) Values(name string) []string {
	var out []string
	for _, fd := range f.Fields {
		if fd.Name == name && fd.File == nil {
			out = append(out, fd.Value)
		}
	}
	return out
}

// Files handles files.
func (f *Form) Files(name string) []FormFile {
	var out []FormFile
	for _, fd := range f.Fields {
		if fd.Name == name && fd.File != nil {
			out = append(out, *fd.File)
		}
	}
	return out
}

// EnableObject handles enable object.
func (w *Wire) EnableObject() { w.objEnabled = true }

func (w *Wire) ObjectEnabled() bool { return w.objEnabled }

// DisableObject handles disable object.
func (w *Wire) DisableObject() {
	if !w.objEnabled && w.obj == nil {
		return
	}
	w.Bytes()
	w.members, w.membersOf = nil, nil
	if w.obj != nil && sameSlice(w.obj.body, w.Body) {
		if spans, ok := w.obj.root.memberSpans(); ok {
			w.members, w.membersOf = spans, w.Body
		}
	}
	w.obj, w.objEnabled = nil, false
}

type MemberSpan struct {
	Key        string
	Start, End int
}

// TopLevelMembers handles top level members.
func (w *Wire) TopLevelMembers() ([]MemberSpan, bool) {
	if w.membersOf == nil || !sameSlice(w.membersOf, w.Body) {
		return nil, false
	}
	return w.members, true
}

func (w *Wire) Dirty() bool { return w.obj != nil && w.obj.root.dirty }

// Bytes handles bytes.
func (w *Wire) Bytes() []byte {
	if w.obj != nil && w.obj.root.dirty {
		w.Body = w.obj.root.bytes()
		w.obj.body = w.Body
	}
	return w.Body
}

func (w *Wire) tree() *wireTree {
	if !w.objEnabled {
		return nil
	}
	if w.obj != nil && !sameSlice(w.obj.body, w.Body) {
		if w.obj.root.dirty {
			panic("structure: Wire.Body was replaced while split members had unwritten changes")
		}
		w.obj = nil
	}
	if w.obj == nil {
		w.obj = newWireTree(w.Body)
	}
	return w.obj
}

func sameSlice(a, b []byte) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// Get handles get.
func (w *Wire) Get(path string) gjson.Result {
	if t := w.tree(); t != nil {
		if segs, rest, ok := readSegments(path); ok {
			t.root.trySplit()
			return t.root.get(segs, rest)
		}
	}
	return gjson.GetBytes(w.Bytes(), path)
}

// SetRaw handles set raw.
func (w *Wire) SetRaw(path string, raw []byte) error {
	if t := w.tree(); t != nil {
		if segs, ok := segments(path); ok {
			if err := t.root.set(segs, raw); err != nil {
				return fmt.Errorf("structure: set wire %q: %w", path, err)
			}
			if !t.root.dirty {

				w.Body, t.body = t.root.raw, t.root.raw
			}
			return nil
		}
	}
	body := w.Bytes()
	if len(body) == 0 {
		body = []byte("{}")
	}
	out, err := sjson.SetRawBytes(body, path, raw)
	if err != nil {
		return fmt.Errorf("structure: set wire %q: %w", path, err)
	}
	w.Body, w.obj = out, nil
	return nil
}

// Set handles set.
func (w *Wire) Set(path string, v any) error {
	if t := w.tree(); t != nil {
		if _, ok := segments(path); ok {
			raw, err := sjsonValue(v)
			if err != nil {
				return fmt.Errorf("structure: set wire %q: %w", path, err)
			}
			return w.SetRaw(path, raw)
		}
	}
	if raw, ok, err := encodedValue(v); ok {
		if err != nil {
			return fmt.Errorf("structure: set wire %q: %w", path, err)
		}
		return w.SetRaw(path, raw)
	}
	body := w.Bytes()
	if len(body) == 0 {
		body = []byte("{}")
	}
	out, err := sjson.SetBytes(body, path, v)
	if err != nil {
		return fmt.Errorf("structure: set wire %q: %w", path, err)
	}
	w.Body, w.obj = out, nil
	return nil
}

// SetContent handles set content.
func (w *Wire) SetContent(path string, v any, size int) error {
	raw, err := MarshalPrompt(v, size)
	if err != nil {
		return fmt.Errorf("structure: set wire %q: %w", path, err)
	}
	return w.SetRaw(path, raw)
}

// Delete handles delete.
func (w *Wire) Delete(path string) error {
	if t := w.tree(); t != nil {
		if segs, ok := segments(path); ok {
			if len(w.Body) == 0 && !t.root.dirty {
				return nil
			}
			if err := t.root.remove(segs); err != nil {
				return fmt.Errorf("structure: delete wire %q: %w", path, err)
			}
			if !t.root.dirty {
				w.Body, t.body = t.root.raw, t.root.raw
			}
			return nil
		}
	}
	body := w.Bytes()
	if len(body) == 0 {
		return nil
	}
	out, err := sjson.DeleteBytes(body, path)
	if err != nil {
		return fmt.Errorf("structure: delete wire %q: %w", path, err)
	}
	w.Body, w.obj = out, nil
	return nil
}

type Doc struct {
	JSON []byte

	prompt      []composite.Message
	typedPrompt bool

	content      []composite.Content
	typedContent bool

	typedBytes int
}

var typedPlaceholder = []byte("null")

// SetPrompt handles set prompt.
func (d *Doc) SetPrompt(prompt []composite.Message) error {
	size, err := normalizeTyped(prompt)
	if err != nil {
		return fmt.Errorf("structure: canonical prompt: %w", err)
	}
	if !d.typedPrompt {
		if err := d.SetRaw("prompt", typedPlaceholder); err != nil {
			return err
		}
	}
	d.prompt, d.typedPrompt, d.typedBytes = prompt, true, size
	return nil
}

// Prompt handles prompt.
func (d *Doc) Prompt() (prompt []composite.Message, ok bool, err error) {
	if d.typedPrompt {
		return d.prompt, true, nil
	}
	raw := gjson.GetBytes(d.JSON, "prompt")
	if !raw.Exists() {
		return nil, false, nil
	}
	if err := json.Unmarshal([]byte(raw.Raw), &prompt); err != nil {
		return nil, true, fmt.Errorf("structure: canonical prompt: %w", err)
	}
	return prompt, true, nil
}

// TypedPrompt handles typed prompt.
func (d *Doc) TypedPrompt() ([]composite.Message, bool) {
	return d.prompt, d.typedPrompt
}

// SetContent handles set content.
func (d *Doc) SetContent(content []composite.Content) error {
	size, err := normalizeTyped(content)
	if err != nil {
		return fmt.Errorf("structure: canonical content: %w", err)
	}
	if !d.typedContent {
		if err := d.SetRaw("content", typedPlaceholder); err != nil {
			return err
		}
	}
	d.content, d.typedContent, d.typedBytes = content, true, size
	return nil
}

// Content handles content.
func (d *Doc) Content() (content []composite.Content, ok bool, err error) {
	if d.typedContent {
		return d.content, true, nil
	}
	raw := gjson.GetBytes(d.JSON, "content")
	if !raw.Exists() {
		return nil, false, nil
	}
	if err := json.Unmarshal([]byte(raw.Raw), &content); err != nil {
		return nil, true, fmt.Errorf("structure: canonical content: %w", err)
	}
	return content, true, nil
}

// V4Content handles v4content.
func V4Content(items []v4.LanguageModelContent) []composite.Content {
	out := make([]composite.Content, len(items))
	for i := range items {
		out[i].LanguageModelContent = items[i]
	}
	return out
}

// TypedContent handles typed content.
func (d *Doc) TypedContent() ([]composite.Content, bool) {
	return d.content, d.typedContent
}

// PromptBytes handles prompt bytes.
func (d *Doc) PromptBytes() int { return d.typedBytes }

func firstKey(path string) string {
	if path == "" || strings.ContainsAny(path[:1], "@[{#!|.") {
		return ""
	}
	end := strings.IndexAny(path, ".|#*?\\")
	if end < 0 {
		end = len(path)
	}
	return path[:end]
}

func (d *Doc) release(path string, replace bool) error {
	if !d.typedPrompt && !d.typedContent {
		return nil
	}
	key := firstKey(path)
	if d.typedPrompt && (key == "" || key == "prompt") {
		if replace && path == "prompt" {
			d.prompt, d.typedPrompt = nil, false
		} else if err := d.materialize("prompt", d.prompt); err != nil {
			return err
		} else {
			d.prompt, d.typedPrompt = nil, false
		}
	}
	if d.typedContent && (key == "" || key == "content") {
		if replace && path == "content" {
			d.content, d.typedContent = nil, false
		} else if err := d.materialize("content", d.content); err != nil {
			return err
		} else {
			d.content, d.typedContent = nil, false
		}
	}
	return nil
}

func (d *Doc) materialize(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("structure: canonical %s: %w", key, err)
	}
	out, err := sjson.SetRawBytes(d.JSON, key, raw)
	if err != nil {
		return fmt.Errorf("structure: set canonical %q: %w", key, err)
	}
	d.JSON = out
	return nil
}

// Get handles get.
func (d *Doc) Get(path string) gjson.Result {
	if err := d.release(path, false); err != nil {
		return gjson.Result{}
	}
	return gjson.GetBytes(d.JSON, path)
}

// SetRaw handles set raw.
func (d *Doc) SetRaw(path string, raw []byte) error {
	if err := d.release(path, true); err != nil {
		return err
	}
	body := d.JSON
	if len(body) == 0 {
		body = []byte("{}")
	}
	out, err := sjson.SetRawBytes(body, path, raw)
	if err != nil {
		return fmt.Errorf("structure: set canonical %q: %w", path, err)
	}
	d.JSON = out
	return nil
}

// Set handles set.
func (d *Doc) Set(path string, v any) error {
	if raw, ok, err := encodedValue(v); ok {
		if err != nil {
			return fmt.Errorf("structure: set canonical %q: %w", path, err)
		}
		return d.SetRaw(path, raw)
	}
	if err := d.release(path, true); err != nil {
		return err
	}
	body := d.JSON
	if len(body) == 0 {
		body = []byte("{}")
	}
	out, err := sjson.SetBytes(body, path, v)
	if err != nil {
		return fmt.Errorf("structure: set canonical %q: %w", path, err)
	}
	d.JSON = out
	return nil
}

// Delete handles delete.
func (d *Doc) Delete(path string) error {
	if err := d.release(path, true); err != nil {
		return err
	}
	if len(d.JSON) == 0 {
		return nil
	}
	out, err := sjson.DeleteBytes(d.JSON, path)
	if err != nil {
		return fmt.Errorf("structure: delete canonical %q: %w", path, err)
	}
	d.JSON = out
	return nil
}

type Warning struct {
	Type    string `json:"type"`
	Feature string `json:"feature,omitempty"`
	Details string `json:"details,omitempty"`
	Message string `json:"message,omitempty"`
}

type Call struct {
	Model string

	WriteModel bool

	ReasoningEfforts []string

	Streaming bool

	Endpoint string

	ClientCodec string

	ResponseID string

	Request *Wire

	CanonicalRequest []byte

	KeepMissingThoughtSignatures bool

	// ProjectGeminiThoughtSignature is set by the gateway for a client response.
	// It has no effect on upstream request encoders.
	ProjectGeminiThoughtSignature bool

	// InlineAssistantItems prevents openai_responses from collapsing assistant
	// items with an itemId into {"type":"item_reference"} when store is true or
	// omitted (used for gateway-managed expanded history and materialized
	// item_references whose IDs are not held by the target upstream).
	InlineAssistantItems bool
}

const FeatureThoughtSignaturePlaceholder = "thoughtSignature.placeholder"

type Exchange struct {
	Direction Direction
	Call      Call

	Canonical *Doc

	Wire *Wire

	Warnings []Warning
}

// Warn handles warn.
func (x *Exchange) Warn(w Warning) {
	x.Warnings = append(x.Warnings, w)
}

const FeatureDecodeTolerated = "decode.tolerated"

const (
	TolerateAsText              = "read_as_text"
	TolerateDropped             = "dropped"
	TolerateRoleAsUser          = "unknown_role_as_user"
	TolerateSchemaFieldsDropped = "schema_fields_dropped"
	TolerateDefaultValue        = "unknown_value_as_default"
	TolerateProviderTool        = "unknown_tool_as_provider_tool"
)

// Tolerate handles tolerate.
func (x *Exchange) Tolerate(path, how string) {
	x.Warn(Warning{Type: "compatibility", Feature: FeatureDecodeTolerated, Details: path, Message: how})
}

type Func func(x *Exchange) error

type Frame struct {
	Event string
	Data  []byte
}

type StreamDecodeOutput struct {
	Events []*composite.StreamEvent

	Finish map[string][]byte
}

// SetFinish handles set finish.
func (o *StreamDecodeOutput) SetFinish(path string, raw []byte) {
	if o.Finish == nil {
		o.Finish = map[string][]byte{}
	}
	o.Finish[path] = raw
}

// StreamDecoder defines the interface for stream decoder.
type StreamDecoder interface {
	DecodeFrame(f Frame, out *StreamDecodeOutput) error

	Close(out *StreamDecodeOutput) error
}

// ModelHasTrait handles model has trait.
func ModelHasTrait(id, model string) (bool, error) {
	idx, ok := rulesgen.TraitIndex[id]
	if !ok {
		return false, fmt.Errorf("structure: unknown model trait %q", id)
	}
	t := &rulesgen.Traits[idx]
	for _, e := range t.Exact {
		if model == e {
			return true, nil
		}
	}
	for _, p := range t.Prefixes {
		if strings.HasPrefix(model, p) {
			return true, nil
		}
	}
	for _, re := range t.Regex {
		if re.MatchString(model) {
			return true, nil
		}
	}
	return false, nil
}

type StreamDecoderFactory func(call Call) StreamDecoder

type StreamEncodeOutput struct {
	Frames []Frame

	FinishCarrier int
}

// StreamEncoder defines the interface for stream encoder.
type StreamEncoder interface {
	EncodeEvent(evt *composite.StreamEvent, out *StreamEncodeOutput) error

	Close(out *StreamEncodeOutput) error
}

// FinishWriter defines the interface for finish writer.
type FinishWriter interface {
	WriteFinish(evt *composite.StreamEvent, out *StreamEncodeOutput) error
}

// FinishSplitter defines the interface for finish splitter.
type FinishSplitter interface {
	SplitFinish(out *StreamEncodeOutput) error
}

type StreamEncoderFactory func(call Call) StreamEncoder

const CodeConversionUnsupported = "conversion_unsupported"

type UnsupportedError struct {
	Field string

	Reason string
}

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf("%s: field %s: %s", CodeConversionUnsupported, e.Field, e.Reason)
}

type Registry struct {
	funcs    map[string]Func
	decoders map[string]StreamDecoderFactory
	encoders map[string]StreamEncoderFactory

	outputReaders map[string]StreamOutputReader

	requestKeys map[string]RequestKeyNormalizer

	requestFinalizers map[string]Func
}

// NewRegistry constructs and initializes a registry.
func NewRegistry() *Registry {
	return &Registry{
		funcs:             map[string]Func{},
		decoders:          map[string]StreamDecoderFactory{},
		encoders:          map[string]StreamEncoderFactory{},
		outputReaders:     map[string]StreamOutputReader{},
		requestKeys:       map[string]RequestKeyNormalizer{},
		requestFinalizers: map[string]Func{},
	}
}

type RequestKeyNormalizer func(body []byte) []byte

// RequestKeys handles request keys.
func (r *Registry) RequestKeys(codecID string, f RequestKeyNormalizer) {
	if _, ok := r.requestKeys[codecID]; ok {
		panic("structure: duplicate request key normalizer for " + codecID)
	}
	r.requestKeys[codecID] = f
}

// LookupRequestKeys handles lookup request keys.
func (r *Registry) LookupRequestKeys(codecID string) (RequestKeyNormalizer, bool) {
	f, ok := r.requestKeys[codecID]
	return f, ok
}

// RequestFinalizer handles request finalizer.
func (r *Registry) RequestFinalizer(codecID string, f Func) {
	if _, ok := r.requestFinalizers[codecID]; ok {
		panic("structure: duplicate request finalizer for " + codecID)
	}
	r.requestFinalizers[codecID] = f
}

// LookupRequestFinalizer handles lookup request finalizer.
func (r *Registry) LookupRequestFinalizer(codecID string) (Func, bool) {
	f, ok := r.requestFinalizers[codecID]
	return f, ok
}

// Func handles func.
func (r *Registry) Func(name string, f Func) {
	r.mustBeNew(name)
	r.funcs[name] = f
}

// Decoder decodes r from wire format.
func (r *Registry) Decoder(name string, f StreamDecoderFactory) {
	r.mustBeNew(name)
	r.decoders[name] = f
}

// Encoder encodes r into wire format.
func (r *Registry) Encoder(name string, f StreamEncoderFactory) {
	r.mustBeNew(name)
	r.encoders[name] = f
}

func (r *Registry) mustBeNew(name string) {
	_, a := r.funcs[name]
	_, b := r.decoders[name]
	_, c := r.encoders[name]
	if a || b || c {
		panic("structure: duplicate registration of " + name)
	}
}

// LookupFunc handles lookup func.
func (r *Registry) LookupFunc(name string) (Func, bool) {
	f, ok := r.funcs[name]
	return f, ok
}

// LookupDecoder handles lookup decoder.
func (r *Registry) LookupDecoder(name string) (StreamDecoderFactory, bool) {
	f, ok := r.decoders[name]
	return f, ok
}

// LookupEncoder handles lookup encoder.
func (r *Registry) LookupEncoder(name string) (StreamEncoderFactory, bool) {
	f, ok := r.encoders[name]
	return f, ok
}

// Names handles names.
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.funcs)+len(r.decoders)+len(r.encoders))
	for n := range r.funcs {
		out = append(out, n)
	}
	for n := range r.decoders {
		out = append(out, n)
	}
	for n := range r.encoders {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
