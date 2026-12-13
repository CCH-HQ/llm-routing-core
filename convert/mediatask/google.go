// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"context"
	"net/url"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

const geminiFilesHost = "generativelanguage.googleapis.com"

func init() {
	Register(&geminiVeo{Declarative: vendorDeclarative("google.video.generate")})
	Register(&vertexVeo{Declarative: vendorDeclarative("google.video.generate~vertex")})
}

type geminiVeo struct{ *Declarative }

var (
	_ CallbackInjector = (*geminiVeo)(nil)
	_ CallbackVerifier = (*geminiVeo)(nil)
)

// DecodeSubmit decodes submit from wire format.
func (c *geminiVeo) DecodeSubmit(resp Response) (string, Snapshot, error) {
	return decodeOperationSubmit(c.submit.Key, resp)
}

// DecodeStatus decodes status from wire format.
func (c *geminiVeo) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if snap, done := operationState(doc); !done {
		return snap, nil
	}
	samples := doc.Get("response.generateVideoResponse.generatedSamples").Array()
	var assets []ext.MediaAsset
	for _, s := range samples {
		if uri := s.Get("video.uri").String(); uri != "" {
			a := videoAsset(uri, nil, 0, 0, nil, nil)
			if mt := s.Get("video.mimeType").String(); mt != "" {
				a.MIMEType = &mt
			}
			assets = append(assets, a)
		}
	}
	if len(assets) == 0 {
		return filteredOrEmpty(doc.Get("response.generateVideoResponse")), nil
	}
	return veoSucceeded(doc.Get("response.generateVideoResponse"), assets), nil
}

// ResolveContent resolves content.
func (c *geminiVeo) ResolveContent(_ Bound, _ int, asset ext.MediaAsset) (Call, error) {
	if asset.UpstreamURL == nil {
		return Call{}, &codecError{key: c.submit.Key, msg: "the video has no download address"}
	}
	u, err := url.Parse(*asset.UpstreamURL)
	if err != nil || !schemeAllowed(u.Scheme) {
		return Call{}, &codecError{key: c.submit.Key, msg: "the video download address is not an https URL"}
	}
	return Call{URL: u.String(), Authorize: u.Host == geminiFilesHost}, nil
}

// InjectCallback handles inject callback.
func (c *geminiVeo) InjectCallback(body []byte, callbackURL string) ([]byte, *ext.ClientCallback, error) {
	out, client, err := takeCallback(body, "webhookConfig.uris", "webhookConfig.uris")
	if err != nil {
		return nil, nil, err
	}
	out, snake, err := takeCallback(out, "webhook_config.uris", "webhook_config.uris")
	if err != nil {
		return nil, nil, err
	}
	if client == nil {
		client = snake
	}
	for _, path := range []string{"webhookConfig", "webhook_config"} {
		if out, err = sjson.DeleteBytes(out, path); err != nil {
			return nil, nil, err
		}
	}
	if callbackURL == "" {
		return out, client, nil
	}
	out, err = setJSON(out, "webhookConfig", map[string]any{"uris": []string{callbackURL}})
	if err != nil {
		return nil, nil, err
	}
	return out, client, nil
}

// VerifyCallback handles verify callback.
func (c *geminiVeo) VerifyCallback(ctx context.Context, in CallbackRequest, keys CallbackKeys) (CallbackVerification, error) {
	if err := verifyGeminiJWT(ctx, in, keys); err != nil {
		return "", err
	}
	return CallbackSigned, nil
}

type vertexVeo struct{ *Declarative }

// DecodeSubmit decodes submit from wire format.
func (c *vertexVeo) DecodeSubmit(resp Response) (string, Snapshot, error) {
	return decodeOperationSubmit(c.submit.Key, resp)
}

// DecodeStatus decodes status from wire format.
func (c *vertexVeo) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if snap, done := operationState(doc); !done {
		return snap, nil
	}
	var assets []ext.MediaAsset
	for _, v := range doc.Get("response.videos").Array() {
		mt := v.Get("mimeType").String()
		if mt == "" {
			mt = "video/mp4"
		}
		a := ext.MediaAsset{Role: ext.MediaAssetRoleVideo, MIMEType: &mt}
		switch {
		case v.Get("bytesBase64Encoded").String() != "":
			a.Data = v.Get("bytesBase64Encoded").String()
		case v.Get("gcsUri").String() != "":
			uri := v.Get("gcsUri").String()
			a.UpstreamURL = &uri
		default:
			continue
		}
		assets = append(assets, a)
	}
	if len(assets) == 0 {
		return filteredOrEmpty(doc.Get("response")), nil
	}
	return veoSucceeded(doc.Get("response"), assets), nil
}

// ResolveContent resolves content.
func (c *vertexVeo) ResolveContent(_ Bound, _ int, asset ext.MediaAsset) (Call, error) {
	if asset.UpstreamURL == nil {
		return Call{}, &codecError{key: c.submit.Key, msg: "the video has neither inline bytes nor a GCS URI"}
	}
	bucket, object, ok := strings.Cut(strings.TrimPrefix(*asset.UpstreamURL, "gs://"), "/")
	if !strings.HasPrefix(*asset.UpstreamURL, "gs://") || !ok || bucket == "" || object == "" {
		return Call{}, &codecError{key: c.submit.Key, msg: "the video URI is not a gs://<bucket>/<object> address"}
	}
	target := (&url.URL{Scheme: "https", Host: "storage.googleapis.com", Path: "/" + bucket + "/" + object}).String()
	return Call{URL: target, Authorize: true}, nil
}

func decodeOperationSubmit(key string, resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	name := scalar(doc.Get("name"))
	if name == "" {
		return "", Snapshot{}, errNoTaskID(key)
	}
	snap, _ := operationState(doc)
	if snap.Status.State == ext.TaskStatusStateRunning {
		snap = state(ext.TaskStatusStateQueued, "")
	}
	return name, snap, nil
}

func operationState(doc gjson.Result) (Snapshot, bool) {
	if !doc.Get("done").Bool() {
		snap := state(ext.TaskStatusStateRunning, "running")
		snap.Status.ProgressPpm = percentPpm(doc.Get("metadata.progressPercent"))
		return snap, false
	}
	if e := doc.Get("error"); e.Exists() && e.Type != gjson.Null {
		return failedSnapshot("done", e.Get("status").String(), e.Get("message").String()), false
	}
	return Snapshot{}, true
}

func filteredOrEmpty(resp gjson.Result) Snapshot {
	if resp.Get("raiMediaFilteredCount").Int() > 0 {
		reasons := make([]string, 0)
		for _, r := range resp.Get("raiMediaFilteredReasons").Array() {
			reasons = append(reasons, r.String())
		}
		snap := failedSnapshot("done", "raiMediaFiltered", strings.Join(reasons, "; "))
		class := ext.TaskStatusFailureClassContentRejected
		snap.Status.FailureClass = &class
		if snap.Status.ErrorMessage == nil {
			msg := "the generated video was removed by the upstream safety filter"
			snap.Status.ErrorMessage = &msg
		}
		snap.FilteredAssets = resp.Get("raiMediaFilteredCount").Int()
		return snap
	}
	return failedSnapshot("done", "", "the upstream finished the operation without a video")
}

func veoSucceeded(resp gjson.Result, assets []ext.MediaAsset) Snapshot {
	snap := succeededSnapshot("done", assets, nil)
	snap.FilteredAssets = resp.Get("raiMediaFilteredCount").Int()
	return snap
}
