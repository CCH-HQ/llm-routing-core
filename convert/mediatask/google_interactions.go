// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/bodyref"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	googleinteractions "github.com/CCH-HQ/llm-routing-core/convert/google_interactions"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

func init() {
	Register(&omniVideo{Declarative: vendorDeclarative("google.video.generate~interactions")})
	Register(&omniVideo{Declarative: vendorDeclarative("google.video.generate~v1_interactions")})
}

type omniVideo struct{ *Declarative }

// ContinuesFrom reports whether continues from.
// See https://ai.google.dev/gemini-api/docs/omni
func (c *omniVideo) ContinuesFrom(upstreamStatus string) bool {
	return upstreamStatus == "completed"
}

// DecodeSubmit decodes submit from wire format.
func (c *omniVideo) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	snap := omniSnapshot(doc)
	if snap.Status.State == ext.TaskStatusStateRunning {
		snap = state(ext.TaskStatusStateQueued, doc.Get("status").String())
	}
	return id, snap, nil
}

// DecodeStatus decodes status from wire format.
func (c *omniVideo) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if !doc.Get("status").Exists() {
		return Snapshot{}, errNoStatus(c.poll.Key, "status")
	}
	return omniSnapshotWith(doc, resp.Inline), nil
}

const (
	omniVideoMaxBytes  = 10 * (85_000_000 + 512_000) / 8
	omniStatusMaxBytes = (omniVideoMaxBytes+2)/3*4 + 1<<20
)

// StatusLimit handles status limit.
func (c *omniVideo) StatusLimit() int64 { return omniStatusMaxBytes }

// InlineLimit handles inline limit.
func (c *omniVideo) InlineLimit() int64 { return omniVideoMaxBytes }

// InlinePaths handles inline paths.
func (c *omniVideo) InlinePaths(doc gjson.Result) []string {
	var out []string
	doc.Get("steps").ForEach(func(i, step gjson.Result) bool {
		if step.Get("type").String() != "model_output" {
			return true
		}
		step.Get("content").ForEach(func(j, block gjson.Result) bool {
			if block.Get("type").String() == "video" && block.Get("data").Type == gjson.String {
				out = append(out, omniDataPath(i.Int(), j.Int()))
			}
			return true
		})
		return true
	})
	return out
}

func omniDataPath(step, block int64) string {
	return "steps." + strconv.FormatInt(step, 10) + ".content." + strconv.FormatInt(block, 10) + ".data"
}

func omniSnapshot(doc gjson.Result) Snapshot {
	return omniSnapshotWith(doc, nil)
}

func omniSnapshotWith(doc gjson.Result, inline map[string]*bodyref.BodyRef) Snapshot {
	raw := doc.Get("status").String()
	switch raw {
	case "in_progress":
		return state(ext.TaskStatusStateRunning, raw)
	case "cancelled":
		return cancelledSnapshot(raw)
	case "failed":
		return failedSnapshot(raw, doc.Get("error.code").String(), doc.Get("error.message").String())
	case "completed":
	default:
		return failedSnapshot(raw, raw, "the interaction ended "+raw+" without a complete video")
	}
	var assets []ext.MediaAsset
	var texts []string
	for i, step := range doc.Get("steps").Array() {
		if step.Get("type").String() != "model_output" {
			continue
		}
		for j, block := range step.Get("content").Array() {
			switch block.Get("type").String() {
			case "video":
				if a, ok := omniAsset(block, inline[omniDataPath(int64(i), int64(j))]); ok {
					assets = append(assets, a)
				}
			case "text":
				texts = append(texts, block.Get("text").String())
			}
		}
	}
	if len(assets) == 0 {
		message := "the upstream finished the interaction without a video"
		if answer := strings.TrimSpace(strings.Join(texts, " ")); answer != "" {
			message += ": " + answer
		}
		return failedSnapshot(raw, "", message)
	}
	return succeededSnapshot(raw, assets, omniUsage(doc.Get("usage")))
}

func omniAsset(block gjson.Result, ref *bodyref.BodyRef) (ext.MediaAsset, bool) {
	mime := block.Get("mime_type").String()
	if mime == "" {
		mime = "video/mp4"
	}
	a := ext.MediaAsset{Role: ext.MediaAssetRoleVideo, MIMEType: &mime}
	switch {
	case ref != nil:
		a.DataRef = ref
	case block.Get("data").String() != "":
		a.Data = block.Get("data").String()
	case block.Get("uri").String() != "":
		a.UpstreamURL = text(block.Get("uri").String())
	default:
		return ext.MediaAsset{}, false
	}
	return a, true
}

func omniUsage(u gjson.Result) *composite.Usage {
	if !u.IsObject() {
		return nil
	}
	tokens, x := googleinteractions.UsageOf(u)
	tokens.Raw = nil
	return &composite.Usage{Tokens: tokens, Ext: x}
}

// ResolveContent resolves content.
func (c *omniVideo) ResolveContent(_ Bound, _ int, asset ext.MediaAsset) (Call, error) {
	if asset.UpstreamURL == nil {
		return Call{}, &codecError{key: c.submit.Key, msg: "the video has neither inline bytes nor a download address"}
	}
	u, err := url.Parse(*asset.UpstreamURL)
	if err != nil || !schemeAllowed(u.Scheme) {
		return Call{}, &codecError{key: c.submit.Key, msg: "the video download address is not an https URL"}
	}
	return Call{URL: u.String(), Authorize: u.Host == geminiFilesHost}, nil
}

type omniTier struct {
	tier            string
	tokensPerSecond int64
}

var omniTiers = []omniTier{{"360p", 1931}, {"720p", 5792}, {"1080p", 8688}, {"4k", 17376}}

const omniDefaultMillis = 10_000

func omniTierFor(short int64) omniTier {
	for _, t := range omniTiers {
		if edge, _ := mediashape.TierEdge(t.tier); edge >= short {
			return t
		}
	}
	return omniTiers[len(omniTiers)-1]
}

// PredictUsage handles predict usage.
func (c *omniVideo) PredictUsage(req *composite.Request) composite.Usage {
	if req.Kind != composite.KindVideo || req.Video == nil {
		return composite.Usage{}
	}
	p := planVideo(req, videoDefaults{millis: omniDefaultMillis, tier: "720p", aspect: "16:9", audio: boolPtr(true)})
	tier := omniTierFor(min(p.width, p.height))
	tokens := tier.tokensPerSecond * p.millis / 1000
	u := videoTokenUsage(tokens * p.count)
	u.Ext.VideoOutputs = p.segments()
	return *u
}
