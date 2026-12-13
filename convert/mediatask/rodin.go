// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	Register(&rodin{Declarative: vendorDeclarative("rodin.model3d.generate")})
}

type rodin struct{ *Declarative }

var (
	_ ResultFetcher    = (*rodin)(nil)
	_ UpstreamIDMapper = (*rodin)(nil)
)

type RodinID struct {
	UUID            string
	Consumed        string
	SubscriptionKey string
}

// String returns the string representation.
func (id RodinID) String() string { return id.UUID + ":" + id.Consumed + ":" + id.SubscriptionKey }

// ParseRodinID parses rodin ID from its wire or text representation.
func ParseRodinID(upstreamID string) (RodinID, error) {
	uuid, rest, ok := strings.Cut(upstreamID, ":")
	consumed, key, ok2 := strings.Cut(rest, ":")
	if !ok || !ok2 || uuid == "" || key == "" {
		return RodinID{}, fmt.Errorf("mediatask: %q is not a Rodin task id", upstreamID)
	}
	return RodinID{UUID: uuid, Consumed: consumed, SubscriptionKey: key}, nil
}

// DecodeSubmit decodes submit from wire format.
func (c *rodin) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	if e := doc.Get("error"); e.Exists() && e.Type != gjson.Null && e.String() != "" {
		return "", Snapshot{}, &codecError{key: c.submit.Key, msg: "the upstream rejected the task: " + e.String()}
	}
	id := RodinID{UUID: scalar(doc.Get("uuid")), Consumed: scalar(doc.Get("consumed")), SubscriptionKey: doc.Get("jobs.subscription_key").String()}
	if id.UUID == "" || id.SubscriptionKey == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id.String(), state(ext.TaskStatusStateQueued, "Waiting"), nil
}

// ClientTaskID handles client task ID.
func (c *rodin) ClientTaskID(_, publicID string) string { return publicID }

// UpstreamIDFor handles upstream ID for.
func (c *rodin) UpstreamIDFor(endpointKey, upstreamID string) (string, error) {
	id, err := ParseRodinID(upstreamID)
	if err != nil {
		return "", err
	}
	if endpointKey == "rodin.model3d.get" {
		return id.SubscriptionKey, nil
	}
	return id.UUID, nil
}

// RewriteResponse handles rewrite response.
func (c *rodin) RewriteResponse(endpointKey string, body []byte, _ string, clientID string) ([]byte, error) {
	if !gjson.ValidBytes(body) {
		return body, nil
	}
	out := body
	set := func(p string) error {
		var err error
		out, err = sjson.SetBytes(out, p, clientID)
		if err != nil {
			return fmt.Errorf("mediatask: rewrite %s of %s: %w", p, endpointKey, err)
		}
		return nil
	}
	doc := gjson.ParseBytes(body)
	if doc.Get("uuid").Exists() {
		if err := set("uuid"); err != nil {
			return nil, err
		}
	}
	if doc.Get("jobs.subscription_key").Exists() {
		if err := set("jobs.subscription_key"); err != nil {
			return nil, err
		}
	}
	for i := range doc.Get("jobs.uuids").Array() {
		if err := set(fmt.Sprintf("jobs.uuids.%d", i)); err != nil {
			return nil, err
		}
	}
	if doc.Get("jobs").IsArray() {
		for i := range doc.Get("jobs").Array() {
			if err := set(fmt.Sprintf("jobs.%d.uuid", i)); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// EncodeStatus encodes status into wire format.
func (c *rodin) EncodeStatus(b Bound) (Call, error) {
	id, err := ParseRodinID(b.UpstreamTaskID)
	if err != nil {
		return Call{}, err
	}
	body, err := sjson.SetBytes([]byte("{}"), "subscription_key", id.SubscriptionKey)
	if err != nil {
		return Call{}, err
	}
	return Call{EndpointKey: "rodin.model3d.get", Body: body}, nil
}

// DecodeStatus decodes status from wire format.
func (c *rodin) DecodeStatus(b Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	jobs := doc.Get("jobs").Array()
	if len(jobs) == 0 {
		return Snapshot{}, errNoStatus(c.poll.Key, "jobs[].status")
	}
	done, generating := 0, false
	for _, j := range jobs {
		switch j.Get("status").String() {
		case "Failed":
			return failedSnapshot("Failed", "", "the upstream failed a job of the task"), nil
		case "Done":
			done++
		case "Generating":
			generating = true
		}
	}
	switch {
	case done == len(jobs):
		return succeededSnapshot("Done", nil, nil), nil
	case generating || done > 0:
		snap := state(ext.TaskStatusStateRunning, "Generating")
		ppm := int64(done) * 1_000_000 / int64(len(jobs))
		snap.Status.ProgressPpm = &ppm
		return snap, nil
	}
	return state(ext.TaskStatusStateQueued, "Waiting"), nil
}

// EncodeResult encodes result into wire format.
func (c *rodin) EncodeResult(b Bound) (Call, error) {
	id, err := ParseRodinID(b.UpstreamTaskID)
	if err != nil {
		return Call{}, err
	}
	body, err := sjson.SetBytes([]byte("{}"), "task_uuid", id.UUID)
	if err != nil {
		return Call{}, err
	}
	return Call{EndpointKey: "rodin.model3d.content", Body: body}, nil
}

// DecodeResult decodes result from wire format.
func (c *rodin) DecodeResult(b Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf("rodin.model3d.content", "download", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	id, err := ParseRodinID(b.UpstreamTaskID)
	if err != nil {
		return Snapshot{}, err
	}
	var models, previews []ext.MediaAsset
	for _, f := range doc.Get("list").Array() {
		link := f.Get("url").String()
		if link == "" {
			continue
		}
		format := urlExtension(f.Get("name").String())
		switch format {
		case "png", "jpg", "jpeg", "webp", "gif":
			previews = append(previews, imageAsset(ext.MediaAssetRoleThumbnail, link, ""))
		default:
			models = append(models, meshAsset(ext.MediaAssetRoleMesh, link, format))
		}
	}
	if len(models) == 0 {
		return failedSnapshot("Done", "", "the upstream finished the task without a model"), nil
	}
	assets := models
	if len(previews) > 0 {
		assets = append(assets, previews[0])
	}
	return succeededSnapshot("Done", assets, creditsUsage(1, gjson.Parse(id.Consumed))), nil
}

// EncodeCancel encodes cancel into wire format.
func (c *rodin) EncodeCancel(Bound) (Call, error) { return Call{}, ErrUnsupported }

// ResolveContent resolves content.
func (c *rodin) ResolveContent(b Bound, index int, asset ext.MediaAsset) (Call, error) {
	if asset.UpstreamURL == nil || *asset.UpstreamURL == "" {
		return Call{}, fmt.Errorf("mediatask: asset %d of %s has no upstream address", index, b.PublicID)
	}
	return Call{URL: *asset.UpstreamURL}, nil
}
