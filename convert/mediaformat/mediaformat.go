// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package mediaformat provides mediaformat primitives.
package mediaformat

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Video handles video.
func Video(x *structure.Exchange) (*composite.VideoRequest, error) {
	req, err := composite.DecodeRequest(composite.KindVideo, x.Call.Model, x.Canonical.JSON)
	if err != nil {
		return nil, err
	}
	if req.Video.ProviderOptions == nil {
		req.Video.ProviderOptions = map[string]json.RawMessage{}
	}
	return req.Video, nil
}

// Model3D handles model3d.
func Model3D(x *structure.Exchange) (*composite.Model3DRequest, error) {
	req, err := composite.DecodeRequest(composite.KindModel3D, x.Call.Model, x.Canonical.JSON)
	if err != nil {
		return nil, err
	}
	return req.Model3D, nil
}

// StoreVideo handles store video.
func StoreVideo(x *structure.Exchange, v *composite.VideoRequest) error {
	if v.ProviderOptions == nil {
		v.ProviderOptions = map[string]json.RawMessage{}
	}
	if v.N == 0 {
		v.N = 1
	}
	return store(x, v)
}

// StoreModel3D handles store model3d.
func StoreModel3D(x *structure.Exchange, m *composite.Model3DRequest) error {
	return store(x, m)
}

func store(x *structure.Exchange, payload any) error {
	raw, err := structure.MarshalRaw(payload)
	if err != nil {
		return err
	}
	var setErr error
	gjson.ParseBytes(raw).ForEach(func(k, v gjson.Result) bool {
		setErr = x.Canonical.SetRaw(k.String(), []byte(v.Raw))
		return setErr == nil
	})
	return setErr
}

// Unsupported handles unsupported.
func Unsupported(x *structure.Exchange, feature, details string) {
	x.Warn(structure.Warning{Type: "unsupported", Feature: feature, Details: details})
}

// ForeignOptions handles foreign options.
func ForeignOptions(x *structure.Exchange, providerOptions map[string]json.RawMessage, namespace string) {
	namespaces := make([]string, 0, len(providerOptions))
	for ns := range providerOptions {
		if ns != namespace {
			namespaces = append(namespaces, ns)
		}
	}
	sort.Strings(namespaces)
	for _, ns := range namespaces {
		keys := gjson.ParseBytes(providerOptions[ns])
		if !keys.IsObject() {
			Unsupported(x, "providerOptions."+ns, "the target format does not read provider options of "+ns)
			continue
		}
		keys.ForEach(func(k, _ gjson.Result) bool {
			Unsupported(x, "providerOptions."+ns+"."+k.String(), "the target format does not read provider options of "+ns)
			return true
		})
	}
}

type Options struct {
	values map[string]json.RawMessage
}

// NamespaceOptions handles namespace options.
func NamespaceOptions(providerOptions map[string]json.RawMessage, namespace string) (Options, error) {
	raw, ok := providerOptions[namespace]
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return Options{values: map[string]json.RawMessage{}}, nil
	}
	values := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &values); err != nil {
		return Options{}, fmt.Errorf("providerOptions.%s is not a JSON object: %w", namespace, err)
	}
	return Options{values: values}, nil
}

// Model3DOptions handles model3d options.
func Model3DOptions(m *composite.Model3DRequest, namespace string) (Options, error) {
	all, err := Model3DProviderOptions(m)
	if err != nil {
		return Options{}, err
	}
	return NamespaceOptions(all, namespace)
}

// Model3DProviderOptions handles model3d provider options.
func Model3DProviderOptions(m *composite.Model3DRequest) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	if len(m.ProviderOptions) == 0 || string(m.ProviderOptions) == "null" {
		return out, nil
	}
	if err := json.Unmarshal(m.ProviderOptions, &out); err != nil {
		return nil, fmt.Errorf("providerOptions is not a JSON object: %w", err)
	}
	return out, nil
}

// SetModel3DOptions handles set model3d options.
func SetModel3DOptions(m *composite.Model3DRequest, b *Builder, namespace string) error {
	raw, err := b.Raw()
	if err != nil || raw == nil {
		return err
	}
	all, err := Model3DProviderOptions(m)
	if err != nil {
		return err
	}
	all[namespace] = raw
	out, err := structure.MarshalRaw(all)
	if err != nil {
		return err
	}
	m.ProviderOptions = out
	return nil
}

// ImageURL handles image URL.
func ImageURL(img ext.Model3DImage) string {
	if img.URL != nil && *img.URL != "" {
		return *img.URL
	}
	if img.Data != "" {
		mt := "image/png"
		if img.MediaType != nil && *img.MediaType != "" {
			mt = *img.MediaType
		}
		return structure.DataURL(mt, img.Data)
	}
	return ""
}

// ImageOf handles image of.
func ImageOf(link string) ext.Model3DImage {
	if mt, data, ok := structure.ParseDataURL(link); ok {
		return ext.Model3DImage{Data: data, MediaType: structure.Ptr(mt)}
	}
	img := ext.Model3DImage{URL: structure.Ptr(link)}
	if mt := mediaTypeOfURL(link); mt != "" {
		img.MediaType = structure.Ptr(mt)
	}
	return img
}

// Get handles get.
func (o Options) Get(key string) (gjson.Result, bool) {
	raw, ok := o.values[key]
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return gjson.Result{}, false
	}
	return gjson.ParseBytes(raw), true
}

// Raw handles raw.
func (o Options) Raw(key string) json.RawMessage {
	raw, ok := o.values[key]
	if !ok || string(raw) == "null" {
		return nil
	}
	return raw
}

// Each handles each.
func (o Options) Each(handled map[string]bool, fn func(key string, raw json.RawMessage)) {
	keys := make([]string, 0, len(o.values))
	for k := range o.values {
		if !handled[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		fn(k, o.values[k])
	}
}

type Builder struct {
	values map[string]json.RawMessage
}

// NewBuilder constructs and initializes a builder.
func NewBuilder() *Builder { return &Builder{values: map[string]json.RawMessage{}} }

// Set handles set.
func (b *Builder) Set(key string, v any) error {
	raw, err := structure.MarshalRaw(v)
	if err != nil {
		return err
	}
	b.values[key] = raw
	return nil
}

// SetRaw handles set raw.
func (b *Builder) SetRaw(key string, raw json.RawMessage) {
	b.values[key] = append(json.RawMessage(nil), raw...)
}

// Apply handles apply.
func (b *Builder) Apply(providerOptions map[string]json.RawMessage, namespace string) error {
	if len(b.values) == 0 {
		return nil
	}
	raw, err := structure.MarshalRaw(b.values)
	if err != nil {
		return err
	}
	providerOptions[namespace] = raw
	return nil
}

// Raw handles raw.
func (b *Builder) Raw() (json.RawMessage, error) {
	if len(b.values) == 0 {
		return nil, nil
	}
	return structure.MarshalRaw(b.values)
}

const (
	OptNegativePrompt   = "negativePrompt"
	OptPersonGeneration = "personGeneration"
	OptEnhancePrompt    = "enhancePrompt"
	OptWatermark        = "watermark"
	OptMode             = "mode"
	OptCameraFixed      = "cameraFixed"
	OptLoop             = "loop"
)

// UnsupportedOptions handles unsupported options.
func UnsupportedOptions(x *structure.Exchange, v *composite.VideoRequest, handled ...string) {
	o := mediashape.Options(v)
	if o == nil {
		return
	}
	set := map[string]bool{
		OptNegativePrompt:   o.NegativePrompt != nil,
		OptPersonGeneration: o.PersonGeneration != nil,
		OptEnhancePrompt:    o.EnhancePrompt != nil,
		OptWatermark:        o.Watermark != nil,
		OptMode:             o.Mode != nil,
		OptCameraFixed:      o.CameraFixed != nil,
		OptLoop:             o.Loop != nil,
	}
	skip := map[string]bool{}
	for _, h := range handled {
		skip[h] = true
	}
	for _, name := range []string{OptNegativePrompt, OptPersonGeneration, OptEnhancePrompt, OptWatermark, OptMode, OptCameraFixed, OptLoop} {
		if set[name] && !skip[name] {
			Unsupported(x, "ext.VideoGenerationOptions."+name, "the target format has no "+name+" parameter")
		}
	}
}

// UnsupportedCommon handles unsupported common.
func UnsupportedCommon(x *structure.Exchange, v *composite.VideoRequest, features ...string) {
	for _, f := range features {
		switch f {
		case "seed":
			if v.Seed != nil {
				Unsupported(x, f, "the target format does not take a seed")
			}
		case "fps":
			if v.Fps != nil {
				Unsupported(x, f, "the target format does not take a frame rate")
			}
		case "n":
			if v.N > 1 {
				Unsupported(x, f, "the target format produces one video per request")
			}
		case "generateAudio":
			if v.GenerateAudio != nil {
				Unsupported(x, f, "the target format has no audio switch")
			}
		case "aspectRatio":
			if v.AspectRatio != nil {
				Unsupported(x, f, "the target format does not take an aspect ratio")
			}
		case "inputReferences":
			if len(v.InputReferences) > 0 {
				Unsupported(x, f, "the target format does not take reference media")
			}
		case "frameImages.last_frame":
			if LastFrame(v) != nil {
				Unsupported(x, f, "the target format does not take a last frame")
			}
		case "image":
			if StartImage(v) != nil {
				Unsupported(x, f, "the target format does not take a start image")
			}
		}
	}
	if v.Ext != nil && v.Ext.TaskRef != nil {
		Unsupported(x, "ext.TaskRef", "the target endpoint does not derive from an existing task")
	}
}

// Ext handles ext.
func Ext(v *composite.VideoRequest) *composite.RequestExt {
	if v.Ext == nil {
		v.Ext = &composite.RequestExt{}
	}
	return v.Ext
}

// GenerationOptions handles generation options.
func GenerationOptions(v *composite.VideoRequest) *ext.VideoGenerationOptions {
	e := Ext(v)
	if e.VideoGenerationOptions == nil {
		e.VideoGenerationOptions = &ext.VideoGenerationOptions{}
	}
	return e.VideoGenerationOptions
}

// SetResolutionTier handles set resolution tier.
func SetResolutionTier(v *composite.VideoRequest, tier string) {
	if normalized, ok := mediashape.NormalizeTier(tier); ok {
		t := ext.VideoGenerationOptionsResolutionTier(normalized)
		if t.Valid() {
			GenerationOptions(v).ResolutionTier = &t
			return
		}
	}
	if w, h, ok := mediashape.ParseSize(tier); ok {
		size := mediashape.FormatSize(w, h, "x")
		v.Resolution = &size
		return
	}
	value := tier
	v.Resolution = &value
}

// ClientCallback handles client callback.
func ClientCallback(e *composite.RequestExt) *ext.ClientCallback {
	if e == nil {
		return nil
	}
	return e.ClientCallback
}

// SetClientCallback handles set client callback.
func SetClientCallback(e *composite.RequestExt, url, wireField string) {
	if strings.TrimSpace(url) == "" {
		return
	}
	field := wireField
	e.ClientCallback = &ext.ClientCallback{URL: url, WireField: &field}
}

// StartImage handles start image.
func StartImage(v *composite.VideoRequest) *v4.VideoModelFile {
	for i := range v.FrameImages {
		if v.FrameImages[i].FrameType == v4.VideoModelFrameTypeFirstFrame {
			return &v.FrameImages[i].Image
		}
	}
	return v.Image
}

// LastFrame handles last frame.
func LastFrame(v *composite.VideoRequest) *v4.VideoModelFile {
	for i := range v.FrameImages {
		if v.FrameImages[i].FrameType == v4.VideoModelFrameTypeLastFrame {
			return &v.FrameImages[i].Image
		}
	}
	return nil
}

// SetFrames handles set frames.
func SetFrames(v *composite.VideoRequest, first, last *v4.VideoModelFile) {
	v.Image, v.FrameImages = nil, nil
	if last == nil {
		v.Image = first
		return
	}
	if first != nil {
		v.FrameImages = append(v.FrameImages, v4.VideoModelFrameImage{FrameType: v4.VideoModelFrameTypeFirstFrame, Image: *first})
	}
	v.FrameImages = append(v.FrameImages, v4.VideoModelFrameImage{FrameType: v4.VideoModelFrameTypeLastFrame, Image: *last})
}

// FileURL handles file URL.
func FileURL(f v4.VideoModelFile) string {
	if f.Type == v4.VideoModelFileTypeURL && f.URL != nil {
		return *f.URL
	}
	mt := "application/octet-stream"
	if f.MediaType != nil && *f.MediaType != "" {
		mt = *f.MediaType
	}
	return structure.DataURL(mt, f.Data)
}

// FileOf handles file of.
func FileOf(link, mediaType string) v4.VideoModelFile {
	if mt, data, ok := structure.ParseDataURL(link); ok {
		if mt == "" {
			mt = mediaType
		}
		return v4.VideoModelFile{Type: v4.VideoModelFileTypeFile, Data: data, MediaType: structure.Ptr(mt)}
	}
	f := v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: structure.Ptr(link)}
	if mediaType == "" {
		mediaType = mediaTypeOfURL(link)
	}
	if mediaType != "" {
		f.MediaType = structure.Ptr(mediaType)
	}
	return f
}

func mediaTypeOfURL(link string) string {
	p := link
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	ext := strings.ToLower(path.Ext(p))
	switch ext {
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	}
	return ""
}

// MediaKind handles media kind.
func MediaKind(f v4.VideoModelFile) string {
	mt := ""
	if f.MediaType != nil {
		mt = *f.MediaType
	}
	if mt == "" && f.URL != nil {
		mt = mediaTypeOfURL(*f.URL)
	}
	switch structure.TopLevelMediaType(mt) {
	case "video":
		return "video"
	case "audio":
		return "audio"
	}
	return "image"
}

// WholeSeconds handles whole seconds.
func WholeSeconds(v *composite.VideoRequest) (int64, bool, bool) {
	if v.Duration != nil {
		s, ok := mediashape.WholeSeconds(v.Duration)
		return s, ok, true
	}
	spec := mediashape.SpecOf(v)
	if spec.DurationMillis > 0 {
		return (spec.DurationMillis + 999) / 1000, true, true
	}
	return 0, false, false
}

// DurationText handles duration text.
func DurationText(v *composite.VideoRequest) string {
	if v.Duration != nil {
		return string(*v.Duration)
	}
	if s, ok, present := WholeSeconds(v); present && ok {
		return fmt.Sprint(s)
	}
	return ""
}

// Size handles size.
func Size(v *composite.VideoRequest) (width, height int64, ok bool) {
	spec := mediashape.SpecOf(v)
	return spec.Width, spec.Height, spec.Width > 0
}

// StatedSize handles stated size.
func StatedSize(v *composite.VideoRequest) (width, height int64, ok bool) {
	if v.Resolution != nil {
		return mediashape.ParseSize(*v.Resolution)
	}
	if v.AspectRatio == nil {
		return 0, 0, false
	}
	return Size(v)
}

// Tier handles tier.
func Tier(v *composite.VideoRequest) string {
	return mediashape.SpecOf(v).Tier
}

// Aspect handles aspect.
func Aspect(v *composite.VideoRequest) string {
	if v.AspectRatio != nil {
		return *v.AspectRatio
	}
	if w, h, ok := StatedSize(v); ok {
		return mediashape.AspectOf(w, h)
	}
	return ""
}

// Bool handles bool.
func Bool(p *bool) (bool, bool) {
	if p == nil {
		return false, false
	}
	return *p, true
}

// Str handles str.
func Str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// NearestSeconds handles nearest seconds.
func NearestSeconds(v *composite.VideoRequest, allowed []int64) (seconds int64, exact, ok bool) {
	millis := mediashape.SpecOf(v).DurationMillis
	if millis <= 0 || len(allowed) == 0 {
		return 0, false, false
	}
	best := allowed[0]
	for _, s := range allowed[1:] {
		if abs64(s*1000-millis) < abs64(best*1000-millis) {
			best = s
		}
	}
	return best, best*1000 == millis, true
}

// NearestTier handles nearest tier.
func NearestTier(tier string, allowed []string) (string, bool) {
	edge, ok := mediashape.TierEdge(tier)
	if !ok || len(allowed) == 0 {
		return "", false
	}
	best, bestGap := "", int64(-1)
	for _, name := range allowed {
		e, known := mediashape.TierEdge(name)
		if !known {
			continue
		}
		if gap := abs64(e - edge); bestGap < 0 || gap < bestGap {
			best, bestGap = name, gap
		}
	}
	return best, bestGap >= 0
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

type InlineMediaError struct{ structure.UnsupportedError }

// Unwrap returns the underlying cause error.
func (e *InlineMediaError) Unwrap() error { return &e.UnsupportedError }

// InlineUnsupported handles inline unsupported.
func InlineUnsupported(field, reason string) error {
	return &InlineMediaError{structure.UnsupportedError{Field: field, Reason: reason}}
}

var inputFileOptions = map[string][][2]string{
	"openai": {{"inputReferenceFileId", "input_reference.file_id"}},
	"xai": {
		{"imageFileId", "image.file_id"}, {"lastFrameFileId", "last_frame.file_id"},
		{"videoFileId", "video.file_id"}, {"referenceImages", "reference_images.file_id"},
	},
}

// ForeignInputFile handles foreign input file.
func ForeignInputFile(providerOptions map[string]json.RawMessage, namespace string) error {
	for ns, keys := range inputFileOptions {
		raw, ok := providerOptions[ns]
		if ns == namespace || !ok {
			continue
		}
		options := gjson.ParseBytes(raw)
		for _, key := range keys {
			if options.Get(key[0]).Exists() {
				return &structure.UnsupportedError{Field: key[1], Reason: "the input is a file stored at " + ns + "; another provider cannot read it"}
			}
		}
	}
	return nil
}

// MainImage handles main image.
func MainImage(images []ext.Model3DImage) int {
	for i := range images {
		if images[i].View == nil || *images[i].View == ext.Model3DImageViewFront {
			return i
		}
	}
	return 0
}

// ExtraImagesDropped handles extra images dropped.
func ExtraImagesDropped(x *structure.Exchange, total, kept int, target string) {
	Unsupported(x, "images", fmt.Sprintf("%s takes %d input image(s); %d of the %d images were left out", target, kept, total-kept, total))
}
