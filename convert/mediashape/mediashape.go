// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package mediashape provides mediashape primitives.
package mediashape

import (
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

var tierShortEdges = map[string]int64{
	"360p": 360, "480p": 480, "512p": 512, "540p": 540, "720p": 720, "768p": 768, "1080p": 1080, "2k": 1440, "4k": 2160,
}

// TierEdge handles tier edge.
func TierEdge(tier string) (int64, bool) {
	t := strings.ToLower(strings.TrimSpace(tier))
	switch t {
	case "2160p":
		t = "4k"
	case "1440p":
		t = "2k"
	}
	edge, ok := tierShortEdges[t]
	return edge, ok
}

// NormalizeTier handles normalize tier.
func NormalizeTier(tier string) (string, bool) {
	edge, ok := TierEdge(tier)
	if !ok {
		return "", false
	}
	return TierOfEdge(edge), true
}

// TierOfEdge handles tier of edge.
func TierOfEdge(short int64) string {
	switch {
	case short <= 360:
		return "360p"
	case short <= 480:
		return "480p"
	case short <= 512:
		return "512p"
	case short <= 540:
		return "540p"
	case short <= 720:
		return "720p"
	case short <= 768:
		return "768p"
	case short <= 1080:
		return "1080p"
	case short <= 1440:
		return "2k"
	}
	return "4k"
}

// Tier handles tier.
func Tier(width, height int64) string {
	return TierOfEdge(min(width, height))
}

// ParseSize parses size from its wire or text representation.
func ParseSize(s string) (width, height int64, ok bool) {
	s = strings.TrimSpace(s)
	for _, sep := range []string{"x", "*", "X", "×", ":"} {
		w, h, found := strings.Cut(s, sep)
		if !found {
			continue
		}
		wi, err1 := strconv.ParseInt(strings.TrimSpace(w), 10, 64)
		hi, err2 := strconv.ParseInt(strings.TrimSpace(h), 10, 64)
		if err1 != nil || err2 != nil || wi <= 0 || hi <= 0 {
			return 0, 0, false
		}
		if sep == ":" && wi < 64 && hi < 64 {
			return 0, 0, false
		}
		return wi, hi, true
	}
	return 0, 0, false
}

// FormatSize handles format size.
func FormatSize(width, height int64, sep string) string {
	return strconv.FormatInt(width, 10) + sep + strconv.FormatInt(height, 10)
}

// ParseAspect parses aspect from its wire or text representation.
func ParseAspect(s string) (w, h int64, ok bool) {
	a, b, found := strings.Cut(strings.TrimSpace(s), ":")
	if !found {
		return 0, 0, false
	}
	wi, err1 := strconv.ParseInt(strings.TrimSpace(a), 10, 64)
	hi, err2 := strconv.ParseInt(strings.TrimSpace(b), 10, 64)
	if err1 != nil || err2 != nil || wi <= 0 || hi <= 0 {
		return 0, 0, false
	}
	return wi, hi, true
}

var commonAspects = []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9", "9:21", "3:2", "2:3", "4:5", "5:4"}

// AspectOf handles aspect of.
func AspectOf(width, height int64) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	ratio := float64(width) / float64(height)
	best, bestDiff := "", math.MaxFloat64
	for _, a := range commonAspects {
		aw, ah, _ := ParseAspect(a)
		diff := math.Abs(ratio/(float64(aw)/float64(ah)) - 1)
		if diff < bestDiff {
			best, bestDiff = a, diff
		}
	}
	if bestDiff <= 0.03 {
		return best
	}
	g := gcd(width, height)
	return fmt.Sprintf("%d:%d", width/g, height/g)
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// SizeOf handles size of.
func SizeOf(value, aspect string) (width, height int64, ok bool) {
	if w, h, ok := ParseSize(value); ok {
		return w, h, true
	}
	short, ok := TierEdge(value)
	if !ok {
		return 0, 0, false
	}
	w, h := SizeFromShortEdge(short, aspect)
	return w, h, true
}

func mulDivInt64(a, b, den int64) int64 {
	if a <= 0 || b <= 0 || den <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi >= uint64(den) {
		return math.MaxInt64 - 1
	}
	q, _ := bits.Div64(hi, lo, uint64(den))
	if q >= math.MaxInt64 {
		return math.MaxInt64 - 1
	}
	return int64(q)
}

// SizeFromShortEdge handles size from short edge.
func SizeFromShortEdge(short int64, aspect string) (width, height int64) {
	if short <= 0 {
		return 0, 0
	}
	aw, ah, ok := ParseAspect(aspect)
	if !ok {
		aw, ah = 16, 9
	}
	if aw >= ah {
		return even(mulDivInt64(short, aw, ah)), short
	}
	return short, even(mulDivInt64(short, ah, aw))
}

func even(n int64) int64 {
	if n%2 != 0 {
		return n + 1
	}
	return n
}
