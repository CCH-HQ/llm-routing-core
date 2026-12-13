// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestMediaTaskConversionsExcludeDerivativeVideoOperationsAsGenericCodecs(t *testing.T) {
	t.Parallel()
	var sawSameShapeRemix bool
	for _, c := range MediaTaskConversions() {
		in, ok := catalog.EndpointByID(c.InboundCatalogEndpointID)
		require.True(t, ok, c.InboundCatalogEndpointID)
		out, ok := catalog.EndpointByID(c.OutboundCatalogEndpointID)
		require.True(t, ok, c.OutboundCatalogEndpointID)
		if in.EndpointType != "video" {
			continue
		}
		switch in.Operation {
		case "video.remix", "video.edit", "video.extend":
			require.Equal(t, in.Operation, out.Operation, "derivative video pair %s -> %s must keep the same operation", in.Key, out.Key)
			require.True(t, sameShapeElsewhere(in, out), "derivative video pair %s -> %s must only pair same-shape passthrough endpoints", in.Key, out.Key)
			if in.Operation == "video.remix" {
				sawSameShapeRemix = true
			}
		case "video.generate":
			require.Equal(t, "video.generate", out.Operation, "video.generate pair %s -> %s must not target %s", in.Key, out.Key, out.Operation)
		}
	}
	require.True(t, sawSameShapeRemix, "expected same-shape minimax.video.remix -> baiduvod.video.remix pair to stay intact")
}

func TestMediaCodecConvertibleOperationRejectsURLBasedVideoDerivatives(t *testing.T) {
	t.Parallel()
	genA := &catgen.Endpoint{Key: "a.video.generate", Provider: "a", EndpointType: "video", Operation: "video.generate", Format: "fmt_a", Codec: "codec_a"}
	genB := &catgen.Endpoint{Key: "b.video.generate", Provider: "b", EndpointType: "video", Operation: "video.generate", Format: "fmt_b", Codec: "codec_b"}
	require.True(t, crossFormat(genA, genB))

	for _, op := range []string{"video.remix", "video.edit", "video.extend"} {
		derivA := &catgen.Endpoint{Key: "a." + op, Provider: "a", EndpointType: "video", Operation: op, Format: "fmt_a", Codec: "codec_a"}
		derivB := &catgen.Endpoint{Key: "b." + op, Provider: "b", EndpointType: "video", Operation: op, Format: "fmt_b", Codec: "codec_b"}
		derivAShape2 := &catgen.Endpoint{Key: "a." + op + "~v2", Provider: "a", EndpointType: "video", Operation: op, Format: "fmt_a", Codec: "codec_a_v2"}

		require.False(t, crossFormat(derivA, genB), "%s -> video.generate must not crossFormat", op)
		require.False(t, crossFormat(genA, derivB), "video.generate -> %s must not crossFormat", op)
		require.False(t, crossFormat(derivA, derivB), "%s -> %s across formats must not crossFormat", op, op)
		require.False(t, otherShape(derivA, derivAShape2), "%s -> %s across shapes must not otherShape", op, op)
		require.False(t, otherShape(derivA, genA), "%s -> video.generate must not otherShape", op)
	}
}
