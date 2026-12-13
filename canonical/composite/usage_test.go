// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"reflect"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

func counterSlots() []func(*Usage) reflect.Value {
	var out []func(*Usage) reflect.Value
	add := func(get func(*Usage) reflect.Value) {
		t := get(&Usage{}).Type()
		for i := range t.NumField() {
			if t.Field(i).Type != reflect.TypeFor[*int64]() {
				continue
			}
			out = append(out, func(u *Usage) reflect.Value { return get(u).Field(i) })
		}
	}
	add(func(u *Usage) reflect.Value { return reflect.ValueOf(&u.Tokens.InputTokens).Elem() })
	add(func(u *Usage) reflect.Value { return reflect.ValueOf(&u.Tokens.OutputTokens).Elem() })
	add(func(u *Usage) reflect.Value { return reflect.ValueOf(&u.Ext).Elem() })
	return out
}

func usageWith(slot func(*Usage) reflect.Value, v int64) Usage {
	var u Usage
	slot(&u).Set(reflect.ValueOf(&v))
	return u
}

func TestUsageMerge_CoversEveryField(t *testing.T) {
	slots := counterSlots()

	want := reflect.TypeFor[v4.LanguageModelUsageInputTokens]().NumField() +
		reflect.TypeFor[v4.LanguageModelUsageOutputTokens]().NumField() +
		reflect.TypeFor[ext.UsageExtension]().NumField() - 3
	if len(slots) != want {
		t.Fatalf("found %d counters, want %d", len(slots), want)
	}
	for i, slot := range slots {
		small, big := usageWith(slot, 3), usageWith(slot, 5)
		get := func(u Usage) int64 {
			v := slot(&u)
			if v.IsNil() {
				t.Fatalf("counter %d lost by merge", i)
			}
			return v.Elem().Int()
		}
		if get(MaxUsage(small, big)) != 5 || get(MaxUsage(big, small)) != 5 {
			t.Fatalf("MaxUsage misses counter %d", i)
		}
		if get(SumUsage(small, big)) != 8 {
			t.Fatalf("SumUsage misses counter %d", i)
		}
		if get(SumUsage(small, Usage{})) != 3 || get(MaxUsage(Usage{}, big)) != 5 {
			t.Fatalf("merge with an unset side drops counter %d", i)
		}

		if reported := small.Ext.UpstreamReportedCostMicros != nil; small.IsZero() != reported {
			t.Fatalf("IsZero = %v for counter %d (upstream reported cost: %v)", small.IsZero(), i, reported)
		}
		if !usageWith(slot, 0).IsZero() {
			t.Fatalf("IsZero treats a zero counter %d as non-zero", i)
		}
	}
	if !(Usage{}).IsZero() {
		t.Fatal("zero Usage must be IsZero")
	}

	a := usageWith(slots[0], 1)
	m := SumUsage(a, Usage{})
	slots[0](&m).Elem().SetInt(9)
	if slots[0](&a).Elem().Int() != 1 {
		t.Fatal("merge result shares a pointer with its input")
	}
}

func TestUsageMerge_VideoSegments(t *testing.T) {
	seg := func(ms int64) ext.VideoOutputSegment { return ext.VideoOutputSegment{Millis: ms} }
	a := Usage{Ext: ext.UsageExtension{VideoOutputs: []ext.VideoOutputSegment{seg(4000)}}}
	b := Usage{Ext: ext.UsageExtension{VideoOutputs: []ext.VideoOutputSegment{seg(3000), seg(2000)}}}
	if got := SumUsage(a, b); len(got.Ext.VideoOutputs) != 3 || got.VideoOutputMillis() != 9000 {
		t.Fatalf("SumUsage segments: %+v", got.Ext.VideoOutputs)
	}
	if got := MaxUsage(a, b); got.VideoOutputMillis() != 5000 {
		t.Fatalf("MaxUsage segments: %+v", got.Ext.VideoOutputs)
	}
	if got := MaxUsage(b, Usage{}); got.VideoOutputMillis() != 5000 {
		t.Fatalf("MaxUsage with an empty side: %+v", got.Ext.VideoOutputs)
	}
	if a.IsZero() {
		t.Fatal("IsZero ignores video segments")
	}
	m := SumUsage(a, Usage{})
	m.Ext.VideoOutputs[0].Millis = 1
	if a.Ext.VideoOutputs[0].Millis != 4000 {
		t.Fatal("merge result shares video segments with its input")
	}
}

func TestUsageMerge_BySizeQuality(t *testing.T) {
	a := Usage{Ext: ext.UsageExtension{ImageOutputCountBySizeQuality: map[string]int64{"1024x1024_low": 2, "1024px_hd": 1}}}
	b := Usage{Ext: ext.UsageExtension{ImageOutputCountBySizeQuality: map[string]int64{"1024x1024_low": 3}}}
	sum := SumUsage(a, b)
	if sum.Ext.ImageOutputCountBySizeQuality["1024x1024_low"] != 5 || sum.Ext.ImageOutputCountBySizeQuality["1024px_hd"] != 1 {
		t.Fatalf("SumUsage by size quality: %+v", sum.Ext.ImageOutputCountBySizeQuality)
	}
	if got := MaxUsage(a, b).Ext.ImageOutputCountBySizeQuality["1024x1024_low"]; got != 3 {
		t.Fatalf("MaxUsage by size quality = %d, want 3", got)
	}
	if a.IsZero() || !(Usage{Ext: ext.UsageExtension{ImageOutputCountBySizeQuality: map[string]int64{"1024px_low": 0}}}).IsZero() {
		t.Fatal("IsZero by size quality")
	}
	sum.Ext.ImageOutputCountBySizeQuality["1024px_hd"] = 9
	if a.Ext.ImageOutputCountBySizeQuality["1024px_hd"] != 1 {
		t.Fatal("merge result shares the size quality map with its input")
	}
	if SumUsage(Usage{}, Usage{}).Ext.ImageOutputCountBySizeQuality != nil {
		t.Fatal("merging two empty usages must keep the map nil")
	}
}

func TestUsageMerge_Unbilled(t *testing.T) {
	a := Usage{Ext: ext.UsageExtension{Unbilled: map[string]int64{"output_tokens": 2, "total_tokens": 9}}}
	b := Usage{Ext: ext.UsageExtension{Unbilled: map[string]int64{"output_tokens": 3}}}
	if got := SumUsage(a, b).Ext.Unbilled; got["output_tokens"] != 5 || got["total_tokens"] != 9 {
		t.Fatalf("SumUsage unbilled: %+v", got)
	}
	if got := MaxUsage(a, b).Ext.Unbilled["output_tokens"]; got != 3 {
		t.Fatalf("MaxUsage unbilled = %d, want 3", got)
	}
	if !a.IsZero() {
		t.Fatal("unbilled usage is not metering")
	}
	resp := &Response{Kind: KindDecision, Decision: &DecisionResponse{}}
	if err := resp.SetUsage(a); err != nil {
		t.Fatal(err)
	}
	got, err := resp.Usage()
	if err != nil {
		t.Fatal(err)
	}
	if got.Ext.Unbilled["total_tokens"] != 9 {
		t.Fatalf("SetUsage dropped the unbilled usage: %+v", got.Ext)
	}
}

func TestUsageUpstreamReportedCost(t *testing.T) {
	micros := int64(480_000)
	u := Usage{Ext: ext.UsageExtension{UpstreamReportedCostMicros: &micros}}
	if got, ok := u.UpstreamReportedCost(); !ok || got != 480_000 {
		t.Fatalf("UpstreamReportedCost = %d %v", got, ok)
	}
	if !u.IsZero() {
		t.Fatal("an upstream reported cost alone is not metering")
	}
	if _, ok := (Usage{}).UpstreamReportedCost(); ok {
		t.Fatal("no reported cost must read as absent")
	}
}

func TestUsageMerge_Raw(t *testing.T) {
	a, b := Usage{}, Usage{}
	a.Tokens.Raw = []byte(`{"a":1}`)
	b.Tokens.Raw = []byte(`{"b":2}`)
	if string(SumUsage(a, b).Tokens.Raw) != `{"b":2}` || string(MaxUsage(a, Usage{}).Tokens.Raw) != `{"a":1}` {
		t.Fatal("raw merge")
	}
}
