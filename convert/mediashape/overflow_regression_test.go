// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediashape

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func TestMediaShapeRejectsExponentBombAndOverflowsCleanly(t *testing.T) {
	bomb := json.Number("1e100000000")
	if _, ok := Number(&bomb); ok {
		t.Fatal("Number accepted 1e100000000 exponent bomb")
	}
	if _, ok := WholeSeconds(&bomb); ok {
		t.Fatal("WholeSeconds accepted 1e100000000 exponent bomb")
	}

	hugeWhole := json.Number("100000000000000000000")
	if _, ok := WholeSeconds(&hugeWhole); ok {
		t.Fatal("WholeSeconds accepted integer exceeding int64")
	}
	if r, ok := Number(&hugeWhole); !ok || Millis(r) != math.MaxInt64 {
		t.Fatalf("Millis(1e20) = %d (ok=%v), want MaxInt64", Millis(r), ok)
	}

	highPrecFPS := json.Number("29.97000000000000000001")
	hugeFrames := int64(math.MaxInt64 / 2)
	spec := SpecOf(&composite.VideoRequest{
		Ext: &composite.RequestExt{
			VideoGenerationOptions: &ext.VideoGenerationOptions{
				Frames: &hugeFrames,
			},
		},
	})
	if spec.DurationMillis <= 0 {
		t.Fatalf("SpecOf huge frames overflowed DurationMillis to %d", spec.DurationMillis)
	}

	v := &composite.VideoRequest{}
	v.Fps = &highPrecFPS
	if got := SpecOf(v).FPS; got != 29 {
		t.Fatalf("SpecOf high-precision FPS = %d, want 29", got)
	}

	w, h := SizeFromShortEdge(1080, "9223372036854775807:1")
	if w <= 0 || h != 1080 {
		t.Fatalf("SizeFromShortEdge overflowed: w=%d h=%d", w, h)
	}
}
