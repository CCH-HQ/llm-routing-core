// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestClientRequestDecodeTolerance(t *testing.T) {
	cases := []struct {
		codec, body string
		want        []string
	}{
		{
			codec: "openai_responses",
			body: `{"model":"gpt-5","input":[
				"stray",
				{"role":"critic","content":"look again"},
				{"role":"user","content":[{"type":"input_text","text":"hi"},{"type":"input_video","text":"clip"},{"type":"input_file","file_data":"not-a-data-url"}]},
				{"role":"assistant","content":[{"type":"output_text","text":"ok"},{"type":"reasoning_text","text":"why"}]},
				{"type":"function_call","call_id":"c1","name":"f","arguments":"{}"},
				{"type":"function_call_output","call_id":"c1"},
				{"type":"function_call_output","call_id":"c1","output":[{"type":"input_text","text":"a"},{"type":"output_audio","data":"x"}]},
				{"type":"future_item","payload":1}
			],
			"tools":[7,{"type":"function","name":"f","parameters":{"type":"object","properties":{"n":{"type":"number","exclusiveMinimum":true}},"exclusiveMinimum":true,"title":5}}],
			"tool_choice":"sometimes",
			"text":{"format":{"type":"json_schema","name":"out"}}}`,
			want: []string{
				"input[0] dropped",
				"input[1].role unknown_role_as_user",
				"input[2].content[1] read_as_text",
				"input[2].content[2].file_data dropped",
				"input[3].content[1] read_as_text",
				"input[5].output read_as_text",
				"input[6].output[1] read_as_text",
				"tools[0] dropped",
				"tools[1].parameters.exclusiveMinimum schema_fields_dropped",
				"tools[1].parameters.title schema_fields_dropped",
				"tool_choice unknown_value_as_default",
				"text.format.schema dropped",
			},
		},
		{
			codec: "openai_chat",
			body: `{"model":"gpt-5","messages":[
				{"role":"system","content":[{"type":"text","text":"s"},{"type":"image_url","image_url":{"url":"https://x/a.png"}}]},
				{"role":"critic","content":"x"},
				{"role":"user","content":[{"type":"image_url"},{"type":"video","text":"v"},{"type":"file","file":{"file_data":"nope"}}]},
				{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":{"a":1}}}]},
				{"role":"tool","tool_call_id":"c1","content":{"ok":true}},
				3
			],
			"tools":[{"type":"code_interpreter"},{"type":"function","function":{"name":"f","parameters":{"type":"object","title":5}}}],
			"tool_choice":7,
			"response_format":{"type":"yaml"},
			"reasoning_effort":"max"}`,
			want: []string{
				"messages[0].content[1] read_as_text",
				"messages[1].role unknown_role_as_user",
				"messages[2].content[0] dropped",
				"messages[2].content[1] read_as_text",
				"messages[2].content[2].file.file_data dropped",
				"messages[4].content read_as_text",
				"messages[5] dropped",
				"tools[0] unknown_tool_as_provider_tool",
				"tools[1].function.parameters.title schema_fields_dropped",
				"tool_choice unknown_value_as_default",
				"response_format.type unknown_value_as_default",
			},
		},
		{
			codec: "anthropic_messages",
			body: `{"model":"claude-sonnet-4-5","max_tokens":16,"messages":[
				{"role":"critic","content":"x"},
				{"role":"user","content":{"text":"object content"}},
				{"role":"user","content":[{"type":"image","source":{"type":"s3","key":"k"}}]},
				"stray"
			],
			"tools":[{"name":"t"}],
			"tool_choice":{"type":"sometimes"}}`,
			want: []string{
				"messages[0].role unknown_role_as_user",
				"messages[1].content read_as_text",
				"user.content[].image.source dropped",
				"messages[3] dropped",
				"tools[0].input_schema unknown_value_as_default",
				"tool_choice.type unknown_value_as_default",
			},
		},
		{
			codec: "google_generate_content",
			body: `{"contents":[
				{"role":"critic","parts":[{"text":"x"}]},
				{"role":"user","parts":[{"text":"hi"},{"videoMetadata":{"fps":1}}]},
				{"role":"model","parts":[{"text":"ok"},{"futurePart":{}}]}
			],
			"tools":[{"futureTool":{}},{"functionDeclarations":[{"name":"f","parameters":{"type":"object","title":5}}]}],
			"toolConfig":{"functionCallingConfig":{"mode":"SOMETIMES"}}}`,
			want: []string{
				"contents[0].role unknown_role_as_user",
				"contents[1].parts[1] dropped",
				"contents[2].parts[1] dropped",
				"tools[0].futureTool unknown_tool_as_provider_tool",
				"tools[1].functionDeclarations[0].parameters.title schema_fields_dropped",
				"toolConfig.functionCallingConfig.mode unknown_value_as_default",
			},
		},
	}
	engine := convert.NewDefault()
	for _, tc := range cases {
		t.Run(tc.codec, func(t *testing.T) {
			codec, err := engine.Codec(tc.codec)
			if err != nil {
				t.Fatal(err)
			}
			req, warnings, err := codec.DecodeRequest(structure.Call{Model: "m", ClientCodec: tc.codec}, &structure.Wire{Body: []byte(tc.body)})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if err := req.Validate(); err != nil {
				t.Fatalf("canonical request invalid: %v", err)
			}
			var got []string
			for _, w := range warnings {
				if w.Feature == structure.FeatureDecodeTolerated {
					got = append(got, w.Details+" "+w.Message)
				}
			}
			want := append([]string(nil), tc.want...)
			sort.Strings(got)
			sort.Strings(want)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Fatalf("tolerated warnings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}
