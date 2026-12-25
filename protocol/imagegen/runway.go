// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

var runwayRatios = []string{
	"1920:1080", "1080:1920", "1024:1024", "1360:768", "1080:1080", "1168:880", "1440:1080", "1080:1440",
	"1808:768", "2112:912", "1280:720", "720:1280", "720:720", "960:720", "720:960", "1680:720",
}

const runwayResultTTL = 24 * time.Hour

var runwayKnownKeys = map[string]bool{
	"model": true, "promptText": true, "ratio": true, "referenceImages": true, "seed": true,
	"background": true, "outputFormat": true, "output_format": true, "frameCount": true, "frameDurationMs": true,
}

type runwayCodec struct{}

func (runwayCodec) decodeRequest(ep *catgen.Endpoint, body []byte, _ http.Header, req *canonical.Request) error {
	if ep.RequestBodyKind == catgen.EndpointRequestBodyKindNone {
		return nil
	}
	doc, err := decodeJSONObject("runway image request", body)
	if err != nil {
		return err
	}
	image := req.Image
	if req.Model, err = stringField(doc, "model"); err != nil {
		return err
	}
	if image.Prompt, err = stringField(doc, "promptText"); err != nil {
		return err
	}
	ratio, err := stringField(doc, "ratio")
	if err != nil {
		return err
	}
	var rawRatioExtra json.RawMessage
	if w, h, ok := strings.Cut(ratio, ":"); ok {
		image.Size = w + "x" + h
	} else if strings.TrimSpace(ratio) != "" {
		rawRatioExtra, _ = sonic.Marshal(strings.TrimSpace(ratio))
	}
	if image.Seed, err = int64Ptr(doc, "seed"); err != nil {
		return err
	}
	if image.Background, err = stringField(doc, "background"); err != nil {
		return err
	}
	if outFmt, err := stringField(doc, "outputFormat"); err != nil {
		return err
	} else if outFmt != "" {
		image.OutputFormat = normalizeRunwayOutputFormat(outFmt)
	} else if outFmt, err := stringField(doc, "output_format"); err != nil {
		return err
	} else if outFmt != "" {
		image.OutputFormat = normalizeRunwayOutputFormat(outFmt)
	}
	if image.FrameCount, err = intPtr(doc, "frameCount"); err != nil {
		return err
	}
	if image.FrameDurationMs, err = intPtr(doc, "frameDurationMs"); err != nil {
		return err
	}
	var refTags []string
	hasTag := false
	for i, ref := range doc.Get("referenceImages").Array() {
		r, err := refFromWire(ref.Get("uri").String())
		if err != nil {
			return routingerr.Wrap(routingerr.KindInvalidParam, fmt.Sprintf("referenceImages[%d].uri", i), err)
		}
		image.SourceImages = append(image.SourceImages, r)
		tag := strings.TrimSpace(ref.Get("tag").String())
		if tag != "" {
			hasTag = true
		}
		refTags = append(refTags, tag)
	}
	image.Extras = extrasOf(doc, runwayKnownKeys)
	if len(rawRatioExtra) > 0 {
		if image.Extras == nil {
			image.Extras = canonical.Extras{}
		}
		image.Extras["ratio"] = rawRatioExtra
	}
	if hasTag {
		if encodedTags, err := sonic.Marshal(refTags); err == nil {
			if image.Extras == nil {
				image.Extras = canonical.Extras{}
			}
			image.Extras["_runwayRefTags"] = encodedTags
		}
	}
	return nil
}

func runwayStrictNonGen4Model(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return m == "muse_image" || strings.HasPrefix(m, "seedream5_") ||
		strings.HasPrefix(m, "grok_imagine_image") || strings.HasPrefix(m, "bria_") ||
		strings.HasPrefix(m, "ideogram_") || strings.HasPrefix(m, "gpt_image_")
}

func (runwayCodec) encodeRequest(_ *catgen.Endpoint, req *canonical.Request) ([]byte, http.Header, error) {
	image := req.Image
	if strings.EqualFold(strings.TrimSpace(req.Model), "gen4_image_turbo") && len(image.SourceImages) == 0 {
		return nil, nil, routingerr.New(routingerr.KindUnprocessable, "runway gen4_image_turbo requires at least one reference image")
	}
	strictNonGen4 := runwayStrictNonGen4Model(req.Model)
	outFmt := normalizeRunwayOutputFormat(image.OutputFormat)
	isGIF := outFmt == "gif"
	isSVG := outFmt == "svg"
	body := map[string]any{"model": req.Model, "promptText": image.Prompt}
	if isGIF || isSVG {
		body["ratio"] = "auto"
		if image.Size != "" || (image.AspectRatio != "" && !strings.EqualFold(strings.TrimSpace(image.AspectRatio), "auto")) {
			addImageLossy(req, FormatRunway, "ratio", "runway "+outFmt+" output requires ratio=auto; forced ratio to auto")
		}
	} else if w, h := imageDims(image); w > 0 && h > 0 {
		if !strictNonGen4 {
			body["ratio"] = nearestRunwayRatio(w, h)
		} else if image.AspectRatio != "" && !strings.EqualFold(strings.TrimSpace(req.Model), "seedream5_pro_layers") {
			body["ratio"] = image.AspectRatio
		}
	} else if !strictNonGen4 {
		body["ratio"] = "1024:1024"
	}
	outputFmtSupported := outFmt == ""
	switch outFmt {
	case "png", "jpeg", "webp", "gif", "svg":
		body["outputFormat"] = outFmt
		outputFmtSupported = true
	}
	bgSupported := false
	if bg := strings.ToLower(strings.TrimSpace(image.Background)); bg != "" {
		if bg == "transparent" && (outFmt == "jpeg" || isGIF) {
			addImageLossy(req, FormatRunway, "background", "runway does not support transparent background with "+outFmt+" output; omitted")
			bgSupported = true
		} else if bg == "auto" || bg == "opaque" || bg == "transparent" {
			body["background"] = bg
			bgSupported = true
		}
	}
	if isGIF {
		if image.FrameCount != nil {
			fc := *image.FrameCount
			if fc < 2 {
				addImageLossy(req, FormatRunway, "frame_count", fmt.Sprintf("runway gif frameCount minimum is 2; clamped %d to 2", fc))
				fc = 2
			} else if fc > 16 {
				addImageLossy(req, FormatRunway, "frame_count", fmt.Sprintf("runway gif frameCount maximum is 16; clamped %d to 16", fc))
				fc = 16
			}
			body["frameCount"] = fc
		}
		if image.FrameDurationMs != nil {
			fd := *image.FrameDurationMs
			clamped := min(2000, max(20, fd))
			rounded := ((clamped + 5) / 10) * 10
			if rounded != fd {
				addImageLossy(req, FormatRunway, "frame_duration_ms", fmt.Sprintf("runway gif frameDurationMs must be in [20, 2000] rounded to 10ms; adjusted %d to %d", fd, rounded))
			}
			body["frameDurationMs"] = rounded
		}
	}
	seedSupported := !strictNonGen4
	if image.Seed != nil && seedSupported {
		s := *image.Seed
		const maxRunwaySeed = int64(4294967295)
		if s < 0 || s > maxRunwaySeed {
			clamped := min(maxRunwaySeed, max(int64(0), s))
			addImageLossy(req, FormatRunway, "seed", fmt.Sprintf("runway seed range is [0, 4294967295]; clamped %d to %d", s, clamped))
			s = clamped
		}
		body["seed"] = s
	}
	var savedTags []string
	if req.ClientFormat == canonical.ClientFormat(FormatRunway) && len(image.Extras["_runwayRefTags"]) > 0 {
		_ = sonic.Unmarshal(image.Extras["_runwayRefTags"], &savedTags)
	}
	if len(image.SourceImages) > 0 {
		if isGIF || isSVG {
			addImageLossy(req, FormatRunway, "image", "runway "+outFmt+" output forbids referenceImages; omitted")
		} else {
			maxRefs := 3
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Model)), "gpt_image_") {
				maxRefs = 16
			} else if strictNonGen4 {
				maxRefs = 5
			}
			refs := make([]map[string]any, 0, min(len(image.SourceImages), maxRefs))
			for i, ref := range image.SourceImages {
				if i == maxRefs {
					addImageLossy(req, FormatRunway, "image", fmt.Sprintf("runway text_to_image accepts at most %d reference images; dropped %d more", maxRefs, len(image.SourceImages)-maxRefs))
					break
				}
				v, err := wireImageValue(ref)
				if err != nil {
					return nil, nil, err
				}
				item := map[string]any{"uri": v}
				if i < len(savedTags) && savedTags[i] != "" {
					item["tag"] = savedTags[i]
				} else if !strictNonGen4 {
					item["tag"] = fmt.Sprintf("ref%d", i+1)
				}
				refs = append(refs, item)
			}
			body["referenceImages"] = refs
		}
	}
	if req.ClientFormat == canonical.ClientFormat(FormatRunway) {
		for k, v := range image.Extras {
			if k == "_runwayRefTags" {
				continue
			}
			if (isGIF || isSVG) && (k == "ratio" || k == "referenceImages") {
				continue
			}
			body[k] = json.RawMessage(v)
		}
	}
	recordLossy(req, FormatRunway, map[string]bool{
		"seed":              seedSupported,
		"reference_images":  true,
		"background":        bgSupported,
		"output_format":     outputFmtSupported,
		"frame_count":       isGIF,
		"frame_duration_ms": isGIF,
	})
	data, err := requestJSON.Marshal(body)
	return data, http.Header{"Content-Type": {"application/json"}, "X-Runway-Version": {"2024-11-06"}}, err
}

func nearestRunwayRatio(w, h int64) string {
	best, bestScore := runwayRatios[0], -1.0
	want := float64(w) / float64(h)
	for _, ratio := range runwayRatios {
		rw, rh, _ := canonical.ParseAspectRatio(ratio)
		got := float64(rw) / float64(rh)
		ratioDiff := want/got + got/want
		areaDiff := float64(rw*rh) / float64(w*h)
		if areaDiff < 1 {
			areaDiff = 1 / areaDiff
		}
		score := ratioDiff*10 + areaDiff
		if bestScore < 0 || score < bestScore {
			best, bestScore = ratio, score
		}
	}
	return best
}

type runwayTask struct {
	ID          string   `json:"id"`
	Status      string   `json:"status,omitempty"`
	Output      []string `json:"output,omitempty"`
	Failure     string   `json:"failure,omitempty"`
	FailureCode string   `json:"failureCode,omitempty"`
	CreatedAt   string   `json:"createdAt,omitempty"`
}

func (runwayCodec) decodeResponse(ep *catgen.Endpoint, body []byte, _ http.Header) (*canonical.Response, error) {
	var raw runwayTask
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("runway image decode response: %w", err)
	}
	created := int64(0)
	if t, err := time.Parse(time.RFC3339, raw.CreatedAt); err == nil {
		created = t.Unix()
	}
	var images []canonical.ImageContent
	for _, url := range raw.Output {
		images = append(images, urlImage(url, runwayURLFormat(url), created, runwayResultTTL))
	}
	resp := imageResponse(ep.Operation, "", created, images)
	resp.ID = raw.ID
	resp.Resource.ID = raw.ID
	resp.Resource.Status = raw.Status
	resp.Usage = imageUsage(images, "", "")
	if raw.Failure != "" {
		resp.FieldAudit = append(resp.FieldAudit, filteredAudit(ep, "$.failure", raw.FailureCode+": "+raw.Failure))
	}
	return resp, nil
}

func (runwayCodec) encodeResponse(_ *catgen.Endpoint, resp *canonical.Response) ([]byte, string, error) {
	out := runwayTask{ID: firstNonEmpty(resp.Resource.ID, resp.ID), Status: resp.Resource.Status, CreatedAt: time.Unix(responseCreated(resp), 0).UTC().Format(time.RFC3339)}
	images := responseImages(resp)
	for _, image := range images {
		out.Output = append(out.Output, dashScopeImageValue(image))
	}
	if len(images) > 0 {
		out.Status = "SUCCEEDED"
	}
	data, err := sonic.Marshal(out)
	return data, "", err
}

func (runwayCodec) encodeError(_ int, ce protocol.ClientError) ([]byte, error) {
	return sonic.Marshal(map[string]string{"error": ce.Message})
}

func normalizeRunwayOutputFormat(format string) string {
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "jpg" {
		return "jpeg"
	}
	return f
}

func runwayURLFormat(rawURL string) string {
	path := rawURL
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".svg"):
		return "svg"
	case strings.HasSuffix(lower, ".gif"):
		return "gif"
	case strings.HasSuffix(lower, ".webp"):
		return "webp"
	case strings.HasSuffix(lower, ".jpg"), strings.HasSuffix(lower, ".jpeg"):
		return "jpeg"
	default:
		return "png"
	}
}
