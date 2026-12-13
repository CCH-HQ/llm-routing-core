// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

// TestResponsesInputImageURLExternalizedUsesRefContentType 验证 §6.5:没有声明媒体类型的图片，未外置时按
// http.DetectContentType 嗅探真实字节；外置时 Data 是标记，不嗅探，用外置时对真实字节求出的 Ref.ContentType,
// 两者得到同样的 data URL 媒体类型。外置图片缺少这一类型时报错。
func TestResponsesInputImageURLExternalizedUsesRefContentType(t *testing.T) {
	raw := []byte(strings.Repeat("plain words, not an image. ", 40))
	data := base64.StdEncoding.EncodeToString(raw)
	sniffed := http.DetectContentType(raw)

	inline, err := responsesInputImageURL(&canonical.ImageContent{Data: data})
	if err != nil {
		t.Fatalf("inline: %v", err)
	}
	if want := "data:" + sniffed + ";base64," + data; inline != want {
		t.Fatalf("inline data URL = %q, want %q", inline[:min(len(inline), 80)], want[:80])
	}

	const marker = "CCHPIMG000000000000000000000000000000001A"
	ext, err := responsesInputImageURL(&canonical.ImageContent{
		Data: marker,
		Ref:  &canonical.ImageRef{Marker: marker, PayloadLen: len(data), ContentType: sniffed},
	})
	if err != nil {
		t.Fatalf("externalized: %v", err)
	}
	if want := "data:" + sniffed + ";base64," + marker; ext != want {
		t.Fatalf("externalized data URL = %q, want %q", ext, want)
	}

	if _, err := responsesInputImageURL(&canonical.ImageContent{
		Data: marker,
		Ref:  &canonical.ImageRef{Marker: marker, PayloadLen: len(data)},
	}); err == nil {
		t.Fatal("externalized image without a content type was encoded instead of failing")
	}

	declared, err := responsesInputImageURL(&canonical.ImageContent{
		Data:      marker,
		MediaType: "image/png",
		Ref:       &canonical.ImageRef{Marker: marker, PayloadLen: len(data)},
	})
	if err != nil || declared != "data:image/png;base64,"+marker {
		t.Fatalf("declared media type: url = %q, err = %v", declared, err)
	}
}
