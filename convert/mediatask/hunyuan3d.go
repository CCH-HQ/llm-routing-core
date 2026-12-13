// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	Register(&hunyuan3D{Declarative: vendorDeclarative("hunyuan3d.model3d.generate")})
	Register(&hunyuan3D{Declarative: vendorDeclarative("hunyuan3d.model3d.generate~rapid")})
}

type hunyuan3D struct{ *Declarative }

// DecodeSubmit decodes submit from wire format.
func (c *hunyuan3D) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	r := doc.Get("Response")
	if e := r.Get("Error"); e.Exists() {
		return "", Snapshot{}, &codecError{key: c.submit.Key, msg: "the upstream rejected the job: " + e.Get("Code").String() + " " + e.Get("Message").String()}
	}
	id := scalar(r.Get("JobId"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, "WAIT"), nil
}

// ClientTaskID handles client task ID.
func (c *hunyuan3D) ClientTaskID(_, publicID string) string { return publicID }

// DecodeStatus decodes status from wire format.
func (c *hunyuan3D) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	r := doc.Get("Response")
	if e := r.Get("Error"); e.Exists() {

		return failedSnapshot("", e.Get("Code").String(), e.Get("Message").String()), nil
	}
	raw := r.Get("Status").String()
	switch raw {
	case "":
		return Snapshot{}, errNoStatus(c.poll.Key, "Response.Status")
	case "WAIT":
		return state(ext.TaskStatusStateQueued, raw), nil
	case "DONE":
		assets := hunyuanAssets(r.Get("ResultFile3Ds"))
		if len(assets) == 0 {
			return failedSnapshot(raw, "", "the upstream finished the job without a model"), nil
		}
		return succeededSnapshot(raw, assets, creditsUsage(1, r.Get("ResultCreditConsumed"))), nil
	case "FAIL":
		return failedSnapshot(raw, r.Get("ErrorCode").String(), r.Get("ErrorMessage").String()), nil
	}
	return state(ext.TaskStatusStateRunning, raw), nil
}

func hunyuanAssets(files gjson.Result) []ext.MediaAsset {
	var assets, videos, previews []ext.MediaAsset
	for _, f := range files.Array() {
		link := f.Get("Url").String()
		kind := strings.ToLower(f.Get("Type").String())
		switch {
		case link == "":
		case kind == "gif" || kind == "image":
			previews = append(previews, imageAsset(ext.MediaAssetRoleThumbnail, link, ""))
		case kind == "mp4":
			video := videoAsset(link, nil, 0, 0, nil, nil)
			video.Role = ext.MediaAssetRolePreviewVideo
			videos = append(videos, video)
		default:
			a := meshAsset(ext.MediaAssetRoleMesh, link, kind)
			if urlExtension(link) == "zip" {

				mime := "application/zip"
				a.MIMEType = &mime
			}
			assets = append(assets, a)
		}
		if p := f.Get("PreviewImageUrl").String(); p != "" && len(previews) == 0 {
			previews = append(previews, imageAsset(ext.MediaAssetRoleThumbnail, p, ""))
		}
	}
	assets = append(assets, videos...)
	if len(assets) == 0 {
		return nil
	}
	if len(previews) > 0 {
		assets = append(assets, previews[0])
	}
	return assets
}
