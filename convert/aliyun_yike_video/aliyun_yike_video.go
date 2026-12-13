// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package aliyunyikevideo converts canonical video requests to/from Alibaba Cloud
// Wanjing Yike RPC SubmitVideoGenerationJob (2026-07-07) query parameters.
package aliyunyikevideo

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/aliyun_yike_video."
	namespace = "aliyunYike"
)

var (
	supportedResolutions = []string{"480p", "720p", "1080p"}
	supportedRatios      = map[string]bool{
		"16:9": true, "9:16": true, "4:3": true, "3:4": true, "1:1": true, "adaptive": true,
	}
	handledOptions = map[string]bool{
		"jobType": true, "aspectRatio": true, "resolution": true, "scene": true,
		"output": true, "userData": true, "clientToken": true, "enableAudio": true,
		"watermark": true, "promptExtend": true, "postProcessing": true, "jobParameters": true,
	}
)

type yikeInput struct {
	Prompt string      `json:"Prompt,omitempty"`
	Medias []yikeMedia `json:"Medias,omitempty"`
}

type yikeMedia struct {
	Type    string `json:"Type"`
	Url     string `json:"Url,omitempty"`
	MediaId string `json:"MediaId,omitempty"`
}

// Register binds EncodeRequest and DecodeRequest on the conversion registry.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
}

// EncodeRequest encodes a canonical VideoRequest into Yike SubmitVideoGenerationJob query params.
func EncodeRequest(x *structure.Exchange) error {
	v, err := mediaformat.Video(x)
	if err != nil {
		return err
	}
	if err := mediaformat.ForeignInputFile(v.ProviderOptions, namespace); err != nil {
		return err
	}
	po, err := mediaformat.NamespaceOptions(v.ProviderOptions, namespace)
	if err != nil {
		return err
	}

	if x.Wire.Query == nil {
		x.Wire.Query = url.Values{}
	}
	q := x.Wire.Query
	if x.Call.Model != "" {
		q.Set("Model", x.Call.Model)
	}

	start, last := mediaformat.StartImage(v), mediaformat.LastFrame(v)
	var medias []yikeMedia
	var jobType string

	switch {
	case len(v.InputReferences) > 0:
		jobType = "reference_to_video"
		if start != nil {
			m, err := videoFileToYikeMedia("image", *start)
			if err != nil {
				return err
			}
			medias = append(medias, m)
		}
		for _, ref := range v.InputReferences {
			m, err := videoFileToYikeMedia("inputReferences", ref)
			if err != nil {
				return err
			}
			medias = append(medias, m)
		}
		if last != nil {
			mediaformat.Unsupported(x, "frameImages.last_frame", "reference_to_video does not take a separate last_frame; ignored")
		}
	case start != nil && last != nil:
		jobType = "first_last_frame"
		m1, err := videoFileToYikeMedia("image", *start)
		if err != nil {
			return err
		}
		m2, err := videoFileToYikeMedia("frameImages.last_frame", *last)
		if err != nil {
			return err
		}
		medias = append(medias, m1, m2)
	case start != nil:
		jobType = "image_to_video"
		m, err := videoFileToYikeMedia("image", *start)
		if err != nil {
			return err
		}
		medias = append(medias, m)
	default:
		jobType = "text_to_video"
	}

	if explicit, ok := po.Get("jobType"); ok && strings.TrimSpace(explicit.String()) != "" {
		jobType = strings.TrimSpace(explicit.String())
	}
	q.Set("JobType", jobType)

	in := yikeInput{
		Prompt: mediaformat.Str(v.Prompt),
		Medias: medias,
	}
	inputRaw, err := structure.MarshalRaw(in)
	if err != nil {
		return err
	}
	q.Set("Input", string(inputRaw))

	// Resolution: 1080P, 720P, 480P
	if res := encodeYikeResolution(x, v, po); res != "" {
		q.Set("Resolution", res)
	}

	// AspectRatio: 16:9, 9:16, 4:3, 3:4, 1:1, adaptive
	if ratio := encodeYikeAspectRatio(v, po); ratio != "" {
		q.Set("AspectRatio", ratio)
	}

	// Duration (seconds string, e.g. "5")
	if v.Duration != nil {
		if s, whole, ok := mediaformat.WholeSeconds(v); ok && whole && s > 0 {
			q.Set("Duration", strconv.FormatInt(s, 10))
		} else if d := strings.TrimSpace(string(*v.Duration)); d != "" {
			q.Set("Duration", d)
		}
	} else if s, whole, ok := mediaformat.WholeSeconds(v); ok && whole && s > 0 {
		q.Set("Duration", strconv.FormatInt(s, 10))
	}

	if v.N > 0 {
		q.Set("N", strconv.FormatInt(v.N, 10))
	}

	if scene, ok := po.Get("scene"); ok && strings.TrimSpace(scene.String()) != "" {
		q.Set("Scene", strings.TrimSpace(scene.String()))
	}
	if output := po.Raw("output"); len(output) > 0 {
		q.Set("Output", jsonOrString(output))
	}
	if userData := po.Raw("userData"); len(userData) > 0 {
		q.Set("UserData", jsonOrString(userData))
	}
	if token, ok := po.Get("clientToken"); ok && strings.TrimSpace(token.String()) != "" {
		q.Set("ClientToken", strings.TrimSpace(token.String()))
	}

	if jp := buildYikeVideoJobParameters(v, po); jp != "" {
		q.Set("JobParameters", jp)
	}

	mediaformat.UnsupportedCommon(x, v, "seed", "fps")
	mediaformat.UnsupportedOptions(x, v, mediaformat.OptEnhancePrompt, mediaformat.OptWatermark)
	mediaformat.ForeignOptions(x, v.ProviderOptions, namespace)
	// RPC POST / sends all parameters via URL query and carries an empty body.
	x.Wire.Body = nil
	return nil
}

func isAliyunYikeMediaURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "oss://")
}

func videoFileToYikeMedia(field string, f v4.VideoModelFile) (yikeMedia, error) {
	kind := mediaformat.MediaKind(f)
	if f.Type == v4.VideoModelFileTypeURL && f.URL != nil {
		raw := strings.TrimSpace(*f.URL)
		if raw != "" {
			if isAliyunYikeMediaURL(raw) {
				return yikeMedia{Type: kind, Url: raw}, nil
			}
			if strings.HasPrefix(strings.ToLower(raw), "data:") {
				return yikeMedia{}, mediaformat.InlineUnsupported(field, "aliyun_yike RPC passes Input in the URL query and requires remote http(s) or oss media URLs")
			}
			return yikeMedia{}, &structure.UnsupportedError{Field: field, Reason: "aliyun_yike requires an http(s) or oss media URL"}
		}
	}
	// Yike RPC query parameters cannot safely embed large base64 data URLs; request staging when possible.
	if f.Data != "" {
		raw := strings.TrimSpace(f.Data)
		if isAliyunYikeMediaURL(raw) {
			return yikeMedia{Type: kind, Url: raw}, nil
		}
		return yikeMedia{}, mediaformat.InlineUnsupported(field, "aliyun_yike RPC passes Input in the URL query and requires remote http(s) or oss media URLs")
	}
	return yikeMedia{}, &structure.UnsupportedError{Field: field, Reason: "aliyun_yike requires a media URL"}
}

func encodeYikeResolution(x *structure.Exchange, v *composite.VideoRequest, po mediaformat.Options) string {
	if raw, ok := po.Get("resolution"); ok && strings.TrimSpace(raw.String()) != "" {
		return strings.ToUpper(strings.TrimSpace(raw.String()))
	}
	if v.Resolution != nil {
		res := strings.TrimSpace(*v.Resolution)
		if w, h, ok := mediashape.ParseSize(res); ok {
			tier := mediashape.Tier(w, h)
			if best, ok := mediaformat.NearestTier(tier, supportedResolutions); ok {
				return strings.ToUpper(best)
			}
		}
		if norm, ok := mediashape.NormalizeTier(res); ok {
			if best, ok := mediaformat.NearestTier(norm, supportedResolutions); ok {
				return strings.ToUpper(best)
			}
		}
		mediaformat.Unsupported(x, "resolution", "aliyun_yike video supports 480P, 720P and 1080P; resolution \""+res+"\" was ignored")
		return ""
	}
	if tier := mediaformat.Tier(v); tier != "" {
		if best, ok := mediaformat.NearestTier(tier, supportedResolutions); ok {
			return strings.ToUpper(best)
		}
	}
	return ""
}

func encodeYikeAspectRatio(v *composite.VideoRequest, po mediaformat.Options) string {
	if raw, ok := po.Get("aspectRatio"); ok && strings.TrimSpace(raw.String()) != "" {
		return strings.TrimSpace(raw.String())
	}
	if ratio := mediaformat.Aspect(v); supportedRatios[ratio] {
		return ratio
	}
	return ""
}

func buildYikeVideoJobParameters(v *composite.VideoRequest, po mediaformat.Options) string {
	params := map[string]any{}
	if raw := po.Raw("jobParameters"); len(raw) > 0 {
		var existing map[string]any
		if json.Unmarshal(raw, &existing) == nil {
			for k, val := range existing {
				params[k] = val
			}
		} else {
			var str string
			if json.Unmarshal(raw, &str) == nil && json.Unmarshal([]byte(str), &existing) == nil {
				for k, val := range existing {
					params[k] = val
				}
			}
		}
	}
	if audio, ok := mediaformat.Bool(v.GenerateAudio); ok {
		params["EnableAudio"] = audio
	} else if a, ok := po.Get("enableAudio"); ok {
		params["EnableAudio"] = a.Bool()
	}
	opts := mediashape.Options(v)
	if opts != nil && opts.Watermark != nil {
		params["Watermark"] = *opts.Watermark
	} else if wm, ok := po.Get("watermark"); ok {
		params["Watermark"] = wm.Bool()
	}
	if opts != nil && opts.EnhancePrompt != nil {
		params["PromptExtend"] = *opts.EnhancePrompt
	} else if pe, ok := po.Get("promptExtend"); ok {
		params["PromptExtend"] = pe.Bool()
	}
	if pp := po.Raw("postProcessing"); len(pp) > 0 {
		params["PostProcessing"] = json.RawMessage(pp)
	}
	po.Each(handledOptions, func(key string, raw json.RawMessage) {
		params[key] = raw
	})
	if len(params) == 0 {
		return ""
	}
	encoded, err := structure.MarshalRaw(params)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func jsonOrString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// DecodeRequest decodes Yike SubmitVideoGenerationJob query parameters into a canonical VideoRequest.
func DecodeRequest(x *structure.Exchange) error {
	q := x.Wire.Query
	v := &composite.VideoRequest{
		ProviderOptions: map[string]json.RawMessage{},
	}
	b := mediaformat.NewBuilder()

	if jobType := strings.TrimSpace(q.Get("JobType")); jobType != "" {
		if err := b.Set("jobType", jobType); err != nil {
			return err
		}
	}

	if inputStr := strings.TrimSpace(q.Get("Input")); inputStr != "" {
		in := gjson.Parse(inputStr)
		if p := in.Get("Prompt").String(); p != "" {
			v.Prompt = structure.Ptr(p)
		}
		medias := in.Get("Medias").Array()
		var files []v4.VideoModelFile
		for _, m := range medias {
			link := strings.TrimSpace(m.Get("Url").String())
			if link == "" {
				link = strings.TrimSpace(m.Get("URL").String())
			}
			if link == "" {
				continue
			}
			mt := ""
			switch strings.ToLower(strings.TrimSpace(m.Get("Type").String())) {
			case "video":
				mt = "video/mp4"
			case "audio":
				mt = "audio/mpeg"
			case "image":
				mt = "image/png"
			}
			files = append(files, mediaformat.FileOf(link, mt))
		}
		jt := strings.TrimSpace(q.Get("JobType"))
		switch {
		case jt == "reference_to_video":
			v.InputReferences = files
		case jt == "first_last_frame" && len(files) >= 2:
			mediaformat.SetFrames(v, &files[0], &files[1])
		case len(files) == 1:
			mediaformat.SetFrames(v, &files[0], nil)
		case len(files) > 1:
			v.InputReferences = files
		}
	}

	if ratio := strings.TrimSpace(q.Get("AspectRatio")); ratio != "" {
		v.AspectRatio = structure.Ptr(ratio)
	}
	if res := strings.TrimSpace(q.Get("Resolution")); res != "" {
		mediaformat.SetResolutionTier(v, res)
	}
	if dur := strings.TrimSpace(q.Get("Duration")); dur != "" {
		if n, err := strconv.ParseInt(dur, 10, 64); err == nil && n > 0 {
			num := json.Number(strconv.FormatInt(n, 10))
			v.Duration = &num
		}
	}
	if nStr := strings.TrimSpace(q.Get("N")); nStr != "" {
		if n, err := strconv.ParseInt(nStr, 10, 64); err == nil && n > 0 {
			v.N = n
		}
	}
	if scene := strings.TrimSpace(q.Get("Scene")); scene != "" {
		if err := b.Set("scene", scene); err != nil {
			return err
		}
	}
	if output := strings.TrimSpace(q.Get("Output")); output != "" {
		if err := b.Set("output", output); err != nil {
			return err
		}
	}
	if userData := strings.TrimSpace(q.Get("UserData")); userData != "" {
		if err := b.Set("userData", userData); err != nil {
			return err
		}
	}
	if token := strings.TrimSpace(q.Get("ClientToken")); token != "" {
		if err := b.Set("clientToken", token); err != nil {
			return err
		}
	}
	if jpStr := strings.TrimSpace(q.Get("JobParameters")); jpStr != "" && gjson.Valid(jpStr) {
		jp := gjson.Parse(jpStr)
		if ea := jp.Get("EnableAudio"); ea.Exists() {
			val := ea.Bool()
			v.GenerateAudio = &val
		}
		if wm := jp.Get("Watermark"); wm.Exists() {
			mediaformat.GenerationOptions(v).Watermark = structure.Ptr(wm.Bool())
		}
		if pe := jp.Get("PromptExtend"); pe.Exists() {
			mediaformat.GenerationOptions(v).EnhancePrompt = structure.Ptr(pe.Bool())
		}
		if pp := jp.Get("PostProcessing"); pp.Exists() {
			b.SetRaw("postProcessing", json.RawMessage(pp.Raw))
		}
	}

	if err := b.Apply(v.ProviderOptions, namespace); err != nil {
		return err
	}
	return mediaformat.StoreVideo(x, v)
}
