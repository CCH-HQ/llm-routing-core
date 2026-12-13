// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"context"
	"net/http"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	Register(&klingVideo{Declarative: vendorDeclarative("kling.video.generate")})
	Register(&klingVideo{Declarative: vendorDeclarative("kling.video.generate~image2video")})
}

type klingVideo struct{ *Declarative }

var (
	_ CallbackInjector = (*klingVideo)(nil)
	_ CallbackBinder   = (*klingVideo)(nil)
	_ CallbackVerifier = (*klingVideo)(nil)
)

// DecodeSubmit decodes submit from wire format.
func (c *klingVideo) DecodeSubmit(resp Response) (string, Snapshot, error) {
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
	return id, klingSnapshot(doc.Get("data")), nil
}

// DecodeStatus decodes status from wire format.
func (c *klingVideo) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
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
	return klingSnapshot(doc.Get("data")), nil
}

func klingSnapshot(data gjson.Result) Snapshot {
	raw := data.Get("task_status").String()
	switch raw {
	case "submitted", "":
		return state(ext.TaskStatusStateQueued, raw)
	case "succeed", "succeeded":
		var assets []ext.MediaAsset
		for _, v := range data.Get("task_result.videos").Array() {
			if link := v.Get("url").String(); link != "" {
				assets = append(assets, videoAsset(link, secondsMillis(v.Get("duration")), 0, 0, nil, nil))
			}
		}
		if len(assets) == 0 {
			return failedSnapshot(raw, "", "the upstream finished the task without a video")
		}
		return succeededSnapshot(raw, assets, nil)
	case "failed":
		return failedSnapshot(raw, "", data.Get("task_status_msg").String())
	}
	return state(ext.TaskStatusStateRunning, raw)
}

// InjectCallback handles inject callback.
func (c *klingVideo) InjectCallback(body []byte, callbackURL string) ([]byte, *ext.ClientCallback, error) {
	return replaceCallback(body, "callback_url", "callback_url", callbackURL, asString)
}

// VerifyCallback handles verify callback.
func (c *klingVideo) VerifyCallback(ctx context.Context, in CallbackRequest, keys CallbackKeys) (CallbackVerification, error) {
	secret, ok, err := keys.SigningSecret(ctx)
	if err != nil {
		return "", err
	}
	if !ok {
		return CallbackUnsigned, nil
	}
	if err := verifyStandardWebhooks(secret, in); err != nil {
		return "", err
	}
	return CallbackSigned, nil
}

// CallbackUpstreamTaskID handles callback upstream task ID.
func (c *klingVideo) CallbackUpstreamTaskID(_ http.Header, body []byte) (string, bool) {
	if !gjson.ValidBytes(body) {
		return "", false
	}
	doc := gjson.ParseBytes(body)
	id := scalar(doc.Get("task_id"))
	if id == "" {
		id = scalar(doc.Get("data.task_id"))
	}
	return id, id != ""
}
