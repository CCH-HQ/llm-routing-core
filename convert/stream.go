// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type finishRule struct {
	m    *rulesgen.Mapping
	rule *rulesgen.Rule

	wirePaths []string

	roots []string
}

func pathRoots(paths []string) []string {
	var roots []string
	for _, p := range paths {
		var name strings.Builder
		escaped := false
		for i := 0; i < len(p); i++ {
			c := p[i]
			if escaped {
				name.WriteByte(c)
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '.' {
				break
			}
			if strings.IndexByte("#*?|@!(){}[]=<>~,", c) >= 0 {
				return nil
			}
			name.WriteByte(c)
		}
		if name.Len() == 0 {
			return nil
		}
		if !slices.Contains(roots, name.String()) {
			roots = append(roots, name.String())
		}
	}
	return roots
}

func (r *finishRule) gatedOut(top []string) bool {
	if r.roots == nil {
		return false
	}
	for _, name := range r.roots {
		if slices.Contains(top, name) {
			return false
		}
	}
	return true
}

func (c *Codec) finishRules(dir structure.Direction, call structure.Call) ([]finishRule, error) {
	var out []finishRule
	for _, m := range c.stream {
		if !isFinishPath(m.Canonical) || !endpointAllowed(m, call.Endpoint) {
			continue
		}
		r, err := ruleFor(m, dir)
		if err != nil {
			return nil, err
		}
		if r.Kind == rulesgen.RuleKindStructure {
			continue
		}
		fr := finishRule{m: m, rule: r}
		collectWirePaths(r, &fr.wirePaths)
		fr.roots = pathRoots(fr.wirePaths)
		out = append(out, fr)
	}
	return out, nil
}

func isFinishPath(p rulesgen.Path) bool {
	for _, c := range p.Checks {
		if c.GJSON == "type" && c.Value == string(v4.LanguageModelStreamPartTypeFinish) {
			return true
		}
	}
	return false
}

func collectWirePaths(r *rulesgen.Rule, out *[]string) {
	if r == nil {
		return
	}
	if r.Wire != nil && (r.WireIn == "" || r.WireIn == rulesgen.RuleWireInBody) {
		*out = append(*out, r.Wire.GJSON)
	}
	collectExprWirePaths(r.Expr, out)
	for i := range r.Branches {
		collectCondWirePaths(&r.Branches[i].When, out)
		collectWirePaths(&r.Branches[i].Then, out)
	}
	collectWirePaths(r.Otherwise, out)
}

func collectExprWirePaths(e *rulesgen.Expr, out *[]string) {
	if e == nil {
		return
	}
	if e.Ref != nil && e.Ref.Side == rulesgen.OperandSideWire {
		*out = append(*out, e.Ref.Path.GJSON)
	}
	for i := range e.Args {
		collectExprWirePaths(&e.Args[i], out)
	}
}

func collectCondWirePaths(c *rulesgen.Condition, out *[]string) {
	if c.Ref != nil && c.Ref.Side == rulesgen.OperandSideWire {
		*out = append(*out, c.Ref.Path.GJSON)
	}
	for i := range c.All {
		collectCondWirePaths(&c.All[i], out)
	}
	for i := range c.Any {
		collectCondWirePaths(&c.Any[i], out)
	}
	if c.Not != nil {
		collectCondWirePaths(c.Not, out)
	}
}

type StreamDecoder struct {
	codec   *Codec
	call    structure.Call
	funcs   []structure.StreamDecoder
	rules   []finishRule
	acc     map[string][]byte
	fromFns map[string][]byte
	closed  bool
	changed bool

	// Precomputed bitmask index for <= 64 finish rules so Decode checks top-level
	// keys with zero slice allocations on every SSE chunk.
	useMask      bool
	alwaysMask   uint64
	rootRuleMask map[string]uint64

	// Reusable per-stream decode output scratch to avoid per-frame struct allocs.
	out structure.StreamDecodeOutput
}

// NewStreamDecoder constructs and initializes a stream decoder.
func (c *Codec) NewStreamDecoder(call structure.Call) (*StreamDecoder, error) {
	names, err := c.StructureFuncs(structure.DecodeUpstreamStream)
	if err != nil {
		return nil, err
	}
	d := &StreamDecoder{codec: c, call: call, acc: map[string][]byte{}, fromFns: map[string][]byte{}}
	for _, name := range names {
		f, ok := c.reg.LookupDecoder(name)
		if !ok {
			return nil, fmt.Errorf("convert: codec %s: stream decoder %s is not registered", c.gen.ID, name)
		}
		d.funcs = append(d.funcs, f(call))
	}
	if d.rules, err = c.finishRules(structure.DecodeUpstreamStream, call); err != nil {
		return nil, err
	}
	if len(d.rules) > 0 && len(d.rules) <= 64 {
		d.useMask = true
		d.rootRuleMask = make(map[string]uint64, len(d.rules))
		for i := range d.rules {
			bit := uint64(1) << uint(i)
			if d.rules[i].roots == nil {
				d.alwaysMask |= bit
				continue
			}
			for _, name := range d.rules[i].roots {
				d.rootRuleMask[name] |= bit
			}
		}
	}

	for _, r := range d.rules {
		if err := d.evalFinishRule(r, []byte("{}")); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func firstNonSpaceByte(b []byte) byte {
	for _, c := range b {
		switch c {
		case ' ', '\t', '\r', '\n':
			continue
		default:
			return c
		}
	}
	return 0
}

func (d *StreamDecoder) evalFinishRule(r finishRule, frame []byte) error {
	doc := &structure.Doc{JSON: []byte(`{"type":"finish"}`)}
	var warnings []structure.Warning
	a := &applier{dir: structure.DecodeUpstreamStream, call: d.call, canonical: doc, wire: newWire(frame, nil), warnings: &warnings, root: payloadType(d.codec.kind, structure.DecodeUpstreamStream)}
	if err := a.apply(r.m, r.rule); err != nil {
		return err
	}
	v := gjson.GetBytes(doc.JSON, r.m.Canonical.GJSON)
	if v.Exists() && v.Type != gjson.Null {
		d.acc[r.m.Canonical.GJSON] = []byte(v.Raw)
	} else {
		d.acc[r.m.Canonical.GJSON] = nil
	}
	return nil
}

// Decode handles decode.
func (d *StreamDecoder) Decode(f structure.Frame) ([]*composite.StreamEvent, error) {
	if d.closed {
		return nil, fmt.Errorf("convert: stream decoder used after close")
	}
	d.changed = false
	if len(d.rules) > 0 && firstNonSpaceByte(f.Data) == '{' && gjson.ValidBytes(f.Data) {
		root := gjson.Parse(jsonview.Of(f.Data))
		if root.IsObject() {
			if d.useMask {
				mask := d.alwaysMask
				root.ForEach(func(key, _ gjson.Result) bool {
					mask |= d.rootRuleMask[key.String()]
					return true
				})
				for m := mask; m != 0; m &= m - 1 {
					i := bits.TrailingZeros64(m)
					r := &d.rules[i]
					if !anyPathPresent(root, r.wirePaths) {
						continue
					}
					if err := d.evalFinishRule(*r, f.Data); err != nil {
						return nil, err
					}
					d.changed = true
				}
			} else {
				var top []string
				root.ForEach(func(key, _ gjson.Result) bool {
					top = append(top, key.String())
					return true
				})
				for i := range d.rules {
					r := &d.rules[i]
					if r.gatedOut(top) || !anyPathPresent(root, r.wirePaths) {
						continue
					}
					if err := d.evalFinishRule(*r, f.Data); err != nil {
						return nil, err
					}
					d.changed = true
				}
			}
		}
	}
	clear(d.out.Events)
	d.out.Events = d.out.Events[:0]
	if len(d.out.Finish) > 0 {
		clear(d.out.Finish)
	}
	for _, fn := range d.funcs {
		if err := fn.DecodeFrame(f, &d.out); err != nil {
			return nil, err
		}
	}
	return d.collect(&d.out)
}

func (d *StreamDecoder) collect(out *structure.StreamDecodeOutput) ([]*composite.StreamEvent, error) {
	for p, v := range out.Finish {
		d.fromFns[p] = v
		d.changed = true
	}
	if len(out.Events) == 0 {
		return nil, nil
	}
	events := make([]*composite.StreamEvent, 0, len(out.Events))
	for _, e := range out.Events {
		if e.Type == v4.LanguageModelStreamPartTypeFinish {
			var err error
			if e, err = applyFinishValues(e, d.acc, d.fromFns); err != nil {
				return nil, err
			}
		}
		events = append(events, e)
	}
	return events, nil
}

func anyPathPresent(root gjson.Result, paths []string) bool {
	for _, p := range paths {
		if present(root.Get(p), strings.Contains(p, "#")) {
			return true
		}
	}
	return false
}

func present(v gjson.Result, multi bool) bool {
	if !v.Exists() || v.Type == gjson.Null {
		return false
	}
	if !multi || !v.IsArray() {
		return true
	}
	found := false
	v.ForEach(func(_, item gjson.Result) bool {
		found = present(item, true)
		return !found
	})
	return found
}

// Close releases resources associated with the receiver.
func (d *StreamDecoder) Close() ([]*composite.StreamEvent, error) {
	if d.closed {
		return nil, nil
	}
	d.closed = true
	out := &structure.StreamDecodeOutput{}
	for _, fn := range d.funcs {
		if err := fn.Close(out); err != nil {
			return nil, err
		}
	}
	return d.collect(out)
}

func (d *StreamDecoder) FinishChanged() bool { return d.changed }

var bareFinishJSON = []byte(`{"type":"finish"}`)

// FinishSnapshot handles finish snapshot.
func (d *StreamDecoder) FinishSnapshot() (*composite.StreamEvent, bool, error) {
	changed := d.changed
	d.changed = false
	base := &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish}}
	evt, err := applyFinishValuesWithBase(bareFinishJSON, base, d.acc, d.fromFns)
	if err != nil {
		return nil, false, err
	}
	return evt, changed, nil
}

func hasAnyFinishValue(values []map[string][]byte) bool {
	for _, m := range values {
		for _, v := range m {
			if v != nil {
				return true
			}
		}
	}
	return false
}

func applyFinishValues(evt *composite.StreamEvent, values ...map[string][]byte) (*composite.StreamEvent, error) {
	return applyFinishValuesWithBase(nil, evt, values...)
}

func applyFinishValuesWithBase(baseJSON []byte, evt *composite.StreamEvent, values ...map[string][]byte) (*composite.StreamEvent, error) {
	if !hasAnyFinishValue(values) {
		cp := *evt
		return &cp, nil
	}
	var (
		raw []byte
		err error
	)
	if baseJSON != nil {
		raw = append([]byte(nil), baseJSON...)
	} else {
		raw, err = json.Marshal(evt)
		if err != nil {
			return nil, err
		}
	}
	doc := &structure.Doc{JSON: raw}
	for _, m := range values {
		for p, v := range m {
			if v == nil {
				continue
			}
			if err := doc.SetRaw(p, v); err != nil {
				return nil, err
			}
		}
	}
	out := &composite.StreamEvent{}
	if err := json.Unmarshal(doc.JSON, out); err != nil {
		return nil, fmt.Errorf("convert: finish part: %w", err)
	}

	out.WireReceivedAt = evt.WireReceivedAt
	out.RawEventType = evt.RawEventType
	out.RawData = evt.RawData
	out.UsageSemantics = evt.UsageSemantics
	out.UsageDelta = evt.UsageDelta
	out.Interrupted = evt.Interrupted
	return out, nil
}

type StreamEncoder struct {
	codec      *Codec
	call       structure.Call
	funcs      []structure.StreamEncoder
	rules      []finishRule
	closedRoot *fieldNode

	ended bool
}

const interruptedStreamMessage = "upstream stream ended before the response was complete"

func interruptedPart() *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{
		Type:  v4.LanguageModelStreamPartTypeError,
		Error: json.RawMessage(`{"message":"` + interruptedStreamMessage + `"}`),
	}}
}

// NewStreamEncoder constructs and initializes a stream encoder.
func (c *Codec) NewStreamEncoder(call structure.Call) (*StreamEncoder, error) {
	names, err := c.StructureFuncs(structure.EncodeClientStream)
	if err != nil {
		return nil, err
	}
	e := &StreamEncoder{
		codec:      c,
		call:       call,
		closedRoot: closedSchema(call.Endpoint, fieldsgen.FieldSurfaceStream),
	}
	for _, name := range names {
		f, ok := c.reg.LookupEncoder(name)
		if !ok {
			return nil, fmt.Errorf("convert: codec %s: stream encoder %s is not registered", c.gen.ID, name)
		}
		e.funcs = append(e.funcs, f(call))
	}
	if e.rules, err = c.finishRules(structure.EncodeClientStream, call); err != nil {
		return nil, err
	}
	return e, nil
}

// Encode handles encode.
func (e *StreamEncoder) Encode(evt *composite.StreamEvent) ([]structure.Frame, error) {
	if e.codec.kind == composite.KindLanguage {
		if e.ended {
			return nil, nil
		}
		switch evt.Type {
		case v4.LanguageModelStreamPartTypeFinish:
			if evt.Interrupted {
				evt = interruptedPart()
			}
			e.ended = true
		case v4.LanguageModelStreamPartTypeError:
			e.ended = true
		}
	}
	return e.encode(evt)
}

func (e *StreamEncoder) encode(evt *composite.StreamEvent) ([]structure.Frame, error) {
	out := &structure.StreamEncodeOutput{FinishCarrier: -1}
	for _, fn := range e.funcs {
		if err := fn.EncodeEvent(evt, out); err != nil {
			return nil, err
		}
	}
	if evt.Type == v4.LanguageModelStreamPartTypeFinish && out.FinishCarrier >= 0 {
		for _, fn := range e.funcs {
			if fw, ok := fn.(structure.FinishWriter); ok {
				if err := fw.WriteFinish(evt, out); err != nil {
					return nil, err
				}
			}
		}
		if out.FinishCarrier >= len(out.Frames) {
			return nil, fmt.Errorf("convert: finish carrier %d out of range", out.FinishCarrier)
		}
		raw, err := json.Marshal(evt)
		if err != nil {
			return nil, err
		}
		frame := &out.Frames[out.FinishCarrier]
		wire := newWire(frame.Data, nil)
		var warnings []structure.Warning
		a := &applier{dir: structure.EncodeClientStream, call: e.call, canonical: &structure.Doc{JSON: raw}, wire: wire, warnings: &warnings, root: payloadType(e.codec.kind, structure.EncodeClientStream)}
		for _, r := range e.rules {
			if err := a.apply(r.m, r.rule); err != nil {
				return nil, err
			}
		}
		frame.Data = wire.Body
		for _, fn := range e.funcs {
			if fs, ok := fn.(structure.FinishSplitter); ok {
				if err := fs.SplitFinish(out); err != nil {
					return nil, err
				}
			}
		}
	}

	closeFramesWithRoot(e.closedRoot, out.Frames)
	return out.Frames, nil
}

// Close releases resources associated with the receiver.
func (e *StreamEncoder) Close() ([]structure.Frame, error) {
	var frames []structure.Frame
	if e.codec.kind == composite.KindLanguage && !e.ended {
		e.ended = true
		var err error
		if frames, err = e.encode(interruptedPart()); err != nil {
			return nil, err
		}
	}
	out := &structure.StreamEncodeOutput{FinishCarrier: -1}
	for _, fn := range e.funcs {
		if err := fn.Close(out); err != nil {
			return nil, err
		}
	}
	closeFramesWithRoot(e.closedRoot, out.Frames)
	if frames == nil {
		return out.Frames, nil
	}
	return append(frames, out.Frames...), nil
}
