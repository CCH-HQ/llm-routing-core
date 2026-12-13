// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput_test

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/imageinput"
)

func TestMarkerFormatAndParse(t *testing.T) {
	nonce, err := imageinput.NewMarkerNonce()
	if err != nil {
		t.Fatalf("NewMarkerNonce err: %v", err)
	}
	m := imageinput.FormatMarker(nonce, 42)
	if len(m) != imageinput.MarkerLength || len(m)%4 != 0 {
		t.Fatalf("marker length = %d (want %d, multiple of 4): %q", len(m), imageinput.MarkerLength, m)
	}
	if !strings.HasPrefix(m, imageinput.MarkerPrefix) || !strings.HasSuffix(m, "A") {
		t.Fatalf("unexpected marker shape: %q", m)
	}
	// 必须是合法的纯 base64 字符串（可直接通过 StdEncoding 解码）。
	if _, err := base64.StdEncoding.DecodeString(m); err != nil {
		t.Fatalf("marker %q is not valid base64: %v", m, err)
	}
	gotNonce, gotOrder, ok := imageinput.ParseMarker(m)
	if !ok || gotNonce != nonce || gotOrder != 42 {
		t.Fatalf("ParseMarker(%q) = (%x, %d, %v), want (%x, 42, true)", m, gotNonce, gotOrder, ok, nonce)
	}

	// 非法标记应被拒绝。
	for _, bad := range []string{
		"",
		"CCHPIMG",
		m[:len(m)-1] + "B",
		"XXXXIMG" + m[7:],
		m[:10] + "zzzz" + m[14:],
	} {
		if imageinput.IsValidMarker(bad) {
			t.Errorf("IsValidMarker(%q) = true, want false", bad)
		}
	}
}

func TestRestoreZeroOneAndDuplicateOccurrences(t *testing.T) {
	nonce := imageinput.MarkerNonce{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x10, 0x20, 0x30, 0x40}
	m1 := imageinput.FormatMarker(nonce, 1)
	m2 := imageinput.FormatMarker(nonce, 2)
	m3 := imageinput.FormatMarker(nonce, 3)

	img1 := []byte("BASE64_PAYLOAD_ONE==")
	img2 := []byte("BASE64_PAYLOAD_TWO==")
	img3 := []byte("BASE64_PAYLOAD_THREE")

	// 包含干扰字面量 "CCHPIMG..."、顺序颠倒的 m2 与 m1，以及未出现的 m3（0 次 -> 静默跳过）。
	encoded := []byte(`{"prompt":"literal CCHPIMGnotamarker and CCHPIMG` + strings.Repeat("0", 33) + `",` +
		`"images":["data:image/jpeg;base64,` + m2 + `","` + m1 + `"]}`)

	edits, err := imageinput.Restore(encoded, []imageinput.RestoreSource{
		{Marker: m1, Data: img1},
		{Marker: m2, Data: img2},
		{Marker: m3, Data: img3},
	})
	if err != nil {
		t.Fatalf("Restore err: %v", err)
	}
	if len(edits) != 2 {
		t.Fatalf("len(edits) = %d, want 2", len(edits))
	}
	// 零拷贝校验：SpanEdit.Data 必须直接指向原切片底层数组。
	if &edits[0].Data[0] != &img2[0] || &edits[1].Data[0] != &img1[0] {
		t.Fatal("Restore did not preserve zero-copy Data backing slices")
	}

	got, err := imageinput.ApplySpanEdits(encoded, edits)
	if err != nil {
		t.Fatalf("ApplySpanEdits err: %v", err)
	}
	want := `{"prompt":"literal CCHPIMGnotamarker and CCHPIMG` + strings.Repeat("0", 33) + `",` +
		`"images":["data:image/jpeg;base64,BASE64_PAYLOAD_TWO==","BASE64_PAYLOAD_ONE=="]}`
	if string(got) != want {
		t.Fatalf("restored mismatch:\n got: %s\nwant: %s", string(got), want)
	}

	// 同一个标记出现多于 1 次必须返回 ErrDuplicateMarker（§6.5）。
	dupBody := []byte(`{"a":"` + m1 + `","b":"` + m1 + `"}`)
	_, err = imageinput.Restore(dupBody, []imageinput.RestoreSource{{Marker: m1, Data: img1}})
	if !errors.Is(err, imageinput.ErrDuplicateMarker) {
		t.Fatalf("duplicate marker err = %v, want ErrDuplicateMarker", err)
	}

	// sources 含非法标记或重复标记必须报错。
	if _, err := imageinput.Restore(encoded, []imageinput.RestoreSource{{Marker: "bad", Data: img1}}); !errors.Is(err, imageinput.ErrInvalidMarker) {
		t.Fatalf("invalid source marker err = %v, want ErrInvalidMarker", err)
	}
	if _, err := imageinput.Restore(encoded, []imageinput.RestoreSource{{Marker: m1, Data: img1}, {Marker: m1, Data: img2}}); !errors.Is(err, imageinput.ErrDuplicateSourceMarker) {
		t.Fatalf("duplicate source marker err = %v, want ErrDuplicateSourceMarker", err)
	}
}
