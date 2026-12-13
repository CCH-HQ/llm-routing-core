// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// UsageOf handles usage of.
func UsageOf(u gjson.Result) (v4.LanguageModelUsage, ext.UsageExtension) {
	var usage v4.LanguageModelUsage
	var x ext.UsageExtension
	if !u.IsObject() {
		return usage, x
	}
	inTok := u.Get("inputTokens")
	outTok := u.Get("outputTokens")
	cacheRead := u.Get("cacheReadInputTokens")
	cacheWrite := u.Get("cacheWriteInputTokens")

	if inTok.Exists() || cacheRead.Exists() || cacheWrite.Exists() {
		noCache := inTok.Int()
		cr := cacheRead.Int()
		cw := cacheWrite.Int()
		usage.InputTokens.NoCache = structure.Ptr(noCache)
		usage.InputTokens.Total = structure.Ptr(noCache + cr + cw)
	}
	if cacheRead.Exists() {
		usage.InputTokens.CacheRead = structure.Ptr(cacheRead.Int())
	}
	if cacheWrite.Exists() {
		usage.InputTokens.CacheWrite = structure.Ptr(cacheWrite.Int())
	}
	if outTok.Exists() {
		out := outTok.Int()
		usage.OutputTokens.Total = structure.Ptr(out)
		if r := u.Get("reasoningTokens"); r.Exists() {
			rt := r.Int()
			usage.OutputTokens.Reasoning = structure.Ptr(rt)
			if out >= rt {
				usage.OutputTokens.Text = structure.Ptr(out - rt)
			}
		} else {
			usage.OutputTokens.Text = structure.Ptr(out)
		}
	}
	if details := u.Get("cacheDetails"); details.IsArray() {
		var w5m, w1h int64
		var has5m, has1h bool
		details.ForEach(func(_, item gjson.Result) bool {
			n := item.Get("inputTokens").Int()
			switch item.Get("ttl").String() {
			case "5m":
				w5m += n
				has5m = true
			case "1h":
				w1h += n
				has1h = true
			}
			return true
		})
		if has5m {
			x.CacheWriteTokens5m = structure.Ptr(w5m)
		}
		if has1h {
			x.CacheWriteTokens1h = structure.Ptr(w1h)
		}
	}
	usage.Raw = []byte(u.Raw)
	return usage, x
}

// WireUsage handles wire usage.
func WireUsage(u gjson.Result, ux gjson.Result) map[string]any {
	var noCache, cacheRead, cacheWrite, outTotal int64
	if cr := u.Get("inputTokens.cacheRead"); cr.Exists() && cr.Type != gjson.Null {
		cacheRead = cr.Int()
	}
	if cw := u.Get("inputTokens.cacheWrite"); cw.Exists() && cw.Type != gjson.Null {
		cacheWrite = cw.Int()
	}
	if nc := u.Get("inputTokens.noCache"); nc.Exists() && nc.Type != gjson.Null {
		noCache = nc.Int()
	} else if tot := u.Get("inputTokens.total"); tot.Exists() && tot.Type != gjson.Null {
		noCache = max(0, tot.Int()-cacheRead-cacheWrite)
	}
	if ot := u.Get("outputTokens.total"); ot.Exists() && ot.Type != gjson.Null {
		outTotal = ot.Int()
	}
	res := map[string]any{
		"inputTokens":  noCache,
		"outputTokens": outTotal,
		"totalTokens":  noCache + cacheRead + cacheWrite + outTotal,
	}
	if u.Get("inputTokens.cacheRead").Exists() && u.Get("inputTokens.cacheRead").Type != gjson.Null {
		res["cacheReadInputTokens"] = cacheRead
	}
	if u.Get("inputTokens.cacheWrite").Exists() && u.Get("inputTokens.cacheWrite").Type != gjson.Null {
		res["cacheWriteInputTokens"] = cacheWrite
	}
	w1h := ux.Get("cacheWriteTokens1h")
	w5m := ux.Get("cacheWriteTokens5m")
	var details []map[string]any
	if w1h.Exists() && w1h.Int() > 0 {
		details = append(details, map[string]any{"ttl": "1h", "inputTokens": w1h.Int()})
	}
	if w5m.Exists() && w5m.Int() > 0 {
		details = append(details, map[string]any{"ttl": "5m", "inputTokens": w5m.Int()})
	}
	if len(details) > 0 {
		res["cacheDetails"] = details
	}
	return res
}

// DecodeResponseUsage decodes response usage from wire format.
func DecodeResponseUsage(x *structure.Exchange) error {
	usage, ux := UsageOf(x.Wire.Get("usage"))
	rawU, err := json.Marshal(usage)
	if err != nil {
		return err
	}
	if err := x.Canonical.SetRaw("usage", rawU); err != nil {
		return err
	}
	if ux.CacheWriteTokens5m != nil {
		if err := x.Canonical.Set("ext.UsageExtension.cacheWriteTokens5m", *ux.CacheWriteTokens5m); err != nil {
			return err
		}
	}
	if ux.CacheWriteTokens1h != nil {
		if err := x.Canonical.Set("ext.UsageExtension.cacheWriteTokens1h", *ux.CacheWriteTokens1h); err != nil {
			return err
		}
	}
	return nil
}

// EncodeResponseUsage encodes response usage into wire format.
func EncodeResponseUsage(x *structure.Exchange) error {
	wireU := WireUsage(x.Canonical.Get("usage"), x.Canonical.Get("ext.UsageExtension"))
	rawU, err := json.Marshal(wireU)
	if err != nil {
		return err
	}
	if err := x.Wire.SetRaw("usage", rawU); err != nil {
		return err
	}

	if !x.Wire.Get("metrics.latencyMs").Exists() {
		latency := int64(0)
		if l := x.Canonical.Get("providerMetadata." + namespace + ".latencyMs"); l.Exists() && l.Type != gjson.Null {
			latency = l.Int()
		}
		if err := x.Wire.Set("metrics.latencyMs", latency); err != nil {
			return err
		}
	}
	return nil
}
