// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/bits"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/imaging"
)

func init() {
	Register(&dashscopeImage{Declarative: vendorDeclarative("dashscope.image.generate~async")})
	Register(&klingImage{klingVideo{Declarative: vendorDeclarative("kling.image.generate")}})
	Register(&runwayImage{Declarative: vendorDeclarative("runway.image.generate")})
	Register(&replicateImage{replicatePrediction{Declarative: vendorDeclarative("replicate.image.generate")}})
	Register(&falQueue{Declarative: vendorDeclarative("fal.image.generate")})
	Register(&falQueue{Declarative: vendorDeclarative("fal.image.generate~app")})
	Register(&falQueue{Declarative: vendorDeclarative("fal.image.generate~app4")})
	Register(&stabilityResult{Declarative: vendorDeclarative("stability.image.upscale~creative")})
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if ep.EndpointType == "image" && ep.AsyncTask == nil && ep.TaskBinding == nil && imaging.Handles(ep.Key) {
			RegisterSync(syncImageCodec{key: ep.Key})
		}
	}
}

func imageUsage(count int) *composite.Usage {
	return &composite.Usage{Ext: ext.UsageExtension{ImageOutputCount: i64(int64(count))}}
}

func imageMegapixelMillis(w, h int64) int64 {
	if w <= 0 || h <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(w), uint64(h))
	lo, carry := bits.Add64(lo, 999, 0)
	hi += carry
	if hi >= 1000 {
		return math.MaxInt64
	}
	q, _ := bits.Div64(hi, lo, 1000)
	if q > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(q)
}

func imageAssets(urls []string) []ext.MediaAsset {
	out := make([]ext.MediaAsset, 0, len(urls))
	for _, u := range urls {
		out = append(out, imageAsset(ext.MediaAssetRoleImage, u, ""))
	}
	return out
}

type dashscopeImage struct{ *Declarative }

// DecodeSubmit decodes submit from wire format.
func (c *dashscopeImage) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("output.task_id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, c.decode(doc), nil
}

// DecodeStatus decodes status from wire format.
func (c *dashscopeImage) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if !doc.Get("output.task_status").Exists() {
		return Snapshot{}, errNoStatus(c.poll.Key, "output.task_status")
	}
	return c.decode(doc), nil
}

func (c *dashscopeImage) decode(doc gjson.Result) Snapshot {
	out := doc.Get("output")
	raw := out.Get("task_status").String()
	switch raw {
	case "PENDING", "":
		return state(ext.TaskStatusStateQueued, raw)
	case "SUCCEEDED":
		var urls []string
		for _, r := range out.Get("results").Array() {
			if u := r.Get("url").String(); u != "" {
				urls = append(urls, u)
			}
		}
		if len(urls) == 0 {
			return failedSnapshot(raw, out.Get("results.0.code").String(), "the upstream finished the task without an image")
		}
		return succeededSnapshot(raw, imageAssets(urls), imageUsage(len(urls)))
	case "FAILED":
		return failedSnapshot(raw, out.Get("code").String(), out.Get("message").String())
	case "CANCELED", "CANCELLED":
		return cancelledSnapshot(raw)
	case "UNKNOWN":
		return expiredSnapshot(raw, "the upstream no longer knows the task")
	}
	return state(ext.TaskStatusStateRunning, raw)
}

type klingImage struct{ klingVideo }

// DecodeSubmit decodes submit from wire format.
func (c *klingImage) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	if code := doc.Get("code").Int(); code != 0 {
		return "", Snapshot{}, &codecError{key: c.submit.Key, msg: "the upstream rejected the task: " + doc.Get("message").String()}
	}
	id := scalar(doc.Get("data.task_id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, klingImageSnapshot(doc.Get("data")), nil
}

// DecodeStatus decodes status from wire format.
func (c *klingImage) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if code := doc.Get("code").Int(); code != 0 {
		return failedSnapshot("", doc.Get("code").String(), doc.Get("message").String()), nil
	}
	if !doc.Get("data.task_status").Exists() {
		return Snapshot{}, errNoStatus(c.poll.Key, "data.task_status")
	}
	return klingImageSnapshot(doc.Get("data")), nil
}

func klingImageSnapshot(data gjson.Result) Snapshot {
	raw := data.Get("task_status").String()
	switch raw {
	case "submitted", "":
		return state(ext.TaskStatusStateQueued, raw)
	case "succeed", "succeeded":
		var urls []string
		for _, img := range data.Get("task_result.images").Array() {
			if u := img.Get("url").String(); u != "" {
				urls = append(urls, u)
			}
		}
		if len(urls) == 0 {
			return failedSnapshot(raw, "", "the upstream finished the task without an image")
		}
		return succeededSnapshot(raw, imageAssets(urls), imageUsage(len(urls)))
	case "failed":
		return failedSnapshot(raw, "", data.Get("task_status_msg").String())
	}
	return state(ext.TaskStatusStateRunning, raw)
}

type runwayImage struct{ *Declarative }

// DecodeSubmit decodes submit from wire format.
func (c *runwayImage) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, "PENDING"), nil
}

// DecodeStatus decodes status from wire format.
func (c *runwayImage) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	raw := doc.Get("status").String()
	if raw == "" {
		return Snapshot{}, errNoStatus(c.poll.Key, "status")
	}
	switch raw {
	case "PENDING", "THROTTLED":
		return state(ext.TaskStatusStateQueued, raw), nil
	case "SUCCEEDED":
		var urls []string
		for _, link := range doc.Get("output").Array() {
			if link.String() != "" {
				urls = append(urls, link.String())
			}
		}
		if len(urls) == 0 {
			return failedSnapshot(raw, "", "the upstream finished the task without an output"), nil
		}
		return succeededSnapshot(raw, imageAssets(urls), imageUsage(len(urls))), nil
	case "FAILED":
		return failedSnapshot(raw, doc.Get("failureCode").String(), doc.Get("failure").String()), nil
	case "CANCELLED":
		return cancelledSnapshot(raw), nil
	}
	snap := state(ext.TaskStatusStateRunning, raw)
	snap.Status.ProgressPpm = fractionPpm(doc.Get("progress"))
	return snap, nil
}

type replicateImage struct{ replicatePrediction }

// DecodeSubmit decodes submit from wire format.
func (c *replicateImage) DecodeSubmit(resp Response) (string, Snapshot, error) {
	id, snap, err := c.replicatePrediction.DecodeSubmit(resp)
	return id, withImageCount(snap), err
}

// DecodeStatus decodes status from wire format.
func (c *replicateImage) DecodeStatus(b Bound, resp Response) (Snapshot, error) {
	snap, err := c.replicatePrediction.DecodeStatus(b, resp)
	return withImageCount(snap), err
}

func withImageCount(snap Snapshot) Snapshot {
	if snap.Status.State == ext.TaskStatusStateSucceeded && snap.Usage == nil {
		snap.Usage = imageUsage(len(snap.Assets))
	}
	return snap
}

type falQueue struct{ *Declarative }

var (
	_ ResultFetcher    = (*falQueue)(nil)
	_ CallbackVerifier = (*falQueue)(nil)
	_ CallbackBinder   = (*falQueue)(nil)
)

// VerifyCallback handles verify callback.
func (c *falQueue) VerifyCallback(ctx context.Context, in CallbackRequest, keys CallbackKeys) (CallbackVerification, error) {
	if err := verifyFal(ctx, in, keys); err != nil {
		return "", err
	}
	return CallbackSigned, nil
}

// CallbackUpstreamTaskID handles callback upstream task ID.
func (c *falQueue) CallbackUpstreamTaskID(_ http.Header, body []byte) (string, bool) {
	if !gjson.ValidBytes(body) {
		return "", false
	}
	id := scalar(gjson.GetBytes(body, "request_id"))
	return id, id != ""
}

// DecodeSubmit decodes submit from wire format.
func (c *falQueue) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("request_id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, falStatus(doc), nil
}

// RewriteResponse handles rewrite response.
func (c *falQueue) RewriteResponse(endpointKey string, body []byte, upstreamID, clientID string) ([]byte, error) {
	if !gjson.ValidBytes(body) {
		return body, nil
	}
	out := body
	set := func(path string, value any) error {
		var err error
		out, err = sjson.SetBytes(out, path, value)
		if err != nil {
			return fmt.Errorf("mediatask: rewrite %s of %s: %w", path, endpointKey, err)
		}
		return nil
	}
	if scalar(gjson.GetBytes(body, "request_id")) == upstreamID {
		if err := set("request_id", clientID); err != nil {
			return nil, err
		}
	}
	for _, field := range []string{"response_url", "status_url", "cancel_url"} {
		link := gjson.GetBytes(body, field).String()
		if link == "" {
			continue
		}
		if err := set(field, falGatewayPath(link, upstreamID, clientID)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func falGatewayPath(link, upstreamID, clientID string) string {
	if _, rest, ok := strings.Cut(link, "://"); ok {
		if i := strings.Index(rest, "/"); i >= 0 {
			link = rest[i:]
		}
	}
	return strings.ReplaceAll(link, upstreamID, clientID)
}

func falApp(model string) string {
	parts := strings.Split(strings.Trim(model, "/"), "/")
	if len(parts) <= 2 {
		return strings.Join(parts, "/")
	}
	return parts[0] + "/" + parts[1]
}

func (c *falQueue) call(key string, b Bound) (Call, error) {
	if b.UpstreamTaskID == "" {
		return Call{}, fmt.Errorf("mediatask: task %s has no upstream task id", b.PublicID)
	}
	if b.UpstreamModel == "" {
		return Call{}, fmt.Errorf("mediatask: task %s has no upstream model", b.PublicID)
	}
	return Call{EndpointKey: key, PathParams: map[string]string{"app": falApp(b.UpstreamModel), "request_id": b.UpstreamTaskID}}, nil
}

func (c *falQueue) endpointKey(operation string) string {
	return "fal." + c.submit.EndpointType + "." + operation
}

// EncodeStatus encodes status into wire format.
func (c *falQueue) EncodeStatus(b Bound) (Call, error) {
	return c.call(c.endpointKey("get~status"), b)
}

// DecodeStatus decodes status from wire format.
func (c *falQueue) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if !doc.Get("status").Exists() {
		return Snapshot{}, errNoStatus(c.poll.Key, "status")
	}
	return falStatus(doc), nil
}

func falStatus(doc gjson.Result) Snapshot {
	raw := doc.Get("status").String()
	switch raw {
	case "IN_QUEUE", "":
		return state(ext.TaskStatusStateQueued, raw)
	case "COMPLETED":
		if msg := doc.Get("error").String(); msg != "" {
			return failedSnapshot(raw, doc.Get("error_type").String(), msg)
		}
		return succeededSnapshot(raw, nil, nil)
	case "FAILED":
		return failedSnapshot(raw, doc.Get("error_type").String(), doc.Get("error").String())
	case "CANCELED", "CANCELLED":
		return cancelledSnapshot(raw)
	}
	return state(ext.TaskStatusStateRunning, raw)
}

// EncodeResult encodes result into wire format.
func (c *falQueue) EncodeResult(b Bound) (Call, error) {
	return c.call(c.endpointKey("get"), b)
}

// DecodeResult decodes result from wire format.
func (c *falQueue) DecodeResult(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.endpointKey("get"), "result", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	switch c.submit.EndpointType {
	case "video":
		return falVideoResult(doc), nil
	case "model3d":
		return falModel3DResult(doc), nil
	}
	return falImageResult(doc), nil
}

func falImageResult(doc gjson.Result) Snapshot {
	var assets []ext.MediaAsset
	var megapixelMillis int64
	items := doc.Get("images").Array()
	if len(items) == 0 && doc.Get("image").IsObject() {
		items = []gjson.Result{doc.Get("image")}
	}
	for _, img := range items {
		link := img.Get("url").String()
		if link == "" {
			continue
		}
		a := imageAsset(ext.MediaAssetRoleImage, link, img.Get("content_type").String())
		if w, h := img.Get("width").Int(), img.Get("height").Int(); w > 0 && h > 0 {
			a.Width, a.Height = i64(w), i64(h)
			megapixelMillis = satAddInt64(megapixelMillis, imageMegapixelMillis(w, h))
		}
		assets = append(assets, a)
	}
	if len(assets) == 0 {
		return failedSnapshot("COMPLETED", "", "the upstream finished the request without an image")
	}
	usage := imageUsage(len(assets))
	if megapixelMillis > 0 {
		usage.Ext.ImageOutputMegapixelMillis = i64(megapixelMillis)
	}
	return succeededSnapshot("COMPLETED", assets, usage)
}

// EncodeCancel encodes cancel into wire format.
func (c *falQueue) EncodeCancel(b Bound) (Call, error) {
	return c.call(c.endpointKey("cancel"), b)
}

type stabilityResult struct{ *Declarative }

// DecodeSubmit decodes submit from wire format.
func (c *stabilityResult) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, "in-progress"), nil
}

// EncodeStatus encodes status into wire format.
func (c *stabilityResult) EncodeStatus(b Bound) (Call, error) {
	call, err := c.Declarative.EncodeStatus(b)
	if err != nil {
		return Call{}, err
	}
	call.Header = http.Header{"Accept": {"application/json"}}
	return call, nil
}

// DecodeStatus decodes status from wire format.
func (c *stabilityResult) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if resp.Status == http.StatusAccepted || doc.Get("status").String() == "in-progress" {
		return state(ext.TaskStatusStateRunning, "in-progress"), nil
	}
	data := doc.Get("image").String()
	if data == "" {
		return failedSnapshot(doc.Get("name").String(), "", strings.Join(stringsOf(doc.Get("errors")), "; ")), nil
	}
	if reason := doc.Get("finish_reason").String(); strings.EqualFold(reason, "CONTENT_FILTERED") {
		return failedSnapshot(reason, "content_moderation", "the upstream filtered the image"), nil
	}
	mime := "image/png"
	a := ext.MediaAsset{Role: ext.MediaAssetRoleImage, Data: data, MIMEType: &mime}
	return succeededSnapshot("succeeded", []ext.MediaAsset{a}, imageUsage(1)), nil
}

func stringsOf(v gjson.Result) []string {
	var out []string
	for _, item := range v.Array() {
		out = append(out, item.String())
	}
	return out
}

type syncImageCodec struct{ key string }

func (c syncImageCodec) SubmitEndpoint() string { return c.key }

func (c syncImageCodec) DecodeResult(resp Response) (Snapshot, error) {
	ep, err := imaging.ForEndpoint(c.key)
	if err != nil {
		return Snapshot{}, err
	}
	decoded, err := ep.DecodeResponse(resp.Body, resp.Header)
	if err != nil {
		return Snapshot{}, err
	}
	comp, err := imaging.ResponseToComposite(decoded)
	if err != nil {
		return Snapshot{}, err
	}
	var inline []string
	if comp.Image != nil && len(comp.Image.Images) > 0 {
		if err := json.Unmarshal(comp.Image.Images, &inline); err != nil {
			return Snapshot{}, fmt.Errorf("mediatask: %s inline images: %w", c.key, err)
		}
	}
	var assets []ext.MediaAsset
	if comp.Image != nil && comp.Image.Ext != nil && len(comp.Image.Ext.MediaAsset) > 0 {
		next := 0
		for _, a := range comp.Image.Ext.MediaAsset {
			if a.Data == "" && (a.UpstreamURL == nil || *a.UpstreamURL == "") && next < len(inline) {
				a.Data = inline[next]
				next++
			}
			assets = append(assets, a)
		}
	} else {
		mime := "image/png"
		for _, d := range inline {
			if d != "" {
				assets = append(assets, ext.MediaAsset{Role: ext.MediaAssetRoleImage, Data: d, MIMEType: &mime})
			}
		}
	}
	if len(assets) == 0 {
		return failedSnapshot("failed", "", "the upstream answered without an image"), nil
	}
	usage, err := comp.Usage()
	if err != nil {
		return Snapshot{}, err
	}
	return succeededSnapshot("succeeded", assets, &usage), nil
}
