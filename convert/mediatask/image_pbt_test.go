// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/mediatask"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const pbtUpstreamMarker = "upstream-secret.example.net"

var asyncImageClientKeys = []string{
	"dashscope.image.generate~async",
	"kling.image.generate",
	"runway.image.generate",
	"replicate.image.generate",
	"stability.image.upscale~creative",
	"fal.image.generate",
	"fal.image.generate~app",
}

func TestPropertyAsyncImageClientCodecs(t *testing.T) {
	states := []ext.TaskStatusState{
		ext.TaskStatusStateQueued,
		ext.TaskStatusStateRunning,
		ext.TaskStatusStateSucceeded,
		ext.TaskStatusStateFailed,
		ext.TaskStatusStateCancelled,
		ext.TaskStatusStateExpired,
	}
	roles := []mediatask.AnswerRole{mediatask.AnswerSubmit, mediatask.AnswerGet}

	rapid.Check(t, func(rt *rapid.T) {
		key := rapid.SampledFrom(asyncImageClientKeys).Draw(rt, "endpoint")
		state := rapid.SampledFrom(states).Draw(rt, "state")
		role := rapid.SampledFrom(roles).Draw(rt, "role")
		count := rapid.IntRange(1, 5).Draw(rt, "imageCount")
		width := int64(rapid.SampledFrom([]int{512, 768, 1024, 1536}).Draw(rt, "width"))
		height := int64(rapid.SampledFrom([]int{512, 768, 1024, 1536}).Draw(rt, "height"))
		suffix := rapid.StringMatching(`[0-9A-Z]{20}`).Draw(rt, "idSuffix")
		publicID := "cchp_01" + suffix
		model := "fal-ai/flux/dev"
		op := "image.generate"
		if key == "stability.image.upscale~creative" {
			op = "image.upscale"
		}

		codec, err := mediatask.LookupClient(key)
		if err != nil {
			rt.Fatalf("LookupClient(%s): %v", key, err)
		}
		clientID := codec.ClientTaskID(publicID, model)
		created := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
		task := composite.MediaTask{
			Task: ext.MediaTask{
				TaskID:       &publicID,
				Kind:         ext.MediaTaskKindImage,
				DeliveryMode: ext.MediaTaskDeliveryModeAsync,
				Model:        &model,
				Operation:    &op,
				CreatedAt:    &created,
			},
			Status: ext.TaskStatus{State: state},
		}
		if state == ext.TaskStatusStateFailed {
			msg := "upstream generation rejected"
			task.Status.ErrorMessage = &msg
		}
		inlineB64 := base64.StdEncoding.EncodeToString([]byte("png-bytes-" + suffix))
		if state == ext.TaskStatusStateSucceeded {
			completed := created.Add(15 * time.Second)
			task.Task.CompletedAt = &completed
			mimeType := "image/png"
			for i := range count {
				idx := int64(i)
				upURL := fmt.Sprintf("https://%s/img/%d.png", pbtUpstreamMarker, i)
				data := ""
				if key == "stability.image.upscale~creative" {
					data = inlineB64
				}
				task.Assets = append(task.Assets, ext.MediaAsset{
					Index:       &idx,
					Role:        ext.MediaAssetRoleImage,
					MIMEType:    &mimeType,
					Width:       &width,
					Height:      &height,
					Data:        data,
					UpstreamURL: &upURL,
				})
			}
		}

		links := mediatask.ClientLinks{
			TaskID: clientID,
			ContentURL: func(index int) string {
				return fmt.Sprintf("https://gw.example.com/v1/cchp/tasks/%s/files/%d/content", publicID, index)
			},
		}
		ans, err := codec.EncodeTask(role, task, links)
		if err != nil {
			rt.Fatalf("%s EncodeTask(%s, %s): %v", key, role, state, err)
		}
		raw := string(ans.Body)
		if strings.Contains(raw, pbtUpstreamMarker) {
			rt.Fatalf("%s leaked upstream URL in %s", key, raw)
		}
		if !strings.Contains(raw, publicID) {
			rt.Fatalf("%s response missing publicID %s: %s", key, publicID, raw)
		}
		if !gjson.ValidBytes(ans.Body) {
			rt.Fatalf("%s produced invalid JSON: %s", key, raw)
		}

		if key == "stability.image.upscale~creative" && role == mediatask.AnswerGet {
			wantStatus := http.StatusAccepted
			if state == ext.TaskStatusStateSucceeded || state == ext.TaskStatusStateFailed ||
				state == ext.TaskStatusStateCancelled || state == ext.TaskStatusStateExpired {
				wantStatus = http.StatusOK
			}
			if ans.Status != wantStatus {
				rt.Fatalf("stability status = %d, want %d (state=%s)", ans.Status, wantStatus, state)
			}
			if state == ext.TaskStatusStateSucceeded && gjson.GetBytes(ans.Body, "image").String() != inlineB64 {
				rt.Fatalf("stability inline image mismatch: %s", raw)
			}
			return
		}
		if ans.Status != http.StatusOK {
			rt.Fatalf("%s status = %d, want 200", key, ans.Status)
		}
		if role == mediatask.AnswerGet && state == ext.TaskStatusStateSucceeded {
			for i := range count {
				wantLink := links.ContentURL(i)
				if !strings.Contains(raw, wantLink) {
					rt.Fatalf("%s succeeded response missing image %d link %s in %s", key, i, wantLink, raw)
				}
			}
		}
	})
}

func TestPropertySyncImageCodecMultiImageAndDelivery(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		count := rapid.IntRange(1, 4).Draw(rt, "count")
		useURL := rapid.Bool().Draw(rt, "useURL")
		var items []map[string]any
		for i := range count {
			if useURL {
				items = append(items, map[string]any{"url": fmt.Sprintf("https://cdn.example.com/out-%d.png", i)})
			} else {
				items = append(items, map[string]any{"b64_json": base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("img-%d", i)))})
			}
		}
		body, err := json.Marshal(map[string]any{"created": 1700000000, "data": items})
		if err != nil {
			rt.Fatal(err)
		}
		syncCodec, ok := mediatask.LookupSync("openai.image.generate")
		if !ok {
			rt.Fatal("missing SyncCodec for openai.image.generate")
		}
		snap, err := syncCodec.DecodeResult(mediatask.Response{
			Status: http.StatusOK,
			Header: http.Header{"Content-Type": {"application/json"}},
			Body:   body,
		})
		if err != nil {
			rt.Fatalf("DecodeResult: %v", err)
		}
		if snap.Status.State != ext.TaskStatusStateSucceeded || len(snap.Assets) != count {
			rt.Fatalf("got state=%s assets=%d, want count=%d", snap.Status.State, len(snap.Assets), count)
		}
		if snap.Usage == nil || snap.Usage.Ext.ImageOutputCount == nil || *snap.Usage.Ext.ImageOutputCount != int64(count) {
			rt.Fatalf("unexpected usage count: %+v", snap.Usage)
		}
		for i, a := range snap.Assets {
			if useURL {
				if a.UpstreamURL == nil || *a.UpstreamURL != fmt.Sprintf("https://cdn.example.com/out-%d.png", i) {
					rt.Fatalf("asset[%d] URL = %+v", i, a)
				}
			} else if a.Data == "" {
				rt.Fatalf("asset[%d] missing inline base64 data", i)
			}
		}
	})
}

func TestPropertyImageGenerateEditAndDualShapeConversions(t *testing.T) {
	engine := convert.NewDefault()
	arkCodec, err := engine.Codec("ark_image")
	if err != nil {
		t.Fatal(err)
	}
	dsCodec, err := engine.Codec("dashscope_image")
	if err != nil {
		t.Fatal(err)
	}
	oaiCodec, err := engine.Codec("openai_image")
	if err != nil {
		t.Fatal(err)
	}
	stbCodec, err := engine.Codec("stability_image")
	if err != nil {
		t.Fatal(err)
	}
	xaiCodec, err := engine.Codec("xai_image")
	if err != nil {
		t.Fatal(err)
	}

	tinyPNG := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0xf8, 0xcf, 0xc0, 0xf0,
		0x1f, 0x00, 0x05, 0x00, 0x01, 0xff, 0x89, 0x99, 0x3d, 0x1d, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45,
		0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
	}
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyPNG)

	rapid.Check(t, func(rt *rapid.T) {
		prompt := rapid.StringMatching(`[a-zA-Z0-9 ]{4,32}`).Draw(rt, "prompt")
		prompt = strings.TrimSpace(prompt)
		if prompt == "" {
			prompt = "lantern"
		}
		seed := rapid.Int64Range(1, 100000).Draw(rt, "seed")

		arkBody, _ := json.Marshal(map[string]any{
			"model":  "seedream-4",
			"prompt": prompt,
			"image":  dataURI,
			"seed":   seed,
		})
		req, _, err := arkCodec.DecodeRequest(structure.Call{Model: "seedream-4", Endpoint: "ark.image.generate"}, &structure.Wire{Body: arkBody})
		if err != nil {
			rt.Fatalf("ark decode: %v", err)
		}
		oaiWire, _, err := oaiCodec.EncodeRequest(structure.Call{Model: "gpt-image-1", Endpoint: "openai.image.edit", ClientCodec: "ark_image"}, req)
		if err != nil || oaiWire.Form == nil {
			rt.Fatalf("ark -> openai.image.edit failed: %v", err)
		}
		sd3Wire, _, err := stbCodec.EncodeRequest(structure.Call{Model: "sd3.5-large", Endpoint: "stability.image.generate~sd3", ClientCodec: "ark_image"}, req)
		if err != nil || sd3Wire.Form == nil {
			rt.Fatalf("ark -> stability.image.generate~sd3 failed: %v", err)
		}
		fields := map[string]string{}
		for _, f := range sd3Wire.Form.Fields {
			fields[f.Name] = f.Value
		}
		if fields["mode"] != "image-to-image" || fields["strength"] != "0.7" || fields["aspect_ratio"] != "" {
			rt.Fatalf("sd3 i2i fields = %+v", fields)
		}
		var unproc *structure.UnprocessableError
		if _, _, err := xaiCodec.EncodeRequest(structure.Call{Model: "grok-imagine-image", Endpoint: "xai.image.generate", ClientCodec: "ark_image"}, req); !errors.As(err, &unproc) {
			rt.Fatalf("xai.image.generate must reject reference image with UnprocessableError, got %v", err)
		}
		if _, _, err := stbCodec.EncodeRequest(structure.Call{Model: "core", Endpoint: "stability.image.generate", ClientCodec: "ark_image"}, req); !errors.As(err, &unproc) {
			rt.Fatalf("stability.image.generate Core must reject reference image with UnprocessableError, got %v", err)
		}

		dsSyncWire, _, err := dsCodec.EncodeRequest(structure.Call{Model: "qwen-image", Endpoint: "dashscope.image.generate", ClientCodec: "ark_image"}, req)
		if err != nil {
			rt.Fatalf("encode dashscope sync: %v", err)
		}
		dsDecoded, _, err := dsCodec.DecodeRequest(structure.Call{Model: "qwen-image", Endpoint: "dashscope.image.generate"}, dsSyncWire)
		if err != nil {
			rt.Fatalf("decode dashscope sync: %v", err)
		}
		dsAsyncWire, _, err := dsCodec.EncodeRequest(structure.Call{Model: "wanx2.1-t2i-turbo", Endpoint: "dashscope.image.generate~async", ClientCodec: "dashscope_image"}, dsDecoded)
		if err != nil {
			rt.Fatalf("encode dashscope async: %v", err)
		}
		if dsAsyncWire.Header.Get("X-DashScope-Async") != "enable" ||
			gjson.GetBytes(dsAsyncWire.Body, "input.prompt").String() != prompt ||
			gjson.GetBytes(dsAsyncWire.Body, "input.ref_img").String() == "" {
			rt.Fatalf("dashscope async wire = %s (hdr=%v)", string(dsAsyncWire.Body), dsAsyncWire.Header)
		}
	})
}
