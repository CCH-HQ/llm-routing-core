// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"
	"math"
	"math/bits"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// UsagePredictor defines the interface for usage predictor.
type UsagePredictor interface {
	PredictUsage(req *composite.Request) composite.Usage
}

type SourceFacts struct {
	VideoMillis int64
}

// BodyUsagePredictor defines the interface for body usage predictor.
type BodyUsagePredictor interface {
	PredictBodyUsage(body []byte, source SourceFacts) (usage composite.Usage, ok bool)
}

// PredictBodyUsage handles predict body usage.
func PredictBodyUsage(submitEndpoint string, body []byte, source SourceFacts) (composite.Usage, bool, error) {
	codec, err := Lookup(submitEndpoint)
	if err != nil {
		return composite.Usage{}, false, err
	}
	p, ok := codec.(BodyUsagePredictor)
	if !ok {
		return composite.Usage{}, false, nil
	}
	usage, ok := p.PredictBodyUsage(body, source)
	return usage, ok, nil
}

// PredictUsage handles predict usage.
func PredictUsage(submitEndpoint string, req *composite.Request) (composite.Usage, error) {
	if req == nil {
		return composite.Usage{}, fmt.Errorf("mediatask: predict usage of %s: the request is nil", submitEndpoint)
	}
	codec, err := Lookup(submitEndpoint)
	if err != nil {
		return composite.Usage{}, err
	}
	ep, err := Endpoint(submitEndpoint)
	if err != nil {
		return composite.Usage{}, err
	}
	switch {
	case ep.EndpointType == "video" && req.Kind == composite.KindVideo && req.Video != nil:
	case ep.EndpointType == "model3d" && req.Kind == composite.KindModel3D && req.Model3D != nil:
	default:
		return composite.Usage{}, fmt.Errorf("mediatask: predict usage of %s: a %s request does not fit a %s endpoint", submitEndpoint, req.Kind, ep.EndpointType)
	}
	if p, ok := codec.(UsagePredictor); ok {
		return p.PredictUsage(req), nil
	}
	if req.Kind == composite.KindVideo {
		return videoPrediction(req, videoDefaults{millis: 10_000, tier: "1080p", aspect: "16:9"}), nil
	}
	return model3dPrediction(0), nil
}

type videoDefaults struct {
	millis int64

	tier          string
	width, height int64
	aspect        string
	audio         *bool
	mode          string
}

type videoPlan struct {
	millis        int64
	width, height int64
	fps           int64
	frames        int64
	audio         *bool
	mode          string
	count         int64
}

const maxPredictedVideoOutputs int64 = 128

func satMulInt64(a, b int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi > 0 || lo > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(lo)
}

func satAddInt64(a, b int64) int64 {
	if b <= 0 {
		return a
	}
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func satMulDivInt64(a, b, den int64) int64 {
	if a <= 0 || b <= 0 || den <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi >= uint64(den) {
		return math.MaxInt64
	}
	q, _ := bits.Div64(hi, lo, uint64(den))
	if q > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(q)
}

func ceilDiv1024Product(w, h, frames int64) int64 {
	if w <= 0 || h <= 0 || frames <= 0 {
		return 0
	}
	area := satMulInt64(w, h)
	hi, lo := bits.Mul64(uint64(area), uint64(frames))
	lo, carry := bits.Add64(lo, 1023, 0)
	hi += carry
	if hi >= 1024 {
		return math.MaxInt64
	}
	q, _ := bits.Div64(hi, lo, 1024)
	if q > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(q)
}

func planVideo(req *composite.Request, d videoDefaults) videoPlan {
	s := mediashape.SpecOf(req.Video)
	p := videoPlan{
		millis: s.DurationMillis,
		width:  s.Width,
		height: s.Height,
		fps:    s.FPS,
		frames: s.Frames,
		audio:  s.Audio,
		mode:   s.Mode,
		count:  min(max(s.Count, 1), maxPredictedVideoOutputs),
	}
	if p.millis <= 0 {
		p.millis = d.millis
	}
	if p.width <= 0 {
		switch {
		case d.width > 0:
			p.width, p.height = d.width, d.height
		default:
			aspect := s.Aspect
			if aspect == "" {
				aspect = d.aspect
			}
			short, _ := mediashape.TierEdge(d.tier)
			p.width, p.height = mediashape.SizeFromShortEdge(short, aspect)
		}
	}
	if p.audio == nil {
		p.audio = d.audio
	}
	if p.mode == "" {
		p.mode = d.mode
	}
	return p
}

func (p videoPlan) segments() []ext.VideoOutputSegment {
	seg := segment(p.millis, p.width, p.height, nil, p.audio, p.mode)
	if p.fps > 0 {
		seg.Fps = i64(p.fps)
	}
	out := make([]ext.VideoOutputSegment, 0, p.count)
	for range p.count {
		out = append(out, seg)
	}
	return out
}

func videoPrediction(req *composite.Request, d videoDefaults) composite.Usage {
	if req.Kind != composite.KindVideo || req.Video == nil {
		return composite.Usage{}
	}
	return composite.Usage{Ext: ext.UsageExtension{VideoOutputs: planVideo(req, d).segments()}}
}

func clipPrediction(req *composite.Request, d videoDefaults) composite.Usage {
	u := videoPrediction(req, d)
	if req.Kind != composite.KindVideo || req.Video == nil {
		return u
	}
	u.Ext.VideoOutputCount = i64(int64(len(u.Ext.VideoOutputs)))
	return u
}

func model3dPrediction(credits int64) composite.Usage {
	u := composite.Usage{Ext: ext.UsageExtension{Model3dOutputCount: i64(1)}}
	if credits > 0 {
		u.Ext.Model3dCreditsMilli = i64(credits * 1000)
	}
	return u
}

func modelOf(req *composite.Request) string {
	return strings.ToLower(req.Model)
}

func boolPtr(v bool) *bool { return &v }

// PredictUsage handles predict usage.
func (c *openAIVideo) PredictUsage(req *composite.Request) composite.Usage {
	return videoPrediction(req, videoDefaults{millis: 4000, width: 720, height: 1280})
}

// PredictUsage handles predict usage.
func (c *geminiVeo) PredictUsage(req *composite.Request) composite.Usage {
	return videoPrediction(req, veoDefaults(req))
}

// PredictUsage handles predict usage.
func (c *vertexVeo) PredictUsage(req *composite.Request) composite.Usage {
	return videoPrediction(req, veoDefaults(req))
}

func veoDefaults(req *composite.Request) videoDefaults {
	d := videoDefaults{millis: 8000, tier: "720p", aspect: "16:9"}
	model := modelOf(req)
	if !strings.Contains(model, "veo-2") {
		d.audio = boolPtr(true)
	}
	if strings.Contains(model, "fast") {
		d.mode = string(ext.VideoGenerationOptionsModeFast)
	}
	return d
}

// PredictUsage handles predict usage.
func (c *xaiVideo) PredictUsage(req *composite.Request) composite.Usage {
	return videoPrediction(req, videoDefaults{millis: 8000, tier: "1080p", aspect: "16:9"})
}

// PredictUsage handles predict usage.
func (c *dashscopeVideo) PredictUsage(req *composite.Request) composite.Usage {
	return videoPrediction(req, videoDefaults{millis: 5000, tier: "1080p", aspect: "16:9"})
}

type seedanceGen struct {
	tier string

	millis, smartMillis int64

	refVideoMillis int64
	audio          bool

	adaptive bool
	sizes    map[string]map[string][2]int64
}

var seedance10Sizes = map[string]map[string][2]int64{
	"480p": {
		"16:9": {864, 480}, "4:3": {736, 544}, "1:1": {640, 640}, "3:4": {544, 736}, "9:16": {480, 864}, "21:9": {960, 416},
	},
	"720p": {
		"16:9": {1248, 704}, "4:3": {1120, 832}, "1:1": {960, 960}, "3:4": {832, 1120}, "9:16": {704, 1248}, "21:9": {1504, 640},
	},
	"1080p": {
		"16:9": {1920, 1088}, "4:3": {1664, 1248}, "1:1": {1440, 1440}, "3:4": {1248, 1664}, "9:16": {1088, 1920}, "21:9": {2176, 928},
	},
}

var seedance20Sizes = map[string]map[string][2]int64{
	"480p": {
		"16:9": {864, 496}, "4:3": {752, 560}, "1:1": {640, 640}, "3:4": {560, 752}, "9:16": {496, 864}, "21:9": {992, 432},
	},
	"720p": {
		"16:9": {1280, 720}, "4:3": {1112, 834}, "1:1": {960, 960}, "3:4": {834, 1112}, "9:16": {720, 1280}, "21:9": {1470, 630},
	},
	"1080p": {
		"16:9": {1920, 1080}, "4:3": {1664, 1248}, "1:1": {1440, 1440}, "3:4": {1248, 1664}, "9:16": {1080, 1920}, "21:9": {2206, 946},
	},
	"4k": {
		"16:9": {3840, 2160}, "4:3": {3326, 2494}, "1:1": {2880, 2880}, "3:4": {2494, 3326}, "9:16": {2160, 3840}, "21:9": {4398, 1886},
	},
}

var seedance25Sizes = map[string]map[string][2]int64{
	"480p": {
		"16:9": {854, 480}, "4:3": {752, 560}, "1:1": {640, 640}, "3:4": {560, 752}, "9:16": {480, 854}, "21:9": {992, 432},
	},
	"720p":  seedance20Sizes["720p"],
	"1080p": seedance20Sizes["1080p"],
}

var (
	seedance25 = seedanceGen{tier: "720p", millis: 30_000, smartMillis: 30_000, refVideoMillis: 30_000, audio: true, adaptive: true, sizes: seedance25Sizes}
	seedance20 = seedanceGen{tier: "720p", millis: 5000, smartMillis: 15_000, refVideoMillis: 15_000, audio: true, adaptive: true, sizes: seedance20Sizes}
	seedance15 = seedanceGen{tier: "720p", millis: 5000, smartMillis: 12_000, audio: true, adaptive: true, sizes: seedance10Sizes}
	seedance10 = seedanceGen{tier: "1080p", millis: 5000, smartMillis: 12_000, sizes: seedance10Sizes}

	seedanceUnknown = seedanceGen{tier: "1080p", millis: 5000, smartMillis: 30_000, refVideoMillis: 30_000, sizes: seedance10Sizes}
)

func seedanceGenOf(model string) seedanceGen {
	name := strings.NewReplacer(".", "-", "_", "-").Replace(strings.ToLower(model))
	switch {
	case strings.Contains(name, "seedance-2-5"):
		return seedance25
	case strings.Contains(name, "seedance-2"):
		return seedance20
	case strings.Contains(name, "seedance-1-5") || strings.Contains(name, "seedance-v1-5"):
		return seedance15
	case strings.Contains(name, "lite"):
		g := seedance10
		g.tier = "720p"
		return g
	case strings.Contains(name, "seedance"):
		return seedance10
	}
	return seedanceUnknown
}

func largestAspect(table map[string][2]int64) string {
	best, area := "", int64(0)
	for _, aspect := range aspectOrder {
		if size, ok := table[aspect]; ok && size[0]*size[1] > area {
			best, area = aspect, size[0]*size[1]
		}
	}
	return best
}

var aspectOrder = [...]string{"16:9", "9:16", "4:3", "3:4", "1:1", "21:9"}

// PredictUsage handles predict usage.
func (c *arkVideo) PredictUsage(req *composite.Request) composite.Usage {
	if req.Kind != composite.KindVideo || req.Video == nil {
		return composite.Usage{}
	}
	g := seedanceGenOf(req.Model)
	d := videoDefaults{millis: g.millis, tier: g.tier, aspect: "16:9"}
	if g.audio {
		d.audio = boolPtr(true)
	}
	if smartDuration(req.Video) {
		d.millis = g.smartMillis
	}
	p := planVideo(req, d)
	s := mediashape.SpecOf(req.Video)
	tier := s.Tier
	if tier == "" {
		tier = d.tier
	}

	w, h := p.width, p.height
	if table, ok := g.sizes[tier]; ok {
		aspect := s.Aspect
		if aspect == "" && !g.adaptive && len(req.Video.FrameImages) == 0 {
			aspect = "16:9"
		}
		if _, known := table[aspect]; !known {
			aspect = largestAspect(table)
		}
		size := table[aspect]
		if explicitSize(req.Video) {
			w, h = max(w, size[0]), max(h, size[1])
		} else {
			w, h = size[0], size[1]
		}
	}
	fps := p.fps
	if fps <= 0 {
		fps = mediashape.DefaultFramesPerSecond
	}
	frames := p.frames
	if frames <= 0 {
		frames = satAddInt64(satMulDivInt64(fps, p.millis, 1000), 1)
	}
	if g.refVideoMillis > 0 && hasReferenceVideo(req.Video) {
		frames = satAddInt64(frames, satMulDivInt64(fps, g.refVideoMillis, 1000))
	}
	tokens := ceilDiv1024Product(w, h, frames)
	u := videoTokenUsage(satMulInt64(tokens, p.count))
	u.Ext.VideoOutputs = p.segments()
	return *u
}

func smartDuration(v *composite.VideoRequest) bool {
	return v.Duration != nil && strings.TrimSpace(v.Duration.String()) == "-1"
}

func hasReferenceVideo(v *composite.VideoRequest) bool {
	if len(v.FrameImages) > 0 {
		return false
	}
	for _, ref := range v.InputReferences {
		if ref.MediaType != nil && structure.TopLevelMediaType(*ref.MediaType) == "video" {
			return true
		}
	}
	return len(v.InputReferences) == 0 && gjson.GetBytes(v.ProviderOptions["bytedance"], "referenceVideos.#").Int() > 0
}

func explicitSize(v *composite.VideoRequest) bool {
	if v.Resolution == nil {
		return false
	}
	_, _, ok := mediashape.ParseSize(*v.Resolution)
	return ok
}

// PredictUsage handles predict usage.
func (c *klingVideo) PredictUsage(req *composite.Request) composite.Usage {
	d := videoDefaults{millis: 5000, tier: "720p", aspect: "16:9", mode: string(ext.VideoGenerationOptionsModeStd)}
	if req.Video != nil && mediashape.SpecOf(req.Video).Mode == string(ext.VideoGenerationOptionsModePro) {
		d.tier = "1080p"
	}
	return videoPrediction(req, d)
}

// PredictUsage handles predict usage.
func (c *minimaxV1) PredictUsage(req *composite.Request) composite.Usage {
	return clipPrediction(req, videoDefaults{millis: 6000, tier: "768p", aspect: "16:9"})
}

// PredictUsage handles predict usage.
func (c *minimaxV2) PredictUsage(req *composite.Request) composite.Usage {
	return videoPrediction(req, videoDefaults{millis: 6000, tier: "768p", aspect: "16:9"})
}

// PredictUsage handles predict usage.
func (c *runwayVideo) PredictUsage(req *composite.Request) composite.Usage {
	return videoPrediction(req, videoDefaults{millis: 10_000, width: 1280, height: 720})
}

// PredictUsage handles predict usage.
func (c *lumaVideo) PredictUsage(req *composite.Request) composite.Usage {
	return clipPrediction(req, videoDefaults{millis: 5000, tier: "1080p", aspect: "16:9"})
}

// PredictUsage handles predict usage.
func (c *replicatePrediction) PredictUsage(req *composite.Request) composite.Usage {
	s := mediashape.SpecOf(req.Video)
	count := min(max(s.Count, 1), maxPredictedVideoOutputs)
	u := composite.Usage{Ext: ext.UsageExtension{VideoOutputCount: i64(count)}}
	if s.DurationMillis > 0 && s.Width > 0 {
		u.Ext.VideoOutputs = planVideo(req, videoDefaults{}).segments()
	}
	return u
}

// PredictUsage handles predict usage.
func (c *tripoModel3D) PredictUsage(req *composite.Request) composite.Usage {
	if req.Kind != composite.KindModel3D || req.Model3D == nil {
		return model3dPrediction(0)
	}
	m := req.Model3D.Model3DRequest
	var credits int64
	switch m.Task {
	case ext.Model3DRequestTaskTextToModel:
		credits = 10
	case ext.Model3DRequestTaskImageToModel, ext.Model3DRequestTaskMultiviewToModel:
		credits = 20
	default:
		return model3dPrediction(50)
	}
	if m.Texture == nil || *m.Texture {
		if strings.EqualFold(textOf(m.TextureQuality), "detailed") {
			credits += 20
		} else {
			credits += 10
		}
	}
	if m.Topology != nil && *m.Topology == ext.Model3DRequestTopologyQuad {
		credits += 5
	}
	if providerOption(m.ProviderOptions, "tripo", "style").Exists() {
		credits += 5
	}
	return model3dPrediction(credits)
}

// PredictUsage handles predict usage.
func (c *meshyModel3D) PredictUsage(req *composite.Request) composite.Usage {
	if req.Kind != composite.KindModel3D || req.Model3D == nil {
		return model3dPrediction(0)
	}
	m := req.Model3D.Model3DRequest
	model := strings.ToLower(textOf(m.ModelVersion))
	if model == "" {
		model = modelOf(req)
	}
	light := strings.Contains(model, "lite") || strings.Contains(model, "t2")
	textureRes := strings.ToLower(providerOption(m.ProviderOptions, "meshy", "texture_resolution").String())
	eightK := textureRes == "8k" || strings.EqualFold(textOf(m.TextureQuality), "8k")
	var credits int64
	refine := m.Task == ext.Model3DRequestTaskRefine || req.Model3D.Ext != nil && req.Model3D.Ext.TaskRef != nil
	switch {
	case refine:
		credits = 10
		if eightK {
			credits = 15
		}
	case c.submit.Key == "meshy.model3d.generate~image" || len(m.Images) > 0:
		textured := m.Texture == nil || *m.Texture
		switch {
		case !textured && light:
			credits = 5
		case !textured:
			credits = 20
		case light && eightK:
			credits = 20
		case light:
			credits = 15
		case eightK:
			credits = 35
		default:
			credits = 30
		}
	default:
		credits = 20
		if light {
			credits = 5
		}
	}
	switch strings.ToLower(providerOption(m.ProviderOptions, "meshy", "geometry_resolution").String()) {
	case "2k", "4k":
		credits += 5
	}
	if providerOption(m.ProviderOptions, "meshy", "add_low_poly").Bool() {
		credits += 10
	}
	return model3dPrediction(credits)
}

func providerOption(raw []byte, ns, key string) gjson.Result {
	if len(raw) == 0 {
		return gjson.Result{}
	}
	return gjson.GetBytes(raw, ns+"."+key)
}
