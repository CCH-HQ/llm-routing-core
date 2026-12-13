package protocol

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestParseOpenAIResponseFormatBranches(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
		want *canonical.ResponseFormat
	}{
		{
			name: "empty_raw",
			raw:  ``,
			want: nil,
		},
		{
			name: "literal_null",
			raw:  `null`,
			want: nil,
		},
		{
			name: "invalid_json",
			raw:  `{not_json`,
			want: nil,
		},
		{
			name: "empty_object_no_type",
			raw:  `{}`,
			want: nil,
		},
		{
			name: "direct_text",
			raw:  `{"type":"text"}`,
			want: &canonical.ResponseFormat{Type: "text"},
		},
		{
			name: "direct_json_object",
			raw:  `{"type":"json_object"}`,
			want: &canonical.ResponseFormat{Type: "json_object"},
		},
		{
			name: "direct_unknown_type",
			raw:  `{"type":"custom_format"}`,
			want: &canonical.ResponseFormat{Type: "custom_format"},
		},
		{
			name: "direct_json_schema_with_top_level_fields",
			raw:  `{"type":"json_schema","name":"my_schema","strict":true,"schema":{"k":"v"}}`,
			want: &canonical.ResponseFormat{
				Type:   "json_schema",
				Name:   "my_schema",
				Strict: true,
				Schema: map[string]any{"k": "v"},
			},
		},
		{
			name: "direct_json_schema_only_name_at_top",
			raw:  `{"type":"json_schema","name":"only_name"}`,
			want: &canonical.ResponseFormat{Type: "json_schema", Name: "only_name"},
		},
		{
			name: "nested_format_envelope",
			raw:  `{"format":{"type":"json_object"}}`,
			want: &canonical.ResponseFormat{Type: "json_object"},
		},
		{
			name: "nested_format_with_json_schema",
			raw:  `{"format":{"type":"json_schema","name":"nested","schema":{"a":1},"strict":false}}`,
			want: &canonical.ResponseFormat{
				Type:   "json_schema",
				Name:   "nested",
				Schema: map[string]any{"a": float64(1)},
			},
		},
		{
			name: "envelope_chat_completions_style",
			raw:  `{"type":"json_schema","json_schema":{"name":"chat_schema","schema":{"x":1},"strict":true}}`,
			want: &canonical.ResponseFormat{
				Type:   "json_schema",
				Name:   "chat_schema",
				Strict: true,
				Schema: map[string]any{"x": float64(1)},
			},
		},
		{
			name: "envelope_type_only_json_schema",
			raw:  `{"type":"json_schema"}`,
			want: &canonical.ResponseFormat{Type: "json_schema"},
		},
		{

			name: "json_schema_empty_schema_object_stays_nil",
			raw:  `{"type":"json_schema","schema":{}}`,
			want: &canonical.ResponseFormat{Type: "json_schema"},
		},
		{

			name: "explicit_null_name_keeps_envelope_payload",
			raw:  `{"type":"json_schema","json_schema":{"name":"y","schema":{"a":1}},"name":null}`,
			want: &canonical.ResponseFormat{
				Type:   "json_schema",
				Name:   "y",
				Schema: map[string]any{"a": float64(1)},
			},
		},
		{
			name: "explicit_null_strict_keeps_envelope_payload",
			raw:  `{"type":"json_schema","json_schema":{"name":"x"},"strict":null}`,
			want: &canonical.ResponseFormat{Type: "json_schema", Name: "x"},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ParseOpenAIResponseFormat(json.RawMessage(tc.raw))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseOpenAIResponseFormat(%s)\n got = %+v\nwant = %+v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestEncodeOpenAIResponseFormatShapes(t *testing.T) {
	t.Parallel()
	schema := map[string]any{"type": "object"}
	unnamed := &canonical.ResponseFormat{Type: "json_schema", Schema: schema}
	named := &canonical.ResponseFormat{Type: "json_schema", Name: "answer", Strict: true, Schema: schema}

	cases := []struct {
		name   string
		encode func(*canonical.ResponseFormat) any
		in     *canonical.ResponseFormat
		want   string
	}{
		{"chat_unnamed", EncodeOpenAIChatResponseFormat, unnamed, `{"json_schema":{"name":"response","schema":{"type":"object"},"strict":false},"type":"json_schema"}`},
		{"chat_named", EncodeOpenAIChatResponseFormat, named, `{"json_schema":{"name":"answer","schema":{"type":"object"},"strict":true},"type":"json_schema"}`},
		{"chat_json_object", EncodeOpenAIChatResponseFormat, &canonical.ResponseFormat{Type: "json_object"}, `{"type":"json_object"}`},
		{"responses_unnamed", EncodeOpenAIResponsesTextFormat, unnamed, `{"name":"response","schema":{"type":"object"},"strict":false,"type":"json_schema"}`},
		{"responses_named", EncodeOpenAIResponsesTextFormat, named, `{"name":"answer","schema":{"type":"object"},"strict":true,"type":"json_schema"}`},
		{"responses_text", EncodeOpenAIResponsesTextFormat, &canonical.ResponseFormat{Type: "text"}, `{"type":"text"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw, err := json.Marshal(tc.encode(tc.in))
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(raw) != tc.want {
				t.Fatalf("encoded = %s, want %s", raw, tc.want)
			}
			decoded := ParseOpenAIResponseFormat(raw)
			if decoded == nil || decoded.Type != tc.in.Type || !reflect.DeepEqual(decoded.Schema, tc.in.Schema) {
				t.Fatalf("round trip = %+v, want type %q schema %v", decoded, tc.in.Type, tc.in.Schema)
			}
		})
	}
	if EncodeOpenAIChatResponseFormat(nil) != nil || EncodeOpenAIResponsesTextFormat(nil) != nil {
		t.Fatal("nil format must encode to nil")
	}
}
