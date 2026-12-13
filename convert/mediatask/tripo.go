// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	Register(&tripoModel3D{Declarative: vendorDeclarative("tripo.model3d.generate")})
}

type tripoModel3D struct{ *Declarative }

// DecodeSubmit decodes submit from wire format.
func (c *tripoModel3D) DecodeSubmit(resp Response) (string, Snapshot, error) {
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
	return id, state(ext.TaskStatusStateQueued, "queued"), nil
}

// DecodeStatus decodes status from wire format.
func (c *tripoModel3D) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if code := doc.Get("code").Int(); code != 0 {
		return failedSnapshot("", doc.Get("code").String(), doc.Get("message").String()), nil
	}
	data := doc.Get("data")
	raw := data.Get("status").String()
	if raw == "" {
		return Snapshot{}, errNoStatus(c.poll.Key, "data.status")
	}
	switch raw {
	case "queued":
		return state(ext.TaskStatusStateQueued, raw), nil
	case "success":
		assets := tripoAssets(data)
		if len(assets) == 0 {
			return failedSnapshot(raw, "", "the upstream finished the task without a model"), nil
		}
		credits := data.Get("credits_consumed")
		if !credits.Exists() {
			credits = data.Get("consumed_credit")
		}
		return succeededSnapshot(raw, assets, creditsUsage(1, credits)), nil
	case "failed":
		code := data.Get("error_code").String()
		if data.Get("error_code").Int() == 2008 {
			code = "content_policy"
		}
		errMsg := data.Get("error_msg").String()
		if errMsg == "" {
			errMsg = data.Get("error_message").String()
		}
		return failedSnapshot(raw, code, errMsg), nil
	case "banned":
		snap := failedSnapshot(raw, "banned", "the upstream rejected the content")
		return snap, nil
	case "expired":
		return expiredSnapshot(raw, "the upstream no longer has the task"), nil
	case "cancelled":
		return cancelledSnapshot(raw), nil
	}
	snap := state(ext.TaskStatusStateRunning, raw)
	snap.Status.ProgressPpm = percentPpm(data.Get("progress"))
	return snap, nil
}

func tripoAssets(data gjson.Result) []ext.MediaAsset {
	out := data.Get("output")
	var assets []ext.MediaAsset
	seen := map[string]bool{}
	for _, src := range []gjson.Result{out, data} {
		for _, field := range []string{"pbr_model", "model", "model_url", "base_model"} {
			link := src.Get(field).String()
			if link == "" || seen[link] {
				continue
			}
			seen[link] = true
			format := urlExtension(link)
			if format == "" {
				format = "glb"
			}
			assets = append(assets, meshAsset(ext.MediaAssetRoleMesh, link, format))
		}
	}
	for _, src := range []gjson.Result{out, data} {
		for _, field := range []string{"rendered_image", "rendered_image_url"} {
			if link := src.Get(field).String(); link != "" {
				assets = append(assets, imageAsset(ext.MediaAssetRoleThumbnail, link, ""))
				return assets
			}
		}
	}
	return assets
}
