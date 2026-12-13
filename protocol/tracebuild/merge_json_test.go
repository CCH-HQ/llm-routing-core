// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// merge_json_test.go:decodeObject(sonic)与 encoding/json 的 Decoder 解码结果相同，包括对象之后还有数据、无效
// UTF-8、孤立代理、控制字符、HTML 字符、U+2028/U+2029、超大数字与重复键。

func decodeObjectStd(data string) map[string]any {
	dec := json.NewDecoder(strings.NewReader(data))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil
	}
	return out
}

func requireSameJSON(t *testing.T, name, data string) {
	t.Helper()
	want := decodeObjectStd(data)
	got := decodeObject(data)
	require.Equal(t, want, got, "%s: decode", name)
}

func TestDecodeObjectMatchesEncodingJSON(t *testing.T) {
	edges := []string{
		`{"a":"<b>&   x","raw":"` + "  " + `"}`,
		"{\"a\":\"\xff\xfe bad\",\"b\":\"\xed\xa0\x80\"}",
		`{"a":"\ud800 lone","b":"\udfff\ud800"}`,
		`{"a":1e400,"b":-0,"c":0.1,"d":12345678901234567890123,"e":1E-7}`,
		`{"a":1} trailing`,
		`{"a":1}{"b":2}`,
		`{"a":1,"a":2}`,
		`{"a":"\u0000\u001f\u007f\t\n\b\f\r\u0008\u000c"}`,
		`  {"a":[1,2,{"x":null,"y":true,"z":[]}]}  `,
		`{"a":"x"`,
		`[1,2]`,
		`null`,
		`null trailing`,
		`{}`,
		`   {}   `,
		``,
		`   `,
		`{"choices":[{"index":0,"delta":{"content":"héllo 😀 \"q\" \\ /"}}]}`,
		// Lone surrogates & surrogate sequences in values and map keys.
		`{"a":"\ud800"}`,
		`{"a":"\udc00"}`,
		`{"a":"\ud800\ud800"}`,
		`{"a":"\ud800\u0041"}`,
		`{"a":"\ud800\ud83d\ude00"}`,
		`{"a":"\ud800x"}`,
		`{"a":"\udc00\ud800"}`,
		`{"\ud800":"v"}`,
		`{"\udc00":"v"}`,
		`{"\ud800\ud83d\ude00":"v"}`,
		// Invalid UTF-8 in map keys and control bytes.
		"{\"\xff\":\"v\"}",
		"{\"\xed\xa0\x80\":\"v\"}",
		"{\"a\":\"\x00\"}",
		"{\"a\":\"\x1f\"}",
		"\x0b{\"a\":1}",
		"\x0c{\"a\":1}",
		"\xef\xbb\xbf{\"a\":1}",
		// Duplicate keys across nested/mixed types.
		`{"a":{"x":1},"a":{"y":2}}`,
		`{"a":[1,2],"a":[3]}`,
		`{"a":1,"a":null}`,
		`{"a":{"x":1},"a":null}`,
		// Malformed numbers, trailing commas, comments, invalid escapes.
		`{"a":+1}`,
		`{"a":01}`,
		`{"a":-01}`,
		`{"a":1.}`,
		`{"a":.5}`,
		`{"a":1e}`,
		`{"a":NaN}`,
		`{"a":Infinity}`,
		`{"a":1e+05,"b":0.0000,"c":-0.0,"d":1.0e-99999}`,
		`{"a":1,}`,
		`{"a":[1,]}`,
		`{"a":1/*x*/}`,
		`{"a":"\x41"}`,
		`{"a":"\a"}`,
		`{"a":"\'"}`,
		`{"a":"\u123"}`,
		`{"a":"\u123g"}`,
		// Deep nesting: beyond sonic recursion limit (4096) and beyond encoding/json limit (10000).
		`{"a":` + strings.Repeat("[", 5000) + `1` + strings.Repeat("]", 5000) + `}`,
		`{"a":` + strings.Repeat("[", 10005) + `1` + strings.Repeat("]", 10005) + `}`,
	}
	for i, e := range edges {
		requireSameJSON(t, "edge-"+strconv.Itoa(i), e)
	}
	// Concurrent decodeObject calls must be race-free and match encoding/json.
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				s := edges[(id+i)%len(edges)]
				if len(s) > 4096 {
					continue
				}
				requireSameJSON(t, "concurrent", s)
			}
		}(g)
	}
	wg.Wait()
	// 测试数据里全部 SSE 帧的 data 与全部 JSON 文件。
	frames := 0
	err := filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path) // #nosec G304 -- 包内测试数据
		if err != nil {
			return err
		}
		switch filepath.Ext(path) {
		case ".sse":
			for _, frame := range parseSSE(raw) {
				if frame.Data != "" {
					requireSameJSON(t, path, frame.Data)
					frames++
				}
			}
		case ".json":
			requireSameJSON(t, path, string(raw))
		}
		return nil
	})
	require.NoError(t, err)
	require.Positive(t, frames, "testdata has no SSE frames")
}

func FuzzDecodeObjectMatchesEncodingJSON(f *testing.F) {
	f.Add(`{"a":"\b0000","b":[1,{"c":null}]}`)
	f.Add(`{"a":1} trailing`)
	f.Fuzz(func(t *testing.T, data string) {
		requireSameJSON(t, "fuzz", data)
	})
}
