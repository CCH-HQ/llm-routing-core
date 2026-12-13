// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"bytes"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

var meshyFormats = []string{"glb", "fbx", "obj", "usdz", "stl", "gltf", "3mf", "blend", "vox"}

func init() {
	Register(&meshyModel3D{Declarative: vendorDeclarative("meshy.model3d.generate")})
	Register(&meshyModel3D{Declarative: vendorDeclarative("meshy.model3d.generate~image")})
}

type meshyModel3D struct{ *Declarative }

var _ Reconciler = (*meshyModel3D)(nil)

// DecodeSubmit decodes submit from wire format.
func (c *meshyModel3D) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("result"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, "PENDING"), nil
}

// DecodeStatus decodes status from wire format.
func (c *meshyModel3D) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	raw := doc.Get("status").String()
	if raw == "" {
		return Snapshot{}, errNoStatus(c.poll.Key, "status")
	}
	switch raw {
	case "PENDING":
		return state(ext.TaskStatusStateQueued, raw), nil
	case "SUCCEEDED":
		assets := meshyAssets(doc, meshyFormats)
		if len(assets) == 0 || assets[0].Role != ext.MediaAssetRoleMesh {
			return failedSnapshot(raw, "", "the upstream finished the task without a model"), nil
		}
		if count := doc.Get("target_polycount"); c.submit.Key == "meshy.model3d.generate~image" && count.Type == gjson.Number {
			for i := range assets {
				if assets[i].Role == ext.MediaAssetRoleMesh {
					assets[i].FaceCount = i64(count.Int())
				}
			}
		}
		// The optional model is independent of the primary result. A failure
		// here leaves the main task successful, with the upstream's refund
		// already reflected in consumed_credits.
		if low := doc.Get("low_poly"); low.Get("status").Str == "SUCCEEDED" {
			for _, a := range meshyAssets(low, []string{"glb", "fbx", "usdz"}) {
				a.Quality = text("low_poly")
				if a.Role == ext.MediaAssetRoleThumbnail {
					// Gateway preview files belong to the primary mesh. Store the
					// optional model's thumbnail as a separately addressable image.
					a.Role = ext.MediaAssetRoleImage
				}
				assets = append(assets, a)
			}
		}
		if c.submit.Key == "meshy.model3d.generate~image" {
			if link := doc.Get("depth_map_url").Str; link != "" {
				depth := imageAsset(ext.MediaAssetRoleImage, link, "image/png")
				depth.Quality = text("depth_map")
				assets = append(assets, depth)
			}
		}
		snap := succeededSnapshot(raw, assets, creditsUsage(1, doc.Get("consumed_credits")))
		snap.LowPolyFailed = doc.Get("low_poly.status").Str == "FAILED"
		snap.Status.UpstreamExpiresAt = unixTime(doc.Get("expires_at"))
		return snap, nil
	case "FAILED":
		return failedSnapshot(raw, doc.Get("task_error.type").String()+" "+doc.Get("task_error.code").String(), doc.Get("task_error.message").String()), nil
	case "CANCELED":
		return cancelledSnapshot(raw), nil
	}
	snap := state(ext.TaskStatusStateRunning, raw)
	snap.Status.ProgressPpm = percentPpm(doc.Get("progress"))
	return snap, nil
}

func (c *meshyModel3D) meshyListEndpoint() string {
	if strings.HasSuffix(c.submit.Key, "~image") {
		return "meshy.model3d.list~image"
	}
	return "meshy.model3d.list"
}

// EncodeReconcile encodes reconcile into wire format.
func (c *meshyModel3D) EncodeReconcile(_ Bound, _, _ time.Time) (Call, error) {
	q := url.Values{"page_num": {"1"}, "page_size": {"100"}, "sort_by": {"-created_at"}}
	return Call{EndpointKey: c.meshyListEndpoint(), Query: q}, nil
}

// MatchReconcile handles match reconcile.
func (c *meshyModel3D) MatchReconcile(b Bound, resp Response) (string, bool, error) {
	key := c.meshyListEndpoint()
	if !gjson.ValidBytes(resp.Body) {
		return "", false, fmt.Errorf("mediatask: %s list answer is not JSON", key)
	}
	doc := gjson.ParseBytes(resp.Body)
	if !doc.IsArray() {
		return "", false, fmt.Errorf("mediatask: %s list answer is not a task array", key)
	}
	from, to := ReconcileWindow(b)
	var candidates []string
	for _, item := range doc.Array() {
		if !within(unixTime(item.Get("created_at")), from, to) {
			continue
		}
		if len(b.PromptSHA256) > 0 && item.Get("prompt").Exists() && !bytes.Equal(PromptDigest(item.Get("prompt").String()), b.PromptSHA256) {
			continue
		}
		if id := scalar(item.Get("id")); id != "" {
			candidates = append(candidates, id)
		}
	}
	id, ok := matchOne(candidates)
	return id, ok, nil
}

func meshyAssets(doc gjson.Result, formats []string) []ext.MediaAsset {
	urls := doc.Get("model_urls")
	var assets []ext.MediaAsset
	for _, format := range formats {
		if link := urls.Get(format).String(); link != "" {
			assets = append(assets, meshAsset(ext.MediaAssetRoleMesh, link, format))
		}
	}
	if link := doc.Get("thumbnail_url").String(); link != "" {
		assets = append(assets, imageAsset(ext.MediaAssetRoleThumbnail, link, ""))
	}
	return assets
}
