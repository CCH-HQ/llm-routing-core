// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediashape

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

func TestSizeOf(t *testing.T) {
	cases := []struct {
		value, aspect string
		w, h          int64
	}{
		{"1280x720", "", 1280, 720},
		{"1280*720", "", 1280, 720},
		{"1280:720", "", 1280, 720},
		{"720p", "", 1280, 720},
		{"480p", "16:9", 854, 480},
		{"1080P", "9:16", 1080, 1920},
		{"768P", "16:9", 1366, 768},
		{"4k", "1:1", 2160, 2160},
		{"2160p", "16:9", 3840, 2160},
	}
	for _, tc := range cases {
		w, h, ok := SizeOf(tc.value, tc.aspect)
		if !ok || w != tc.w || h != tc.h {
			t.Errorf("SizeOf(%q, %q) = %d %d %v, want %d %d", tc.value, tc.aspect, w, h, ok, tc.w, tc.h)
		}
	}
	for _, bad := range []string{"huge", "16:9", ""} {
		if _, _, ok := SizeOf(bad, ""); ok {
			t.Errorf("SizeOf(%q) must not give a size", bad)
		}
	}
}

func TestTierAndAspect(t *testing.T) {
	cases := []struct {
		w, h         int64
		tier, aspect string
	}{
		{1280, 720, "720p", "16:9"},
		{720, 1280, "720p", "9:16"},
		{1024, 1792, "1080p", "9:16"},
		{1792, 1024, "1080p", "16:9"},
		{854, 480, "480p", "16:9"},
		{960, 540, "540p", "16:9"},
		{1366, 768, "768p", "16:9"},
		{2560, 1440, "2k", "16:9"},
		{3840, 2160, "4k", "16:9"},
		{1024, 1024, "1080p", "1:1"},
		{1440, 1080, "1080p", "4:3"},
		{1000, 700, "720p", "10:7"},
	}
	for _, tc := range cases {
		if got := Tier(tc.w, tc.h); got != tc.tier {
			t.Errorf("Tier(%d, %d) = %s, want %s", tc.w, tc.h, got, tc.tier)
		}
		if got := AspectOf(tc.w, tc.h); got != tc.aspect {
			t.Errorf("AspectOf(%d, %d) = %s, want %s", tc.w, tc.h, got, tc.aspect)
		}
	}
	for in, want := range map[string]string{"720P": "720p", "2160p": "4k", "1440P": "2k", "4K": "4k", "512P": "512p"} {
		if got, ok := NormalizeTier(in); !ok || got != want {
			t.Errorf("NormalizeTier(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
}

func TestSpecOf(t *testing.T) {
	n := func(s string) *json.Number { v := json.Number(s); return &v }
	str := func(s string) *string { return &s }
	tier := ext.VideoGenerationOptionsResolutionTier1080p
	frames := int64(121)
	audio := true
	mode := ext.VideoGenerationOptionsModePro

	sora := SpecOf(&composite.VideoRequest{VideoModelCallOptions: v4.VideoModelCallOptions{N: 1, Duration: n("8"), Resolution: str("1280x720")}})
	if sora.DurationMillis != 8000 || sora.Width != 1280 || sora.Height != 720 || sora.Tier != "720p" || sora.Aspect != "16:9" || sora.Count != 1 {
		t.Errorf("sora spec = %+v", sora)
	}
	veo := SpecOf(&composite.VideoRequest{
		VideoModelCallOptions: v4.VideoModelCallOptions{N: 2, Duration: n("6"), AspectRatio: str("9:16"), GenerateAudio: &audio},
		Ext:                   &composite.RequestExt{VideoGenerationOptions: &ext.VideoGenerationOptions{ResolutionTier: &tier, Mode: &mode}},
	})
	if veo.Width != 1080 || veo.Height != 1920 || veo.Tier != "1080p" || veo.Count != 2 || veo.Audio == nil || !*veo.Audio || veo.Mode != "pro" {
		t.Errorf("veo spec = %+v", veo)
	}
	seedance := SpecOf(&composite.VideoRequest{
		VideoModelCallOptions: v4.VideoModelCallOptions{N: 1, Fps: n("24")},
		Ext:                   &composite.RequestExt{VideoGenerationOptions: &ext.VideoGenerationOptions{Frames: &frames}},
	})
	if seedance.DurationMillis != 5041 || seedance.Frames != 121 || seedance.FPS != 24 {
		t.Errorf("seedance spec = %+v", seedance)
	}
	fractional := SpecOf(&composite.VideoRequest{VideoModelCallOptions: v4.VideoModelCallOptions{Duration: n("5.5")}})
	if fractional.DurationMillis != 5500 || fractional.Count != 1 {
		t.Errorf("fractional spec = %+v", fractional)
	}
	if _, ok := WholeSeconds(n("5.5")); ok {
		t.Error("5.5 seconds is not a whole number of seconds")
	}
	if s, ok := WholeSeconds(n("10")); !ok || s != 10 {
		t.Errorf("WholeSeconds(10) = %d %v", s, ok)
	}
}
