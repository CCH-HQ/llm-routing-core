// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

type Usage struct {
	Tokens v4.LanguageModelUsage
	Ext    ext.UsageExtension
}

var (
	inputTokenFields  = int64PtrFields(reflect.TypeFor[v4.LanguageModelUsageInputTokens](), nil)
	outputTokenFields = int64PtrFields(reflect.TypeFor[v4.LanguageModelUsageOutputTokens](), nil)
	extUsageFields    = int64PtrFields(reflect.TypeFor[ext.UsageExtension](), map[string]bool{"VideoOutputs": true, "ImageOutputCountBySizeQuality": true, "Unbilled": true})
	extMeterFields    = int64PtrFields(reflect.TypeFor[ext.UsageExtension](), map[string]bool{"VideoOutputs": true, "ImageOutputCountBySizeQuality": true, "Unbilled": true, "UpstreamReportedCostMicros": true})
)

func int64PtrFields(t reflect.Type, skip map[string]bool) []int {
	want := reflect.TypeFor[*int64]()
	var out []int
	for i := range t.NumField() {
		f := t.Field(i)
		if skip[f.Name] {
			continue
		}
		if f.Type != want {
			panic(fmt.Sprintf("composite: usage field %s.%s has type %s; Max / Sum only merge *int64 counters", t.Name(), f.Name, f.Type))
		}
		out = append(out, i)
	}
	return out
}

func mergeCounters(dst, a, b reflect.Value, fields []int, op func(x, y int64) int64) {
	for _, i := range fields {
		x, y := a.Field(i), b.Field(i)
		switch {
		case x.IsNil() && y.IsNil():
			continue
		case x.IsNil():
			v := y.Elem().Int()
			dst.Field(i).Set(reflect.ValueOf(&v))
		case y.IsNil():
			v := x.Elem().Int()
			dst.Field(i).Set(reflect.ValueOf(&v))
		default:
			v := op(x.Elem().Int(), y.Elem().Int())
			dst.Field(i).Set(reflect.ValueOf(&v))
		}
	}
}

func mergeUsage(a, b Usage, op func(x, y int64) int64, videos func(x, y []ext.VideoOutputSegment) []ext.VideoOutputSegment) Usage {
	var out Usage
	mergeCounters(reflect.ValueOf(&out.Tokens.InputTokens).Elem(), reflect.ValueOf(a.Tokens.InputTokens), reflect.ValueOf(b.Tokens.InputTokens), inputTokenFields, op)
	mergeCounters(reflect.ValueOf(&out.Tokens.OutputTokens).Elem(), reflect.ValueOf(a.Tokens.OutputTokens), reflect.ValueOf(b.Tokens.OutputTokens), outputTokenFields, op)
	mergeCounters(reflect.ValueOf(&out.Ext).Elem(), reflect.ValueOf(a.Ext), reflect.ValueOf(b.Ext), extUsageFields, op)
	out.Ext.VideoOutputs = videos(a.Ext.VideoOutputs, b.Ext.VideoOutputs)
	out.Ext.ImageOutputCountBySizeQuality = mergeKeyed(a.Ext.ImageOutputCountBySizeQuality, b.Ext.ImageOutputCountBySizeQuality, op)
	out.Ext.Unbilled = mergeKeyed(a.Ext.Unbilled, b.Ext.Unbilled, op)

	out.Tokens.Raw = a.Tokens.Raw
	if len(b.Tokens.Raw) > 0 {
		out.Tokens.Raw = append(json.RawMessage(nil), b.Tokens.Raw...)
	}
	return out
}

// MaxUsage handles max usage.
func MaxUsage(a, b Usage) Usage {
	return mergeUsage(a, b, func(x, y int64) int64 { return max(x, y) }, func(x, y []ext.VideoOutputSegment) []ext.VideoOutputSegment {
		if videoMillis(x) > videoMillis(y) {
			return cloneSegments(x)
		}
		if len(y) == 0 {
			return cloneSegments(x)
		}
		return cloneSegments(y)
	})
}

// SumUsage handles sum usage.
func SumUsage(a, b Usage) Usage {
	return mergeUsage(a, b, func(x, y int64) int64 { return x + y }, func(x, y []ext.VideoOutputSegment) []ext.VideoOutputSegment {
		if len(x)+len(y) == 0 {
			return nil
		}
		return append(cloneSegments(x), cloneSegments(y)...)
	})
}

func (u Usage) IsZero() bool {
	for _, c := range []struct {
		v      reflect.Value
		fields []int
	}{
		{reflect.ValueOf(u.Tokens.InputTokens), inputTokenFields},
		{reflect.ValueOf(u.Tokens.OutputTokens), outputTokenFields},
		{reflect.ValueOf(u.Ext), extMeterFields},
	} {
		for _, i := range c.fields {
			if f := c.v.Field(i); !f.IsNil() && f.Elem().Int() != 0 {
				return false
			}
		}
	}
	for _, n := range u.Ext.ImageOutputCountBySizeQuality {
		if n != 0 {
			return false
		}
	}
	return len(u.Ext.VideoOutputs) == 0
}

// UpstreamReportedCost handles upstream reported cost.
func (u Usage) UpstreamReportedCost() (micros int64, ok bool) {
	if u.Ext.UpstreamReportedCostMicros == nil {
		return 0, false
	}
	return *u.Ext.UpstreamReportedCostMicros, true
}

func mergeKeyed(a, b map[string]int64, op func(x, y int64) int64) map[string]int64 {
	if len(a)+len(b) == 0 {
		return nil
	}
	out := make(map[string]int64, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		if x, ok := out[k]; ok {
			out[k] = op(x, v)
			continue
		}
		out[k] = v
	}
	return out
}

// InputTokens handles input tokens.
func (u Usage) InputTokens() int64 {
	in := u.Tokens.InputTokens
	if in.Total != nil {
		return *in.Total
	}
	return deref(in.NoCache) + deref(in.CacheRead) + deref(in.CacheWrite)
}

// OutputTokens handles output tokens.
func (u Usage) OutputTokens() int64 {
	out := u.Tokens.OutputTokens
	if out.Total != nil {
		return *out.Total
	}
	return deref(out.Text) + deref(out.Reasoning)
}

// CacheReadTokens handles cache read tokens.
func (u Usage) CacheReadTokens() int64 { return deref(u.Tokens.InputTokens.CacheRead) }

// ReasoningTokens handles reasoning tokens.
func (u Usage) ReasoningTokens() int64 { return deref(u.Tokens.OutputTokens.Reasoning) }

// CacheWriteSplit handles cache write split.
func (u Usage) CacheWriteSplit() (write5m, write1h int64) {
	write1h = deref(u.Ext.CacheWriteTokens1h)
	total := max(deref(u.Tokens.InputTokens.CacheWrite), deref(u.Ext.CacheWriteTokens5m)+write1h)
	return total - write1h, write1h
}

// CacheWriteTokens handles cache write tokens.
func (u Usage) CacheWriteTokens() int64 {
	w5, w1 := u.CacheWriteSplit()
	return w5 + w1
}

// FreshInputTokens handles fresh input tokens.
func (u Usage) FreshInputTokens() int64 {
	return max(u.InputTokens()-u.CacheReadTokens()-u.CacheWriteTokens(), 0)
}

// AdvisorInputTokens handles advisor input tokens.
func (u Usage) AdvisorInputTokens() int64 { return deref(u.Ext.AdvisorInputTokens) }

// VideoOutputMillis handles video output millis.
func (u Usage) VideoOutputMillis() int64 {
	return videoMillis(u.Ext.VideoOutputs)
}

func videoMillis(segs []ext.VideoOutputSegment) int64 {
	var total int64
	for _, s := range segs {
		total += s.Millis
	}
	return total
}

func cloneSegments(segs []ext.VideoOutputSegment) []ext.VideoOutputSegment {
	if segs == nil {
		return nil
	}
	return deepCopy(segs)
}
