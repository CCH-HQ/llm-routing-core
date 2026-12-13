// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

func init() {
	Register(&minimaxV1{minimaxCallbacks{Declarative: vendorDeclarative("minimax.video.generate")}})
	for _, key := range []string{"minimax.video.generate~v2", "minimax.video.prompt", "minimax.video.remix"} {
		Register(&minimaxV2{minimaxCallbacks: minimaxCallbacks{Declarative: vendorDeclarative(key)}, list: "minimax.video.list~v2"})
	}
}

type minimaxCallbacks struct{ *Declarative }

var (
	_ CallbackInjector = (*minimaxV1)(nil)
	_ CallbackAnswerer = (*minimaxV1)(nil)
	_ CallbackBinder   = (*minimaxV1)(nil)
	_ ContentLocator   = (*minimaxV1)(nil)
	_ CallbackAnswerer = (*minimaxV2)(nil)
)

// InjectCallback handles inject callback.
func (c minimaxCallbacks) InjectCallback(body []byte, callbackURL string) ([]byte, *ext.ClientCallback, error) {
	return replaceCallback(body, "callback_url", "callback_url", callbackURL, asString)
}

// CallbackAnswer handles callback answer.
func (c minimaxCallbacks) CallbackAnswer(_ http.Header, body []byte) ([]byte, string, bool) {
	if !gjson.ValidBytes(body) {
		return nil, "", false
	}
	challenge := gjson.GetBytes(body, "challenge")
	if challenge.Type != gjson.String {
		return nil, "", false
	}
	answer, err := json.Marshal(map[string]string{"challenge": challenge.Str})
	if err != nil {
		return nil, "", false
	}
	return answer, "application/json", true
}

// CallbackUpstreamTaskID handles callback upstream task ID.
func (c minimaxCallbacks) CallbackUpstreamTaskID(_ http.Header, body []byte) (string, bool) {
	if !gjson.ValidBytes(body) {
		return "", false
	}
	id := scalar(gjson.GetBytes(body, "task_id"))
	return id, id != ""
}

func (c minimaxCallbacks) decodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	if code := doc.Get("base_resp.status_code").Int(); code != 0 {
		return "", Snapshot{}, &codecError{key: c.submit.Key, msg: "the upstream rejected the task: " + doc.Get("base_resp.status_msg").String()}
	}
	id := scalar(doc.Get("task_id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, "queued"), nil
}

type minimaxV1 struct{ minimaxCallbacks }

// DecodeSubmit decodes submit from wire format.
func (c *minimaxV1) DecodeSubmit(resp Response) (string, Snapshot, error) {
	return c.decodeSubmit(resp)
}

// DecodeStatus decodes status from wire format.
func (c *minimaxV1) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if code := doc.Get("base_resp.status_code").Int(); code != 0 {
		return failedSnapshot("", doc.Get("base_resp.status_code").String(), doc.Get("base_resp.status_msg").String()), nil
	}
	raw := doc.Get("status").String()
	switch raw {
	case "Preparing", "Queueing", "":
		return state(ext.TaskStatusStateQueued, raw), nil
	case "Success":
		fileID := scalar(doc.Get("file_id"))
		if fileID == "" {
			return failedSnapshot(raw, "", "the upstream finished the task without a file id"), nil
		}
		a := videoAsset("", nil, doc.Get("video_width").Int(), doc.Get("video_height").Int(), nil, nil)
		a.UpstreamFileID = &fileID
		return succeededSnapshot(raw, []ext.MediaAsset{a}, nil), nil
	case "Fail":
		return failedSnapshot(raw, "", doc.Get("base_resp.status_msg").String()), nil
	}
	return state(ext.TaskStatusStateRunning, raw), nil
}

// ResolveContent resolves content.
func (c *minimaxV1) ResolveContent(_ Bound, _ int, asset ext.MediaAsset) (Call, error) {
	if asset.UpstreamFileID == nil || *asset.UpstreamFileID == "" {
		return Call{}, &codecError{key: c.submit.Key, msg: "the video has no file id"}
	}
	return Call{EndpointKey: c.content.Key, Query: url.Values{"file_id": {*asset.UpstreamFileID}}}, nil
}

// LocateContent handles locate content.
func (c *minimaxV1) LocateContent(_ Bound, _ int, _ ext.MediaAsset, resp Response) (Call, error) {
	doc, err := jsonOf(c.content.Key, "file", resp.Body)
	if err != nil {
		return Call{}, err
	}
	if code := doc.Get("base_resp.status_code").Int(); code != 0 {
		return Call{}, &codecError{key: c.content.Key, msg: "the upstream refused the file: " + doc.Get("base_resp.status_msg").String()}
	}
	link := doc.Get("file.download_url").String()
	if link == "" {
		return Call{}, &codecError{key: c.content.Key, msg: "the file answer has no download_url"}
	}
	return Call{URL: link}, nil
}

type minimaxV2 struct {
	minimaxCallbacks
	list string
}

var (
	_ Reconciler         = (*minimaxV2)(nil)
	_ BodyUsagePredictor = (*minimaxV2)(nil)
)

// DecodeSubmit decodes submit from wire format.
func (c *minimaxV2) DecodeSubmit(resp Response) (string, Snapshot, error) {
	return c.decodeSubmit(resp)
}

// DecodeStatus decodes status from wire format.
func (c *minimaxV2) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	return decodeMiniMaxV2Status(c.poll.Key, c.submit.Operation, resp.Body)
}

func v2TaskType(operation string) string {
	switch operation {
	case "video.prompt":
		return "h3_context_ir"
	case "video.remix":
		return "regeneration"
	}
	return "generation"
}

func decodeMiniMaxV2Status(pollKey, operation string, body []byte) (Snapshot, error) {
	doc, err := jsonOf(pollKey, "status", body)
	if err != nil {
		return Snapshot{}, err
	}
	task := doc.Get("task")
	if !task.Get("status").Exists() {
		return Snapshot{}, errNoStatus(pollKey, "task.status")
	}
	raw := task.Get("status").String()
	switch raw {
	case "queued":
		return state(ext.TaskStatusStateQueued, raw), nil
	case "succeeded":
		if operation == "video.prompt" || task.Get("task_type").String() == "h3_context_ir" {
			prompt := task.Get("content.prompt").String()
			if prompt == "" {
				return failedSnapshot(raw, "", "the upstream finished the context task without a prompt"), nil
			}
			return succeededSnapshot(raw, []ext.MediaAsset{TextAsset(prompt)}, tokenUsage(task.Get("usage"))), nil
		}
		link := task.Get("content.url").String()
		if link == "" {
			return failedSnapshot(raw, "", "the upstream finished the task without a video URL"), nil
		}
		millis := secondsMillis(task.Get("usage.output_seconds"))
		if millis == nil {
			millis = secondsMillis(task.Get("duration"))
		}
		w, h, _ := mediashape.SizeOf(task.Get("resolution").String(), task.Get("ratio").String())
		assets := []ext.MediaAsset{videoAsset(link, millis, w, h, nil, nil)}
		return succeededSnapshot(raw, assets, videoUsage(segmentsOf(assets)...)), nil
	case "failed":
		return failedSnapshot(raw, task.Get("error.code").String(), task.Get("error.message").String()), nil
	case "cancelled", "canceled":
		return cancelledSnapshot(raw), nil
	}
	return state(ext.TaskStatusStateRunning, raw), nil
}

// EncodeReconcile encodes reconcile into wire format.
func (c *minimaxV2) EncodeReconcile(b Bound, _, _ time.Time) (Call, error) {
	return v2ListCall(c.list, b, c.submit.Operation), nil
}

// MatchReconcile handles match reconcile.
func (c *minimaxV2) MatchReconcile(b Bound, resp Response) (string, bool, error) {
	return matchV2List(c.list, b, c.submit.Operation, resp)
}

func v2ListCall(list string, b Bound, operation string) Call {
	q := url.Values{"page_num": {"1"}, "page_size": {"100"}, "filter.task_type": {v2TaskType(operation)}}
	if b.UpstreamModel != "" {
		q.Set("filter.model", b.UpstreamModel)
	}
	return Call{EndpointKey: list, Query: q}
}

func matchV2List(list string, b Bound, operation string, resp Response) (string, bool, error) {
	doc, err := jsonOf(list, "list", resp.Body)
	if err != nil {
		return "", false, err
	}
	from, to := ReconcileWindow(b)
	taskType := v2TaskType(operation)
	var candidates []string
	for _, item := range doc.Get("items").Array() {
		if b.UpstreamModel != "" && item.Get("model").String() != "" && item.Get("model").String() != b.UpstreamModel {
			continue
		}
		if t := item.Get("task_type").String(); t != "" && t != taskType {
			continue
		}
		if !within(unixTime(item.Get("created_at")), from, to) {
			continue
		}
		if id := scalar(item.Get("id")); id != "" {
			candidates = append(candidates, id)
		}
	}
	id, ok := matchOne(candidates)
	return id, ok, nil
}

// PredictBodyUsage handles predict body usage.
func (c *minimaxV2) PredictBodyUsage(body []byte, source SourceFacts) (composite.Usage, bool) {
	return h3BodyPrediction(c.submit.Operation, body, source)
}

const h3MaxMillis = 15_000

func h3BodyPrediction(operation string, body []byte, source SourceFacts) (composite.Usage, bool) {
	if operation != "video.remix" {
		return composite.Usage{}, false
	}
	millis := int64(h3MaxMillis)
	if source.VideoMillis > 0 {
		millis = source.VideoMillis
	}
	tier := gjson.GetBytes(body, "resolution").String()
	if tier == "" {
		tier = "2K"
	}
	w, h, ok := mediashape.SizeOf(tier, gjson.GetBytes(body, "ratio").String())
	if !ok {
		w, h, _ = mediashape.SizeOf("2K", "16:9")
	}
	return composite.Usage{Ext: ext.UsageExtension{VideoOutputs: []ext.VideoOutputSegment{segment(millis, w, h, nil, nil, "")}}}, true
}
