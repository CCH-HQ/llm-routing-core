// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/url"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

func init() {
	Register(&dashscopeVideo{Declarative: vendorDeclarative("dashscope.video.generate")})
	Register(&dashscopeVideo{Declarative: vendorDeclarative("dashscope.video.generate~kf2v")})
}

type dashscopeVideo struct{ *Declarative }

var _ Reconciler = (*dashscopeVideo)(nil)

// DecodeSubmit decodes submit from wire format.
func (c *dashscopeVideo) DecodeSubmit(resp Response) (string, Snapshot, error) {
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
func (c *dashscopeVideo) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if !doc.Get("output.task_status").Exists() {
		return Snapshot{}, errNoStatus(c.poll.Key, "output.task_status")
	}
	return c.decode(doc), nil
}

func (c *dashscopeVideo) decode(doc gjson.Result) Snapshot {
	out := doc.Get("output")
	raw := out.Get("task_status").String()
	switch raw {
	case "PENDING", "":
		return state(ext.TaskStatusStateQueued, raw)
	case "SUCCEEDED":
		link := out.Get("video_url").String()
		if link == "" {
			return failedSnapshot(raw, "", "the upstream finished the task without a video URL")
		}
		usage := doc.Get("usage")
		millis := secondsMillis(usage.Get("output_video_duration"))
		if millis == nil {
			millis = secondsMillis(usage.Get("duration"))
		}
		w, h := dashscopeSize(usage)
		var fps *int64
		if f := usage.Get("fps"); f.Exists() {
			fps = i64(f.Int())
		}
		a := videoAsset(link, millis, w, h, fps, nil)
		count := usage.Get("video_count").Int()
		if count <= 1 {
			count = 1
		}
		var u = videoUsage(segmentsOf([]ext.MediaAsset{a})...)
		if u != nil && count > 1 {
			seg := u.Ext.VideoOutputs[0]
			u.Ext.VideoOutputs = nil
			for range count {
				u.Ext.VideoOutputs = append(u.Ext.VideoOutputs, seg)
			}
		}
		return succeededSnapshot(raw, []ext.MediaAsset{a}, u)
	case "FAILED":
		return failedSnapshot(raw, out.Get("code").String(), out.Get("message").String())
	case "CANCELED", "CANCELLED":
		return cancelledSnapshot(raw)
	case "UNKNOWN":
		return expiredSnapshot(raw, "the upstream no longer knows the task")
	}
	return state(ext.TaskStatusStateRunning, raw)
}

const dashscopeListTimeLayout = "20060102150405"

// EncodeReconcile encodes reconcile into wire format.
func (c *dashscopeVideo) EncodeReconcile(b Bound, from, to time.Time) (Call, error) {
	q := url.Values{
		"start_time": {from.In(dashscopeZone).Format(dashscopeListTimeLayout)},
		"end_time":   {to.In(dashscopeZone).Format(dashscopeListTimeLayout)},
		"page_no":    {"1"},
		"page_size":  {"100"},
	}
	if b.UpstreamModel != "" {
		q.Set("model_name", b.UpstreamModel)
	}
	return Call{EndpointKey: "dashscope.video.list", Query: q}, nil
}

// MatchReconcile handles match reconcile.
func (c *dashscopeVideo) MatchReconcile(b Bound, resp Response) (string, bool, error) {
	doc, err := jsonOf("dashscope.video.list", "list", resp.Body)
	if err != nil {
		return "", false, err
	}
	from, to := ReconcileWindow(b)
	var candidates []string
	for _, item := range doc.Get("data").Array() {
		if b.UpstreamModel != "" && item.Get("model_name").String() != "" && item.Get("model_name").String() != b.UpstreamModel {
			continue
		}
		if !within(unixTime(item.Get("gmt_create")), from, to) {
			continue
		}
		if id := scalar(item.Get("task_id")); id != "" {
			candidates = append(candidates, id)
		}
	}
	id, ok := matchOne(candidates)
	return id, ok, nil
}

func dashscopeSize(usage gjson.Result) (int64, int64) {
	if w, h, ok := mediashape.ParseSize(usage.Get("size").String()); ok {
		return w, h
	}
	if sr := usage.Get("SR").Int(); sr > 0 {
		return mediashape.SizeFromShortEdge(sr, usage.Get("ratio").String())
	}
	return 0, 0
}
