// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func TestApplyMeasured(t *testing.T) {
	a := ext.MediaAsset{Role: ext.MediaAssetRoleVideo, Width: ptr[int64](1920), Height: ptr[int64](1080)}
	probeHasAudio := true
	ApplyMeasured(&a, Measured{
		Width: ptr[int64](1280), Height: ptr[int64](720), FPS: ptr[int64](24), DurationMillis: ptr[int64](8000), HasAudio: &probeHasAudio,
	})
	if *a.Width != 1920 || *a.WidthSource != ext.MeasureSourceUpstream || *a.HeightSource != ext.MeasureSourceUpstream {
		t.Fatalf("upstream values must win: %+v", a)
	}
	if *a.Fps != 24 || *a.FpsSource != ext.MeasureSourceProbe || *a.DurationMillis != 8000 || *a.DurationMillisSource != ext.MeasureSourceProbe {
		t.Fatalf("probe values must fill the gaps: %+v", a)
	}
	if !*a.HasAudio || *a.HasAudioSource != ext.MeasureSourceProbe {
		t.Fatalf("hasAudio: %+v", a)
	}

	b := ext.MediaAsset{Role: ext.MediaAssetRoleAudio, DurationMillis: ptr[int64](500), DurationMillisSource: &[]ext.MeasureSource{ext.MeasureSourceProbe}[0]}
	ApplyMeasured(&b, Measured{})
	if *b.DurationMillisSource != ext.MeasureSourceProbe || b.Width != nil || b.WidthSource != nil {
		t.Fatalf("existing marker or empty measurement: %+v", b)
	}
}
