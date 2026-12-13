// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// ImageSpan 描述单张图片块在原始请求体字节切片中的各区间（与 §4.1 inlinemedia 扫描输出对齐）。
type ImageSpan struct {
	// Order 是图片在请求中的 1-based 序号。
	Order int
	// Source 是原始图片来源（base64 / url / file）。
	Source catgen.ImageInputSource
	// ValueStart / ValueEnd 是 base64 原文或 URL 字符串值的字节区间（不含首尾双引号）。
	ValueStart int
	ValueEnd   int
	// PayloadStart 对 data URL 指向逗号后的 base64 起始偏移；非 data URL 为 0 或等于 ValueStart。
	PayloadStart int
	// IsDataURL 为 true 表示 ValueStart..ValueEnd 是 data URL 形式。
	IsDataURL bool
	// RepairCarrier 表示 URI 带内联载荷，转码时保留载体并同步其独立媒体类型。
	RepairCarrier bool
	// MediaTypeStart / MediaTypeEnd 是独立媒体类型字段值的区间（不含首尾双引号），不存在时均为 0。
	MediaTypeStart int
	MediaTypeEnd   int
	// SourceStart / SourceEnd 是 Anthropic source 对象的完整区间 {...}（用于 §9 链接转内联时保留同级字段）。
	SourceStart int
	SourceEnd   int
	// PartStart / PartEnd 是整个内容块对象的完整区间 {...}。
	PartStart int
	PartEnd   int
	// CacheControlRaw 是原块上 cache_control 字段的原值 JSON 字节（例如 {"type":"ephemeral"}）；没有时为空。
	CacheControlRaw []byte
}

// ImageRewrite 描述要对单张图片应用的改写结果。
type ImageRewrite struct {
	// Span 是该图片在原请求体中的区间描述。
	Span ImageSpan
	// KeepOriginal 为 true 时不产生任何改动。
	KeepOriginal bool
	// FixMediaTypeOnly 为 true 时只改写声明媒体类型，不替换 base64 数据。
	FixMediaTypeOnly bool
	// NewMediaType 是替换后的规范 MIME 类型（如 image/jpeg）。
	NewMediaType string
	// NewData 是替换后的 base64 文本字节切片（零拷贝引用结果文件的只读映射页，不复制）。
	NewData []byte
}

// MergedGroupRewrite 描述一个合并组的渲染结果（§5.3）。
type MergedGroupRewrite struct {
	// Members 是组内全部成员在原请求体中的区间（按请求顺序，至少 2 张）。
	Members []ImageSpan
	// NewMediaType 是合并图的输出 MIME 类型。
	NewMediaType string
	// NewData 是合并图的 base64 文本字节切片（零拷贝引用结果文件的只读映射页）。
	NewData []byte
}

// RenderRequest 是 RenderEdits 的完整输入。
type RenderRequest struct {
	Protocol     Protocol
	SingleImages []ImageRewrite
	MergedGroups []MergedGroupRewrite
}

// RenderEdits 按 §5.3、§5.6 与 §9 生成严格按位置排序、互不重叠的零拷贝替换片段列表。
// 对所有包含 NewData 的替换，NewData 始终作为独立 SpanEdit.Data 原样传递，不与前缀/后缀拼接拷贝，
// 以满足 §6.1“除请求体本身外 gateway 的 Go 堆不出现图片数据”的不变式。
func RenderEdits(req RenderRequest) ([]SpanEdit, error) {
	var edits []SpanEdit
	for _, img := range req.SingleImages {
		if img.KeepOriginal {
			continue
		}
		imgEdits, err := renderSingleImageEdits(req.Protocol, img)
		if err != nil {
			return nil, err
		}
		edits = append(edits, imgEdits...)
	}

	for _, grp := range req.MergedGroups {
		if len(grp.Members) < 2 {
			return nil, fmt.Errorf("imageinput: merged group requires at least 2 members, got %d", len(grp.Members))
		}
		orders := make([]int, len(grp.Members))
		for i, m := range grp.Members {
			orders[i] = m.Order
		}

		// 1. 合并图之前插入固定英文说明文字块（§5.3）。
		first := grp.Members[0]
		if first.PartStart < 0 || first.PartEnd <= first.PartStart {
			return nil, fmt.Errorf("imageinput: invalid PartStart/PartEnd [%d,%d) for merged first image #%d", first.PartStart, first.PartEnd, first.Order)
		}
		headerBlock, err := RenderTextBlock(req.Protocol, CombinedImageText(orders), nil)
		if err != nil {
			return nil, err
		}
		insertBuf := make([]byte, len(headerBlock)+1)
		copy(insertBuf, headerBlock)
		insertBuf[len(headerBlock)] = ','
		edits = append(edits, SpanEdit{
			Start: first.PartStart,
			End:   first.PartStart,
			Data:  insertBuf,
		})

		// 2. 合并图放在组内第一张图的位置，复用该块其他字段（detail、cache_control 等），只替换数据与媒体类型。
		firstEdits, err := renderSingleImageEdits(req.Protocol, ImageRewrite{
			Span:         first,
			NewMediaType: grp.NewMediaType,
			NewData:      grp.NewData,
		})
		if err != nil {
			return nil, err
		}
		edits = append(edits, firstEdits...)

		// 3. 组内其余图片块整体替换为同一容器形状的文字块；原块带 cache_control 时复制原值。
		for _, member := range grp.Members[1:] {
			if member.PartStart < 0 || member.PartEnd <= member.PartStart {
				return nil, fmt.Errorf("imageinput: invalid PartStart/PartEnd [%d,%d) for merged member #%d", member.PartStart, member.PartEnd, member.Order)
			}
			placeholder, err := RenderTextBlock(req.Protocol, PlaceholderImageText(member.Order), member.CacheControlRaw)
			if err != nil {
				return nil, err
			}
			edits = append(edits, SpanEdit{
				Start: member.PartStart,
				End:   member.PartEnd,
				Data:  placeholder,
			})
		}
	}

	if len(edits) == 0 {
		return nil, nil
	}

	// 按 (Start, End) 稳定排序，保持同一位置插入片段（前缀/数据/后缀）的先后顺序。
	slices.SortStableFunc(edits, func(a, b SpanEdit) int {
		if a.Start != b.Start {
			if a.Start < b.Start {
				return -1
			}
			return 1
		}
		if a.End != b.End {
			if a.End < b.End {
				return -1
			}
			return 1
		}
		return 0
	})

	// 校验区间非负且互不重叠。
	cursor := 0
	for i, e := range edits {
		if e.Start < 0 || e.End < e.Start {
			return nil, fmt.Errorf("imageinput: invalid edit[%d] span [%d,%d)", i, e.Start, e.End)
		}
		if e.Start < cursor {
			return nil, fmt.Errorf("imageinput: overlapping edit[%d] [%d,%d) after cursor %d", i, e.Start, e.End, cursor)
		}
		cursor = e.End
	}
	return edits, nil
}

// renderSingleImageEdits 为单张图片的改写（仅修正类型、内联替换或链接转内联）构造零拷贝片段。
func renderSingleImageEdits(proto Protocol, img ImageRewrite) ([]SpanEdit, error) {
	sp := img.Span
	mime := normalizeMIME(img.NewMediaType)

	// 仅修正媒体类型，不改图片数据。
	if img.FixMediaTypeOnly {
		if mime == "" {
			return nil, errors.New("imageinput: FixMediaTypeOnly requires non-empty NewMediaType")
		}
		if sp.IsDataURL {
			if sp.PayloadStart <= sp.ValueStart || sp.PayloadStart > sp.ValueEnd {
				return nil, fmt.Errorf("imageinput: invalid data URL spans [%d,%d) payload=%d", sp.ValueStart, sp.ValueEnd, sp.PayloadStart)
			}
			return dataURLMIMEEdits(sp, mime), nil
		}
		if sp.MediaTypeStart < sp.MediaTypeEnd {
			return []SpanEdit{{
				Start: sp.MediaTypeStart,
				End:   sp.MediaTypeEnd,
				Data:  []byte(jsonStringInterior(mime)),
			}}, nil
		}
		return nil, nil
	}

	// §9：外部链接图片下载处理后改为各协议的内联形状，且零拷贝引用 NewData。
	if sp.Source == catgen.ImageInputSourceURL {
		return renderURLToInlineEdits(proto, sp, mime, img.NewData)
	}

	// 内联 data URL（OpenAI Chat / OpenAI Responses 等）：拆成前缀 + 零拷贝载荷两段替换。
	if sp.IsDataURL {
		if sp.PayloadStart <= sp.ValueStart || sp.PayloadStart > sp.ValueEnd {
			return nil, fmt.Errorf("imageinput: invalid data URL spans [%d,%d) payload=%d", sp.ValueStart, sp.ValueEnd, sp.PayloadStart)
		}
		var out []SpanEdit
		if mime != "" {
			out = dataURLMIMEEdits(sp, mime)
		}
		out = append(out, SpanEdit{
			Start: sp.PayloadStart,
			End:   sp.ValueEnd,
			Data:  img.NewData,
		})
		return out, nil
	}

	// 普通内联 base64 字段（Anthropic source.data / Gemini inlineData.data / 图片接口字段）。
	if sp.ValueStart < 0 || sp.ValueEnd < sp.ValueStart {
		return nil, fmt.Errorf("imageinput: invalid value span [%d,%d)", sp.ValueStart, sp.ValueEnd)
	}
	edits := make([]SpanEdit, 0, 2)
	if sp.MediaTypeStart < sp.MediaTypeEnd && mime != "" {
		edits = append(edits, SpanEdit{
			Start: sp.MediaTypeStart,
			End:   sp.MediaTypeEnd,
			Data:  []byte(jsonStringInterior(mime)),
		})
	}
	edits = append(edits, SpanEdit{
		Start: sp.ValueStart,
		End:   sp.ValueEnd,
		Data:  img.NewData,
	})
	return edits, nil
}

// renderURLToInlineEdits 按 §9 把外部链接图片块改写为协议对应的内联 base64 形状，且零拷贝引用 newData。
func renderURLToInlineEdits(proto Protocol, sp ImageSpan, mime string, newData []byte) ([]SpanEdit, error) {
	if mime == "" {
		return nil, errors.New("imageinput: URL-to-inline rewrite requires non-empty NewMediaType")
	}
	escapedMIME := jsonStringInterior(mime)

	switch proto {
	case ProtocolAnthropic:
		// 优先只替换 source 对象，完整保留 image 块上的 cache_control 与其他字段。
		if sp.SourceStart > 0 && sp.SourceEnd > sp.SourceStart {
			prefix := []byte(`{"type":"base64","media_type":"` + escapedMIME + `","data":"`)
			suffix := []byte(`"}`)
			return []SpanEdit{
				{Start: sp.SourceStart, End: sp.SourceStart, Data: prefix},
				{Start: sp.SourceStart, End: sp.SourceEnd, Data: newData},
				{Start: sp.SourceEnd, End: sp.SourceEnd, Data: suffix},
			}, nil
		}
		if sp.PartStart < 0 || sp.PartEnd <= sp.PartStart {
			return nil, fmt.Errorf("imageinput: anthropic URL-to-inline requires Source or Part span")
		}
		prefix := []byte(`{"type":"image","source":{"type":"base64","media_type":"` + escapedMIME + `","data":"`)
		var suffix []byte
		if cc := bytes.TrimSpace(sp.CacheControlRaw); len(cc) > 0 {
			if !json.Valid(cc) {
				return nil, fmt.Errorf("imageinput: invalid cache_control JSON %q", string(cc))
			}
			suffix = make([]byte, 0, len(`"},"cache_control":}`)+len(cc))
			suffix = append(suffix, `"},"cache_control":`...)
			suffix = append(suffix, cc...)
			suffix = append(suffix, '}')
		} else {
			suffix = []byte(`"}}`)
		}
		return []SpanEdit{
			{Start: sp.PartStart, End: sp.PartStart, Data: prefix},
			{Start: sp.PartStart, End: sp.PartEnd, Data: newData},
			{Start: sp.PartEnd, End: sp.PartEnd, Data: suffix},
		}, nil

	case ProtocolOpenAIChat, ProtocolOpenAIResponses:
		// OpenAI Chat（字符串或 {url, detail}）与 Responses（input_image.image_url）均为改写 URL 字符串值本身。
		if sp.ValueStart < 0 || sp.ValueEnd < sp.ValueStart {
			return nil, fmt.Errorf("imageinput: openai URL-to-inline requires valid Value span [%d,%d)", sp.ValueStart, sp.ValueEnd)
		}
		prefix := []byte("data:" + escapedMIME + ";base64,")
		return []SpanEdit{
			{Start: sp.ValueStart, End: sp.ValueStart, Data: prefix},
			{Start: sp.ValueStart, End: sp.ValueEnd, Data: newData},
		}, nil

	case ProtocolGemini:
		// Gemini 外部链接（fileData）整体替换为 inlineData 对象（§9）。
		if sp.PartStart < 0 || sp.PartEnd <= sp.PartStart {
			return nil, fmt.Errorf("imageinput: gemini URL-to-inline requires valid Part span [%d,%d)", sp.PartStart, sp.PartEnd)
		}
		prefix := []byte(`{"inlineData":{"mimeType":"` + escapedMIME + `","data":"`)
		suffix := []byte(`"}}`)
		return []SpanEdit{
			{Start: sp.PartStart, End: sp.PartStart, Data: prefix},
			{Start: sp.PartStart, End: sp.PartEnd, Data: newData},
			{Start: sp.PartEnd, End: sp.PartEnd, Data: suffix},
		}, nil

	default:
		return nil, fmt.Errorf("imageinput: unsupported protocol %q for URL-to-inline rewrite", proto)
	}
}

func dataURLMIMEEdits(sp ImageSpan, mime string) []SpanEdit {
	encoded := jsonStringInterior(mime)
	edits := []SpanEdit{{Start: sp.ValueStart, End: sp.PayloadStart, Data: []byte("data:" + encoded + ";base64,")}}
	if sp.RepairCarrier && sp.MediaTypeStart < sp.MediaTypeEnd {
		edits = append(edits, SpanEdit{Start: sp.MediaTypeStart, End: sp.MediaTypeEnd, Data: []byte(encoded)})
	}
	return edits
}

// RenderTextBlock 按 §5.3 构造协议对应的文字块 JSON 对象：
//   - Anthropic 与 OpenAI Chat：{"type":"text","text":…}（带 cache_control 时原样附加 "cache_control":<raw>）；
//   - OpenAI Responses：{"type":"input_text","text":…}；
//   - Gemini：{"text":…}。
func RenderTextBlock(proto Protocol, text string, cacheControlRaw []byte) ([]byte, error) {
	encodedText, err := marshalJSONString(text)
	if err != nil {
		return nil, err
	}
	cc := bytes.TrimSpace(cacheControlRaw)
	if len(cc) > 0 && !json.Valid(cc) {
		return nil, fmt.Errorf("imageinput: invalid cache_control JSON %q", string(cc))
	}

	var buf bytes.Buffer
	switch proto {
	case ProtocolAnthropic, ProtocolOpenAIChat:
		buf.WriteString(`{"type":"text","text":`)
		buf.Write(encodedText)
		if len(cc) > 0 {
			buf.WriteString(`,"cache_control":`)
			buf.Write(cc)
		}
		buf.WriteByte('}')
	case ProtocolOpenAIResponses:
		buf.WriteString(`{"type":"input_text","text":`)
		buf.Write(encodedText)
		buf.WriteByte('}')
	case ProtocolGemini:
		buf.WriteString(`{"text":`)
		buf.Write(encodedText)
		buf.WriteByte('}')
	default:
		return nil, fmt.Errorf("imageinput: unsupported protocol %q for text block", proto)
	}
	return buf.Bytes(), nil
}

// ApplySpanEdits 将已排序且不重叠的 edits 应用到 src，返回拼装后的新字节切片。
// 与 internal/gateway/pieces.Body.Apply 语义一致，供测试与纯内存调用方使用。
func ApplySpanEdits(src []byte, edits []SpanEdit) ([]byte, error) {
	if len(edits) == 0 {
		return slices.Clone(src), nil
	}
	total := len(src)
	cursor := 0
	for _, e := range edits {
		if e.Start < cursor || e.End < e.Start || e.End > len(src) {
			return nil, fmt.Errorf("imageinput: edit [%d,%d) is out of order or outside source of %d bytes", e.Start, e.End, len(src))
		}
		total += len(e.Data) - (e.End - e.Start)
		cursor = e.End
	}
	out := make([]byte, 0, max(0, total))
	cursor = 0
	for _, e := range edits {
		out = append(out, src[cursor:e.Start]...)
		out = append(out, e.Data...)
		cursor = e.End
	}
	out = append(out, src[cursor:]...)
	return out, nil
}

func marshalJSONString(s string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("imageinput: encode JSON string: %w", err)
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b, nil
}

// jsonStringInterior 返回 s 经 JSON 字符串转义后去掉首尾双引号的内容。
func jsonStringInterior(s string) string {
	b, err := marshalJSONString(s)
	if err != nil || len(b) < 2 {
		return s
	}
	return string(b[1 : len(b)-1])
}
