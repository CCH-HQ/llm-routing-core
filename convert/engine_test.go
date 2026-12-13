// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"errors"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func mustMapping(t *testing.T, key string) *rulesgen.Mapping {
	t.Helper()
	idx, ok := rulesgen.MappingIndex[key]
	if !ok {
		t.Fatalf("mapping %s not generated", key)
	}
	return &rulesgen.Mappings[idx]
}

func applyOne(t *testing.T, dir structure.Direction, model, key string, canonical, wire string) (*structure.Doc, *structure.Wire, []structure.Warning) {
	t.Helper()
	doc := &structure.Doc{JSON: []byte(canonical)}
	w := newWire([]byte(wire), nil)
	var warnings []structure.Warning
	a := &applier{dir: dir, call: structure.Call{Model: model}, canonical: doc, wire: w, warnings: &warnings}
	if err := a.applyMapping(mustMapping(t, key)); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	return doc, w, warnings
}

func TestConditionalSamplingDropForReasoningModels(t *testing.T) {
	_, w, warnings := applyOne(t, structure.EncodeUpstreamRequest, "gpt-4o", "openai_chat.request.temperature", `{"temperature":0.3}`, `{}`)
	if got := gjson.GetBytes(w.Body, "temperature").Raw; got != "0.3" {
		t.Fatalf("gpt-4o temperature = %q, body %s", got, w.Body)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings %v", warnings)
	}
	_, w, warnings = applyOne(t, structure.EncodeUpstreamRequest, "o3", "openai_chat.request.temperature", `{"temperature":0.3}`, `{}`)
	if gjson.GetBytes(w.Body, "temperature").Exists() {
		t.Fatalf("o3 must drop temperature: %s", w.Body)
	}
	if len(warnings) != 1 || warnings[0].Type != "unsupported" || warnings[0].Feature != "temperature" {
		t.Fatalf("warnings = %+v", warnings)
	}

	doc, _, _ := applyOne(t, structure.DecodeClientRequest, "o3", "openai_chat.request.temperature", `{}`, `{"temperature":1}`)
	if got := gjson.GetBytes(doc.JSON, "temperature").Raw; got != "1" {
		t.Fatalf("decoded temperature = %q", got)
	}
}

func TestUsageFormulaAndFinishReasonValueMap(t *testing.T) {
	wire := `{"choices":[{"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":30}}}`
	doc, _, _ := applyOne(t, structure.DecodeUpstreamResponse, "", "openai_chat.response.usage.inputTokens.noCache", `{}`, wire)
	if got := gjson.GetBytes(doc.JSON, "usage.inputTokens.noCache").Int(); got != 70 {
		t.Fatalf("noCache = %d, doc %s", got, doc.JSON)
	}
	doc, _, _ = applyOne(t, structure.DecodeUpstreamResponse, "", "openai_chat.response.finishReason.unified", `{}`, wire)
	if got := gjson.GetBytes(doc.JSON, "finishReason.unified").String(); got != "tool-calls" {
		t.Fatalf("unified = %q", got)
	}

	doc, _, _ = applyOne(t, structure.DecodeUpstreamResponse, "", "openai_chat.response.finishReason.unified", `{}`, `{"choices":[{}]}`)
	if got := gjson.GetBytes(doc.JSON, "finishReason.unified").String(); got != "other" {
		t.Fatalf("missing finish reason = %q", got)
	}

	_, w, _ := applyOne(t, structure.EncodeClientResponse, "", "openai_chat.response.finishReason.unified", `{"finishReason":{"unified":"other"}}`, `{}`)
	if got := gjson.GetBytes(w.Body, "choices.0.finish_reason").String(); got != "stop" {
		t.Fatalf("encoded finish_reason = %q, body %s", got, w.Body)
	}
}

func TestEvalExprSemantics(t *testing.T) {
	ref := func(path string, def bool) rulesgen.Expr {
		return rulesgen.Expr{Kind: rulesgen.ExprKindRef, Ref: &rulesgen.Operand{Side: rulesgen.OperandSideWire, Path: rulesgen.Path{GJSON: path}}, HasDefault: def}
	}
	op := func(o rulesgen.ExprOp, args ...rulesgen.Expr) *rulesgen.Expr {
		return &rulesgen.Expr{Kind: rulesgen.ExprKindOp, Op: o, Args: args}
	}
	env := &Env{Wire: []byte(`{"duration":3.25,"a":7,"b":2,"z":0,"items":[{"n":4},{"n":5},{}],"c":[{"q":[1,2]},{"q":[3]}],"s":[{"id":"x"},{"id":"y"},{"id":"x"}]}`)}
	cases := []struct {
		name string
		e    *rulesgen.Expr
		want int64
		ok   bool
	}{
		{"mul decimal rounds", op(rulesgen.ExprOpMul, ref("duration", false), rulesgen.Expr{Kind: rulesgen.ExprKindConst, Const: 1000}), 3250, true},
		{"decimal outside mul is missing", op(rulesgen.ExprOpAdd, ref("duration", false)), 0, false},
		{"div floors", op(rulesgen.ExprOpDiv, ref("a", false), ref("b", false)), 3, true},
		{"div by zero is missing", op(rulesgen.ExprOpDiv, ref("a", false), ref("z", false)), 0, false},
		{"missing ref without default", op(rulesgen.ExprOpAdd, ref("a", false), ref("nope", false)), 0, false},
		{"missing ref with default", op(rulesgen.ExprOpAdd, ref("a", false), ref("nope", true)), 7, true},
		{"coalesce", op(rulesgen.ExprOpCoalesce, ref("nope", false), ref("b", false)), 2, true},
		{"sum over matches", op(rulesgen.ExprOpSum, ref("items.#.n", false)), 9, true},
		{"sum without matches", op(rulesgen.ExprOpSum, ref("items.#.m", false)), 0, false},
		{"count matches", op(rulesgen.ExprOpCount, ref("items.#.n", false)), 2, true},
		{"count elements", op(rulesgen.ExprOpCount, rulesgen.Expr{Kind: rulesgen.ExprKindRef, Ref: &rulesgen.Operand{Side: rulesgen.OperandSideWire, Path: rulesgen.Path{GJSON: "c.#.q.#"}, CountElements: true}}), 3, true},
		{"count distinct", op(rulesgen.ExprOpCountDistinct, ref("s.#.id", false)), 2, true},
	}
	for _, c := range cases {
		got, ok, err := EvalExpr(env, c.e)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if ok != c.ok || (ok && got != c.want) {
			t.Fatalf("%s: got %d,%v want %d,%v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestTier(t *testing.T) {
	cases := []struct {
		tier rulesgen.ConditionTier
		in   string
		want string
	}{
		{rulesgen.ConditionTierImageSize, "1024x1536", "2048px"},
		{rulesgen.ConditionTierImageSize, "1024*1024", "1024px"},
		{rulesgen.ConditionTierImageSize, "4k", "4096px"},
		{rulesgen.ConditionTierVideoResolution, "1280x720", "720p"},
		{rulesgen.ConditionTierVideoResolution, "960x540", "540p"},
		{rulesgen.ConditionTierVideoResolution, "2k", "2k"},
		{rulesgen.ConditionTierVideoResolution, "1080p", "1080p"},
	}
	for _, c := range cases {
		got, ok := Tier(c.tier, c.in)
		if !ok || got != c.want {
			t.Fatalf("Tier(%s,%q) = %q,%v want %q", c.tier, c.in, got, ok, c.want)
		}
	}
	if _, ok := Tier(rulesgen.ConditionTierImageSize, "auto"); ok {
		t.Fatal("auto must not resolve to a tier")
	}
}

func TestAdmissionRejectsMultipleCandidatesAcrossFormats(t *testing.T) {
	e := New(structure.NewRegistry())
	c, err := e.Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	field := "n"
	req := &composite.Request{Kind: composite.KindLanguage, Model: "claude", Language: &composite.LanguageRequest{
		Ext: &composite.RequestExt{MultiChoiceRequest: &ext.MultiChoiceRequest{N: 2, WireField: &field}},
	}}
	_, _, err = c.EncodeRequest(structure.Call{Model: "claude", ClientCodec: "openai_chat"}, req)
	var ue *UnsupportedError
	if !errors.As(err, &ue) || ue.Field != "n" {
		t.Fatalf("err = %v", err)
	}
}

func TestEveryGoFuncIsRegistered(t *testing.T) {
	reg := Registry()
	e := New(reg)
	referenced := map[string]bool{}
	for i := range rulesgen.Codecs {
		c, err := e.Codec(rulesgen.Codecs[i].ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range []structure.Direction{structure.DecodeClientRequest, structure.EncodeUpstreamRequest, structure.DecodeUpstreamResponse, structure.EncodeClientResponse, structure.DecodeUpstreamStream, structure.EncodeClientStream} {
			names, err := c.StructureFuncs(dir)
			if err != nil {
				t.Fatalf("%s %s: %v", c.ID(), dir, err)
			}
			for _, name := range names {
				referenced[name] = true
				var ok bool
				switch dir {
				case structure.DecodeUpstreamStream:
					_, ok = reg.LookupDecoder(name)
				case structure.EncodeClientStream:
					_, ok = reg.LookupEncoder(name)
				default:
					_, ok = reg.LookupFunc(name)
				}
				if !ok {
					t.Errorf("%s %s: %s is not registered", c.ID(), dir, name)
				}
			}
		}
	}
	for _, name := range reg.Names() {
		if !referenced[name] {
			t.Errorf("%s is registered but no mapping references it", name)
		}
	}
}

func TestWholeBodyCodecsHaveOnlyStructureMappings(t *testing.T) {
	var onlyStructure func(r *rulesgen.Rule) bool
	onlyStructure = func(r *rulesgen.Rule) bool {
		if r == nil {
			return true
		}
		switch r.Kind {
		case rulesgen.RuleKindStructure:
			return true
		case rulesgen.RuleKindConditional:
			for i := range r.Branches {
				if !onlyStructure(&r.Branches[i].Then) {
					return false
				}
			}
			return onlyStructure(r.Otherwise)
		}
		return false
	}
	whole := 0
	for i := range rulesgen.Codecs {
		c := &rulesgen.Codecs[i]
		if !c.WholeBody {
			continue
		}
		whole++
		for j := range rulesgen.Mappings {
			m := &rulesgen.Mappings[j]
			if m.Codec == c.ID && (!onlyStructure(&m.Rule) || !onlyStructure(m.Inverse)) {
				t.Errorf("%s declares wholeBody but mapping %s is not a structure rule", c.ID, m.Key)
			}
		}
	}
	if whole == 0 {
		t.Fatal("no codec declares wholeBody")
	}
}
