// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func init() {
	Register(&replicatePrediction{Declarative: vendorDeclarative("replicate.video.generate")})
	Register(&replicatePrediction{Declarative: vendorDeclarative("replicate.model3d.generate")})
}

type replicatePrediction struct{ *Declarative }

var (
	_ CallbackInjector     = (*replicatePrediction)(nil)
	_ CallbackBinder       = (*replicatePrediction)(nil)
	_ CallbackVerifier     = (*replicatePrediction)(nil)
	_ UpstreamSecretSource = (*replicatePrediction)(nil)
	_ Reconciler           = (*replicatePrediction)(nil)
)

// DecodeSubmit decodes submit from wire format.
func (c *replicatePrediction) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, c.decode(doc), nil
}

// DecodeStatus decodes status from wire format.
func (c *replicatePrediction) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if !doc.Get("status").Exists() {
		return Snapshot{}, errNoStatus(c.poll.Key, "status")
	}
	return c.decode(doc), nil
}

func (c *replicatePrediction) decode(doc gjson.Result) Snapshot {
	raw := doc.Get("status").String()
	switch raw {
	case "starting", "":
		return state(ext.TaskStatusStateQueued, raw)
	case "succeeded":
		links := outputLinks(doc.Get("output"))
		if len(links) == 0 {
			return failedSnapshot(raw, "", "the upstream finished the prediction without an output")
		}
		if c.role == ext.MediaAssetRoleMesh {
			return succeededSnapshot(raw, model3DAssets(links), creditsUsage(1, gjson.Result{}))
		}
		assets := make([]ext.MediaAsset, 0, len(links))
		for _, link := range links {
			if mt, b64, ok := structure.ParseDataURL(link); ok {
				assets = append(assets, ext.MediaAsset{Role: c.role, Data: b64, MIMEType: text(mt)})
				continue
			}
			a := ext.MediaAsset{Role: c.role, UpstreamURL: text(link)}
			assets = append(assets, a)
		}
		return succeededSnapshot(raw, assets, nil)
	case "failed", "aborted":
		return failedSnapshot(raw, "", doc.Get("error").String())
	case "canceled":
		return cancelledSnapshot(raw)
	}
	return state(ext.TaskStatusStateRunning, raw)
}

func outputLinks(out gjson.Result) []string {
	var links []string
	add := func(v gjson.Result) {
		if v.Type == gjson.String && v.Str != "" {
			links = append(links, v.Str)
		}
	}
	switch {
	case out.IsArray():
		for _, o := range out.Array() {
			add(o)
		}
	case out.IsObject():
		out.ForEach(func(_, v gjson.Result) bool {
			if v.IsArray() {
				for _, o := range v.Array() {
					add(o)
				}
			} else {
				add(v)
			}
			return true
		})
	default:
		add(out)
	}
	return links
}

func model3DAssets(links []string) []ext.MediaAsset {
	var meshes, others []ext.MediaAsset
	for _, link := range links {
		if mt, b64, ok := structure.ParseDataURL(link); ok {
			switch {
			case strings.HasPrefix(mt, "image/"):
				others = append(others, ext.MediaAsset{Role: ext.MediaAssetRoleThumbnail, Data: b64, MIMEType: text(mt)})
			case strings.HasPrefix(mt, "video/"):
				others = append(others, ext.MediaAsset{Role: ext.MediaAssetRolePreviewVideo, Data: b64, MIMEType: text(mt)})
			default:
				format := "glb"
				if mt == "model/obj" {
					format = "obj"
				}
				meshes = append(meshes, ext.MediaAsset{Role: ext.MediaAssetRoleMesh, Data: b64, MIMEType: text(mt), Format: text(format)})
			}
			continue
		}
		ext3 := strings.ToLower(strings.TrimPrefix(path.Ext(strings.SplitN(link, "?", 2)[0]), "."))
		switch {
		case meshMIME(ext3) != "":
			meshes = append(meshes, meshAsset(ext.MediaAssetRoleMesh, link, ext3))
		case ext3 == "mp4" || ext3 == "webm":
			others = append(others, ext.MediaAsset{Role: ext.MediaAssetRolePreviewVideo, UpstreamURL: text(link)})
		case ext3 == "png" || ext3 == "jpg" || ext3 == "jpeg" || ext3 == "webp":
			others = append(others, imageAsset(ext.MediaAssetRoleThumbnail, link, ""))
		default:
			others = append(others, ext.MediaAsset{Role: ext.MediaAssetRoleMesh, UpstreamURL: text(link), Format: text(ext3)})
		}
	}
	return append(meshes, others...)
}

// InjectCallback handles inject callback.
func (c *replicatePrediction) InjectCallback(body []byte, callbackURL string) ([]byte, *ext.ClientCallback, error) {
	out, client, err := replaceCallback(body, "webhook", "webhook", callbackURL, asString)
	if err != nil {
		return nil, nil, err
	}
	if callbackURL == "" {
		out, err = sjson.DeleteBytes(out, "webhook_events_filter")
		if err != nil {
			return nil, nil, err
		}
		return out, client, nil
	}
	out, err = setJSON(out, "webhook_events_filter", []string{"completed"})
	if err != nil {
		return nil, nil, err
	}
	return out, client, nil
}

// VerifyCallback handles verify callback.
func (c *replicatePrediction) VerifyCallback(ctx context.Context, in CallbackRequest, keys CallbackKeys) (CallbackVerification, error) {
	secret, err := keys.UpstreamSecret(ctx, false)
	if err != nil {
		return "", err
	}
	if err := verifyStandardWebhooks(secret, in); err == nil {
		return CallbackSigned, nil
	} else if !errors.Is(err, ErrCallbackRejected) {
		return "", err
	}
	fresh, err := keys.UpstreamSecret(ctx, true)
	if err != nil {
		return "", err
	}
	if err := verifyStandardWebhooks(fresh, in); err != nil {
		return "", err
	}
	return CallbackSigned, nil
}

// SecretPath handles secret path.
func (c *replicatePrediction) SecretPath() string { return "/v1/webhooks/default/secret" }

// DecodeSecret decodes secret from wire format.
func (c *replicatePrediction) DecodeSecret(resp Response) (string, error) {
	doc, err := jsonOf(c.submit.Key, "webhook secret", resp.Body)
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(doc.Get("key").String())
	if key == "" {
		return "", &codecError{key: c.submit.Key, msg: "the webhook secret answer has no key"}
	}
	return key, nil
}

// CallbackUpstreamTaskID handles callback upstream task ID.
func (c *replicatePrediction) CallbackUpstreamTaskID(_ http.Header, body []byte) (string, bool) {
	if !gjson.ValidBytes(body) {
		return "", false
	}
	id := scalar(gjson.GetBytes(body, "id"))
	return id, id != ""
}

// EncodeReconcile encodes reconcile into wire format.
func (c *replicatePrediction) EncodeReconcile(_ Bound, _, _ time.Time) (Call, error) {
	return Call{EndpointKey: "replicate.video.list"}, nil
}

// MatchReconcile handles match reconcile.
func (c *replicatePrediction) MatchReconcile(b Bound, resp Response) (string, bool, error) {
	doc, err := jsonOf("replicate.video.list", "list", resp.Body)
	if err != nil {
		return "", false, err
	}
	from, to := ReconcileWindow(b)
	var candidates []string
	for _, item := range doc.Get("results").Array() {
		if !within(rfc3339(item.Get("created_at")), from, to) {
			continue
		}
		if b.UpstreamModel != "" && item.Get("model").String() != "" && !replicateSameModel(item.Get("model").String(), b.UpstreamModel) {
			continue
		}
		if len(b.PromptSHA256) > 0 && item.Get("input.prompt").Exists() && !bytes.Equal(PromptDigest(item.Get("input.prompt").String()), b.PromptSHA256) {
			continue
		}
		if id := scalar(item.Get("id")); id != "" {
			candidates = append(candidates, id)
		}
	}
	id, ok := matchOne(candidates)
	return id, ok, nil
}

func replicateSameModel(listed, submitted string) bool {
	name, _, _ := strings.Cut(submitted, ":")
	if !strings.Contains(name, "/") {
		return true
	}
	return listed == name
}
