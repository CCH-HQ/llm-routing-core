// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"
	"net/url"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

func init() {
	Register(&arkVideo{Declarative: vendorDeclarative("ark.video.generate")})
}

type arkVideo struct{ *Declarative }

var (
	_ CallbackInjector = (*arkVideo)(nil)
	_ CallbackBinder   = (*arkVideo)(nil)
	_ Reconciler       = (*arkVideo)(nil)
)

// DecodeSubmit decodes submit from wire format.
func (c *arkVideo) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, "queued"), nil
}

// DecodeStatus decodes status from wire format.
func (c *arkVideo) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if !doc.Get("status").Exists() {
		return Snapshot{}, errNoStatus(c.poll.Key, "status")
	}
	return arkSnapshot(doc), nil
}

func arkSnapshot(doc gjson.Result) Snapshot {
	raw := doc.Get("status").String()
	switch raw {
	case "queued":
		return state(ext.TaskStatusStateQueued, raw)
	case "succeeded":
		link := doc.Get("content.video_url").String()
		if link == "" {
			return failedSnapshot(raw, "", "the upstream finished the task without a video URL")
		}
		w, h, _ := mediashape.SizeOf(doc.Get("resolution").String(), doc.Get("ratio").String())
		var fps *int64
		if f := doc.Get("framespersecond"); f.Exists() {
			fps = i64(f.Int())
		}
		var audio *bool
		if a := doc.Get("generate_audio"); a.Exists() {
			v := a.Bool()
			audio = &v
		}
		video := videoAsset(link, secondsMillis(doc.Get("duration")), w, h, fps, audio)
		assets := []ext.MediaAsset{video}
		if last := doc.Get("content.last_frame_url").String(); last != "" {
			assets = append(assets, imageAsset(ext.MediaAssetRoleImage, last, ""))
		}
		var usage *composite.Usage
		if tokens := doc.Get("usage.completion_tokens"); tokens.Exists() && tokens.Int() >= 0 {

			usage = videoTokenUsage(tokens.Int())
			if total := doc.Get("usage.total_tokens").Int(); total > tokens.Int() {
				usage.Tokens.InputTokens.Total = i64(total - tokens.Int())
			}
			if seg := segmentsOf(assets); videoUsage(seg...) != nil {
				usage.Ext.VideoOutputs = seg
			}
		} else {
			usage = videoUsage(segmentsOf(assets)...)
		}
		return succeededSnapshot(raw, assets, usage)
	case "failed":
		return failedSnapshot(raw, doc.Get("error.code").String(), doc.Get("error.message").String())
	case "cancelled", "canceled":
		return cancelledSnapshot(raw)
	case "expired":
		return expiredSnapshot(raw, doc.Get("error.message").String())
	}
	return state(ext.TaskStatusStateRunning, raw)
}

func videoTokenUsage(tokens int64) *composite.Usage {
	u := &composite.Usage{Ext: ext.UsageExtension{VideoOutputTokens: i64(tokens)}}
	u.Tokens.OutputTokens.Total = i64(tokens)
	return u
}

// InjectCallback handles inject callback.
func (c *arkVideo) InjectCallback(body []byte, callbackURL string) ([]byte, *ext.ClientCallback, error) {
	return replaceCallback(body, "callback_url", "callback_url", callbackURL, asString)
}

// CallbackUpstreamTaskID handles callback upstream task ID.
func (c *arkVideo) CallbackUpstreamTaskID(_ http.Header, body []byte) (string, bool) {
	if !gjson.ValidBytes(body) {
		return "", false
	}
	id := scalar(gjson.GetBytes(body, "id"))
	return id, id != ""
}

// EncodeReconcile encodes reconcile into wire format.
func (c *arkVideo) EncodeReconcile(b Bound, _, _ time.Time) (Call, error) {
	q := url.Values{"page_num": {"1"}, "page_size": {"100"}}
	if b.UpstreamModel != "" {
		q.Set("filter.model", b.UpstreamModel)
	}
	return Call{EndpointKey: "ark.video.list", Query: q}, nil
}

// MatchReconcile handles match reconcile.
func (c *arkVideo) MatchReconcile(b Bound, resp Response) (string, bool, error) {
	doc, err := jsonOf("ark.video.list", "list", resp.Body)
	if err != nil {
		return "", false, err
	}
	from, to := ReconcileWindow(b)
	var candidates []string
	for _, item := range doc.Get("items").Array() {
		if b.UpstreamModel != "" && item.Get("model").String() != "" && item.Get("model").String() != b.UpstreamModel {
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
