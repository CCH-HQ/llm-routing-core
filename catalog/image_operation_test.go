// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestImageOperationServedBy(t *testing.T) {
	cases := []struct {
		name              string
		needed            string
		inbound, outbound string
		want              bool
	}{
		{"generation on a generate endpoint", "image.generate", "openai.conversation.responses.create", "openai.image.generate", true},
		{"generation on an edit endpoint", "image.generate", "openai.conversation.responses.create", "openai.image.edit", false},
		{"generation on an upscale endpoint", "image.generate", "openai.conversation.chat_completions.create", "stability.image.upscale", false},
		{"native generation on the edit endpoint of the same format", "image.generate", "openai.image.generate", "openai.image.edit", false},
		{"edit on an edit endpoint", "image.edit", "openai.image.edit", "stability.image.edit", true},
		{"edit on a generate endpoint without reference images", "image.edit", "openai.conversation.responses.create", "openai.image.generate", false},
		{"edit on a reference-image generate endpoint", "image.edit", "openai.image.edit", "ark.image.generate", true},
		{"edit on an asynchronous reference-image generate endpoint", "image.edit", "openai.image.edit", "kling.image.generate", true},
		{"edit on stability core generation", "image.edit", "openai.image.edit", "stability.image.generate", false},
		{"stability image-to-image passthrough", "image.edit", "stability.image.generate~sd3", "stability.image.generate~sd3", true},
		{"edit on stability ultra generation", "image.edit", "openai.image.edit", "stability.image.generate~ultra", true},
		{"edit on stability sd3 generation", "image.edit", "stability.image.edit", "stability.image.generate~sd3", true},
		{"stability sd3 image-to-image rejected on core", "image.edit", "stability.image.generate~sd3", "stability.image.generate", false},
		{"edit rejected on xai generation without image input", "image.edit", "openai.image.edit", "xai.image.generate", false},
		{"upscale on an upscale endpoint", "image.upscale", "stability.image.upscale", "stability.image.upscale~creative", true},
		{"upscale on a generate endpoint", "image.upscale", "stability.image.upscale", "ark.image.generate", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ImageOperationServedBy(tc.needed, MustEndpoint(tc.inbound), MustEndpoint(tc.outbound)); got != tc.want {
				t.Fatalf("ImageOperationServedBy(%s, %s, %s) = %v, want %v", tc.needed, tc.inbound, tc.outbound, got, tc.want)
			}
		})
	}
	if ImageOperationServedBy("image.generate", nil, MustEndpoint("openai.image.generate")) != true {
		t.Fatal("an internal caller without an inbound endpoint is judged by the operation")
	}
	var missing *catgen.Endpoint
	if ImageOperationServedBy("image.generate", nil, missing) {
		t.Fatal("an outbound endpoint missing from the catalog performs nothing")
	}
}

func TestImageOutputOperation(t *testing.T) {
	for op, want := range map[string]bool{
		"image.generate": true, "image.edit": true, "image.variation": true, "image.upscale": true,
		"image.get": false, "image.cancel": false, "conversation.responses.create": false,
	} {
		if got := ImageOutputOperation(op); got != want {
			t.Fatalf("ImageOutputOperation(%s) = %v, want %v", op, got, want)
		}
	}
}

func TestImageFileReferenceServedBy(t *testing.T) {
	cases := []struct {
		name              string
		inbound, outbound string
		want              bool
	}{
		{"openai json_or_multipart edit", "openai.image.edit", "openai.image.edit", true},
		{"azure v1 multipart-only edit rejected", "openai.image.edit", "azure.image.edit", false},
		{"azure dated multipart-only edit rejected", "openai.image.edit", "azure.image.edit~dated", false},
		{"deepinfra multipart-only edit rejected", "openai.image.edit", "deepinfra.image.edit", false},
		{"foreign format rejected", "openai.image.edit", "ark.image.generate", false},
		{"non-image endpoint rejected", "openai.image.edit", "openai.conversation.chat_completions.create", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ImageFileReferenceServedBy(MustEndpoint(tc.inbound), MustEndpoint(tc.outbound)); got != tc.want {
				t.Fatalf("ImageFileReferenceServedBy(%s, %s) = %v, want %v", tc.inbound, tc.outbound, got, tc.want)
			}
		})
	}
	if ImageFileReferenceServedBy(nil, MustEndpoint("openai.image.edit")) || ImageFileReferenceServedBy(MustEndpoint("openai.image.edit"), nil) {
		t.Fatal("nil endpoints cannot serve file_id references")
	}
}
