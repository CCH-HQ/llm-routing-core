// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"bytes"
	"net/url"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

var openAIVideoSubmitEndpoints = []string{"openai.video.generate", "openai.video.remix", "openai.video.edit", "openai.video.extend"}

func init() {
	for _, key := range openAIVideoSubmitEndpoints {
		Register(&openAIVideo{Declarative: vendorDeclarative(key)})
	}
}

type openAIVideo struct{ *Declarative }

var _ Reconciler = (*openAIVideo)(nil)

// DecodeSubmit decodes submit from wire format.
func (c *openAIVideo) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, c.decodeVideo(doc), nil
}

// DecodeStatus decodes status from wire format.
func (c *openAIVideo) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if !doc.Get("status").Exists() {
		return Snapshot{}, errNoStatus(c.poll.Key, "status")
	}
	return c.decodeVideo(doc), nil
}

func (c *openAIVideo) decodeVideo(doc gjson.Result) Snapshot {
	raw := doc.Get("status").String()
	var snap Snapshot
	switch raw {
	case "queued":
		snap = state(ext.TaskStatusStateQueued, raw)
	case "completed":
		millis := secondsMillis(doc.Get("seconds"))
		w, h, _ := mediashape.ParseSize(doc.Get("size").String())
		expires := unixTime(doc.Get("expires_at"))
		video := videoAsset("", millis, w, h, nil, nil)
		video.UpstreamExpiresAt = expires
		thumb := imageAsset(ext.MediaAssetRoleThumbnail, "", "image/webp")
		thumb.UpstreamExpiresAt = expires
		assets := []ext.MediaAsset{video, thumb}
		snap = succeededSnapshot(raw, assets, videoUsage(segmentsOf(assets)...))
		snap.Status.UpstreamExpiresAt = expires
		return snap
	case "failed":
		return failedSnapshot(raw, doc.Get("error.code").String(), doc.Get("error.message").String())
	default:
		snap = state(ext.TaskStatusStateRunning, raw)
	}
	snap.Status.ProgressPpm = percentPpm(doc.Get("progress"))
	return snap
}

// ResolveContent resolves content.
func (c *openAIVideo) ResolveContent(b Bound, index int, asset ext.MediaAsset) (Call, error) {
	call, err := bindingCall(c.content, b)
	if err != nil {
		return Call{}, err
	}
	variant := "video"
	if asset.Role == ext.MediaAssetRoleThumbnail {
		variant = "thumbnail"
	}
	call.Query = url.Values{"variant": {variant}}
	return call, nil
}

// EncodeReconcile encodes reconcile into wire format.
func (c *openAIVideo) EncodeReconcile(_ Bound, _, _ time.Time) (Call, error) {
	return Call{EndpointKey: "openai.video.list", Query: url.Values{"order": {"desc"}, "limit": {"100"}}}, nil
}

// MatchReconcile handles match reconcile.
func (c *openAIVideo) MatchReconcile(b Bound, resp Response) (string, bool, error) {
	doc, err := jsonOf("openai.video.list", "list", resp.Body)
	if err != nil {
		return "", false, err
	}
	from, to := ReconcileWindow(b)
	var candidates []string
	for _, item := range doc.Get("data").Array() {
		if !within(unixTime(item.Get("created_at")), from, to) {
			continue
		}
		if len(b.PromptSHA256) > 0 && !bytes.Equal(PromptDigest(item.Get("prompt").String()), b.PromptSHA256) {
			continue
		}
		if id := scalar(item.Get("id")); id != "" {
			candidates = append(candidates, id)
		}
	}
	id, ok := matchOne(candidates)
	return id, ok, nil
}

func errNoTaskID(key string) error {
	return &codecError{key: key, msg: "the submit answer has no task id"}
}

func errNoStatus(key, path string) error {
	return &codecError{key: key, msg: "the status answer has no status at " + path}
}

type codecError struct{ key, msg string }

func (e *codecError) Error() string { return "mediatask: " + e.key + ": " + e.msg }
