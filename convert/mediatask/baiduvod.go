// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func init() {
	for _, key := range []string{"baiduvod.video.generate", "baiduvod.video.generate~aksk"} {
		Register(&vodV1{vodTask: newVODTask(key)})
	}
	for _, key := range []string{
		"baiduvod.video.generate~v2", "baiduvod.video.generate~v2_aksk",
		"baiduvod.video.prompt", "baiduvod.video.prompt~aksk",
		"baiduvod.video.remix", "baiduvod.video.remix~aksk",
	} {
		Register(&vodV2{vodTask: newVODTask(key)})
	}
}

const vodCurrency = "CNY"

type vodTask struct {
	*Declarative
	detail string
	list   string
}

var (
	_ DetailReader       = (*vodV1)(nil)
	_ CallbackInjector   = (*vodV1)(nil)
	_ DetailReader       = (*vodV2)(nil)
	_ CallbackInjector   = (*vodV2)(nil)
	_ Reconciler         = (*vodV2)(nil)
	_ BodyUsagePredictor = (*vodV2)(nil)
	_ UsagePredictor     = (*vodV1)(nil)
	_ UsagePredictor     = (*vodV2)(nil)
)

func newVODTask(key string) vodTask {
	d := vendorDeclarative(key)
	t := vodTask{Declarative: d, detail: "baiduvod.video.get~task", list: "baiduvod.video.list~v2"}
	if d.submit.Credential.Scheme == gen.CredentialSchemeBceAuthV1 {
		t.detail, t.list = "baiduvod.video.get~task_aksk", "baiduvod.video.list~v2_aksk"
	}
	return t
}

func (c vodTask) decodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	if base := doc.Get("base_resp"); base.Exists() && base.Get("status_code").Int() != 0 {
		return "", Snapshot{}, fmt.Errorf("%w: %s: %s (%s)", ErrSubmitRejected, c.submit.Key, base.Get("status_msg").String(), base.Get("status_code").Raw)
	}
	id := scalar(doc.Get("task_id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, "queued"), nil
}

// InjectCallback handles inject callback.
func (c vodTask) InjectCallback(body []byte, _ string) ([]byte, *ext.ClientCallback, error) {
	return replaceCallback(body, "callback_url", "callback_url", "", asString)
}

// DetailEndpoint handles detail endpoint.
func (c vodTask) DetailEndpoint() string { return c.detail }

// EncodeDetail encodes detail into wire format.
func (c vodTask) EncodeDetail(b Bound) (Call, error) {
	if b.UpstreamTaskID == "" {
		return Call{}, fmt.Errorf("mediatask: task %s has no upstream task id", b.PublicID)
	}
	return Call{EndpointKey: c.detail, PathParams: map[string]string{"taskId": b.UpstreamTaskID}}, nil
}

// DecodeDetail decodes detail from wire format.
func (c vodTask) DecodeDetail(_ Bound, snap Snapshot, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.detail, "detail", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	info := doc.Get("videoGenerateTaskInfo")
	if snap.Status.State == "" {
		snap = vodDetailState(doc)
	}
	if price := info.Get("unitPrice"); price.Exists() && price.Type != gjson.Null {
		amount := strings.TrimSpace(price.String())
		if q, ok := rational(price); !ok || q.Sign() < 0 {
			return Snapshot{}, &codecError{key: c.detail, msg: fmt.Sprintf("videoGenerateTaskInfo.unitPrice %s is not a non-negative number", price.Raw)}
		}
		snap.UpstreamCharge = &UpstreamCharge{Amount: amount, Currency: vodCurrency}
	}
	switch snap.Status.State {
	case ext.TaskStatusStateFailed:
		if message := strings.TrimSpace(info.Get("errMsg").String()); message != "" {
			class := ClassifyFailure("", message)
			snap.Status.ErrorMessage, snap.Status.FailureClass = &message, &class
		}
	case ext.TaskStatusStateSucceeded:
		media := info.Get("videoGenerateTaskOutput.mediaBasicInfos.0")
		if !media.Exists() {
			return snap, nil
		}
		for i := range snap.Assets {
			if snap.Assets[i].Role == ext.MediaAssetRoleVideo {
				fillVideoMetadata(&snap.Assets[i], media.Get("sourceMetadata"))
				break
			}
		}
		if cover := strings.TrimSpace(media.Get("source.coverUrl").String()); cover != "" {
			snap.Assets = append(snap.Assets, imageAsset(ext.MediaAssetRoleThumbnail, cover, ""))
		}
	}
	return snap, nil
}

func vodDetailState(doc gjson.Result) Snapshot {
	raw := doc.Get("status").String()
	source := strings.TrimSpace(doc.Get("videoGenerateTaskInfo.videoGenerateTaskOutput.mediaBasicInfos.0.source.sourceUrl").String())
	switch {
	case raw == "READY":
		return state(ext.TaskStatusStateQueued, raw)
	case raw == "RUNNING":
		return state(ext.TaskStatusStateRunning, raw)
	case (raw == "SUCCESS" || raw == "FINISHED") && source != "":
		return succeededSnapshot(raw, []ext.MediaAsset{videoAsset(source, nil, 0, 0, nil, nil)}, nil)
	case raw == "SUCCESS":
		return succeededSnapshot(raw, nil, nil)
	case raw == "FAILED", raw == "FINISHED":
		return failedSnapshot(raw, "", "")
	}
	return state(ext.TaskStatusStateRunning, raw)
}

func fillVideoMetadata(a *ext.MediaAsset, meta gjson.Result) {
	if a.DurationMillis == nil {
		if millis, ok := scaled(meta.Get("durationInMillisecond"), 1); ok && millis > 0 {
			a.DurationMillis, a.DurationMillisSource = i64(millis), upstreamSource()
		}
	}
	if a.Width == nil || a.Height == nil {
		w, h := meta.Get("video.widthInPixel").Int(), meta.Get("video.heightInPixel").Int()
		if w > 0 && h > 0 {
			a.Width, a.WidthSource = i64(w), upstreamSource()
			a.Height, a.HeightSource = i64(h), upstreamSource()
		}
	}
	if a.Fps == nil {
		if fps, ok := scaled(meta.Get("video.frameRate"), 1); ok && fps > 0 {
			a.Fps, a.FpsSource = i64(fps), upstreamSource()
		}
	}
}

type vodV1 struct{ vodTask }

// PredictUsage handles predict usage.
func (c *vodV1) PredictUsage(req *composite.Request) composite.Usage {
	return (&minimaxV1{}).PredictUsage(req)
}

// DecodeSubmit decodes submit from wire format.
func (c *vodV1) DecodeSubmit(resp Response) (string, Snapshot, error) {
	return c.decodeSubmit(resp)
}

// DecodeStatus decodes status from wire format.
func (c *vodV1) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	raw := doc.Get("status").String()
	if base := doc.Get("base_resp"); base.Exists() && base.Get("status_code").Int() != 0 {
		return failedSnapshot(raw, base.Get("status_code").Raw, base.Get("status_msg").String()), nil
	}
	switch raw {
	case "Preparing", "Queueing", "":
		return state(ext.TaskStatusStateQueued, raw), nil
	case "Success":
		link := strings.TrimSpace(doc.Get("file.download_url").String())
		if link == "" {
			return failedSnapshot(raw, "", "the upstream finished the task without file.download_url"), nil
		}
		a := videoAsset(link, nil, doc.Get("video_width").Int(), doc.Get("video_height").Int(), nil, nil)
		return succeededSnapshot(raw, []ext.MediaAsset{a}, nil), nil
	case "Fail":
		return failedSnapshot(raw, "", ""), nil
	}
	return state(ext.TaskStatusStateRunning, raw), nil
}

type vodV2 struct{ vodTask }

// DecodeSubmit decodes submit from wire format.
func (c *vodV2) DecodeSubmit(resp Response) (string, Snapshot, error) {
	return c.decodeSubmit(resp)
}

// DecodeStatus decodes status from wire format.
func (c *vodV2) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	return decodeMiniMaxV2Status(c.poll.Key, c.submit.Operation, resp.Body)
}

// EncodeReconcile encodes reconcile into wire format.
func (c *vodV2) EncodeReconcile(b Bound, _, _ time.Time) (Call, error) {
	return v2ListCall(c.list, b, c.submit.Operation), nil
}

// MatchReconcile handles match reconcile.
func (c *vodV2) MatchReconcile(b Bound, resp Response) (string, bool, error) {
	return matchV2List(c.list, b, c.submit.Operation, resp)
}

// PredictBodyUsage handles predict body usage.
func (c *vodV2) PredictBodyUsage(body []byte, source SourceFacts) (composite.Usage, bool) {
	return h3BodyPrediction(c.submit.Operation, body, source)
}

// PredictUsage handles predict usage.
func (c *vodV2) PredictUsage(req *composite.Request) composite.Usage {
	return (&minimaxV2{}).PredictUsage(req)
}
