package canonical

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
)

func TestSonicVsStdRoundTripEquivalence(t *testing.T) {
	fixtures := []struct {
		name string
		in   []byte
	}{
		{
			name: "nested_tool_call",
			in: []byte(`{
				"model": "claude-sonnet-4",
				"messages": [
					{"role": "user", "content": "use search"},
					{"role": "assistant", "content": [
						{"type": "tool_use", "id": "call_1", "name": "search", "input": {"q": "go sonic perf", "limit": 5}}
					]},
					{"role": "user", "content": [
						{"type": "tool_result", "tool_use_id": "call_1", "content": [
							{"type": "text", "text": "found 3 results"},
							{"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "iVBORw0K"}}
						]}
					]}
				],
				"tools": [
					{"name": "search", "description": "web search", "input_schema": {"type": "object", "properties": {"q": {"type": "string"}, "limit": {"type": "integer"}}}}
				],
				"tool_choice": {"type": "auto"}
			}`),
		},
		{
			name: "unicode_cjk_emoji",
			in: []byte(`{
				"prompt": "中文测试 · 日本語のテスト · 한국어 시험 · 😀🚀✨",
				"system": "你是一个有用的助手",
				"max_tokens": 100,
				"messages": [
					{"role": "user", "content": "请用中日韩三种语言介绍编程"}
				]
			}`),
		},
		{
			name: "html_chars",
			in: []byte(`{
				"text": "if (a < b && c > d) { return a & b; }",
				"html": "<script>alert('xss')</script>",
				"reference": "https://example.com/path?key=val&other=2",
				"description": "x < y > z & w"
			}`),
		},
		{
			name: "raw_message_passthrough",
			in: []byte(`{
				"model": "gpt-4",
				"extra_unknown": {"nested": {"key": "value", "n": 42}},
				"vendor_specific": [1, 2, 3, "x", null, true, false],
				"input": "hello world"
			}`),
		},
		{
			name: "large_array_stress",
			in:   buildLargeArrayFixture(),
		},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {

			var stdValue any
			if err := json.Unmarshal(fx.in, &stdValue); err != nil {
				t.Fatalf("std unmarshal failed: %v", err)
			}
			var sonicValue any
			if err := sonic.Unmarshal(fx.in, &sonicValue); err != nil {
				t.Fatalf("sonic unmarshal failed: %v", err)
			}
			if !reflect.DeepEqual(stdValue, sonicValue) {
				t.Fatalf("unmarshal mismatch:\n std = %#v\n sonic = %#v", stdValue, sonicValue)
			}

			stdEncoded, err := json.Marshal(stdValue)
			if err != nil {
				t.Fatalf("std marshal failed: %v", err)
			}
			sonicEncoded, err := sonic.Marshal(sonicValue)
			if err != nil {
				t.Fatalf("sonic marshal failed: %v", err)
			}

			var stdReparsed any
			if err := json.Unmarshal(stdEncoded, &stdReparsed); err != nil {
				t.Fatalf("std re-parse failed: %v; bytes=%s", err, stdEncoded)
			}
			var sonicReparsed any
			if err := json.Unmarshal(sonicEncoded, &sonicReparsed); err != nil {
				t.Fatalf("sonic re-parse with std failed: %v; bytes=%s", err, sonicEncoded)
			}
			if !reflect.DeepEqual(stdReparsed, sonicReparsed) {
				t.Fatalf("re-parse mismatch:\n std = %#v\n sonic = %#v", stdReparsed, sonicReparsed)
			}

			var crossA any
			if err := sonic.Unmarshal(stdEncoded, &crossA); err != nil {
				t.Fatalf("sonic cannot parse std output: %v; bytes=%s", err, stdEncoded)
			}
			var crossB any
			if err := json.Unmarshal(sonicEncoded, &crossB); err != nil {
				t.Fatalf("std cannot parse sonic output: %v; bytes=%s", err, sonicEncoded)
			}
		})
	}
}

func TestSonicRawMessageRoundTrip(t *testing.T) {
	type envelope struct {
		Model string                     `json:"model"`
		Probe map[string]json.RawMessage `json:"probe"`
	}
	src := envelope{
		Model: "claude-sonnet-4",
		Probe: map[string]json.RawMessage{
			"a": json.RawMessage(`"string"`),
			"b": json.RawMessage(`42`),
			"c": json.RawMessage(`[1,2,3]`),
			"d": json.RawMessage(`{"k":"v"}`),
			"e": json.RawMessage(`null`),
			"f": json.RawMessage(`true`),
		},
	}
	data, err := sonic.Marshal(src)
	if err != nil {
		t.Fatalf("sonic marshal: %v", err)
	}
	var dst envelope
	if err := sonic.Unmarshal(data, &dst); err != nil {
		t.Fatalf("sonic unmarshal: %v", err)
	}
	if dst.Model != src.Model {
		t.Fatalf("model = %q, want %q", dst.Model, src.Model)
	}
	if len(dst.Probe) != len(src.Probe) {
		t.Fatalf("probe len = %d, want %d", len(dst.Probe), len(src.Probe))
	}
	for k, want := range src.Probe {
		got, ok := dst.Probe[k]
		if !ok {
			t.Fatalf("probe key %q missing", k)
		}

		if !bytes.Equal(bytes.TrimSpace(got), bytes.TrimSpace(want)) {
			t.Fatalf("probe[%q] = %s, want %s", k, got, want)
		}
	}
}

func TestSonicHTMLNotEscaped(t *testing.T) {
	out, err := sonic.Marshal(map[string]any{"text": "<a>&amp;</a>"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	str := string(out)
	if !strings.Contains(str, "<a>") {
		t.Fatalf("sonic 默认应原样输出 <,实际 = %s", str)
	}
	if !strings.Contains(str, "&amp;") {
		t.Fatalf("sonic 默认应原样输出 &,实际 = %s", str)
	}

	forbiddenEscapes := []string{"\\u003c", "\\u003e", "\\u0026"}
	for _, escaped := range forbiddenEscapes {
		if strings.Contains(str, escaped) {
			t.Fatalf("sonic 默认不应输出 %q escape,实际 = %s", escaped, str)
		}
	}
}

func buildLargeArrayFixture() []byte {
	var buf bytes.Buffer
	buf.WriteString(`{"messages":[`)
	const n = 200
	for i := 0; i < n; i++ {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(`{"role":"user","content":"msg `)

		buf.WriteString(itoa(i))
		buf.WriteString(`","tokens":`)
		buf.WriteString(itoa(i * 7))
		buf.WriteString(`}`)
	}
	buf.WriteString(`]}`)
	return buf.Bytes()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := false
	if n < 0 {
		neg = true
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
