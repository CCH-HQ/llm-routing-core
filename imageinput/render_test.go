// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/imageinput"
)

// findSpan 返回 sub 在 body 中第一次出现的 [start, end) 字节区间。
func findSpan(t *testing.T, body, sub string) (int, int) {
	t.Helper()
	i := strings.Index(body, sub)
	if i < 0 {
		t.Fatalf("substring %q not found in %s", sub, body)
	}
	return i, i + len(sub)
}

func assertValidJSON(t *testing.T, b []byte) {
	t.Helper()
	if !json.Valid(b) {
		t.Fatalf("rendered output is not valid JSON:\n%s", string(b))
	}
}

func assertZeroCopyData(t *testing.T, edits []imageinput.SpanEdit, want []byte) {
	t.Helper()
	for _, e := range edits {
		if bytes.Equal(e.Data, want) && len(want) > 0 && &e.Data[0] == &want[0] {
			return
		}
	}
	t.Fatalf("expected at least one SpanEdit referencing want backing slice zero-copy")
}

// TestRenderGoldenAllFourProtocols 是任务 2 规定的四种协议渲染金样例测试，
// 覆盖单张替换、仅修正类型、链接转内联、合并插入文字块、占位替换与 cache_control 原值复制。
func TestRenderGoldenAllFourProtocols(t *testing.T) {
	t.Run("anthropic_messages_merge_and_cache_control", func(t *testing.T) {
		body := `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[` +
			`{"type":"image","source":{"type":"base64","data":"OLD_B64_1","media_type":"image/png"},"cache_control":{"type":"ephemeral"}},` +
			`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"OLD_B64_2"}},` +
			`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"OLD_B64_3"},"cache_control":{"type":"ephemeral","ttl":"1h"}},` +
			`{"type":"image","source":{"type":"url","url":"https://example.com/pic.png"},"cache_control":{"type":"ephemeral"}}` +
			`]}]}`

		p1Start, p1End := findSpan(t, body, `{"type":"image","source":{"type":"base64","data":"OLD_B64_1","media_type":"image/png"},"cache_control":{"type":"ephemeral"}}`)
		v1Start, v1End := findSpan(t, body, `OLD_B64_1`)
		m1Start, m1End := findSpan(t, body, `image/png`)

		p2Start, p2End := findSpan(t, body, `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"OLD_B64_2"}}`)
		p3Start, p3End := findSpan(t, body, `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"OLD_B64_3"},"cache_control":{"type":"ephemeral","ttl":"1h"}}`)
		p4Start, p4End := findSpan(t, body, `{"type":"image","source":{"type":"url","url":"https://example.com/pic.png"},"cache_control":{"type":"ephemeral"}}`)
		s4Start, s4End := findSpan(t, body, `{"type":"url","url":"https://example.com/pic.png"}`)

		mergedBytes := []byte("MERGED_JPEG_B64")
		urlBytes := []byte("INLINED_URL_B64")

		edits, err := imageinput.RenderEdits(imageinput.RenderRequest{
			Protocol: imageinput.ProtocolAnthropic,
			SingleImages: []imageinput.ImageRewrite{
				{
					Span: imageinput.ImageSpan{
						Order:       4,
						Source:      catgen.ImageInputSourceURL,
						SourceStart: s4Start,
						SourceEnd:   s4End,
						PartStart:   p4Start,
						PartEnd:     p4End,
					},
					NewMediaType: "image/jpeg",
					NewData:      urlBytes,
				},
			},
			MergedGroups: []imageinput.MergedGroupRewrite{
				{
					Members: []imageinput.ImageSpan{
						{
							Order:          1,
							Source:         catgen.ImageInputSourceBase64,
							ValueStart:     v1Start,
							ValueEnd:       v1End,
							MediaTypeStart: m1Start,
							MediaTypeEnd:   m1End,
							PartStart:      p1Start,
							PartEnd:        p1End,
						},
						{
							Order:     2,
							PartStart: p2Start,
							PartEnd:   p2End,
						},
						{
							Order:           3,
							PartStart:       p3Start,
							PartEnd:         p3End,
							CacheControlRaw: []byte(`{"type":"ephemeral","ttl":"1h"}`),
						},
					},
					NewMediaType: "image/jpeg",
					NewData:      mergedBytes,
				},
			},
		})
		if err != nil {
			t.Fatalf("RenderEdits err: %v", err)
		}
		assertZeroCopyData(t, edits, mergedBytes)
		assertZeroCopyData(t, edits, urlBytes)

		got, err := imageinput.ApplySpanEdits([]byte(body), edits)
		if err != nil {
			t.Fatalf("ApplySpanEdits err: %v", err)
		}
		assertValidJSON(t, got)

		want := `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[` +
			`{"type":"text","text":"[Combined image: images 1, 2, 3 of this request, each labeled with its number in the top-left corner, left to right, top to bottom.]"},` +
			`{"type":"image","source":{"type":"base64","data":"MERGED_JPEG_B64","media_type":"image/jpeg"},"cache_control":{"type":"ephemeral"}},` +
			`{"type":"text","text":"[Image 2 of this request is shown in the combined image above, labeled 2.]"},` +
			`{"type":"text","text":"[Image 3 of this request is shown in the combined image above, labeled 3.]","cache_control":{"type":"ephemeral","ttl":"1h"}},` +
			`{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"INLINED_URL_B64"},"cache_control":{"type":"ephemeral"}}` +
			`]}]}`
		if string(got) != want {
			t.Fatalf("anthropic golden mismatch:\n got: %s\nwant: %s", string(got), want)
		}
	})

	t.Run("openai_chat_object_shorthand_url_and_merge", func(t *testing.T) {
		body := `{"model":"gpt-4o","messages":[{"role":"user","content":[` +
			`{"type":"image_url","image_url":{"url":"data:image/png;base64,OLD_1","detail":"high"}},` +
			`{"type":"image_url","image_url":"data:image/png;base64,OLD_2"},` +
			`{"type":"image_url","image_url":{"url":"https://example.com/a.webp","detail":"low"}}` +
			`]}]}`

		p1Start, p1End := findSpan(t, body, `{"type":"image_url","image_url":{"url":"data:image/png;base64,OLD_1","detail":"high"}}`)
		v1Start, v1End := findSpan(t, body, `data:image/png;base64,OLD_1`)
		pay1Start, _ := findSpan(t, body, `OLD_1`)

		p2Start, p2End := findSpan(t, body, `{"type":"image_url","image_url":"data:image/png;base64,OLD_2"}`)

		p3Start, p3End := findSpan(t, body, `{"type":"image_url","image_url":{"url":"https://example.com/a.webp","detail":"low"}}`)
		v3Start, v3End := findSpan(t, body, `https://example.com/a.webp`)

		mergedBytes := []byte("MERGED_CHAT_B64")
		inlinedBytes := []byte("URL_CHAT_B64")

		edits, err := imageinput.RenderEdits(imageinput.RenderRequest{
			Protocol: imageinput.ProtocolOpenAIChat,
			SingleImages: []imageinput.ImageRewrite{
				{
					Span: imageinput.ImageSpan{
						Order:      3,
						Source:     catgen.ImageInputSourceURL,
						ValueStart: v3Start,
						ValueEnd:   v3End,
						PartStart:  p3Start,
						PartEnd:    p3End,
					},
					NewMediaType: "image/jpeg",
					NewData:      inlinedBytes,
				},
			},
			MergedGroups: []imageinput.MergedGroupRewrite{
				{
					Members: []imageinput.ImageSpan{
						{
							Order:        1,
							Source:       catgen.ImageInputSourceBase64,
							ValueStart:   v1Start,
							ValueEnd:     v1End,
							PayloadStart: pay1Start,
							IsDataURL:    true,
							PartStart:    p1Start,
							PartEnd:      p1End,
						},
						{
							Order:     2,
							PartStart: p2Start,
							PartEnd:   p2End,
						},
					},
					NewMediaType: "image/jpeg",
					NewData:      mergedBytes,
				},
			},
		})
		if err != nil {
			t.Fatalf("RenderEdits err: %v", err)
		}
		assertZeroCopyData(t, edits, mergedBytes)
		assertZeroCopyData(t, edits, inlinedBytes)

		got, err := imageinput.ApplySpanEdits([]byte(body), edits)
		if err != nil {
			t.Fatalf("ApplySpanEdits err: %v", err)
		}
		assertValidJSON(t, got)

		want := `{"model":"gpt-4o","messages":[{"role":"user","content":[` +
			`{"type":"text","text":"[Combined image: images 1, 2 of this request, each labeled with its number in the top-left corner, left to right, top to bottom.]"},` +
			`{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,MERGED_CHAT_B64","detail":"high"}},` +
			`{"type":"text","text":"[Image 2 of this request is shown in the combined image above, labeled 2.]"},` +
			`{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,URL_CHAT_B64","detail":"low"}}` +
			`]}]}`
		if string(got) != want {
			t.Fatalf("openai_chat golden mismatch:\n got: %s\nwant: %s", string(got), want)
		}
	})

	t.Run("openai_responses_input_text_and_fix_media_type", func(t *testing.T) {
		body := `{"model":"gpt-5","input":[{"role":"user","content":[` +
			`{"type":"input_image","image_url":"data:image/png;base64,RESP_1","detail":"auto"},` +
			`{"type":"input_image","image_url":"data:image/png;base64,RESP_2"},` +
			`{"type":"input_image","image_url":"data:image/png;base64,RESP_3_REAL_JPEG"}` +
			`]}]}`

		p1Start, p1End := findSpan(t, body, `{"type":"input_image","image_url":"data:image/png;base64,RESP_1","detail":"auto"}`)
		v1Start, v1End := findSpan(t, body, `data:image/png;base64,RESP_1`)
		pay1Start, _ := findSpan(t, body, `RESP_1`)

		p2Start, p2End := findSpan(t, body, `{"type":"input_image","image_url":"data:image/png;base64,RESP_2"}`)

		v3Start, v3End := findSpan(t, body, `data:image/png;base64,RESP_3_REAL_JPEG`)
		pay3Start, _ := findSpan(t, body, `RESP_3_REAL_JPEG`)

		mergedBytes := []byte("MERGED_RESP_B64")

		edits, err := imageinput.RenderEdits(imageinput.RenderRequest{
			Protocol: imageinput.ProtocolOpenAIResponses,
			SingleImages: []imageinput.ImageRewrite{
				{
					Span: imageinput.ImageSpan{
						Order:        3,
						Source:       catgen.ImageInputSourceBase64,
						ValueStart:   v3Start,
						ValueEnd:     v3End,
						PayloadStart: pay3Start,
						IsDataURL:    true,
					},
					FixMediaTypeOnly: true,
					NewMediaType:     "image/jpeg",
				},
			},
			MergedGroups: []imageinput.MergedGroupRewrite{
				{
					Members: []imageinput.ImageSpan{
						{
							Order:        1,
							Source:       catgen.ImageInputSourceBase64,
							ValueStart:   v1Start,
							ValueEnd:     v1End,
							PayloadStart: pay1Start,
							IsDataURL:    true,
							PartStart:    p1Start,
							PartEnd:      p1End,
						},
						{
							Order:     2,
							PartStart: p2Start,
							PartEnd:   p2End,
						},
					},
					NewMediaType: "image/webp",
					NewData:      mergedBytes,
				},
			},
		})
		if err != nil {
			t.Fatalf("RenderEdits err: %v", err)
		}
		assertZeroCopyData(t, edits, mergedBytes)

		got, err := imageinput.ApplySpanEdits([]byte(body), edits)
		if err != nil {
			t.Fatalf("ApplySpanEdits err: %v", err)
		}
		assertValidJSON(t, got)

		want := `{"model":"gpt-5","input":[{"role":"user","content":[` +
			`{"type":"input_text","text":"[Combined image: images 1, 2 of this request, each labeled with its number in the top-left corner, left to right, top to bottom.]"},` +
			`{"type":"input_image","image_url":"data:image/webp;base64,MERGED_RESP_B64","detail":"auto"},` +
			`{"type":"input_text","text":"[Image 2 of this request is shown in the combined image above, labeled 2.]"},` +
			`{"type":"input_image","image_url":"data:image/jpeg;base64,RESP_3_REAL_JPEG"}` +
			`]}]}`
		if string(got) != want {
			t.Fatalf("openai_responses golden mismatch:\n got: %s\nwant: %s", string(got), want)
		}
	})

	t.Run("gemini_inline_url_and_merge", func(t *testing.T) {
		body := `{"contents":[{"role":"user","parts":[` +
			`{"fileData":{"mimeType":"image/png","fileUri":"https://example.com/1.png"}},` +
			`{"inlineData":{"mimeType":"image/png","data":"GEM_2"}},` +
			`{"inlineData":{"mimeType":"image/bmp","data":"GEM_3"}}` +
			`]}]}`

		p1Start, p1End := findSpan(t, body, `{"fileData":{"mimeType":"image/png","fileUri":"https://example.com/1.png"}}`)
		p2Start, p2End := findSpan(t, body, `{"inlineData":{"mimeType":"image/png","data":"GEM_2"}}`)
		m3Start, m3End := findSpan(t, body, `image/bmp`)
		v3Start, v3End := findSpan(t, body, `GEM_3`)

		mergedBytes := []byte("MERGED_GEM_B64")
		singleBytes := []byte("TRANSCODED_GEM_3")

		edits, err := imageinput.RenderEdits(imageinput.RenderRequest{
			Protocol: imageinput.ProtocolGemini,
			SingleImages: []imageinput.ImageRewrite{
				{
					Span: imageinput.ImageSpan{
						Order:          3,
						Source:         catgen.ImageInputSourceBase64,
						ValueStart:     v3Start,
						ValueEnd:       v3End,
						MediaTypeStart: m3Start,
						MediaTypeEnd:   m3End,
					},
					NewMediaType: "image/jpeg",
					NewData:      singleBytes,
				},
			},
			MergedGroups: []imageinput.MergedGroupRewrite{
				{
					Members: []imageinput.ImageSpan{
						{
							Order:     1,
							Source:    catgen.ImageInputSourceURL,
							PartStart: p1Start,
							PartEnd:   p1End,
						},
						{
							Order:     2,
							PartStart: p2Start,
							PartEnd:   p2End,
						},
					},
					NewMediaType: "image/jpeg",
					NewData:      mergedBytes,
				},
			},
		})
		if err != nil {
			t.Fatalf("RenderEdits err: %v", err)
		}
		assertZeroCopyData(t, edits, mergedBytes)
		assertZeroCopyData(t, edits, singleBytes)

		got, err := imageinput.ApplySpanEdits([]byte(body), edits)
		if err != nil {
			t.Fatalf("ApplySpanEdits err: %v", err)
		}
		assertValidJSON(t, got)

		want := `{"contents":[{"role":"user","parts":[` +
			`{"text":"[Combined image: images 1, 2 of this request, each labeled with its number in the top-left corner, left to right, top to bottom.]"},` +
			`{"inlineData":{"mimeType":"image/jpeg","data":"MERGED_GEM_B64"}},` +
			`{"text":"[Image 2 of this request is shown in the combined image above, labeled 2.]"},` +
			`{"inlineData":{"mimeType":"image/jpeg","data":"TRANSCODED_GEM_3"}}` +
			`]}]}`
		if string(got) != want {
			t.Fatalf("gemini golden mismatch:\n got: %s\nwant: %s", string(got), want)
		}
	})
}

func TestRenderEditsValidation(t *testing.T) {
	t.Run("rejects_empty_merged_first_part_span", func(t *testing.T) {
		_, err := imageinput.RenderEdits(imageinput.RenderRequest{
			Protocol: imageinput.ProtocolAnthropic,
			MergedGroups: []imageinput.MergedGroupRewrite{
				{
					Members: []imageinput.ImageSpan{
						{Order: 1, PartStart: 0, PartEnd: 0},
						{Order: 2, PartStart: 10, PartEnd: 20},
					},
					NewMediaType: "image/jpeg",
					NewData:      []byte("AAA"),
				},
			},
		})
		if err == nil {
			t.Fatal("expected error for empty first PartStart==PartEnd span")
		}
	})

	t.Run("rejects_empty_merged_member_part_span", func(t *testing.T) {
		_, err := imageinput.RenderEdits(imageinput.RenderRequest{
			Protocol: imageinput.ProtocolAnthropic,
			MergedGroups: []imageinput.MergedGroupRewrite{
				{
					Members: []imageinput.ImageSpan{
						{Order: 1, PartStart: 10, PartEnd: 50, ValueStart: 20, ValueEnd: 30},
						{Order: 2, PartStart: 60, PartEnd: 60},
					},
					NewMediaType: "image/jpeg",
					NewData:      []byte("AAA"),
				},
			},
		})
		if err == nil {
			t.Fatal("expected error for empty member PartStart==PartEnd span")
		}
	})

	t.Run("rejects_invalid_cache_control_in_anthropic_url_part_fallback", func(t *testing.T) {
		_, err := imageinput.RenderEdits(imageinput.RenderRequest{
			Protocol: imageinput.ProtocolAnthropic,
			SingleImages: []imageinput.ImageRewrite{
				{
					Span: imageinput.ImageSpan{
						Order:           1,
						Source:          catgen.ImageInputSourceURL,
						PartStart:       10,
						PartEnd:         50,
						CacheControlRaw: []byte(`{invalid`),
					},
					NewMediaType: "image/jpeg",
					NewData:      []byte("AAA"),
				},
			},
		})
		if err == nil {
			t.Fatal("expected error for invalid CacheControlRaw JSON")
		}
	})
}
