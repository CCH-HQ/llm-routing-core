// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"bytes"
	"net/http"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

const xaiTicksPerMicro = 10_000

func init() {
	Register(&xaiVideo{Declarative: vendorDeclarative("xai.video.generate")})
}

type xaiVideo struct{ *Declarative }

// DecodeSubmit decodes submit from wire format.
func (c *xaiVideo) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("request_id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, ""), nil
}

// DecodeStatus decodes status from wire format.
func (c *xaiVideo) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	if resp.Status == http.StatusAccepted && len(bytes.TrimSpace(resp.Body)) == 0 {
		return state(ext.TaskStatusStateRunning, "pending"), nil
	}
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	raw := doc.Get("status").String()
	video := doc.Get("video")
	switch {
	case raw == "expired":
		return expiredSnapshot(raw, "the video generation request expired"), nil
	case raw == "failed":
		return failedSnapshot(raw, doc.Get("error.code").String(), doc.Get("error.message").String()), nil
	case raw == "done" || raw == "" && video.Get("url").String() != "":
		if video.Get("respect_moderation").Exists() && !video.Get("respect_moderation").Bool() {
			snap := failedSnapshot(raw, "content_policy", "the video was blocked by the upstream content moderation")
			return snap, nil
		}
		link := video.Get("url").String()
		if link == "" {
			link = video.Get("file_output.public_url").String()
		}
		if link == "" {
			if se := video.Get("storage_error"); se.Exists() && se.Type != gjson.Null {
				return failedSnapshot(raw, se.Get("code").String(), se.Get("message").String()), nil
			}

			if video.Get("file_output.file_id").String() != "" || (raw == "done" && video.Get("duration").Int() > 0) {
				return succeededSnapshot(raw, nil, reportedCostUsage(doc.Get("usage.cost_in_usd_ticks"), 1, xaiTicksPerMicro)), nil
			}
			return failedSnapshot(raw, "", "the upstream finished the video without a download address"), nil
		}
		a := videoAsset(link, secondsMillis(video.Get("duration")), 0, 0, nil, nil)
		a.UpstreamExpiresAt = unixTime(video.Get("file_output.public_url_expires_at"))
		return succeededSnapshot(raw, []ext.MediaAsset{a}, reportedCostUsage(doc.Get("usage.cost_in_usd_ticks"), 1, xaiTicksPerMicro)), nil
	}
	snap := state(ext.TaskStatusStateRunning, raw)
	snap.Status.ProgressPpm = percentPpm(doc.Get("progress"))
	return snap, nil
}
