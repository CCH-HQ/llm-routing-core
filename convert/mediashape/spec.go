// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediashape

import (
	"encoding/json"
	"math"
	"math/big"
	"math/bits"
	"strconv"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

const DefaultFramesPerSecond = 24

type VideoSpec struct {
	DurationMillis int64

	Width, Height int64

	Tier string

	Aspect string

	Audio *bool

	Count int64

	FPS int64

	Frames int64

	Mode string
}

// Options handles options.
func Options(v *composite.VideoRequest) *ext.VideoGenerationOptions {
	if v == nil || v.Ext == nil {
		return nil
	}
	return v.Ext.VideoGenerationOptions
}

// SpecOf handles spec of.
func SpecOf(v *composite.VideoRequest) VideoSpec {
	var s VideoSpec
	if v == nil {
		return s
	}
	s.Count = max(v.N, 1)
	opts := Options(v)
	if fps, ok := Number(v.Fps); ok {
		s.FPS = clampedBigInt64(new(big.Int).Quo(fps.Num(), fps.Denom()))
	}
	if d, ok := Number(v.Duration); ok {
		s.DurationMillis = Millis(d)
	}
	if opts != nil && opts.Frames != nil && *opts.Frames > 0 {
		s.Frames = *opts.Frames
		if s.DurationMillis == 0 {
			fps := s.FPS
			if fps <= 0 {
				fps = DefaultFramesPerSecond
			}
			hi, lo := bits.Mul64(uint64(*opts.Frames), 1000)
			if hi >= uint64(fps) {
				s.DurationMillis = math.MaxInt64
			} else if q, _ := bits.Div64(hi, lo, uint64(fps)); q > math.MaxInt64 {
				s.DurationMillis = math.MaxInt64
			} else {
				s.DurationMillis = int64(q)
			}
		}
	}
	if v.AspectRatio != nil {
		s.Aspect = *v.AspectRatio
	}
	if v.Resolution != nil {
		if w, h, ok := ParseSize(*v.Resolution); ok {
			s.Width, s.Height = w, h
		}
	}
	if s.Width == 0 && opts != nil && opts.ResolutionTier != nil {
		if short, ok := TierEdge(string(*opts.ResolutionTier)); ok {
			s.Width, s.Height = SizeFromShortEdge(short, s.Aspect)
		}
	}
	if s.Width > 0 {
		s.Tier = Tier(s.Width, s.Height)
		if s.Aspect == "" {
			s.Aspect = AspectOf(s.Width, s.Height)
		}
	}
	if opts != nil && opts.ResolutionTier != nil {
		if tier, ok := NormalizeTier(string(*opts.ResolutionTier)); ok {
			s.Tier = tier
		}
	}
	if v.GenerateAudio != nil {
		audio := *v.GenerateAudio
		s.Audio = &audio
	}
	if opts != nil && opts.Mode != nil {
		s.Mode = string(*opts.Mode)
	}
	return s
}

const (
	maxNumericTextBytes = 128
	maxDecimalExponent  = 38
)

func clampedBigInt64(z *big.Int) int64 {
	if z.IsInt64() {
		return z.Int64()
	}
	if z.Sign() < 0 {
		return math.MinInt64
	}
	return math.MaxInt64
}

// Number handles number.
func Number(n *json.Number) (*big.Rat, bool) {
	if n == nil || *n == "" {
		return nil, false
	}
	s := strings.TrimSpace(string(*n))
	if s == "" || len(s) > maxNumericTextBytes {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 && !strings.Contains(s, "/") {
		exp, err := strconv.Atoi(s[i+1:])
		if err != nil || exp < -maxDecimalExponent || exp > maxDecimalExponent {
			return nil, false
		}
	}
	q, ok := new(big.Rat).SetString(s)
	if !ok || q.Sign() <= 0 {
		return nil, false
	}
	return q, true
}

// Millis handles millis.
func Millis(seconds *big.Rat) int64 {
	q := new(big.Rat).Mul(seconds, big.NewRat(1000, 1))
	return clampedBigInt64(new(big.Int).Quo(q.Num(), q.Denom()))
}

// WholeSeconds handles whole seconds.
func WholeSeconds(n *json.Number) (int64, bool) {
	q, ok := Number(n)
	if !ok || !q.IsInt() || !q.Num().IsInt64() {
		return 0, false
	}
	return q.Num().Int64(), true
}

// Seconds handles seconds.
func Seconds(seconds int64) *json.Number {
	n := json.Number(big.NewInt(seconds).String())
	return &n
}
