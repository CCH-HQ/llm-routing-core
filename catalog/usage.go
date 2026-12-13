// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type Facts map[catgen.RequestFeatureFeature]gjson.Result

// FactString handles fact string.
func FactString(s string) gjson.Result { return gjson.Parse(strconv.Quote(s)) }

// FactInt handles fact int.
func FactInt(n int64) gjson.Result { return gjson.Parse(strconv.FormatInt(n, 10)) }

// FactBool handles fact bool.
func FactBool(b bool) gjson.Result { return gjson.Parse(strconv.FormatBool(b)) }

// String handles string.
func (f Facts) String(feature catgen.RequestFeatureFeature) (string, bool) {
	v, ok := f[feature]
	if !ok || !v.Exists() {
		return "", false
	}
	return v.String(), true
}

// Int handles int.
func (f Facts) Int(feature catgen.RequestFeatureFeature) (int64, bool) {
	v, ok := f[feature]
	if !ok {
		return 0, false
	}
	r, ok := numberOf(v)
	if !ok || !r.IsInt() || !r.Num().IsInt64() {
		return 0, false
	}
	return r.Num().Int64(), true
}

func (f Facts) Bool(feature catgen.RequestFeatureFeature) bool {
	return Truthy(f[feature])
}

type BinaryMeasure struct {
	Bytes int64
	MIME  string

	Duration func() (millis int64, ok bool)
}

type UsageSources struct {
	Request Facts

	RequestMeasure map[catgen.RequestFeatureFeature]func() (int64, bool)
	Header         http.Header
	Binary         *BinaryMeasure
	Gateway        map[catgen.OperandGateway]int64

	Streaming bool

	ModelTrait func(trait string) bool
}

type Usage struct {
	Values        map[catgen.UsageTarget]int64
	BySizeQuality map[string]int64
}

// Get handles get.
func (u Usage) Get(target catgen.UsageTarget) (int64, bool) {
	v, ok := u.Values[target]
	return v, ok
}

func (u Usage) Empty() bool {
	for _, v := range u.Values {
		if v != 0 {
			return false
		}
	}
	for _, v := range u.BySizeQuality {
		if v != 0 {
			return false
		}
	}
	return true
}

func parseView(b []byte) gjson.Result {
	if len(b) == 0 {
		return gjson.Result{}
	}
	return gjson.Parse(jsonview.Of(b))
}

func newUsage() Usage {
	return Usage{Values: map[catgen.UsageTarget]int64{}, BySizeQuality: map[string]int64{}}
}

func UsageFree(ep *catgen.Endpoint) bool {
	return ep != nil && ep.Usage != nil && ep.Usage.Free
}

const ResourceContainer = "container"

// UsageResource handles usage resource.
func UsageResource(ep *catgen.Endpoint) string {
	if ep == nil || ep.Usage == nil {
		return ""
	}
	return ep.Usage.Resource
}

func UsageNotExtracted(ep *catgen.Endpoint) bool {
	return UsageFree(ep) || UsageResource(ep) != ""
}

func UsageBills(ep *catgen.Endpoint, target catgen.UsageTarget) (bills, ok bool) {
	if ep == nil || ep.Usage == nil {
		return false, false
	}
	for i := range ep.Usage.Fields {
		if ep.Usage.Fields[i].Target == target {
			return true, true
		}
	}
	return false, true
}

func UsageReadsResponseBody(ep *catgen.Endpoint) bool {
	if ep == nil || ep.Usage == nil || ep.Usage.Free {
		return false
	}
	rule := ep.Usage
	if rule.Roots.Body != nil || rule.Roots.Binary || rule.Roots.Gateway {
		return true
	}
	for i := range rule.Fields {
		f := &rule.Fields[i]
		if exprReadsResponseBody(&f.Expr) || conditionReadsResponseBody(f.When) {
			return true
		}
		for j := range f.Key {
			if operandReadsResponseBody(&f.Key[j]) {
				return true
			}
		}
	}
	return false
}

func exprReadsResponseBody(x *catgen.Expr) bool {
	if operandReadsResponseBody(x.Ref) {
		return true
	}
	for i := range x.Args {
		if exprReadsResponseBody(&x.Args[i]) {
			return true
		}
	}
	return false
}

func conditionReadsResponseBody(c *catgen.Condition) bool {
	if c == nil {
		return false
	}
	if operandReadsResponseBody(c.Ref) || conditionReadsResponseBody(c.Not) {
		return true
	}
	for i := range c.All {
		if conditionReadsResponseBody(&c.All[i]) {
			return true
		}
	}
	for i := range c.Any {
		if conditionReadsResponseBody(&c.Any[i]) {
			return true
		}
	}
	return false
}

func operandReadsResponseBody(o *catgen.Operand) bool {
	return o != nil && (o.Side == catgen.OperandSideWire || o.Side == catgen.OperandSideBinary || o.Side == catgen.OperandSideGateway)
}

// ErrUsageRule indicates usage rule.
var ErrUsageRule = errors.New("catalog: usage rule cannot be evaluated")

// EvaluateBody handles evaluate body.
func EvaluateBody(rule *catgen.UsageRule, body []byte, src UsageSources) (Usage, error) {
	out := newUsage()
	if rule == nil {
		return out, nil
	}
	var doc gjson.Result
	if gjson.ValidBytes(body) {
		doc = parseView(body)
	}
	root := gjson.Result{}
	if rule.Roots.Body != nil {
		root = Get(doc, *rule.Roots.Body)
		if root.Type == gjson.Null {
			root = gjson.Result{}
		}
	}
	if isAnthropicMessageSnapshot(rule) {
		root = normalizeAnthropicIterationUsage(root)
	}
	ev := evaluator{src: &src, doc: doc, root: root}
	for i := range rule.Fields {
		f := &rule.Fields[i]
		v, key, ok, err := ev.field(f)
		if err != nil {
			return Usage{}, err
		}
		if !ok {
			continue
		}
		if f.Target == catgen.UsageTargetImageOutputCountBySizeQuality {
			if _, seen := out.BySizeQuality[key]; !seen {
				out.BySizeQuality[key] = v
			}
			continue
		}
		if _, seen := out.Values[f.Target]; !seen {
			out.Values[f.Target] = v
		}
	}
	return out, nil
}

type StreamUsage struct {
	rule   *catgen.UsageRule
	src    UsageSources
	out    Usage
	events map[string]map[string]bool

	snapshot string
}

// NewStreamUsage constructs and initializes a stream usage.
func NewStreamUsage(rule *catgen.UsageRule, src UsageSources) *StreamUsage {
	return &StreamUsage{rule: rule, src: src, out: newUsage(), events: map[string]map[string]bool{}}
}

// AddFrame handles add frame.
func (s *StreamUsage) AddFrame(eventType, eventID string, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	return s.AddFrameString(eventType, eventID, jsonview.Of(data))
}

// AddFrameString handles add frame string.
func (s *StreamUsage) AddFrameString(eventType, eventID, data string) error {
	if s.rule == nil || len(s.rule.Roots.Stream) == 0 || !gjson.Valid(data) {
		return nil
	}
	doc := gjson.Parse(data)
	effective := strings.TrimSpace(eventType)
	if effective == "" && doc.IsObject() {
		effective = doc.Get("type").String()
	}
	root := gjson.Result{}
	for i := range s.rule.Roots.Stream {
		sr := &s.rule.Roots.Stream[i]
		if len(sr.EventTypes) > 0 && !containsValue(sr.EventTypes, effective) {
			continue
		}
		r := Get(doc, sr.Path)
		if r.Exists() && r.Type != gjson.Null {
			root = r
			break
		}
	}
	hasRoot := root.Exists()
	snapshot := s.rule.StreamSemantics == catgen.UsageRuleStreamSemanticsCumulativeSnapshot
	if hasRoot && snapshot {
		merged, err := s.mergeSnapshot(root, effective == "message_delta" && isAnthropicMessageSnapshot(s.rule))
		if err != nil {
			return err
		}
		root = merged
	}
	if effective == "message_delta" && isAnthropicMessageSnapshot(s.rule) {
		root = normalizeAnthropicIterationUsage(root)
	}
	ev := evaluator{src: &s.src, doc: doc, root: root}
	for i := range s.rule.Fields {
		f := &s.rule.Fields[i]
		// Preserve cumulative tokens on frames without usage, but count incremental
		// output and tool facts carried in the document (for example Gemini images).
		if !hasRoot && f.Merge != catgen.UsageFieldMergeSum && f.Merge != catgen.UsageFieldMergeDedupeByEventID {
			continue
		}
		if !hasRoot && !usesDocument(f.Expr) {
			continue
		}
		v, key, ok, err := ev.field(f)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if snapshot && f.Merge == "" {

			if f.Target == catgen.UsageTargetImageOutputCountBySizeQuality {
				s.out.BySizeQuality[key] = v
			} else {
				s.out.Values[f.Target] = v
			}
			continue
		}
		mode, err := s.mergeMode(f)
		if err != nil {
			return err
		}
		id := string(f.Target)
		if f.Target == catgen.UsageTargetImageOutputCountBySizeQuality {
			id += ":" + key
		}
		if mode == catgen.UsageFieldMergeDedupeByEventID {
			if eventID == "" {
				return fmt.Errorf("%w: field %s merges by event ID but the frame has none", ErrUsageRule, f.Target)
			}
			seen := s.events[id]
			if seen == nil {
				seen = map[string]bool{}
				s.events[id] = seen
			}
			if seen[eventID] {
				continue
			}
			seen[eventID] = true
		}
		if f.Target == catgen.UsageTargetImageOutputCountBySizeQuality {
			s.out.BySizeQuality[key] = merge(mode, s.out.BySizeQuality, key, v)
			continue
		}
		s.out.Values[f.Target] = mergeTarget(mode, s.out.Values, f.Target, v)
	}
	return nil
}

func usesDocument(expr catgen.Expr) bool {
	if expr.Ref != nil && expr.Ref.From == catgen.OperandFromDocument {
		return true
	}
	return slices.ContainsFunc(expr.Args, usesDocument)
}

// AnthropicIterationTotals returns eligible primary usage iterations. Cache
// fields absent from all eligible iterations leave their envelope values intact.
func AnthropicIterationTotals(iterations gjson.Result) (input, output, read, write int64, present, hasRead, hasWrite bool) {
	for _, iteration := range iterations.Array() {
		switch iteration.Get("type").String() {
		case "fallback_message":
			return 0, 0, 0, 0, false, false, false
		case "compaction", "message":
			present = true
			input += iteration.Get("input_tokens").Int()
			output += iteration.Get("output_tokens").Int()
			if value := iteration.Get("cache_read_input_tokens"); value.Type == gjson.Number {
				read += value.Int()
				hasRead = true
			}
			if value := iteration.Get("cache_creation_input_tokens"); value.Type == gjson.Number {
				write += value.Int()
				hasWrite = true
			}
		}
	}
	return
}

func normalizeAnthropicIterationUsage(root gjson.Result) gjson.Result {
	_, _, read, write, _, hasRead, hasWrite := AnthropicIterationTotals(root.Get("iterations"))
	if !hasRead && !hasWrite {
		return root
	}
	var usage map[string]json.RawMessage
	if err := json.Unmarshal([]byte(root.Raw), &usage); err != nil {
		return root
	}
	if hasRead {
		usage["cache_read_input_tokens"] = json.RawMessage(strconv.FormatInt(read, 10))
	}
	if hasWrite {
		usage["cache_creation_input_tokens"] = json.RawMessage(strconv.FormatInt(write, 10))
	}
	raw, err := json.Marshal(usage)
	if err != nil {
		return root
	}
	return gjson.ParseBytes(raw)
}

func isAnthropicMessageSnapshot(rule *catgen.UsageRule) bool {
	for _, root := range rule.Roots.Stream {
		if root.Path.GJSON == "message.usage" && slices.Contains(root.EventTypes, "message_start") {
			return true
		}
	}
	return false
}

// KeepAnthropicStartInput keeps observed input counters when a later message_delta
// uses zero placeholders. Nonzero updates still replace the starting values.
func KeepAnthropicStartInput(key string, next, previous gjson.Result) bool {
	switch key {
	case "input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens":
		return next.Type == gjson.Number && next.Num == 0 && previous.Num > 0
	default:
		return false
	}
}

func (s *StreamUsage) mergeSnapshot(root gjson.Result, reconcileInput bool) (gjson.Result, error) {
	if !root.IsObject() {
		s.snapshot = ""
		return root, nil
	}
	if s.snapshot == "" {

		s.snapshot = strings.Clone(root.Raw)
		return gjson.Parse(s.snapshot), nil
	}
	s.snapshot = mergeUsageObjectRaw(s.snapshot, root, reconcileInput)
	return gjson.Parse(s.snapshot), nil
}

func mergeObjectRaw(dst string, src gjson.Result) string {
	return mergeUsageObjectRaw(dst, src, false)
}

func mergeUsageObjectRaw(dst string, src gjson.Result, reconcileInput bool) string {
	var b strings.Builder
	b.Grow(len(dst) + len(src.Raw))
	writeMergedObject(&b, gjson.Parse(dst), src, reconcileInput)
	return b.String()
}

type rawMember struct {
	keyRaw string
	key    string
	val    gjson.Result
}

func objectMembers(obj gjson.Result, out []rawMember) []rawMember {
	obj.ForEach(func(k, v gjson.Result) bool {
		key := k.String()
		for i := range out {
			if out[i].key == key {
				out[i].val = v
				return true
			}
		}
		out = append(out, rawMember{keyRaw: k.Raw, key: key, val: v})
		return true
	})
	return out
}

func findMember(members []rawMember, key string) (gjson.Result, bool) {
	for i := range members {
		if members[i].key == key {
			return members[i].val, true
		}
	}
	return gjson.Result{}, false
}

func writeMergedObject(b *strings.Builder, dst, src gjson.Result, reconcileInput bool) {
	var dstBuf, srcBuf [16]rawMember
	dm := objectMembers(dst, dstBuf[:0])
	sm := objectMembers(src, srcBuf[:0])
	b.WriteByte('{')
	n := 0
	for _, d := range dm {
		if n > 0 {
			b.WriteByte(',')
		}
		n++
		b.WriteString(d.keyRaw)
		b.WriteByte(':')
		s, ok := findMember(sm, d.key)
		switch {
		case !ok || (reconcileInput && KeepAnthropicStartInput(d.key, s, d.val)):
			b.WriteString(d.val.Raw)
		case s.IsObject() && d.val.IsObject():
			writeMergedObject(b, d.val, s, false)
		default:
			b.WriteString(s.Raw)
		}
	}
	for _, s := range sm {
		if _, ok := findMember(dm, s.key); ok {
			continue
		}
		if n > 0 {
			b.WriteByte(',')
		}
		n++
		b.WriteString(s.keyRaw)
		b.WriteByte(':')
		b.WriteString(s.val.Raw)
	}
	b.WriteByte('}')
}

func (s *StreamUsage) mergeMode(f *catgen.UsageField) (catgen.UsageFieldMerge, error) {
	if f.Merge != "" {
		return f.Merge, nil
	}
	switch s.rule.StreamSemantics {
	case catgen.UsageRuleStreamSemanticsCumulativeSnapshot:

		return catgen.UsageFieldMergeMax, nil
	case catgen.UsageRuleStreamSemanticsFinalSummary:
		return catgen.UsageFieldMergePreferFinal, nil
	case catgen.UsageRuleStreamSemanticsIncrementalDelta:
		return catgen.UsageFieldMergeSum, nil
	}
	return "", fmt.Errorf("%w: field %s has no merge mode under stream semantics %q", ErrUsageRule, f.Target, s.rule.StreamSemantics)
}

func merge(mode catgen.UsageFieldMerge, m map[string]int64, key string, v int64) int64 {
	old, had := m[key]
	return mergeValue(mode, old, had, v)
}

func mergeTarget(mode catgen.UsageFieldMerge, m map[catgen.UsageTarget]int64, key catgen.UsageTarget, v int64) int64 {
	old, had := m[key]
	return mergeValue(mode, old, had, v)
}

func mergeValue(mode catgen.UsageFieldMerge, old int64, had bool, v int64) int64 {
	if !had {
		return v
	}
	switch mode {
	case catgen.UsageFieldMergeSum, catgen.UsageFieldMergeDedupeByEventID:
		return old + v
	case catgen.UsageFieldMergeMax:
		return max(old, v)
	case catgen.UsageFieldMergeLastNonzero:
		if v == 0 {
			return old
		}
		return v
	}
	return v
}

// Result handles result.
func (s *StreamUsage) Result() Usage { return s.out }

type evaluator struct {
	src  *UsageSources
	doc  gjson.Result
	root gjson.Result
}

func (e *evaluator) field(f *catgen.UsageField) (int64, string, bool, error) {
	if f.When != nil {
		ok, err := e.cond(f.When)
		if err != nil || !ok {
			return 0, "", false, err
		}
	}
	v, ok, err := e.intExpr(&f.Expr)
	if err != nil || !ok {
		return 0, "", false, err
	}
	key := ""
	if len(f.Key) > 0 {
		parts := make([]string, 0, len(f.Key))
		for i := range f.Key {
			var buf [1]gjson.Result
			m, err := e.operandInto(&f.Key[i], &buf)
			if err != nil {
				return 0, "", false, err
			}
			if len(m) == 0 || m[0].String() == "" {
				return 0, "", false, nil
			}
			parts = append(parts, m[0].String())
		}

		key = strings.Clone(strings.Join(parts, "_"))
	}
	return v, key, true, nil
}

func (e *evaluator) operandInto(o *catgen.Operand, buf *[1]gjson.Result) ([]gjson.Result, error) {
	if o.Side != catgen.OperandSideWire || multiDepth(o.Path.GJSON) != 0 {
		return e.operand(o)
	}
	base := e.root
	if o.From == catgen.OperandFromDocument {
		base = e.doc
	}
	if !base.Exists() {
		return nil, nil
	}
	r := Get(base, o.Path)
	if !r.Exists() {
		return nil, nil
	}
	buf[0] = r
	return buf[:1], nil
}

func (e *evaluator) operand(o *catgen.Operand) ([]gjson.Result, error) {
	switch o.Side {
	case catgen.OperandSideWire:
		base := e.root
		if o.From == catgen.OperandFromDocument {
			base = e.doc
		}
		if !base.Exists() {
			return nil, nil
		}
		return Matches(base, o.Path), nil
	case catgen.OperandSideRequest:
		v, ok := e.src.Request[o.Request]
		if ok && v.Exists() {
			return []gjson.Result{v}, nil
		}
		measure := e.src.RequestMeasure[o.Request]
		if measure == nil {
			return nil, nil
		}
		value, measured := measure()
		if !measured {
			return nil, nil
		}
		return []gjson.Result{FactInt(value)}, nil
	case catgen.OperandSideHeader:
		if e.src.Header == nil {
			return nil, nil
		}
		h := e.src.Header.Get(o.Header)
		if h == "" {
			return nil, nil
		}
		return []gjson.Result{FactString(h)}, nil
	case catgen.OperandSideBinary:
		b := e.src.Binary
		if b == nil {
			return nil, nil
		}
		switch o.Binary {
		case catgen.OperandBinaryBytes:
			return []gjson.Result{FactInt(b.Bytes)}, nil
		case catgen.OperandBinaryDurationMillis:
			if b.Duration == nil {
				return nil, nil
			}
			millis, ok := b.Duration()
			if !ok {
				return nil, nil
			}
			return []gjson.Result{FactInt(millis)}, nil
		case catgen.OperandBinaryMIME:
			if b.MIME == "" {
				return nil, nil
			}
			return []gjson.Result{FactString(b.MIME)}, nil
		}
	case catgen.OperandSideGateway:
		v, ok := e.src.Gateway[o.Gateway]
		if !ok {
			return nil, nil
		}
		return []gjson.Result{FactInt(v)}, nil
	}
	return nil, fmt.Errorf("%w: operand side %q", ErrUsageRule, o.Side)
}

func numberOf(r gjson.Result) (*big.Rat, bool) {
	var text string
	switch r.Type {
	case gjson.Number:
		text = r.Raw
	case gjson.String:
		text = strings.TrimSpace(r.Str)
	default:
		return nil, false
	}
	v, ok := new(big.Rat).SetString(text)
	return v, ok
}

func ratInt(r *big.Rat) (int64, bool) {
	if !r.IsInt() || !r.Num().IsInt64() {
		return 0, false
	}
	return r.Num().Int64(), true
}

func (e *evaluator) intExpr(x *catgen.Expr) (int64, bool, error) {
	switch x.Kind {
	case catgen.ExprKindConst:
		return x.Const, true, nil
	case catgen.ExprKindRef:
		var buf [1]gjson.Result
		m, err := e.operandInto(x.Ref, &buf)
		if err != nil {
			return 0, false, err
		}
		if len(m) > 0 {

			if m[0].Type == gjson.Number {
				if v, err := strconv.ParseInt(m[0].Raw, 10, 64); err == nil {
					return v, true, nil
				}
			}
			if r, ok := numberOf(m[0]); ok {
				v, ok := ratInt(r)
				return v, ok, nil
			}
		}
		if x.HasDefault {
			return x.Default, true, nil
		}
		return 0, false, nil
	case catgen.ExprKindOp:
		return e.op(x)
	}
	return 0, false, fmt.Errorf("%w: expression kind %q", ErrUsageRule, x.Kind)
}

func (e *evaluator) refRat(x *catgen.Expr) (*big.Rat, bool, error) {
	var buf [1]gjson.Result
	m, err := e.operandInto(x.Ref, &buf)
	if err != nil {
		return nil, false, err
	}
	if len(m) > 0 {
		if r, ok := numberOf(m[0]); ok {
			return r, true, nil
		}
	}
	if x.HasDefault {
		return new(big.Rat).SetInt64(x.Default), true, nil
	}
	return nil, false, nil
}

func (e *evaluator) op(x *catgen.Expr) (int64, bool, error) {
	switch x.Op {
	case catgen.ExprOpCoalesce:
		for i := range x.Args {
			v, ok, err := e.intExpr(&x.Args[i])
			if err != nil {
				return 0, false, err
			}
			if ok {
				return v, true, nil
			}
		}
		return 0, false, nil
	case catgen.ExprOpCount, catgen.ExprOpCountDistinct, catgen.ExprOpCountTier, catgen.ExprOpSum:
		return e.aggregate(x)
	case catgen.ExprOpMul:
		prod := big.NewRat(1, 1)
		for i := range x.Args {
			arg := &x.Args[i]
			var r *big.Rat
			if arg.Kind == catgen.ExprKindRef {
				v, ok, err := e.refRat(arg)
				if err != nil || !ok {
					return 0, false, err
				}
				r = v
			} else {
				v, ok, err := e.intExpr(arg)
				if err != nil || !ok {
					return 0, false, err
				}
				r = new(big.Rat).SetInt64(v)
			}
			prod.Mul(prod, r)
		}
		return roundRat(prod)
	}
	vals := make([]int64, len(x.Args))
	for i := range x.Args {
		v, ok, err := e.intExpr(&x.Args[i])
		if err != nil || !ok {
			return 0, false, err
		}
		vals[i] = v
	}
	if len(vals) == 0 {
		return 0, false, fmt.Errorf("%w: operator %q without arguments", ErrUsageRule, x.Op)
	}
	acc := vals[0]
	for _, v := range vals[1:] {
		switch x.Op {
		case catgen.ExprOpAdd:
			acc += v
		case catgen.ExprOpSub:
			acc -= v
		case catgen.ExprOpDiv:
			if v == 0 {
				return 0, false, nil
			}
			q := acc / v
			if (acc%v != 0) && ((acc < 0) != (v < 0)) {
				q--
			}
			acc = q
		case catgen.ExprOpMin:
			acc = min(acc, v)
		case catgen.ExprOpMax:
			acc = max(acc, v)
		default:
			return 0, false, fmt.Errorf("%w: operator %q", ErrUsageRule, x.Op)
		}
	}
	return acc, true, nil
}

func roundRat(r *big.Rat) (int64, bool, error) {
	num := new(big.Int).Set(r.Num())
	den := r.Denom()
	twice := new(big.Int).Mul(num, big.NewInt(2))
	twice.Add(twice, new(big.Int).Mul(den, big.NewInt(int64(sign(num)))))
	q := new(big.Int).Quo(twice, new(big.Int).Mul(den, big.NewInt(2)))
	if !q.IsInt64() {
		return 0, false, nil
	}
	return q.Int64(), true, nil
}

func sign(n *big.Int) int {
	if n.Sign() < 0 {
		return -1
	}
	return 1
}

func (e *evaluator) aggregate(x *catgen.Expr) (int64, bool, error) {
	if len(x.Args) != 1 || x.Args[0].Kind != catgen.ExprKindRef {
		return 0, false, fmt.Errorf("%w: %s takes one reference", ErrUsageRule, x.Op)
	}
	ref := x.Args[0].Ref
	m, err := e.operand(ref)
	if err != nil {
		return 0, false, err
	}
	switch x.Op {
	case catgen.ExprOpCount:
		if !ref.CountElements {
			return int64(len(m)), true, nil
		}
		var n int64
		for _, item := range m {
			n += item.Int()
		}
		return n, true, nil
	case catgen.ExprOpCountDistinct:
		seen := map[string]bool{}
		for _, item := range m {
			seen[item.String()] = true
		}
		return int64(len(seen)), true, nil
	case catgen.ExprOpCountTier:
		var n int64
		for _, item := range m {
			if tier, ok := Tier(x.Tier, item.String()); ok && slices.Contains(x.TierValues, tier) {
				n++
			}
		}
		return n, true, nil
	}
	var total int64
	found := false
	for _, item := range m {
		r, ok := numberOf(item)
		if !ok {
			continue
		}
		v, ok := ratInt(r)
		if !ok {
			continue
		}
		total += v
		found = true
	}
	return total, found, nil
}

func (e *evaluator) cond(c *catgen.Condition) (bool, error) {
	switch c.Kind {
	case catgen.ConditionKindAll:
		for i := range c.All {
			ok, err := e.cond(&c.All[i])
			if err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	case catgen.ConditionKindAny:
		for i := range c.Any {
			ok, err := e.cond(&c.Any[i])
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return false, nil
	case catgen.ConditionKindNot:
		ok, err := e.cond(c.Not)
		return !ok, err
	case catgen.ConditionKindStreaming:
		return e.src.Streaming == c.Streaming, nil
	case catgen.ConditionKindModelTrait:
		if e.src.ModelTrait == nil {
			return false, fmt.Errorf("%w: model_trait %q needs a trait matcher", ErrUsageRule, c.ModelTrait)
		}
		return e.src.ModelTrait(c.ModelTrait), nil
	case catgen.ConditionKindRef:
		var buf [1]gjson.Result
		m, err := e.operandInto(c.Ref, &buf)
		if err != nil {
			return false, err
		}
		return testRef(c, m)
	}
	return false, fmt.Errorf("%w: condition kind %q", ErrUsageRule, c.Kind)
}

func testRef(c *catgen.Condition, m []gjson.Result) (bool, error) {
	switch c.Op {
	case catgen.ConditionOpExists:
		return len(m) > 0, nil
	case catgen.ConditionOpAbsent:
		return len(m) == 0, nil
	case catgen.ConditionOpNonEmpty:
		for _, item := range m {
			if NonEmpty(item) {
				return true, nil
			}
		}
		return false, nil
	}
	var first gjson.Result
	if len(m) > 0 {
		first = m[0]
	}
	switch c.Op {
	case catgen.ConditionOpTruthy:
		return Truthy(first), nil
	case catgen.ConditionOpFalsy:
		return !Truthy(first), nil
	case catgen.ConditionOpEquals:
		return first.Exists() && scalarEquals(first, c.Value), nil
	case catgen.ConditionOpIn:
		if !first.Exists() {
			return false, nil
		}
		for _, v := range c.Values {
			if scalarEquals(first, v) {
				return true, nil
			}
		}
		return false, nil
	case catgen.ConditionOpTierIn:
		if !first.Exists() {
			return false, nil
		}
		tier, ok := Tier(c.Tier, first.String())
		if !ok {
			return false, nil
		}
		for _, v := range c.Values {
			if parseView(v).String() == tier {
				return true, nil
			}
		}
		return false, nil
	}
	return false, fmt.Errorf("%w: condition op %q", ErrUsageRule, c.Op)
}

func scalarEquals(got gjson.Result, literal []byte) bool {
	want := parseView(literal)
	switch want.Type {
	case gjson.String:
		return got.Type == gjson.String && got.Str == want.Str
	case gjson.Number:
		a, okA := numberOf(got)
		b, okB := numberOf(want)
		return okA && okB && got.Type == gjson.Number && a.Cmp(b) == 0
	case gjson.True, gjson.False, gjson.Null:
		return got.Type == want.Type
	}
	return false
}

var dimensionPattern = regexp.MustCompile(`^\s*(\d+)\s*[xX*×]\s*(\d+)\s*$`)

// Tier handles tier.
func Tier(tier catgen.ConditionTier, value string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(value))
	switch tier {
	case catgen.ConditionTierImageSize:
		var edge int64
		switch v {
		case "1k":
			edge = 1024
		case "2k":
			edge = 2048
		case "4k":
			edge = 4096
		case "8k":
			edge = 8192
		default:
			w, h, ok := dimensions(v)
			if !ok {
				return "", false
			}
			edge = max(w, h)
		}
		switch {
		case edge <= 512:
			return "512px", true
		case edge <= 1024:
			return "1024px", true
		case edge <= 2048:
			return "2048px", true
		case edge <= 4096:
			return "4096px", true
		}
		return "8192px", true
	case catgen.ConditionTierVideoResolution:
		var edge int64
		switch {
		case v == "2k":
			edge = 1440
		case v == "4k":
			edge = 2160
		case strings.HasSuffix(v, "p"):
			n, err := strconv.ParseInt(strings.TrimSuffix(v, "p"), 10, 64)
			if err != nil || n <= 0 {
				return "", false
			}
			edge = n
		default:
			w, h, ok := dimensions(v)
			if !ok {
				return "", false
			}
			edge = min(w, h)
		}
		switch {
		case edge <= 480:
			return "480p", true
		case edge <= 540:
			return "540p", true
		case edge <= 720:
			return "720p", true
		case edge <= 768:
			return "768p", true
		case edge <= 1080:
			return "1080p", true
		case edge <= 1440:
			return "2k", true
		}
		return "4k", true
	}
	return "", false
}

func dimensions(v string) (int64, int64, bool) {
	m := dimensionPattern.FindStringSubmatch(v)
	if m == nil {
		return 0, 0, false
	}
	w, err1 := strconv.ParseInt(m[1], 10, 64)
	h, err2 := strconv.ParseInt(m[2], 10, 64)
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}
