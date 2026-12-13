// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// FactSource defines the interface for fact source.
type FactSource interface {
	RequestFact(f rulesgen.RequestFeatureFeature) (json.RawMessage, bool)

	Header(name string) (string, bool)

	Binary(b rulesgen.OperandBinary) (json.RawMessage, bool)

	Gateway(g rulesgen.OperandGateway) (int64, bool)
}

type Env struct {
	Canonical []byte

	Wire []byte

	WireGet func(path string) gjson.Result

	WireUsage []byte

	Model string

	Streaming bool

	Facts FactSource
}

func (env *Env) operandValues(op *rulesgen.Operand) []gjson.Result {
	switch op.Side {
	case rulesgen.OperandSideCanonical:
		return pathValues(env.Canonical, op.Path)
	case rulesgen.OperandSideWire:
		if op.From == rulesgen.OperandFromUsage && env.WireUsage != nil {
			return pathValues(env.WireUsage, op.Path)
		}
		if env.WireGet != nil {
			return pathValuesGet(env.WireGet, op.Path)
		}
		return pathValues(env.Wire, op.Path)
	case rulesgen.OperandSideRequest:
		if env.Facts == nil {
			return nil
		}
		raw, ok := env.Facts.RequestFact(op.Request)
		return rawValue(raw, ok)
	case rulesgen.OperandSideHeader:
		if env.Facts == nil {
			return nil
		}
		v, ok := env.Facts.Header(op.Header)
		if !ok {
			return nil
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil
		}
		return []gjson.Result{gjson.ParseBytes(b)}
	case rulesgen.OperandSideBinary:
		if env.Facts == nil {
			return nil
		}
		raw, ok := env.Facts.Binary(op.Binary)
		return rawValue(raw, ok)
	case rulesgen.OperandSideGateway:
		if env.Facts == nil {
			return nil
		}
		v, ok := env.Facts.Gateway(op.Gateway)
		if !ok {
			return nil
		}
		return []gjson.Result{gjson.Parse(strconv.FormatInt(v, 10))}
	}
	return nil
}

func rawValue(raw json.RawMessage, ok bool) []gjson.Result {
	if !ok || len(raw) == 0 {
		return nil
	}
	r := gjson.ParseBytes(raw)
	if r.Type == gjson.Null {
		return nil
	}
	return []gjson.Result{r}
}

func pathValues(doc []byte, p rulesgen.Path) []gjson.Result {
	if len(doc) == 0 {
		return nil
	}
	return pathValuesGet(func(path string) gjson.Result { return gjson.GetBytes(doc, path) }, p)
}

func pathValuesGet(get func(path string) gjson.Result, p rulesgen.Path) []gjson.Result {
	if p.GJSON == "" {
		return nil
	}
	for _, c := range p.Checks {
		if get(c.GJSON).String() != c.Value {
			return nil
		}
	}
	res := get(p.GJSON)
	return flatten(res, wildcardDepth(p.GJSON))
}

func flatten(r gjson.Result, depth int) []gjson.Result {
	if !r.Exists() || r.Type == gjson.Null {
		return nil
	}
	if depth == 0 {
		return []gjson.Result{r}
	}
	if !r.IsArray() {
		return nil
	}
	var out []gjson.Result
	for _, e := range r.Array() {
		out = append(out, flatten(e, depth-1)...)
	}
	return out
}

func pathSegments(path string) []string {
	var segs []string
	depth, inQuote, start := 0, false, 0
	for i := 0; i < len(path); i++ {
		c := path[i]
		switch {
		case c == '\\':
			i++
		case inQuote:
			if c == '"' {
				inQuote = false
			}
		case c == '"':
			inQuote = true
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == '.' && depth == 0:
			segs = append(segs, path[start:i])
			start = i + 1
		}
	}
	return append(segs, path[start:])
}

func wildcardDepth(path string) int {
	segs := pathSegments(path)
	n := 0
	for i, s := range segs {
		if !strings.HasPrefix(s, "#") {
			continue
		}
		if s == "#" && i == len(segs)-1 {
			continue
		}
		n++
	}
	return n
}

func first(vs []gjson.Result) (gjson.Result, bool) {
	if len(vs) == 0 {
		return gjson.Result{}, false
	}
	return vs[0], true
}

// EvalCondition handles eval condition.
func EvalCondition(env *Env, c *rulesgen.Condition) (bool, error) {
	switch c.Kind {
	case rulesgen.ConditionKindAll:
		for i := range c.All {
			ok, err := EvalCondition(env, &c.All[i])
			if err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	case rulesgen.ConditionKindAny:
		for i := range c.Any {
			ok, err := EvalCondition(env, &c.Any[i])
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return false, nil
	case rulesgen.ConditionKindNot:
		if c.Not == nil {
			return false, fmt.Errorf("convert: not condition without operand")
		}
		ok, err := EvalCondition(env, c.Not)
		return !ok, err
	case rulesgen.ConditionKindModelTrait:
		return ModelHasTrait(c.ModelTrait, env.Model)
	case rulesgen.ConditionKindStreaming:
		return env.Streaming == c.Streaming, nil
	case rulesgen.ConditionKindRef:
		if c.Ref == nil {
			return false, fmt.Errorf("convert: ref condition without operand")
		}
		return evalRefCondition(env, c)
	}
	return false, fmt.Errorf("convert: unknown condition kind %q", c.Kind)
}

func evalRefCondition(env *Env, c *rulesgen.Condition) (bool, error) {
	vs := env.operandValues(c.Ref)
	switch c.Op {
	case rulesgen.ConditionOpExists:
		return len(vs) > 0, nil
	case rulesgen.ConditionOpAbsent:
		return len(vs) == 0, nil
	case rulesgen.ConditionOpNonEmpty:
		for _, v := range vs {
			if nonEmpty(v) {
				return true, nil
			}
		}
		return false, nil
	case rulesgen.ConditionOpEquals:
		v, ok := first(vs)
		return ok && scalarEqual(v, gjson.ParseBytes(c.Value)), nil
	case rulesgen.ConditionOpIn:
		v, ok := first(vs)
		if !ok {
			return false, nil
		}
		for _, want := range c.Values {
			if scalarEqual(v, gjson.ParseBytes(want)) {
				return true, nil
			}
		}
		return false, nil
	case rulesgen.ConditionOpTruthy:
		v, ok := first(vs)
		return ok && truthy(v), nil
	case rulesgen.ConditionOpFalsy:
		v, ok := first(vs)
		return !ok || !truthy(v), nil
	case rulesgen.ConditionOpTierIn:
		v, ok := first(vs)
		if !ok {
			return false, nil
		}
		tier, ok := Tier(c.Tier, v.String())
		if !ok {
			return false, nil
		}
		for _, want := range c.Values {
			if gjson.ParseBytes(want).String() == tier {
				return true, nil
			}
		}
		return false, nil
	}
	return false, fmt.Errorf("convert: unknown condition op %q", c.Op)
}

func nonEmpty(v gjson.Result) bool {
	switch {
	case v.IsArray():
		return len(v.Array()) > 0
	case v.IsObject():
		return len(v.Map()) > 0
	case v.Type == gjson.String:
		return v.Str != ""
	}
	return v.Exists() && v.Type != gjson.Null
}

func truthy(v gjson.Result) bool {
	switch v.Type {
	case gjson.False, gjson.Null:
		return false
	case gjson.Number:
		return v.Num != 0
	case gjson.String:
		return v.Str != ""
	}
	return v.Exists()
}

func scalarEqual(a, b gjson.Result) bool {
	if a.Type != b.Type {
		return false
	}
	switch a.Type {
	case gjson.Number:
		x, okx := new(big.Rat).SetString(a.Raw)
		y, oky := new(big.Rat).SetString(b.Raw)
		if okx && oky {
			return x.Cmp(y) == 0
		}
		return a.Num == b.Num
	case gjson.String:
		return a.Str == b.Str
	case gjson.True, gjson.False, gjson.Null:
		return true
	}
	return bytes.Equal([]byte(a.Raw), []byte(b.Raw))
}

// ModelHasTrait handles model has trait.
func ModelHasTrait(id, model string) (bool, error) {
	return structure.ModelHasTrait(id, model)
}

// Tier handles tier.
func Tier(tier rulesgen.ConditionTier, s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch tier {
	case rulesgen.ConditionTierImageSize:
		long, ok := imageLongEdge(s)
		if !ok {
			return "", false
		}
		switch {
		case long <= 512:
			return "512px", true
		case long <= 1024:
			return "1024px", true
		case long <= 2048:
			return "2048px", true
		case long <= 4096:
			return "4096px", true
		}
		return "8192px", true
	case rulesgen.ConditionTierVideoResolution:
		short, ok := videoShortEdge(s)
		if !ok {
			return "", false
		}
		switch {
		case short <= 480:
			return "480p", true
		case short <= 540:
			return "540p", true
		case short <= 720:
			return "720p", true
		case short <= 768:
			return "768p", true
		case short <= 1080:
			return "1080p", true
		case short <= 1440:
			return "2k", true
		}
		return "4k", true
	}
	return "", false
}

func parseDims(s string) (int64, int64, bool) {
	sep := strings.IndexAny(s, "x*×")
	if sep <= 0 {
		return 0, 0, false
	}
	w, err1 := strconv.ParseInt(strings.TrimSpace(s[:sep]), 10, 64)
	rest := s[sep:]
	_, size := firstRune(rest)
	h, err2 := strconv.ParseInt(strings.TrimSpace(rest[size:]), 10, 64)
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func firstRune(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}

func imageLongEdge(s string) (int64, bool) {
	switch s {
	case "1k":
		return 1024, true
	case "2k":
		return 2048, true
	case "4k":
		return 4096, true
	case "8k":
		return 8192, true
	}
	w, h, ok := parseDims(s)
	if !ok {
		return 0, false
	}
	return max(w, h), true
}

func videoShortEdge(s string) (int64, bool) {
	switch s {
	case "2k":
		return 1440, true
	case "4k":
		return 2160, true
	}
	if strings.HasSuffix(s, "p") {
		n, err := strconv.ParseInt(strings.TrimSuffix(s, "p"), 10, 64)
		if err != nil || n <= 0 {
			return 0, false
		}
		return n, true
	}
	w, h, ok := parseDims(s)
	if !ok {
		return 0, false
	}
	return min(w, h), true
}

type number struct {
	rat *big.Rat
}

func (n number) integer() (int64, bool) {
	if !n.rat.IsInt() || !n.rat.Num().IsInt64() {
		return 0, false
	}
	return n.rat.Num().Int64(), true
}

func intNumber(v int64) number { return number{rat: new(big.Rat).SetInt64(v)} }

func toNumber(v gjson.Result, fromHeader bool) (number, bool) {
	raw := v.Raw
	switch v.Type {
	case gjson.Number:
	case gjson.String:
		if !fromHeader {
			return number{}, false
		}
		raw = strings.TrimSpace(v.Str)
	default:
		return number{}, false
	}
	r, ok := new(big.Rat).SetString(raw)
	if !ok {
		return number{}, false
	}
	return number{rat: r}, true
}

// EvalExpr handles eval expr.
func EvalExpr(env *Env, e *rulesgen.Expr) (int64, bool, error) {
	n, ok, err := evalNumber(env, e, false)
	if err != nil || !ok {
		return 0, false, err
	}
	v, ok := n.integer()
	return v, ok, nil
}

func evalNumber(env *Env, e *rulesgen.Expr, inMul bool) (number, bool, error) {
	switch e.Kind {
	case rulesgen.ExprKindConst:
		return intNumber(e.Const), true, nil
	case rulesgen.ExprKindRef:
		if e.Ref == nil {
			return number{}, false, fmt.Errorf("convert: ref expression without operand")
		}
		v, ok := first(env.operandValues(e.Ref))
		if ok {
			n, ok := toNumber(v, e.Ref.Side == rulesgen.OperandSideHeader)
			if ok && (inMul || n.rat.IsInt()) {
				return n, true, nil
			}
		}
		if e.HasDefault {
			return intNumber(e.Default), true, nil
		}
		return number{}, false, nil
	case rulesgen.ExprKindOp:
		return evalOp(env, e)
	}
	return number{}, false, fmt.Errorf("convert: unknown expression kind %q", e.Kind)
}

func evalOp(env *Env, e *rulesgen.Expr) (number, bool, error) {
	switch e.Op {
	case rulesgen.ExprOpCount, rulesgen.ExprOpCountDistinct:
		return evalCount(env, e)
	case rulesgen.ExprOpSum:
		return evalSum(env, e)
	case rulesgen.ExprOpCoalesce:
		for i := range e.Args {
			n, ok, err := evalNumber(env, &e.Args[i], false)
			if err != nil {
				return number{}, false, err
			}
			if ok {
				return n, true, nil
			}
		}
		return number{}, false, nil
	}
	inMul := e.Op == rulesgen.ExprOpMul
	args := make([]number, 0, len(e.Args))
	for i := range e.Args {
		n, ok, err := evalNumber(env, &e.Args[i], inMul)
		if err != nil || !ok {
			return number{}, false, err
		}
		args = append(args, n)
	}
	if len(args) == 0 {
		return number{}, false, fmt.Errorf("convert: %s without operands", e.Op)
	}
	acc := new(big.Rat).Set(args[0].rat)
	switch e.Op {
	case rulesgen.ExprOpAdd:
		for _, a := range args[1:] {
			acc.Add(acc, a.rat)
		}
	case rulesgen.ExprOpSub:
		for _, a := range args[1:] {
			acc.Sub(acc, a.rat)
		}
	case rulesgen.ExprOpMul:
		for _, a := range args[1:] {
			acc.Mul(acc, a.rat)
		}
		return number{rat: roundHalfAway(acc)}, true, nil
	case rulesgen.ExprOpDiv:
		for _, a := range args[1:] {
			if a.rat.Sign() == 0 {
				return number{}, false, nil
			}
			acc.Quo(acc, a.rat)
			acc = floorRat(acc)
		}
	case rulesgen.ExprOpMin:
		for _, a := range args[1:] {
			if a.rat.Cmp(acc) < 0 {
				acc.Set(a.rat)
			}
		}
	case rulesgen.ExprOpMax:
		for _, a := range args[1:] {
			if a.rat.Cmp(acc) > 0 {
				acc.Set(a.rat)
			}
		}
	default:
		return number{}, false, fmt.Errorf("convert: unknown expression op %q", e.Op)
	}
	return number{rat: acc}, true, nil
}

func evalCount(env *Env, e *rulesgen.Expr) (number, bool, error) {
	var total int64
	distinct := map[string]struct{}{}
	for i := range e.Args {
		a := &e.Args[i]
		if a.Kind != rulesgen.ExprKindRef || a.Ref == nil {
			return number{}, false, fmt.Errorf("convert: %s operand must be a reference", e.Op)
		}
		if a.Ref.CountElements {
			for _, v := range lengthValues(env, a.Ref) {
				total += v
			}
			continue
		}
		vs := env.operandValues(a.Ref)
		if e.Op == rulesgen.ExprOpCountDistinct {
			for _, v := range vs {
				distinct[v.Raw] = struct{}{}
			}
			continue
		}
		total += int64(len(vs))
	}
	if e.Op == rulesgen.ExprOpCountDistinct {
		total = int64(len(distinct))
	}
	return intNumber(total), true, nil
}

func lengthValues(env *Env, op *rulesgen.Operand) []int64 {
	var out []int64
	var walk func(r gjson.Result)
	walk = func(r gjson.Result) {
		switch {
		case r.IsArray():
			for _, e := range r.Array() {
				walk(e)
			}
		case r.Type == gjson.Number:
			out = append(out, r.Int())
		}
	}
	for _, v := range env.operandValues(op) {
		walk(v)
	}
	return out
}

func evalSum(env *Env, e *rulesgen.Expr) (number, bool, error) {
	acc := new(big.Rat)
	found := false
	for i := range e.Args {
		a := &e.Args[i]
		if a.Kind != rulesgen.ExprKindRef {
			n, ok, err := evalNumber(env, a, false)
			if err != nil {
				return number{}, false, err
			}
			if ok {
				acc.Add(acc, n.rat)
				found = true
			}
			continue
		}
		if a.Ref == nil {
			return number{}, false, fmt.Errorf("convert: sum reference without operand")
		}
		matched := false
		for _, v := range env.operandValues(a.Ref) {
			n, ok := toNumber(v, a.Ref.Side == rulesgen.OperandSideHeader)
			if !ok || !n.rat.IsInt() {
				continue
			}
			acc.Add(acc, n.rat)
			matched = true
		}
		if !matched && a.HasDefault {
			acc.Add(acc, new(big.Rat).SetInt64(a.Default))
			matched = true
		}
		found = found || matched
	}
	if !found {
		return number{}, false, nil
	}
	return number{rat: acc}, true, nil
}

func floorRat(r *big.Rat) *big.Rat {
	return new(big.Rat).SetInt(new(big.Int).Div(r.Num(), r.Denom()))
}

func roundHalfAway(r *big.Rat) *big.Rat {
	if r.IsInt() {
		return new(big.Rat).Set(r)
	}
	abs := new(big.Rat).Abs(r)
	abs.Add(abs, big.NewRat(1, 2))
	out := floorRat(abs)
	if r.Sign() < 0 {
		out.Neg(out)
	}
	return out
}
