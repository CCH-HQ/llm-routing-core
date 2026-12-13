// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"

	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type applier struct {
	dir       structure.Direction
	call      structure.Call
	canonical *structure.Doc
	wire      *structure.Wire
	warnings  *[]structure.Warning
	pending   []string
	counter   int64

	root reflect.Type
}

func (a *applier) env() *Env {
	return &Env{Canonical: a.canonical.JSON, WireGet: a.wire.Get, Model: a.call.Model, Streaming: a.call.Streaming}
}

func ruleFor(m *rulesgen.Mapping, dir structure.Direction) (*rulesgen.Rule, error) {
	if !dir.UsesInverse() {
		return &m.Rule, nil
	}
	if m.Inverse != nil {
		return m.Inverse, nil
	}
	if m.Invertible {
		return &m.Rule, nil
	}
	return nil, fmt.Errorf("convert: mapping %s has neither inverse nor an invertible rule", m.Key)
}

func endpointAllowed(m *rulesgen.Mapping, endpoint string) bool {
	return len(m.Endpoints) == 0 || slices.Contains(m.Endpoints, endpoint)
}

func checksHold(doc []byte, checks []rulesgen.PathCheck) bool {
	for _, c := range checks {
		if gjson.GetBytes(doc, c.GJSON).String() != c.Value {
			return false
		}
	}
	return true
}

func (a *applier) applyMapping(m *rulesgen.Mapping) error {
	if !endpointAllowed(m, a.call.Endpoint) {
		return nil
	}
	if a.dir.ToWire() && !checksHold(a.canonical.JSON, m.Canonical.Checks) {
		return nil
	}
	r, err := ruleFor(m, a.dir)
	if err != nil {
		return err
	}
	return a.apply(m, r)
}

func (a *applier) apply(m *rulesgen.Mapping, r *rulesgen.Rule) error {
	switch r.Kind {
	case rulesgen.RuleKindStructure:
		if r.GoFunc == "" {
			return fmt.Errorf("convert: mapping %s: structure rule without goFunc", m.Key)
		}
		if !slices.Contains(a.pending, r.GoFunc) {
			a.pending = append(a.pending, r.GoFunc)
		}
		return nil
	case rulesgen.RuleKindConditional:
		for i := range r.Branches {
			ok, err := EvalCondition(a.env(), &r.Branches[i].When)
			if err != nil {
				return fmt.Errorf("convert: mapping %s: %w", m.Key, err)
			}
			if ok {
				return a.apply(m, &r.Branches[i].Then)
			}
		}
		if r.Otherwise != nil {
			return a.apply(m, r.Otherwise)
		}
		return nil
	case rulesgen.RuleKindDrop:
		if r.Warning != nil && a.dir.ToWire() && len(pathValues(a.canonical.JSON, m.Canonical)) > 0 {
			*a.warnings = append(*a.warnings, structure.Warning{Type: string(r.Warning.Type), Feature: r.Warning.Feature})
		}
		return nil
	case rulesgen.RuleKindRename:
		return a.copyValues(m, r, func(v gjson.Result) ([]byte, bool, error) { return []byte(v.Raw), true, nil })
	case rulesgen.RuleKindJSONString:
		return a.copyValues(m, r, a.jsonString)
	case rulesgen.RuleKindValueMap:
		return a.valueMap(m, r)
	case rulesgen.RuleKindConstant:
		return a.writeTarget(m, r, r.Value, -1)
	case rulesgen.RuleKindFormula:
		if r.Expr == nil {
			return fmt.Errorf("convert: mapping %s: formula without expression", m.Key)
		}
		v, ok, err := EvalExpr(a.env(), r.Expr)
		if err != nil {
			return fmt.Errorf("convert: mapping %s: %w", m.Key, err)
		}
		if !ok {
			return nil
		}
		return a.writeTarget(m, r, []byte(strconv.FormatInt(v, 10)), -1)
	case rulesgen.RuleKindTemplate:
		return a.template(m, r)
	case rulesgen.RuleKindGenerated:
		v, err := a.generate(r.Generator)
		if err != nil {
			return fmt.Errorf("convert: mapping %s: %w", m.Key, err)
		}
		return a.writeTarget(m, r, v, -1)
	}
	return fmt.Errorf("convert: mapping %s: unknown rule kind %q", m.Key, r.Kind)
}

func (a *applier) sourceValues(m *rulesgen.Mapping, r *rulesgen.Rule) ([]gjson.Result, error) {
	if a.dir.ToWire() {
		return pathValues(a.canonical.JSON, m.Canonical), nil
	}
	if r.Wire == nil {
		return nil, fmt.Errorf("convert: mapping %s: %s rule without wire path", m.Key, r.Kind)
	}
	return a.wireValues(r)
}

func (a *applier) wireValues(r *rulesgen.Rule) ([]gjson.Result, error) {
	switch r.WireIn {
	case "", rulesgen.RuleWireInBody:
		if len(a.wire.Body) == 0 && !a.wire.Dirty() {
			return nil, nil
		}
		return pathValuesGet(a.wire.Get, *r.Wire), nil
	case rulesgen.RuleWireInHeader:
		return stringValue(a.wire.Header.Get(r.Wire.Path))
	case rulesgen.RuleWireInQuery:
		return stringValue(a.wire.Query.Get(r.Wire.Path))
	case rulesgen.RuleWireInPath:
		return stringValue(a.wire.PathParams[r.Wire.Path])
	}
	return nil, fmt.Errorf("convert: unknown wire location %q", r.WireIn)
}

func stringValue(s string) ([]gjson.Result, error) {
	if s == "" {
		return nil, nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return []gjson.Result{gjson.ParseBytes(b)}, nil
}

func (a *applier) copyValues(m *rulesgen.Mapping, r *rulesgen.Rule, conv func(gjson.Result) ([]byte, bool, error)) error {
	vs, err := a.sourceValues(m, r)
	if err != nil {
		return err
	}
	if len(vs) == 0 {
		return nil
	}
	target := a.targetGJSON(m, r)
	canonicalArray := a.root != nil && wildcardDepth(m.Canonical.GJSON) == 0 && isArrayPath(a.root, m.Canonical.GJSON)
	if a.dir.ToWire() && canonicalArray && len(vs) == 1 && vs[0].IsArray() && wildcardDepth(target) == 1 {
		vs = vs[0].Array()
		if len(vs) == 0 {
			return nil
		}
	}
	if !a.dir.ToWire() && canonicalArray && r.Wire != nil && wildcardDepth(r.Wire.GJSON) > 0 {
		items := make([]json.RawMessage, 0, len(vs))
		for _, v := range vs {
			raw, ok, err := conv(v)
			if err != nil {
				return fmt.Errorf("convert: mapping %s: %w", m.Key, err)
			}
			if ok {
				items = append(items, raw)
			}
		}
		b, err := json.Marshal(items)
		if err != nil {
			return err
		}
		return a.writeTarget(m, r, b, -1)
	}
	if (len(vs) > 1 || a.dir.ToWire() && canonicalArray) && wildcardDepth(target) == 1 {
		for i, v := range vs {
			raw, ok, err := conv(v)
			if err != nil {
				return fmt.Errorf("convert: mapping %s: %w", m.Key, err)
			}
			if ok {
				if err := a.writeTarget(m, r, raw, i); err != nil {
					return err
				}
			}
		}
		return nil
	}
	raw, ok, err := conv(vs[0])
	if err != nil {
		return fmt.Errorf("convert: mapping %s: %w", m.Key, err)
	}
	if !ok {
		return nil
	}
	return a.writeTarget(m, r, raw, -1)
}

func (a *applier) jsonString(v gjson.Result) ([]byte, bool, error) {
	if a.dir.ToWire() {
		if v.Type == gjson.String {

			return []byte(v.Raw), true, nil
		}
		b, err := json.Marshal(v.Raw)
		return b, err == nil, err
	}
	if v.Type != gjson.String {
		return []byte(v.Raw), true, nil
	}
	if gjson.Valid(v.Str) {
		return []byte(v.Str), true, nil
	}

	return []byte(v.Raw), true, nil
}

func (a *applier) valueMap(m *rulesgen.Mapping, r *rulesgen.Rule) error {
	vs, err := a.sourceValues(m, r)
	if err != nil {
		return err
	}
	toWire := a.dir.ToWire()
	pick := func(p *rulesgen.ValuePair) []byte {
		if toWire {
			return p.Wire
		}
		return p.Canonical
	}
	match := func(p *rulesgen.ValuePair) []byte {
		if toWire {
			return p.Canonical
		}
		return p.Wire
	}
	if len(vs) == 0 {

		if !toWire && r.OtherwisePair != nil && len(r.OtherwisePair.Canonical) > 0 {
			return a.writeTarget(m, r, r.OtherwisePair.Canonical, -1)
		}
		return nil
	}
	v := vs[0]
	for i := range r.Pairs {
		if scalarEqual(v, gjson.ParseBytes(match(&r.Pairs[i]))) {
			return a.writeTarget(m, r, pick(&r.Pairs[i]), -1)
		}
	}
	if r.OtherwisePair != nil && len(pick(r.OtherwisePair)) > 0 {
		return a.writeTarget(m, r, pick(r.OtherwisePair), -1)
	}
	return nil
}

func (a *applier) template(m *rulesgen.Mapping, r *rulesgen.Rule) error {
	if a.dir.ToWire() {
		var sb strings.Builder
		for _, p := range r.TemplateParts {
			if p.Var == "" {
				sb.WriteString(p.Literal)
				continue
			}
			path, ok := r.Vars[p.Var]
			if !ok {
				return fmt.Errorf("convert: mapping %s: template variable %q has no path", m.Key, p.Var)
			}
			v, ok := first(pathValues(a.canonical.JSON, path))
			if !ok {
				return nil
			}
			sb.WriteString(v.String())
		}
		b, err := json.Marshal(sb.String())
		if err != nil {
			return err
		}
		return a.writeTarget(m, r, b, -1)
	}
	vs, err := a.sourceValues(m, r)
	if err != nil {
		return err
	}
	v, ok := first(vs)
	if !ok || v.Type != gjson.String {
		return nil
	}
	vars, ok := parseTemplate(r.TemplateParts, v.Str)
	if !ok {
		return nil
	}
	for name, val := range vars {
		path, ok := r.Vars[name]
		if !ok {
			return fmt.Errorf("convert: mapping %s: template variable %q has no path", m.Key, name)
		}
		b, err := json.Marshal(val)
		if err != nil {
			return err
		}
		if err := a.setCanonical(path, b, -1); err != nil {
			return err
		}
	}
	return nil
}

func parseTemplate(parts []rulesgen.TemplatePart, s string) (map[string]string, bool) {
	out := map[string]string{}
	rest := s
	for i, p := range parts {
		if p.Var == "" {
			if !strings.HasPrefix(rest, p.Literal) {
				return nil, false
			}
			rest = rest[len(p.Literal):]
			continue
		}
		if i+1 < len(parts) && parts[i+1].Var == "" {
			idx := strings.Index(rest, parts[i+1].Literal)
			if idx < 0 {
				return nil, false
			}
			out[p.Var] = rest[:idx]
			rest = rest[idx:]
			continue
		}
		out[p.Var] = rest
		rest = ""
	}
	return out, rest == ""
}

func (a *applier) generate(g rulesgen.RuleGenerator) ([]byte, error) {
	switch g {
	case rulesgen.RuleGeneratorUUID:
		return json.Marshal(uuid.NewString())
	case rulesgen.RuleGeneratorCallID:
		var b [12]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		return json.Marshal("call_" + hex.EncodeToString(b[:]))
	case rulesgen.RuleGeneratorTimestamp:
		return []byte(strconv.FormatInt(time.Now().Unix(), 10)), nil
	case rulesgen.RuleGeneratorCounter:
		v := a.counter
		a.counter++
		return []byte(strconv.FormatInt(v, 10)), nil
	}
	return nil, fmt.Errorf("unknown generator %q", g)
}

func (a *applier) targetGJSON(m *rulesgen.Mapping, r *rulesgen.Rule) string {
	if a.dir.ToWire() {
		if r.Wire == nil {
			return ""
		}
		return r.Wire.GJSON
	}
	return m.Canonical.GJSON
}

func (a *applier) writeTarget(m *rulesgen.Mapping, r *rulesgen.Rule, raw []byte, idx int) error {
	if a.dir.ToWire() {
		if r.Wire == nil {
			return fmt.Errorf("convert: mapping %s: %s rule without wire path", m.Key, r.Kind)
		}
		return a.setWire(r, raw, idx)
	}
	return a.setCanonical(m.Canonical, raw, idx)
}

func (a *applier) setWire(r *rulesgen.Rule, raw []byte, idx int) error {
	switch r.WireIn {
	case "", rulesgen.RuleWireInBody:
		for _, c := range r.Wire.Checks {
			cp, err := writablePath(c.GJSON, idx)
			if err != nil {
				return err
			}
			if err := a.wire.Set(cp, c.Value); err != nil {
				return err
			}
		}
		p, err := writablePath(r.Wire.GJSON, idx)
		if err != nil {
			return err
		}
		return a.wire.SetRaw(p, raw)
	case rulesgen.RuleWireInHeader:
		a.wire.Header.Set(r.Wire.Path, scalarString(raw))
		return nil
	case rulesgen.RuleWireInQuery:
		a.wire.Query.Set(r.Wire.Path, scalarString(raw))
		return nil
	case rulesgen.RuleWireInPath:
		a.wire.PathParams[r.Wire.Path] = scalarString(raw)
		return nil
	}
	return fmt.Errorf("convert: unknown wire location %q", r.WireIn)
}

func (a *applier) setCanonical(p rulesgen.Path, raw []byte, idx int) error {
	for _, c := range p.Checks {
		cp, err := writablePath(c.GJSON, idx)
		if err != nil {
			return err
		}
		if err := a.canonical.Set(cp, c.Value); err != nil {
			return err
		}
	}
	if a.root != nil {
		if err := checkCanonicalValue(a.root, p.GJSON, raw); err != nil {
			return err
		}
	}
	wp, err := writablePath(p.GJSON, idx)
	if err != nil {
		return err
	}
	return a.canonical.SetRaw(wp, raw)
}

func writablePath(gpath string, idx int) (string, error) {
	segs := pathSegments(gpath)
	used := false
	for i, s := range segs {
		switch {
		case s == "#":
			n := 0
			if !used && idx >= 0 {
				n = idx
			}
			used = true
			segs[i] = strconv.Itoa(n)
		case strings.HasPrefix(s, "#("):
			return "", fmt.Errorf("convert: cannot write through query segment in %q", gpath)
		}
	}
	return strings.Join(segs, "."), nil
}

func scalarString(raw []byte) string {
	r := gjson.ParseBytes(raw)
	if r.Type == gjson.String {
		return r.Str
	}
	return r.Raw
}
