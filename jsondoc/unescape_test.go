// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestChunkUnescaperMatchesJSONUnmarshal(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"plain_base64", "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="},
		{"escaped_slashes_and_newlines", `iVBORw0KGgo\/AAAANSUhEUg\r\nAAAAEAAAABCAYAAAAfFcSJ\/+\u002b\u002f\u003d\u003D`},
		{"all_simple_escapes", `\"\\\/\b\f\n\r\t`},
		{"surrogate_pair_emoji", `prefix\uD83D\uDE00suffix\ud83d\ude80end`},
		{"lone_high_surrogate_before_char", `a\uD83Db`},
		{"lone_high_surrogate_before_escape", `a\uD83D\nb`},
		{"lone_high_surrogate_before_non_low_u", `a\uD83D\u0041b`},
		{"lone_high_surrogate_at_eof", `a\uD83D`},
		{"lone_low_surrogate", `a\uDC00b`},
		{"consecutive_high_then_pair", `\uD83D\uD83D\uDE00`},
		{"unicode_and_mixed", `中文\u4e2d\u6587\/base64\n\t\u0041\u0042`},
	}

	chunkSizes := []int{1, 2, 3, 4, 5, 6, 7, 11, 12, 13, 64, 4096}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var want string
			if err := json.Unmarshal([]byte(`"`+tc.raw+`"`), &want); err != nil {
				t.Fatalf("json.Unmarshal reference failed on %q: %v", tc.raw, err)
			}

			for _, step := range chunkSizes {
				var u ChunkUnescaper
				var out []byte
				src := []byte(tc.raw)
				for i := 0; i < len(src); i += step {
					end := min(len(src), i+step)
					var err error
					out, err = u.Append(out, src[i:end], false)
					if err != nil {
						t.Fatalf("step=%d chunk [%d:%d] err=%v", step, i, end, err)
					}
				}
				var err error
				out, err = u.Append(out, nil, true)
				if err != nil {
					t.Fatalf("step=%d eof err=%v", step, err)
				}
				if u.Pending() != 0 {
					t.Fatalf("step=%d pending=%d after eof", step, u.Pending())
				}
				if string(out) != want {
					t.Fatalf("step=%d got %q, want %q", step, string(out), want)
				}
			}
		})
	}
}

func TestChunkUnescaperErrors(t *testing.T) {
	bad := []struct {
		name string
		raw  string
	}{
		{"unescaped_quote", `abc"def`},
		{"raw_newline", "abc\ndef"},
		{"raw_nul", "abc\x00def"},
		{"dangling_backslash", `abc\`},
		{"unknown_escape", `abc\xdef`},
		{"truncated_u_1", `abc\u`},
		{"truncated_u_3", `abc\u12`},
		{"invalid_u_hex", `abc\u123g`},
		{"high_surrogate_then_truncated_u", `\uD83D\uDC0`},
		{"high_surrogate_then_bad_hex", `\uD83D\uDC0Z`},
	}

	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			for _, step := range []int{1, 3, len(tc.raw) + 1} {
				var u ChunkUnescaper
				var out []byte
				var gotErr error
				src := []byte(tc.raw)
				for i := 0; i < len(src) && gotErr == nil; i += step {
					end := min(len(src), i+step)
					out, gotErr = u.Append(out, src[i:end], false)
				}
				if gotErr == nil {
					_, gotErr = u.Append(out, nil, true)
				}
				if !errors.Is(gotErr, ErrInvalidEscape) {
					t.Fatalf("step=%d raw=%q err=%v, want ErrInvalidEscape", step, tc.raw, gotErr)
				}
			}
		})
	}
}

type byteByByteReader struct {
	data         []byte
	pos          int
	maxStep      int
	injectEmpty  bool
	emptyCounter int
}

func (r *byteByByteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	if r.injectEmpty {
		r.emptyCounter++
		if r.emptyCounter%3 == 1 {
			return 0, nil
		}
	}
	n := min(len(p), r.maxStep, len(r.data)-r.pos)
	copy(p[:n], r.data[r.pos:r.pos+n])
	r.pos += n
	if r.pos >= len(r.data) {
		return n, io.EOF
	}
	return n, nil
}

func TestUnescapeReaderStreamingAndTinyBuffers(t *testing.T) {
	raw := strings.Repeat(`QUJD\/REVG\r\n\u002b\u002f\u003d\uD83D\uDE00`, 200)
	var want string
	if err := json.Unmarshal([]byte(`"`+raw+`"`), &want); err != nil {
		t.Fatalf("reference unmarshal: %v", err)
	}

	for _, inStep := range []int{1, 2, 7, 13, 1024} {
		for _, outStep := range []int{1, 3, 17, 4096} {
			src := &byteByByteReader{data: []byte(raw), maxStep: inStep, injectEmpty: true}
			ur := NewUnescapeReaderSize(src, 16)
			var got bytes.Buffer
			buf := make([]byte, outStep)
			for {
				n, err := ur.Read(buf)
				if n > 0 {
					got.Write(buf[:n])
				}
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("inStep=%d outStep=%d err=%v", inStep, outStep, err)
				}
			}
			if got.String() != want {
				t.Fatalf("inStep=%d outStep=%d mismatch: len(got)=%d len(want)=%d", inStep, outStep, got.Len(), len(want))
			}
		}
	}
}

func TestChunkUnescaperPropertyMatchesJSON(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		lit := genString(t)
		raw := lit[1 : len(lit)-1]
		var want string
		if err := json.Unmarshal([]byte(lit), &want); err != nil {
			t.Fatalf("invalid generated string %q: %v", lit, err)
		}

		// 随机切分点流式喂入 ChunkUnescaper。
		var u ChunkUnescaper
		var out []byte
		pos := 0
		for pos < len(raw) {
			step := rapid.IntRange(1, max(1, min(15, len(raw)-pos))).Draw(t, "step")
			var err error
			out, err = u.Append(out, []byte(raw[pos:pos+step]), false)
			if err != nil {
				t.Fatalf("Append(%q) err=%v", raw, err)
			}
			pos += step
		}
		var err error
		out, err = u.Append(out, nil, true)
		if err != nil {
			t.Fatalf("Append EOF(%q) err=%v", raw, err)
		}
		if string(out) != want {
			t.Fatalf("raw=%q got=%q want=%q", raw, string(out), want)
		}
	})
}
