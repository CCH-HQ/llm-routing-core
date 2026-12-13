// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

func init() {
	Register(&lumaVideo{Declarative: vendorDeclarative("luma.video.generate")})
}

type lumaVideo struct{ *Declarative }

var (
	_ CallbackInjector = (*lumaVideo)(nil)
	_ CallbackBinder   = (*lumaVideo)(nil)
)

// DecodeSubmit decodes submit from wire format.
func (c *lumaVideo) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, lumaSnapshot(doc), nil
}

// DecodeStatus decodes status from wire format.
func (c *lumaVideo) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if !doc.Get("state").Exists() {
		return Snapshot{}, errNoStatus(c.poll.Key, "state")
	}
	return lumaSnapshot(doc), nil
}

func lumaSnapshot(doc gjson.Result) Snapshot {
	raw := doc.Get("state").String()
	switch raw {
	case "queued", "":
		return state(ext.TaskStatusStateQueued, raw)
	case "completed":
		link := doc.Get("assets.video").String()
		if link == "" {
			return failedSnapshot(raw, "", "the upstream finished the generation without a video")
		}
		req := doc.Get("request")
		w, h, _ := mediashape.SizeOf(req.Get("resolution").String(), req.Get("aspect_ratio").String())
		assets := []ext.MediaAsset{videoAsset(link, secondsMillis(req.Get("duration")), w, h, nil, nil)}
		if img := doc.Get("assets.image").String(); img != "" {
			assets = append(assets, imageAsset(ext.MediaAssetRoleThumbnail, img, ""))
		}
		return succeededSnapshot(raw, assets, videoUsage(segmentsOf(assets)...))
	case "failed":
		reason := doc.Get("failure_reason").String()
		code := ""
		rl := strings.ToLower(reason)
		if strings.Contains(rl, "moderation") || strings.Contains(rl, "blacklisted") || strings.Contains(rl, "safety") {
			code = "content_policy"
		}
		return failedSnapshot(raw, code, reason)
	}
	return state(ext.TaskStatusStateRunning, raw)
}

// InjectCallback handles inject callback.
func (c *lumaVideo) InjectCallback(body []byte, callbackURL string) ([]byte, *ext.ClientCallback, error) {
	return replaceCallback(body, "callback_url", "callback_url", callbackURL, asString)
}

// CallbackUpstreamTaskID handles callback upstream task ID.
func (c *lumaVideo) CallbackUpstreamTaskID(_ http.Header, body []byte) (string, bool) {
	if !gjson.ValidBytes(body) {
		return "", false
	}
	id := scalar(gjson.GetBytes(body, "id"))
	return id, id != ""
}
