// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/base64"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func vendorDeclarative(key string) *Declarative {
	d, err := NewDeclarative(key)
	if err != nil {
		panic(err)
	}
	return d
}

func jsonOf(key, what string, body []byte) (gjson.Result, error) {
	if !gjson.ValidBytes(body) {
		return gjson.Result{}, fmt.Errorf("mediatask: %s %s answer is not JSON", key, what)
	}
	doc := gjson.ParseBytes(body)
	if !doc.IsObject() {
		return gjson.Result{}, fmt.Errorf("mediatask: %s %s answer is not a JSON object", key, what)
	}
	return doc, nil
}

func state(s ext.TaskStatusState, upstream string) Snapshot {
	return Snapshot{Status: ext.TaskStatus{State: s}, UpstreamStatus: upstream}
}

func failedSnapshot(upstream, code, message string) Snapshot {
	snap := state(ext.TaskStatusStateFailed, upstream)
	class := ClassifyFailure(code, message)
	snap.Status.FailureClass = &class
	if msg := strings.TrimSpace(message); msg != "" {
		snap.Status.ErrorMessage = &msg
	} else if code != "" {
		snap.Status.ErrorMessage = &code
	}
	return snap
}

func expiredSnapshot(upstream, message string) Snapshot {
	snap := state(ext.TaskStatusStateExpired, upstream)
	class := ext.TaskStatusFailureClassUpstreamExpired
	snap.Status.FailureClass = &class
	if msg := strings.TrimSpace(message); msg != "" {
		snap.Status.ErrorMessage = &msg
	}
	return snap
}

func cancelledSnapshot(upstream string) Snapshot {
	snap := state(ext.TaskStatusStateCancelled, upstream)
	class := ext.TaskStatusFailureClassCancelled
	snap.Status.FailureClass = &class
	return snap
}

func succeededSnapshot(upstream string, assets []ext.MediaAsset, usage *composite.Usage) Snapshot {
	snap := state(ext.TaskStatusStateSucceeded, upstream)
	full := int64(1_000_000)
	snap.Status.ProgressPpm = &full
	for i := range assets {
		if assets[i].Index == nil {
			index := int64(i)
			assets[i].Index = &index
		}
	}
	snap.Assets = assets
	snap.Usage = usage
	return snap
}

// ClassifyFailure handles classify failure.
func ClassifyFailure(code, message string) ext.TaskStatusFailureClass {
	s := strings.ToLower(code + " " + message)
	switch {
	case containsAny(s, "moderation", "safety", "sensitive", "content_policy", "content policy", "inappropriate", "nsfw",
		"violat", "raimediafiltered", "responsible ai", "blocked", "banned", "filtered", "risk control", "datainspection", "data inspection"):
		return ext.TaskStatusFailureClassContentRejected
	case containsAny(s, "quota", "balance", "insufficient", "credit", "billing", "rate limit", "ratelimit", "throttl", "too many"):
		return ext.TaskStatusFailureClassUpstreamQuota
	case containsAny(s, "timeout", "timed out", "deadline"):
		return ext.TaskStatusFailureClassUpstreamTimeout
	case containsAny(s, "expired"):
		return ext.TaskStatusFailureClassUpstreamExpired
	case containsAny(s, "invalid", "parameter", "bad request", "badrequest", "unsupported", "not support", "required", "must be"):
		return ext.TaskStatusFailureClassInvalidRequest
	}
	return ext.TaskStatusFailureClassUpstreamServerError
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

const (
	maxRationalBytes  = 128
	maxRationalAbsExp = 38
)

func clampedBigInt64(z *big.Int) int64 {
	if z.IsInt64() {
		return z.Int64()
	}
	if z.Sign() < 0 {
		return math.MinInt64
	}
	return math.MaxInt64
}

func rational(r gjson.Result) (*big.Rat, bool) {
	if !r.Exists() || r.Type == gjson.Null {
		return nil, false
	}
	s := strings.TrimSpace(r.String())
	s = strings.TrimSuffix(strings.TrimSuffix(s, "%"), "s")
	if s == "" || len(s) > maxRationalBytes {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 && !strings.Contains(s, "/") {
		exp, err := strconv.Atoi(s[i+1:])
		if err != nil || exp < -maxRationalAbsExp || exp > maxRationalAbsExp {
			return nil, false
		}
	}
	q, ok := new(big.Rat).SetString(s)
	return q, ok
}

func scaled(r gjson.Result, factor int64) (int64, bool) {
	q, ok := rational(r)
	if !ok {
		return 0, false
	}
	q.Mul(q, new(big.Rat).SetInt64(factor))
	return clampedBigInt64(new(big.Int).Quo(q.Num(), q.Denom())), true
}

func secondsMillis(r gjson.Result) *int64 {
	n, ok := scaled(r, 1000)
	if !ok || n <= 0 {
		return nil
	}
	return &n
}

func percentPpm(r gjson.Result) *int64 {
	n, ok := scaled(r, 10_000)
	if !ok {
		return nil
	}
	n = min(max(n, 0), 1_000_000)
	return &n
}

func fractionPpm(r gjson.Result) *int64 {
	n, ok := scaled(r, 1_000_000)
	if !ok {
		return nil
	}
	n = min(max(n, 0), 1_000_000)
	return &n
}

func unixTime(r gjson.Result) *time.Time {
	if r.Type != gjson.Number && r.Type != gjson.String {
		return nil
	}
	n, err := strconv.ParseInt(strings.TrimSpace(r.String()), 10, 64)
	if err != nil || n <= 0 {
		return nil
	}
	var t time.Time
	if n > 1_000_000_000_000 {
		t = time.UnixMilli(n).UTC()
	} else {
		t = time.Unix(n, 0).UTC()
	}
	return &t
}

func rfc3339(r gjson.Result) *time.Time {
	if r.Type != gjson.String {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(r.Str))
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

func text(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func i64(n int64) *int64 { return &n }

func upstreamSource() *ext.MeasureSource {
	s := ext.MeasureSourceUpstream
	return &s
}

func videoAsset(url string, millis *int64, width, height int64, fps *int64, audio *bool) ext.MediaAsset {
	mime := "video/mp4"
	a := ext.MediaAsset{Role: ext.MediaAssetRoleVideo, MIMEType: &mime, UpstreamURL: text(url)}
	if millis != nil {
		a.DurationMillis, a.DurationMillisSource = millis, upstreamSource()
	}
	if width > 0 && height > 0 {
		a.Width, a.WidthSource = i64(width), upstreamSource()
		a.Height, a.HeightSource = i64(height), upstreamSource()
	}
	if fps != nil && *fps > 0 {
		a.Fps, a.FpsSource = fps, upstreamSource()
	}
	if audio != nil {
		a.HasAudio, a.HasAudioSource = audio, upstreamSource()
	}
	return a
}

// TextAsset handles text asset.
func TextAsset(s string) ext.MediaAsset {
	index := int64(0)
	mime, format := "text/plain; charset=utf-8", "txt"
	return ext.MediaAsset{Index: &index, Role: ext.MediaAssetRoleText, MIMEType: &mime, Format: &format, Data: base64.StdEncoding.EncodeToString([]byte(s))}
}

func tokenUsage(usage gjson.Result) *composite.Usage {
	input, output := usage.Get("prompt_tokens"), usage.Get("completion_tokens")
	if !input.Exists() && !output.Exists() {
		return nil
	}
	u := &composite.Usage{}
	if n, ok := scaled(input, 1); ok && n >= 0 {
		u.Tokens.InputTokens.Total, u.Tokens.InputTokens.NoCache = i64(n), i64(n)
	}
	if n, ok := scaled(output, 1); ok && n >= 0 {
		u.Tokens.OutputTokens.Total, u.Tokens.OutputTokens.Text = i64(n), i64(n)
	}
	return u
}

func imageAsset(role ext.MediaAssetRole, url, mime string) ext.MediaAsset {
	a := ext.MediaAsset{Role: role, UpstreamURL: text(url)}
	if mime != "" {
		a.MIMEType = &mime
	}
	return a
}

func meshAsset(role ext.MediaAssetRole, url, format string) ext.MediaAsset {
	format = strings.ToLower(strings.TrimSpace(format))
	a := ext.MediaAsset{Role: role, UpstreamURL: text(url), Format: text(format)}
	if mime := meshMIME(format); mime != "" {
		a.MIMEType = &mime
	}
	return a
}

func meshMIME(format string) string {
	switch format {
	case "glb":
		return "model/gltf-binary"
	case "gltf":
		return "model/gltf+json"
	case "obj":
		return "model/obj"
	case "stl":
		return "model/stl"
	case "usdz":
		return "model/vnd.usdz+zip"
	case "fbx":
		return "application/octet-stream"
	}
	return ""
}

// MeshFormat handles mesh format.
func MeshFormat(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "model/gltf-binary":
		return "glb"
	case "model/gltf+json":
		return "gltf"
	case "model/obj":
		return "obj"
	case "model/stl":
		return "stl"
	case "model/vnd.usdz+zip":
		return "usdz"
	}
	return ""
}

func videoUsage(segments ...ext.VideoOutputSegment) *composite.Usage {
	if len(segments) == 0 {
		return nil
	}
	for _, seg := range segments {
		if seg.Millis <= 0 || seg.Width == nil || seg.Height == nil {
			return nil
		}
	}
	return &composite.Usage{Ext: ext.UsageExtension{VideoOutputs: segments}}
}

func segment(millis int64, width, height int64, fps *int64, audio *bool, mode string) ext.VideoOutputSegment {
	seg := ext.VideoOutputSegment{Millis: millis, Fps: fps, WithAudio: audio, Mode: text(mode)}
	if width > 0 && height > 0 {
		seg.Width, seg.Height = i64(width), i64(height)
	}
	return seg
}

func segmentsOf(assets []ext.MediaAsset) []ext.VideoOutputSegment {
	var out []ext.VideoOutputSegment
	for _, a := range assets {
		if a.Role != ext.MediaAssetRoleVideo || a.DurationMillis == nil {
			continue
		}
		var w, h int64
		if a.Width != nil && a.Height != nil {
			w, h = *a.Width, *a.Height
		}
		out = append(out, segment(*a.DurationMillis, w, h, a.Fps, a.HasAudio, ""))
	}
	return out
}

func reportedCostUsage(amount gjson.Result, microsNum, microsDen int64) *composite.Usage {
	q, ok := rational(amount)
	if !ok || q.Sign() < 0 {
		return nil
	}
	q.Mul(q, big.NewRat(microsNum, microsDen))
	micros := clampedBigInt64(new(big.Int).Quo(q.Num(), q.Denom()))
	return &composite.Usage{Ext: ext.UsageExtension{UpstreamReportedCostMicros: &micros}}
}

func creditsUsage(models int64, credits gjson.Result) *composite.Usage {
	u := &composite.Usage{Ext: ext.UsageExtension{Model3dOutputCount: i64(models)}}
	if milli, ok := scaled(credits, 1000); ok && milli >= 0 {
		u.Ext.Model3dCreditsMilli = &milli
	}
	return u
}

func setJSON(body []byte, path string, value any) ([]byte, error) {
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return nil, fmt.Errorf("mediatask: the submit body is not a JSON object")
	}
	out, err := sjson.SetBytes(body, path, value)
	if err != nil {
		return nil, fmt.Errorf("mediatask: set %s in the submit body: %w", path, err)
	}
	return out, nil
}

func matchOne(candidates []string) (string, bool) {
	if len(candidates) != 1 {
		return "", false
	}
	return candidates[0], true
}

func within(t *time.Time, from, to time.Time) bool {
	return t != nil && !t.Before(from) && !t.After(to)
}
