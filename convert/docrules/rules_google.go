// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

func init() {
	Register(googleGenerateContentRules()...)
	Register(googleCountTokensRules()...)
	Register(googleVertexRules()...)
	Register(googleInteractionsRules()...)
}

var googleModelNamePattern = regexp.MustCompile(`^models/[^/]+$`)

func googleGenerateContentRules() []Rule {
	return []Rule{
		googleRule("google.generate_content.contents_required",
			googleDiscoveryBoth+"#/schemas/GenerateContentRequest/properties/contents/description",
			"Required. The content of the current conversation with the model.",
			googleGCOnly,
			func(req Request) error {
				if len(googleContents(req.Body)) == 0 {
					return errors.New("contents is missing or empty")
				}
				return nil
			},
			[]string{`{"contents":[{"role":"user","parts":[{"text":"describe the brass lamp"}]}]}`},
			[]string{`{"generationConfig":{"temperature":0.4}}`, `{"contents":[]}`}),

		googleGCRule("google.generate_content.content_role",
			googleDiscoveryBoth+"#/schemas/Content/properties/role/description",
			"Optional. The producer of the content. Must be either 'user' or 'model'. Useful to set for multi-turn conversations, otherwise can be left blank or unset.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				for i, c := range googleContents(root) {
					if r := googleField(c, "role"); googleSet(r) && r.String() != "" && r.String() != "user" && r.String() != "model" {
						return fmt.Errorf("contents[%d].role = %s, want user or model", i, r.Raw)
					}
				}
				return nil
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"teapot"}]},{"role":"model","parts":[{"text":"porcelain"}]},{"parts":[{"text":"lamp"}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"assistant","parts":[{"text":"porcelain"}]}]}`,
				`{"contents":[{"role":"function","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}}]}]}`,
			}),

		googleGCRule("google.generate_content.content_parts_non_empty",
			googleSDKChats,
			"func validateContent(content *Content) bool { if content == nil || len(content.Parts) == 0 { return false } ...",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				for i, c := range googleContents(root) {
					if len(googleArray(googleField(c, "parts"))) == 0 {
						return fmt.Errorf("contents[%d].parts is missing or empty", i)
					}
				}
				return nil
			},
			[]string{`{"contents":[{"role":"user","parts":[{"text":"bound notebook"}]}]}`},
			[]string{`{"contents":[{"role":"user","parts":[]}]}`, `{"contents":[{"role":"model"}]}`}),

		googleGCRule("google.generate_content.part_data_one_of",
			googleDiscoveryBoth+"#/schemas/Part/description;https://ai.google.dev/api/caching#Part (Union field `data` can be only one of the following)",
			"A `Part` can only contain one of the accepted types in `Part.data`.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, true, func(path string, p gjson.Result) error {
					var found []string
					for _, f := range googleDataFields {
						if googleSet(googleField(p, f)) {
							found = append(found, f)
						}
					}
					if len(found) > 1 {
						return fmt.Errorf("%s carries more than one data field: %v", path, found)
					}
					return nil
				})
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"teapot"},{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}},"thoughtSignature":"c2lnLXRlYXBvdA=="}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"teapot","inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"text":"calling","functionCall":{"name":"lookup_weather","args":{}}}]}]}`,
			}),

		googleGCRule("google.generate_content.part_data_present",
			googleDiscoveryBoth+"#/schemas/Part/description;"+googleSDKChats+"与同版本 types.go 的 Part.Text(`json:\"text,omitempty\"`);"+googleThoughtSigGuide,
			"A `Part` consists of data which has an associated datatype. / if part.Text != \"\" { continue }; if part.InlineData == nil && part.FileData == nil && part.FunctionCall == nil && part.FunctionResponse == nil && part.ExecutableCode == nil && part.CodeExecutionResult == nil { return false }(官方 SDK 用 validateContent 判定回放进历史的 model 回合是否有效,空文本算没有数据;Part.Text 是 omitempty,官方客户端发不出只有空文本的 part。systemInstruction 的 part 是同一个 Part 类型,按同一条核对。官方文档没有写上游怎样处理空文本 part。只带 thoughtSignature 的 part 按指南原样回传:\"if you receive a thought signature in a model response, you should pass it back exactly as received\")",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, true, func(path string, p gjson.Result) error {
					if googleField(p, "text").String() != "" || googleField(p, "thoughtSignature").String() != "" {
						return nil
					}
					for _, f := range googleDataFields[1:] {
						if googleSet(googleField(p, f)) {
							return nil
						}
					}
					return fmt.Errorf("%s carries no data", path)
				})
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"teapot"}]},{"role":"model","parts":[{"text":"","thoughtSignature":"c2lnLXRlYXBvdA=="}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{}]}]}`,
				`{"contents":[{"role":"user","parts":[{"text":""}]}]}`,
				`{"contents":[{"role":"model","parts":[{"thought":true}]}]}`,
			}),

		googleGCRule("google.generate_content.inline_data_mime_type",
			googleDiscoveryBoth+"#/schemas/Part/description 与 #/schemas/Blob/properties/mimeType/description",
			"A `Part` must have a fixed IANA MIME type identifying the type and subtype of the media if the `inline_data` field is filled with raw bytes. / The IANA standard MIME type of the source data.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, true, func(path string, p gjson.Result) error {
					blobs := map[string]gjson.Result{path + ".inlineData": googleField(p, "inlineData")}
					for i, fp := range googleArray(googlePath(p, "functionResponse", "parts")) {
						blobs[fmt.Sprintf("%s.functionResponse.parts[%d].inlineData", path, i)] = googleField(fp, "inlineData")
					}
					for at, blob := range blobs {
						if !googleSet(blob) {
							continue
						}
						if mt := googleField(blob, "mimeType"); mt.Type != gjson.String || !googleMIMEPattern.MatchString(mt.Str) {
							return fmt.Errorf("%s.mimeType = %q is not a fixed type/subtype", at, mt.String())
						}
					}
					return nil
				})
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"inline_data":{"mime_type":"audio/L16;rate=24000","data":"AAAA"}}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"inlineData":{"data":"iVBORw0KGgo="}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/*","data":"iVBORw0KGgo="}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"take_photo","response":{"ok":true},"parts":[{"inlineData":{"mimeType":"image","data":"iVBORw0KGgo="}}]}}]}]}`,
			}),

		googleGCRule("google.generate_content.inline_data_base64",
			googleDiscoveryBoth+"#/schemas/Blob/properties/data",
			"data: type string, format byte(Raw bytes for media formats.)",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, true, func(path string, p gjson.Result) error {
					if d := googlePath(p, "inlineData", "data"); googleSet(d) && (d.Type != gjson.String || !googleBase64(d.Str)) {
						return fmt.Errorf("%s.inlineData.data is not base64", path)
					}
					return nil
				})
			},
			[]string{`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}]}`},
			[]string{`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"data:image/png;base64,iVBORw0KGgo="}}]}]}`}),

		googleGCRule("google.generate_content.file_data_file_uri",
			googleDiscoveryBoth+"#/schemas/FileData/properties/fileUri/description 与 #/schemas/FileData/properties/mimeType/description",
			"fileUri: Required. URI. / mimeType: Optional. The IANA standard MIME type of the source data.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, true, func(path string, p gjson.Result) error {
					fd := googleField(p, "fileData")
					if !googleSet(fd) {
						return nil
					}
					if uri := googleField(fd, "fileUri"); uri.Type != gjson.String || uri.Str == "" {
						return fmt.Errorf("%s.fileData.fileUri is required", path)
					}
					if mt := googleField(fd, "mimeType"); googleSet(mt) && (mt.Type != gjson.String || !googleMIMEPattern.MatchString(mt.Str)) {
						return fmt.Errorf("%s.fileData.mimeType = %s is not an IANA type/subtype", path, mt.Raw)
					}
					return nil
				})
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/lamp-manual","mimeType":"application/pdf"}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://example.com/teapot.png"}}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"application/pdf"}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://example.com/teapot.png","mimeType":"image/*"}}]}]}`,
			}),

		googleGCRule("google.generate_content.thought_signature_base64",
			googleDiscoveryBoth+"#/schemas/Part/properties/thoughtSignature",
			"thoughtSignature: type string, format byte(Optional. An opaque signature for the thought so it can be reused in subsequent requests.)",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, false, func(path string, p gjson.Result) error {
					if s := googleField(p, "thoughtSignature"); googleSet(s) && (s.Type != gjson.String || !googleBase64(s.Str)) {
						return fmt.Errorf("%s.thoughtSignature is not base64", path)
					}
					return nil
				})
			},
			[]string{
				`{"contents":[{"role":"model","parts":[{"text":"thinking about lamps","thought":true,"thoughtSignature":"c2lnLXRlYXBvdA=="}]}]}`,
				`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}},"thoughtSignature":"skip_thought_signature_validator"}]}]}`,
			},
			[]string{`{"contents":[{"role":"model","parts":[{"text":"thinking","thoughtSignature":"not base64 at all!"}]}]}`}),

		googleGCRule("google.generate_content.function_call_name",
			googleDiscoveryBoth+"#/schemas/FunctionCall/properties/name/description 与 #/schemas/FunctionDeclaration/properties/name/description",
			"Required. The name of the function to call. Must be a-z, A-Z, 0-9, or contain underscores and dashes, with a maximum length of 128.(调用指向声明的函数,声明名另允许 colons 与 dots:\"Must be a-z, A-Z, 0-9, or contain underscores, colons, dots, and dashes, with a maximum length of 128.\",按较宽的写法核对)",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, false, func(path string, p gjson.Result) error {
					fc := googleField(p, "functionCall")
					if !googleSet(fc) {
						return nil
					}
					if n := googleField(fc, "name"); n.Type != gjson.String || !googleFunctionNamePattern.MatchString(n.Str) {
						return fmt.Errorf("%s.functionCall.name = %s is missing or not a function name", path, n.Raw)
					}
					return nil
				})
			},
			[]string{`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{"city":"Kyoto"}}}]}]}`},
			[]string{
				`{"contents":[{"role":"model","parts":[{"functionCall":{"args":{"city":"Kyoto"}}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup weather","args":{}}}]}]}`,
			}),

		googleGCRule("google.generate_content.function_call_args_object",
			googleDiscoveryBoth+"#/schemas/FunctionCall/properties/args",
			"args: type object(Optional. The function parameters and values in JSON object format.)",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, false, func(path string, p gjson.Result) error {
					if a := googlePath(p, "functionCall", "args"); googleSet(a) && !a.IsObject() {
						return fmt.Errorf("%s.functionCall.args must be a JSON object, got %s", path, a.Raw)
					}
					return nil
				})
			},
			[]string{
				`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{"city":"Kyoto"}}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup_weather"}}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":"{\"city\":\"Kyoto\"}"}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":["Kyoto"]}}]}]}`,
			}),

		googleGCRule("google.generate_content.function_response_name",
			googleDiscoveryBoth+"#/schemas/FunctionResponse/properties/name/description 与 #/schemas/FunctionDeclaration/properties/name/description",
			"Required. The name of the function to call. Must be a-z, A-Z, 0-9, or contain underscores and dashes, with a maximum length of 128.(声明名另允许 colons 与 dots,按较宽的写法核对)",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, false, func(path string, p gjson.Result) error {
					fr := googleField(p, "functionResponse")
					if !googleSet(fr) {
						return nil
					}
					if n := googleField(fr, "name"); n.Type != gjson.String || !googleFunctionNamePattern.MatchString(n.Str) {
						return fmt.Errorf("%s.functionResponse.name = %s is missing or not a function name", path, n.Raw)
					}
					return nil
				})
			},
			[]string{`{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}}]}]}`},
			[]string{
				`{"contents":[{"role":"user","parts":[{"functionResponse":{"response":{"sky":"clear"}}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"","response":{"sky":"clear"}}}]}]}`,
			}),

		googleGCRule("google.generate_content.function_response_object",
			googleDiscoveryBoth+"#/schemas/FunctionResponse/properties/response",
			"response: type object(Required. The function response in JSON object format.)",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, false, func(path string, p gjson.Result) error {
					fr := googleField(p, "functionResponse")
					if !googleSet(fr) {
						return nil
					}
					if r := googleField(fr, "response"); !r.IsObject() {
						return fmt.Errorf("%s.functionResponse.response must be a JSON object, got %q", path, r.Raw)
					}
					return nil
				})
			},
			[]string{`{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"output":"clear sky"}}}]}]}`},
			[]string{
				`{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":"clear sky"}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather"}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":[1,2]}}]}]}`,
			}),

		googleGCRule("google.generate_content.function_response_id_matches",
			googleDiscoveryBoth+"#/schemas/FunctionCall/properties/id/description 与 #/schemas/FunctionResponse/properties/id/description;"+googleFunctionGuide,
			"FunctionCall.id: If populated, the client to execute the `function_call` and return the response with the matching `id`. / FunctionResponse.id: The identifier of the function call this response is for. Populated by the client to match the corresponding function call `id`. / Always include the exact `id` from the `function_call` in your `function_response` so the API can map the result to the correct request.",
			googleGCAll,
			googleFunctionResponseIDs,
			[]string{
				`{"contents":[{"role":"model","parts":[{"functionCall":{"id":"call_lamp_1","name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"id":"call_lamp_1","name":"lookup_weather","response":{"sky":"clear"}}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"functionCall":{"id":"call_lamp_1","name":"lookup_weather","args":{}}}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"model","parts":[{"functionCall":{"id":"call_lamp_1","name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"functionCall":{"id":"call_lamp_1","name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"id":"call_book_9","name":"lookup_weather","response":{"sky":"clear"}}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"functionCall":{"id":"call_lamp_1","name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"id":"call_lamp_1","name":"lookup_weather","response":{"sky":"clear"}}},{"functionResponse":{"id":"call_lamp_1","name":"lookup_weather","response":{"sky":"sunny"}}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"functionCall":{"id":"call_lamp_1","name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"id":"call_lamp_1","name":"lookup_weather","response":{"sky":"clear"}}}]},{"role":"model","parts":[{"functionCall":{"id":"call_lamp_1","name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"id":"call_lamp_1","name":"lookup_weather","response":{"sky":"cloudy"}}}]}]}`,
			}),

		googleGCRule("google.generate_content.function_parts_not_interleaved",
			googleThoughtSigGuide,
			"When the API returns parallel function calls \"FC1 + signature, FC2\", the user response expected is \"FC1+ signature, FC2, FR1, FR2\". If you have them interleaved as \"FC1 + signature, FR1, FC2, FR2\" the API will return a 400 error.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				for i, c := range googleContents(root) {
					calls, responses := false, false
					for _, p := range googleArray(googleField(c, "parts")) {
						calls = calls || googleSet(googleField(p, "functionCall"))
						responses = responses || googleSet(googleField(p, "functionResponse"))
					}
					if calls && responses {
						return fmt.Errorf("contents[%d] interleaves functionCall and functionResponse parts", i)
					}
				}
				return nil
			},
			[]string{
				`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}}},{"functionCall":{"name":"catalog_books","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}},{"functionResponse":{"name":"catalog_books","response":{"count":3}}}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}}},{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}},{"functionCall":{"name":"catalog_books","args":{}}},{"functionResponse":{"name":"catalog_books","response":{"count":3}}}]}]}`,
			}),

		googleGCRule("google.generate_content.function_call_thought_signature",
			googleThoughtSigGuide,
			"When using Gemini 4 and Gemini 3 models, you must pass back thought signatures during function calling, otherwise you will get a validation error (4xx status code). ... The API goes back in the history (newest to oldest) to find the most recent User message that contains standard content (e.g., `text`) (which would be the start of the current turn). ... The first `functionCall` part in each step of the current turn must include its `thought_signature`.",
			googleGCOnly,
			googleCurrentTurnSignatures,
			[]string{
				`{"model":"models/gemini-3-flash-preview","contents":[{"role":"user","parts":[{"text":"weather for the meadow"}]},{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}},"thoughtSignature":"c2lnLXRlYXBvdA=="},{"functionCall":{"name":"catalog_books","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}},{"functionResponse":{"name":"catalog_books","response":{"count":3}}}]}]}`,
				`{"model":"models/gemini-2.5-pro","contents":[{"role":"user","parts":[{"text":"weather for the meadow"}]},{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}}}]}]}`,
				`{"model":"models/gemini-3-flash-preview","contents":[{"role":"user","parts":[{"text":"earlier turn"}]},{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}}]},{"role":"model","parts":[{"text":"clear sky"}]},{"role":"user","parts":[{"text":"new turn about lamps"}]}]}`,
			},
			[]string{
				`{"model":"models/gemini-3-flash-preview","contents":[{"role":"user","parts":[{"text":"weather for the meadow"}]},{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}}]}]}`,
				`{"model":"models/gemini-5-pro","contents":[{"role":"user","parts":[{"text":"weather for the meadow"}]},{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}}]}]}`,
				`{"model":"publishers/google/models/gemini-3.5-pro","contents":[{"role":"user","parts":[{"text":"weather for the meadow"}]},{"role":"model","parts":[{"functionCall":{"name":"lookup_weather","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"}}}]}]}`,
			}),

		googleGCRule("google.generate_content.function_declaration_name",
			googleDiscoveryBoth+"#/schemas/FunctionDeclaration/properties/name/description;"+googleSDKTypes+":2527-2529",
			"Required. The name of the function. Must be a-z, A-Z, 0-9, or contain underscores, colons, dots, and dashes, with a maximum length of 128. / Required. The name of the function to call. Must start with a letter or an underscore.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachDeclaration(root, func(path string, fd gjson.Result) error {
					if n := googleField(fd, "name"); n.Type != gjson.String || !googleFunctionNamePattern.MatchString(n.Str) {
						return fmt.Errorf("%s.name = %s is missing or not a function name", path, n.Raw)
					}
					return nil
				})
			},
			[]string{
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","description":"helper"},{"name":"_books.catalog:v2-beta","description":"helper"}]}]}`,
			},
			[]string{
				`{"tools":[{"functionDeclarations":[{"description":"helper"}]}]}`,
				`{"tools":[{"functionDeclarations":[{"name":"9lives","description":"helper"}]}]}`,
				`{"tools":[{"functionDeclarations":[{"name":"lookup weather","description":"helper"}]}]}`,
				`{"tools":[{"functionDeclarations":[{"name":"a23456789012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789","description":"helper"}]}]}`,
			}),

		googleGCRule("google.generate_content.function_declaration_parameters_exclusive",
			googleDiscoveryBoth+"#/schemas/FunctionDeclaration/properties/parametersJsonSchema/description",
			"Optional. Describes the parameters to the function in JSON Schema format. ... This field is mutually exclusive with `parameters`.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachDeclaration(root, func(path string, fd gjson.Result) error {
					if googleSet(googleField(fd, "parameters")) && googleSet(googleField(fd, "parametersJsonSchema")) {
						return fmt.Errorf("%s sets both parameters and parametersJsonSchema", path)
					}
					return nil
				})
			},
			[]string{
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parametersJsonSchema":{"type":"object","properties":{"city":{"type":"string"}}}}]}]}`,
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parameters":{"type":"OBJECT","properties":{"city":{"type":"STRING"}}}}]}]}`,
			},
			[]string{
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parameters":{"type":"OBJECT"},"parametersJsonSchema":{"type":"object"}}]}]}`,
			}),

		googleGCRule("google.generate_content.function_declaration_response_exclusive",
			googleDiscoveryBoth+"#/schemas/FunctionDeclaration/properties/responseJsonSchema/description",
			"Optional. Describes the output from this function in JSON Schema format. The value specified by the schema is the response value of the function. This field is mutually exclusive with `response`.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachDeclaration(root, func(path string, fd gjson.Result) error {
					if googleSet(googleField(fd, "response")) && googleSet(googleField(fd, "responseJsonSchema")) {
						return fmt.Errorf("%s sets both response and responseJsonSchema", path)
					}
					return nil
				})
			},
			[]string{`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","responseJsonSchema":{"type":"object"}}]}]}`},
			[]string{`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","response":{"type":"OBJECT"},"responseJsonSchema":{"type":"object"}}]}]}`}),

		googleGCRule("google.generate_content.function_declaration_schema_subset",
			googleDiscoveryBoth+"#/schemas/Schema(description、properties 的键、properties/type);#/schemas/FunctionDeclaration/properties/parameters 与 properties/response($ref Schema)",
			"The `Schema` object allows the definition of input and output data types. ... Represents a select subset of an [OpenAPI 3.0 schema object](https://spec.openapis.org/oas/v3.0.3#schema). / type: Required. Data type. enum: TYPE_UNSPECIFIED, STRING, NUMBER, INTEGER, BOOLEAN, ARRAY, OBJECT, NULL / Schema 的字段: anyOf default description enum example format items maxItems maxLength maxProperties maximum minItems minLength minProperties minimum nullable pattern properties propertyOrdering required title type",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachDeclaration(root, func(path string, fd gjson.Result) error {
					for _, f := range []string{"parameters", "response"} {
						if s := googleField(fd, f); googleSet(s) {
							if err := googleSchemaSubset(path+"."+f, s); err != nil {
								return err
							}
						}
					}
					return nil
				})
			},
			[]string{
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parameters":{"type":"OBJECT","properties":{"city":{"type":"STRING","description":"city name"},"days":{"type":"ARRAY","items":{"type":"INTEGER"}}},"required":["city"]}}]}]}`,
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parameters":{"type":"object","properties":{"unit":{"anyOf":[{"type":"string"},{"type":"null"}]}}}}]}]}`,
			},
			[]string{
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parameters":{"type":"object","additionalProperties":false}}]}]}`,
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parameters":{"type":"object","properties":{"city":{"type":"text"}}}}]}]}`,
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parameters":{"type":"object","properties":{"city":{"$ref":"#/$defs/city"}}}}]}]}`,
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parameters":{"properties":{"city":{"type":"string"}}}}]}]}`,
			}),

		googleGCRule("google.generate_content.function_declaration_parameters_json_schema_object",
			googleDiscoveryBoth+"#/schemas/FunctionDeclaration/properties/parametersJsonSchema/description",
			"The schema must describe an object where the properties are the parameters to the function.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachDeclaration(root, func(path string, fd gjson.Result) error {
					s := googleField(fd, "parametersJsonSchema")
					if !googleSet(s) {
						return nil
					}
					typ := s.Get("type")
					object := typ.String() == "object"
					for _, t := range googleArray(typ) {
						object = object || t.String() == "object"
					}
					if !s.IsObject() || !object {
						return fmt.Errorf("%s.parametersJsonSchema must describe an object, got type %q", path, typ.String())
					}
					return nil
				})
			},
			[]string{`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parametersJsonSchema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}]}`},
			[]string{
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parametersJsonSchema":{"type":"string"}}]}]}`,
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","parametersJsonSchema":{}}]}]}`,
			}),

		googleGCRule("google.generate_content.function_declaration_behavior",
			googleDiscoveryBeta+"#/schemas/FunctionDeclaration/properties/behavior/description",
			"Optional. Specifies the function Behavior. Currently only supported by the BidiGenerateContent method.",
			googleGCBeta,
			func(root gjson.Result, _ Request) error {
				return googleEachDeclaration(root, func(path string, fd gjson.Result) error {
					if googleSet(googleField(fd, "behavior")) {
						return fmt.Errorf("%s.behavior is only supported by BidiGenerateContent", path)
					}
					return nil
				})
			},
			[]string{`{"tools":[{"functionDeclarations":[{"name":"lookup_weather"}]}]}`},
			[]string{`{"tools":[{"functionDeclarations":[{"name":"lookup_weather","behavior":"NON_BLOCKING"}]}]}`}),

		googleGCRule("google.generate_content.function_calling_mode",
			googleDiscoveryBoth+"#/schemas/FunctionCallingConfig/properties/mode/enum",
			"mode: enum MODE_UNSPECIFIED, AUTO, ANY, NONE, VALIDATED",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEnum("toolConfig.functionCallingConfig.mode", googlePath(root, "toolConfig", "functionCallingConfig", "mode"),
					[]string{"MODE_UNSPECIFIED", "AUTO", "ANY", "NONE", "VALIDATED"})
			},
			[]string{`{"toolConfig":{"functionCallingConfig":{"mode":"ANY"}}}`, `{"tool_config":{"function_calling_config":{"mode":"VALIDATED"}}}`, `{"toolConfig":{}}`},
			[]string{`{"toolConfig":{"functionCallingConfig":{"mode":"required"}}}`, `{"toolConfig":{"functionCallingConfig":{"mode":"auto"}}}`}),

		googleGCRule("google.generate_content.allowed_function_names_mode",
			googleDiscoveryBoth+"#/schemas/FunctionCallingConfig/properties/allowedFunctionNames/description",
			"Optional. A set of function names that, when provided, limits the functions the model will call. This should only be set when the Mode is ANY or VALIDATED.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				fcc := googlePath(root, "toolConfig", "functionCallingConfig")
				if len(googleArray(googleField(fcc, "allowedFunctionNames"))) == 0 {
					return nil
				}
				if mode := googleField(fcc, "mode").String(); mode != "ANY" && mode != "VALIDATED" {
					return fmt.Errorf("toolConfig.functionCallingConfig.allowedFunctionNames is set with mode %q", mode)
				}
				return nil
			},
			[]string{
				`{"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["lookup_weather"]}}}`,
				`{"toolConfig":{"functionCallingConfig":{"mode":"VALIDATED","allowedFunctionNames":["lookup_weather"]}}}`,
				`{"toolConfig":{"functionCallingConfig":{"mode":"AUTO"}}}`,
			},
			[]string{
				`{"toolConfig":{"functionCallingConfig":{"mode":"AUTO","allowedFunctionNames":["lookup_weather"]}}}`,
				`{"toolConfig":{"functionCallingConfig":{"mode":"NONE","allowedFunctionNames":["lookup_weather"]}}}`,
				`{"toolConfig":{"functionCallingConfig":{"allowedFunctionNames":["lookup_weather"]}}}`,
			}),

		googleGCRule("google.generate_content.allowed_function_names_declared",
			googleDiscoveryBoth+"#/schemas/FunctionCallingConfig/properties/allowedFunctionNames/description",
			"Function names should match [FunctionDeclaration.name]. When set, model will predict a function call from only allowed function names.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				names := googleArray(googlePath(root, "toolConfig", "functionCallingConfig", "allowedFunctionNames"))
				if len(names) == 0 {
					return nil
				}
				var declared []string
				_ = googleEachDeclaration(root, func(_ string, fd gjson.Result) error {
					declared = append(declared, googleField(fd, "name").String())
					return nil
				})
				for _, n := range names {
					if !slices.Contains(declared, n.String()) {
						return fmt.Errorf("toolConfig.functionCallingConfig.allowedFunctionNames names %q, which no functionDeclarations entry declares", n.String())
					}
				}
				return nil
			},
			[]string{`{"tools":[{"functionDeclarations":[{"name":"lookup_weather"}]}],"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["lookup_weather"]}}}`},
			[]string{
				`{"tools":[{"functionDeclarations":[{"name":"lookup_weather"}]}],"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["catalog_books"]}}}`,
				`{"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["lookup_weather"]}}}`,
			}),

		googleGCRule("google.generate_content.temperature_range",
			googleDiscoveryBoth+"#/schemas/GenerationConfig/properties/temperature/description",
			"Optional. Controls the randomness of the output. ... Values can range from [0.0, 2.0].",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				if t := googlePath(root, "generationConfig", "temperature"); googleSet(t) && (t.Type != gjson.Number || t.Num < 0 || t.Num > 2) {
					return fmt.Errorf("generationConfig.temperature = %s is outside [0.0, 2.0]", t.Raw)
				}
				return nil
			},
			[]string{`{"generationConfig":{"temperature":0}}`, `{"generationConfig":{"temperature":2.0}}`, `{"generation_config":{"temperature":0.7}}`, `{"generationConfig":{}}`},
			[]string{`{"generationConfig":{"temperature":2.5}}`, `{"generationConfig":{"temperature":-0.1}}`, `{"generation_config":{"temperature":3}}`}),

		googleGCRule("google.generate_content.stop_sequences_max",
			googleDiscoveryBoth+"#/schemas/GenerationConfig/properties/stopSequences/description",
			"Optional. The set of character sequences (up to 5) that will stop output generation.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				if n := len(googleArray(googlePath(root, "generationConfig", "stopSequences"))); n > 5 {
					return fmt.Errorf("generationConfig.stopSequences has %d entries, the maximum is 5", n)
				}
				return nil
			},
			[]string{`{"generationConfig":{"stopSequences":["END","STOP","DONE","FIN","HALT"]}}`},
			[]string{`{"generationConfig":{"stopSequences":["END","STOP","DONE","FIN","HALT","CLOSE"]}}`}),

		googleGCRule("google.generate_content.logprobs",
			googleDiscoveryBoth+"#/schemas/GenerationConfig/properties/logprobs/description",
			"Optional. Only valid if response_logprobs=True. This sets the number of top logprobs, including the chosen candidate, to return at each decoding step in the Candidate.logprobs_result. The number must be in the range of [0, 20].",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				gc := googleField(root, "generationConfig")
				lp := googleField(gc, "logprobs")
				if !googleSet(lp) {
					return nil
				}
				if !googleField(gc, "responseLogprobs").Bool() {
					return errors.New("generationConfig.logprobs is set without responseLogprobs=true")
				}
				if lp.Type != gjson.Number || lp.Num < 0 || lp.Num > 20 {
					return fmt.Errorf("generationConfig.logprobs = %s is outside [0, 20]", lp.Raw)
				}
				return nil
			},
			[]string{`{"generationConfig":{"responseLogprobs":true,"logprobs":5}}`, `{"generationConfig":{"responseLogprobs":true}}`},
			[]string{`{"generationConfig":{"logprobs":5}}`, `{"generationConfig":{"responseLogprobs":true,"logprobs":21}}`}),

		googleGCRule("google.generate_content.generation_config_types",
			googleDiscoveryBoth+"#/schemas/GenerationConfig/properties/{candidateCount,maxOutputTokens,topK,seed,logprobs,temperature,topP,presencePenalty,frequencyPenalty,stopSequences}",
			"candidateCount, maxOutputTokens, topK, seed, logprobs: type integer, format int32 / temperature, topP, presencePenalty, frequencyPenalty: type number, format float / stopSequences: type array, items type string",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				gc := googleField(root, "generationConfig")
				for _, f := range []string{"candidateCount", "maxOutputTokens", "topK", "seed", "logprobs"} {
					if v := googleField(gc, f); googleSet(v) && !googleInt32(v) {
						return fmt.Errorf("generationConfig.%s = %s is not an int32", f, v.Raw)
					}
				}
				for _, f := range []string{"temperature", "topP", "presencePenalty", "frequencyPenalty"} {
					if v := googleField(gc, f); googleSet(v) && v.Type != gjson.Number {
						return fmt.Errorf("generationConfig.%s = %s is not a number", f, v.Raw)
					}
				}
				if ss := googleField(gc, "stopSequences"); googleSet(ss) {
					if !ss.IsArray() {
						return fmt.Errorf("generationConfig.stopSequences = %s is not an array", ss.Raw)
					}
					for i, s := range ss.Array() {
						if s.Type != gjson.String {
							return fmt.Errorf("generationConfig.stopSequences[%d] = %s is not a string", i, s.Raw)
						}
					}
				}
				return nil
			},
			[]string{`{"generationConfig":{"candidateCount":1,"maxOutputTokens":256,"topK":40,"seed":7,"temperature":0.4,"topP":0.9,"stopSequences":["END"]}}`},
			[]string{
				`{"generationConfig":{"seed":4294967296}}`,
				`{"generationConfig":{"maxOutputTokens":256.5}}`,
				`{"generationConfig":{"topK":"40"}}`,
				`{"generationConfig":{"topP":"0.9"}}`,
				`{"generationConfig":{"stopSequences":"END"}}`,
			}),

		googleGCRule("google.generate_content.response_mime_type",
			googleDiscoveryBoth+"#/schemas/GenerationConfig/properties/responseMimeType/description",
			"Optional. MIME type of the generated candidate text. Supported MIME types are: `text/plain`: (default) Text output. `application/json`: JSON response in the response candidates. `text/x.enum`: ENUM as a string response in the response candidates.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEnum("generationConfig.responseMimeType", googlePath(root, "generationConfig", "responseMimeType"),
					[]string{"text/plain", "application/json", "text/x.enum"})
			},
			[]string{`{"generationConfig":{"responseMimeType":"application/json"}}`, `{"generationConfig":{"responseMimeType":"text/x.enum"}}`, `{"generationConfig":{}}`},
			[]string{`{"generationConfig":{"responseMimeType":"json"}}`, `{"generationConfig":{"responseMimeType":"application/xml"}}`}),

		googleGCRule("google.generate_content.response_schema_mime_type",
			googleDiscoveryBoth+"#/schemas/GenerationConfig/properties/responseSchema/description",
			"Optional. Output schema of the generated candidate text. ... If set, a compatible `response_mime_type` must also be set. Compatible MIME types: `application/json`: Schema for JSON response.(text/x.enum 的枚举输出同样带 responseSchema,见 responseMimeType 的说明)",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				gc := googleField(root, "generationConfig")
				if !googleSet(googleField(gc, "responseSchema")) {
					return nil
				}
				if mt := googleField(gc, "responseMimeType").String(); mt != "application/json" && mt != "text/x.enum" {
					return fmt.Errorf("generationConfig.responseSchema is set with responseMimeType %q", mt)
				}
				return nil
			},
			[]string{`{"generationConfig":{"responseMimeType":"application/json","responseSchema":{"type":"OBJECT"}}}`},
			[]string{`{"generationConfig":{"responseSchema":{"type":"OBJECT"}}}`, `{"generationConfig":{"responseMimeType":"text/plain","responseSchema":{"type":"OBJECT"}}}`}),

		googleGCRule("google.generate_content.response_schema_subset",
			googleDiscoveryBoth+"#/schemas/GenerationConfig/properties/responseSchema/description 与 #/schemas/Schema",
			"Schemas must be a subset of the [OpenAPI schema](https://spec.openapis.org/oas/v3.0.3#schema) and can be objects, primitives or arrays.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				if s := googlePath(root, "generationConfig", "responseSchema"); googleSet(s) {
					return googleSchemaSubset("generationConfig.responseSchema", s)
				}
				return nil
			},
			[]string{`{"generationConfig":{"responseMimeType":"application/json","responseSchema":{"type":"OBJECT","properties":{"summary":{"type":"STRING"}},"required":["summary"]}}}`},
			[]string{`{"generationConfig":{"responseMimeType":"application/json","responseSchema":{"type":"OBJECT","properties":{"summary":{"type":"STRING","const":"x"}}}}}`}),

		googleGCRule("google.generate_content.response_json_schema_requirements",
			googleDiscoveryBoth+"#/schemas/GenerationConfig/properties/_responseJsonSchema/description(线上字段是 responseJsonSchema,同一 schema 的 properties/responseJsonSchema 指回它)",
			"Optional. Output schema of the generated response. This is an alternative to `response_schema` that accepts [JSON Schema](https://json-schema.org/). If set, `response_schema` must be omitted, but `response_mime_type` is required.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				gc := googleField(root, "generationConfig")
				for _, f := range []string{"responseJsonSchema", "_responseJsonSchema"} {
					if !googleSet(googleField(gc, f)) {
						continue
					}
					if googleSet(googleField(gc, "responseSchema")) {
						return fmt.Errorf("generationConfig.%s is set together with responseSchema", f)
					}
					if googleField(gc, "responseMimeType").String() == "" {
						return fmt.Errorf("generationConfig.%s is set without responseMimeType", f)
					}
				}
				return nil
			},
			[]string{`{"generationConfig":{"responseMimeType":"application/json","responseJsonSchema":{"type":"object"}}}`},
			[]string{
				`{"generationConfig":{"responseJsonSchema":{"type":"object"}}}`,
				`{"generationConfig":{"responseMimeType":"application/json","responseJsonSchema":{"type":"object"},"responseSchema":{"type":"OBJECT"}}}`,
			}),

		googleGCRule("google.generate_content.response_json_schema_keywords",
			googleDiscoveryBoth+"#/schemas/GenerationConfig/properties/_responseJsonSchema/description",
			"While the full JSON Schema may be sent, not all features are supported. Specifically, only the following properties are supported: - `$id` - `$defs` - `$ref` - `$anchor` - `type` - `format` - `title` - `description` - `enum` (for strings and numbers) - `items` - `prefixItems` - `minItems` - `maxItems` - `minimum` - `maximum` - `anyOf` - `oneOf` (interpreted the same as `anyOf`) - `properties` - `additionalProperties` - `required` The non-standard `propertyOrdering` property may also be set. ... If `$ref` is set on a sub-schema, no other properties, except for than those starting as a `$`, may be set.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				gc := googleField(root, "generationConfig")
				for _, f := range []string{"responseJsonSchema", "_responseJsonSchema"} {
					if err := googleJSONSchemaSupported("generationConfig."+f, googleField(gc, f)); err != nil {
						return err
					}
				}
				return nil
			},
			[]string{
				`{"generationConfig":{"responseMimeType":"application/json","responseJsonSchema":{"type":"object","properties":{"summary":{"type":"string"},"pages":{"type":"array","items":{"type":"integer","minimum":1},"minItems":1}},"required":["summary"],"additionalProperties":false}}}`,
				`{"generationConfig":{"responseMimeType":"application/json","responseJsonSchema":{"$defs":{"book":{"type":"object"}},"type":"object","properties":{"book":{"$ref":"#/$defs/book"}}}}}`,
			},
			[]string{
				`{"generationConfig":{"responseMimeType":"application/json","responseJsonSchema":{"type":"object","properties":{"kind":{"const":"lamp"}}}}}`,
				`{"generationConfig":{"responseMimeType":"application/json","responseJsonSchema":{"type":"string","pattern":"^[a-z]+$"}}}`,
				`{"generationConfig":{"responseMimeType":"application/json","responseJsonSchema":{"$defs":{"book":{"type":"object"}},"type":"object","properties":{"book":{"$ref":"#/$defs/book","description":"a book"}}}}}`,
			}),

		googleGCRule("google.generate_content.thinking_level",
			googleDiscoveryBoth+"#/schemas/ThinkingConfig/properties/thinkingLevel/enum",
			"thinkingLevel: enum THINKING_LEVEL_UNSPECIFIED, MINIMAL, LOW, MEDIUM, HIGH, XHIGH",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				l := googlePath(root, "generationConfig", "thinkingConfig", "thinkingLevel")
				if !googleSet(l) {
					return nil
				}

				if l.Type != gjson.String || !slices.Contains([]string{"THINKING_LEVEL_UNSPECIFIED", "MINIMAL", "LOW", "MEDIUM", "HIGH", "XHIGH"}, strings.ToUpper(l.Str)) {
					return fmt.Errorf("generationConfig.thinkingConfig.thinkingLevel = %s is not a thinking level", l.Raw)
				}
				return nil
			},
			[]string{`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"XHIGH"}}}`, `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"low"}}}`, `{"generationConfig":{"thinkingConfig":{"includeThoughts":true}}}`},
			[]string{`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"none"}}}`}),

		googleGCRule("google.generate_content.thinking_config_types",
			googleDiscoveryBoth+"#/schemas/ThinkingConfig/properties/{thinkingBudget,includeThoughts}",
			"thinkingBudget: type integer, format int32(The number of thoughts tokens that the model should generate.)/ includeThoughts: type boolean",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				tc := googlePath(root, "generationConfig", "thinkingConfig")
				if b := googleField(tc, "thinkingBudget"); googleSet(b) && !googleInt32(b) {
					return fmt.Errorf("generationConfig.thinkingConfig.thinkingBudget = %s is not an int32", b.Raw)
				}
				if it := googleField(tc, "includeThoughts"); googleSet(it) && !it.IsBool() {
					return fmt.Errorf("generationConfig.thinkingConfig.includeThoughts = %s is not a boolean", it.Raw)
				}
				return nil
			},
			[]string{`{"generationConfig":{"thinkingConfig":{"thinkingBudget":1024,"includeThoughts":true}}}`, `{"generationConfig":{"thinkingConfig":{"thinkingBudget":-1}}}`},
			[]string{`{"generationConfig":{"thinkingConfig":{"thinkingBudget":"high"}}}`, `{"generationConfig":{"thinkingConfig":{"thinkingBudget":1024.5}}}`, `{"generationConfig":{"thinkingConfig":{"includeThoughts":"yes"}}}`}),

		googleGCRule("google.generate_content.thinking_budget_and_level",
			googleThinkingGuide,
			"In Gemini 4 models (`gemini-4-carbon` and `gemini-4-argon`), `thinkingBudget` (`thinking_budget`) is deprecated. If passed alone, it maps to the nearest `thinkingLevel` (`thinking_level`) and returns a warning; sending `thinkingBudget` and `thinkingLevel` together returns a `400` error.",
			googleGCOnly,
			func(root gjson.Result, req Request) error {
				if !strings.HasPrefix(googleModel(req, root), "gemini-4") {
					return nil
				}
				tc := googlePath(root, "generationConfig", "thinkingConfig")
				if googleSet(googleField(tc, "thinkingBudget")) && googleSet(googleField(tc, "thinkingLevel")) {
					return errors.New("generationConfig.thinkingConfig sets both thinkingBudget and thinkingLevel for a Gemini 4 model")
				}
				return nil
			},
			[]string{
				`{"model":"models/gemini-4-carbon","generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}}}`,
				`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH","thinkingBudget":1024}}}`,
			},
			[]string{`{"model":"models/gemini-4-carbon","generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH","thinkingBudget":1024}}}`}),

		googleGCRule("google.generate_content.system_instruction_shape",
			googleDiscoveryBoth+"#/schemas/GenerateContentRequest/properties/systemInstruction($ref Content,description)",
			"systemInstruction: $ref Content / Optional. Developer set [system instruction(s)](https://ai.google.dev/gemini-api/docs/system-instructions). Currently, text only.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				si := googleField(root, "systemInstruction")
				if !googleSet(si) {
					return nil
				}
				if !si.IsObject() || !googleField(si, "parts").IsArray() {
					return fmt.Errorf("systemInstruction must be a Content object with parts, got %s", si.Raw)
				}
				for i, p := range googleField(si, "parts").Array() {
					for _, f := range googleDataFields[1:] {
						if googleSet(googleField(p, f)) {
							return fmt.Errorf("systemInstruction.parts[%d] carries %s; system instructions are text only", i, f)
						}
					}
					if googleField(p, "text").Type != gjson.String {
						return fmt.Errorf("systemInstruction.parts[%d] has no text", i)
					}
				}
				return nil
			},
			[]string{
				`{"systemInstruction":{"parts":[{"text":"answer about teapots"}]}}`,
				`{"system_instruction":{"role":"user","parts":[{"text":"answer about teapots"},{"text":"be brief"}]}}`,
			},
			[]string{
				`{"systemInstruction":"answer about teapots"}`,
				`{"systemInstruction":{"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}}`,
				`{"systemInstruction":{"text":"answer about teapots"}}`,
			}),

		googleGCRule("google.generate_content.cache_control_mode",
			googleDiscoveryBoth+"#/schemas/RequestCacheControl/properties/mode;#/schemas/GenerateContentRequest/properties/cacheControl",
			"mode: MODE_UNSPECIFIED, OFF. Cannot be combined with cached_content unless mode is OFF.",
			googleGCOnly,
			func(root gjson.Result, _ Request) error {
				control := googleField(root, "cacheControl")
				if !googleSet(control) {
					return nil
				}
				if !control.IsObject() {
					return errors.New("cacheControl must be an object")
				}
				mode := googleField(control, "mode")
				if googleSet(googleField(root, "cachedContent")) && mode.String() != "OFF" {
					return errors.New("cacheControl.mode must be OFF with cachedContent")
				}
				return googleEnum("cacheControl.mode", mode, []string{"MODE_UNSPECIFIED", "OFF"})
			},
			[]string{`{"cache_control":{"mode":"OFF"}}`, `{"cacheControl":{}}`},
			[]string{`{"cacheControl":{"mode":"ON"}}`, `{"cache_control":{"mode":"MODE_UNSPECIFIED"},"cached_content":"cachedContents/report"}`}),

		googleGCRule("google.generate_content.image_response_mime_type",
			googleDiscoveryBoth+"#/schemas/ImageResponseFormat/properties/mimeType/enum",
			"mimeType: MIME_TYPE_UNSPECIFIED, IMAGE_JPEG; v1beta also accepts IMAGE_PNG.",
			googleGCOnly,
			func(root gjson.Result, req Request) error {
				mimes := []string{"MIME_TYPE_UNSPECIFIED", "IMAGE_JPEG"}
				if req.Endpoint == GeminiGenerateContent {
					mimes = append(mimes, "IMAGE_PNG")
				}
				return googleEnum("generationConfig.responseFormat.image.mimeType", googlePath(root, "generationConfig", "responseFormat", "image", "mimeType"), mimes)
			},
			[]string{`{"generation_config":{"response_format":{"image":{"mime_type":"IMAGE_JPEG"}}}}`},
			[]string{`{"generationConfig":{"responseFormat":{"image":{"mimeType":"image/png"}}}}`}),

		googleRule("google.generate_content.fields_v1beta",
			googleDiscoveryBeta+"#/schemas/{CountTokensRequest,GenerateContentRequest,Content,Part,Blob,FileData,FunctionCall,FunctionResponse,Tool,FunctionDeclaration,ToolConfig,FunctionCallingConfig,GenerationConfig,ThinkingConfig,SafetySetting,VideoMetadata}/properties",
			"请求里的字段都是 v1beta Discovery 文件里对应 schema 的 properties，包括 Part 的 audioMetadata、documentMetadata、imageMetadata、spreadsheetMetadata 和 videoMetadata。",
			googleGCBeta,
			func(req Request) error {
				return googleKnownFields(googleGCFieldsBeta, googleGCRootSchema(req.Endpoint), "", req.Body)
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"teapot","mediaResolution":{"level":"MEDIA_RESOLUTION_LOW"}},{"inline_data":{"mime_type":"image/png","data":"iVBORw0KGgo=","displayName":"lamp.png"}}]}],"cachedContent":"cachedContents/lamp","labels":{"team":"books"},"generationConfig":{"speechConfig":{"languageCode":"en-US"},"thinkingConfig":{"includeThoughts":true}},"tools":[{"computerUse":{"environment":"ENVIRONMENT_BROWSER"}},{"functionDeclarations":[{"name":"lookup_weather","parametersJsonSchema":{"type":"object","additionalProperties":false}}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"teapot","cacheControl":{"type":"ephemeral"}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"text":"teapot"}]}],"stream":true}`,
				`{"contents":[{"role":"user","parts":[{"text":"teapot"}]}],"generationConfig":{"maxTokens":64}}`,
				`{"contents":[{"role":"user","parts":[{"text":"teapot"}]}],"tools":[{"functionDeclarations":[{"name":"lookup_weather","strict":true}]}]}`,
			}),

		googleRule("google.generate_content.fields_v1",
			googleDiscoveryV1+"#/schemas/{CountTokensRequest,GenerateContentRequest,Content,Part,Blob,FileData,FunctionCall,FunctionResponse,Tool,FunctionDeclaration,ToolConfig,FunctionCallingConfig,GenerationConfig,ThinkingConfig,SafetySetting,VideoMetadata}/properties",
			"v1 Discovery 的 Tool 包含 computerUse，FunctionResponsePart 支持 fileData 和 inlineData。Part.imageMetadata、GenerateContentRequest.cachedContent 和 GenerationConfig.speechConfig 仅适用于 v1beta。",
			googleGCV1,
			func(req Request) error {
				return googleKnownFields(googleGCFieldsV1, googleGCRootSchema(req.Endpoint), "", req.Body)
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"teapot"}]}],"tools":[{"computerUse":{"environment":"ENVIRONMENT_BROWSER"}}],"cacheControl":{"mode":"OFF"}}`,
				`{"contents":[{"role":"user","parts":[{"text":"teapot"},{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}],"systemInstruction":{"parts":[{"text":"be brief"}]},"generationConfig":{"responseMimeType":"application/json","responseJsonSchema":{"type":"object"},"thinkingConfig":{"thinkingBudget":0}},"tools":[{"functionDeclarations":[{"name":"lookup_weather","parametersJsonSchema":{"type":"object"}}]}],"toolConfig":{"functionCallingConfig":{"mode":"AUTO"}}}`,
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"teapot"}]}],"cachedContent":"cachedContents/lamp"}`,
				`{"contents":[{"role":"user","parts":[{"text":"teapot"}]}],"labels":{"team":"books"}}`,
				`{"contents":[{"role":"user","parts":[{"text":"teapot"}]}],"generationConfig":{"speechConfig":{"languageCode":"en-US"}}}`,
				`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo=","displayName":"lamp.png"}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"AA=="},"imageMetadata":{"referenceType":"REFERENCE_TYPE_UNSPECIFIED"}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"lookup_weather","response":{"sky":"clear"},"willContinue":false}}]}]}`,
			}),

		googleGCRule("google.generate_content.safety_settings",
			googleDiscoveryBoth+"#/schemas/SafetySetting/properties/{category,threshold}",
			"category: Required. The category for this setting. enum HARM_CATEGORY_UNSPECIFIED ... HARM_CATEGORY_JAILBREAK / threshold: Required. Controls the probability threshold at which harm is blocked. enum HARM_BLOCK_THRESHOLD_UNSPECIFIED, BLOCK_LOW_AND_ABOVE, BLOCK_MEDIUM_AND_ABOVE, BLOCK_ONLY_HIGH, BLOCK_NONE, OFF",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				categories := []string{"HARM_CATEGORY_UNSPECIFIED", "HARM_CATEGORY_DEROGATORY", "HARM_CATEGORY_TOXICITY", "HARM_CATEGORY_VIOLENCE", "HARM_CATEGORY_SEXUAL", "HARM_CATEGORY_MEDICAL", "HARM_CATEGORY_DANGEROUS", "HARM_CATEGORY_HARASSMENT", "HARM_CATEGORY_HATE_SPEECH", "HARM_CATEGORY_SEXUALLY_EXPLICIT", "HARM_CATEGORY_DANGEROUS_CONTENT", "HARM_CATEGORY_CIVIC_INTEGRITY", "HARM_CATEGORY_JAILBREAK"}
				thresholds := []string{"HARM_BLOCK_THRESHOLD_UNSPECIFIED", "BLOCK_LOW_AND_ABOVE", "BLOCK_MEDIUM_AND_ABOVE", "BLOCK_ONLY_HIGH", "BLOCK_NONE", "OFF"}
				for i, s := range googleArray(googleField(root, "safetySettings")) {
					c, th := googleField(s, "category"), googleField(s, "threshold")
					if !googleSet(c) || !googleSet(th) {
						return fmt.Errorf("safetySettings[%d] needs category and threshold", i)
					}
					if err := googleEnum(fmt.Sprintf("safetySettings[%d].category", i), c, categories); err != nil {
						return err
					}
					if err := googleEnum(fmt.Sprintf("safetySettings[%d].threshold", i), th, thresholds); err != nil {
						return err
					}
				}
				return nil
			},
			[]string{`{"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}]}`},
			[]string{
				`{"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT"}]}`,
				`{"safetySettings":[{"category":"harassment","threshold":"BLOCK_ONLY_HIGH"}]}`,
				`{"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"block_only_high"}]}`,
			}),

		googleGCRule("google.generate_content.safety_settings_unique",
			googleDiscoveryBoth+"#/schemas/GenerateContentRequest/properties/safetySettings/description",
			"Optional. A list of unique `SafetySetting` instances for blocking unsafe content. ... There should not be more than one setting for each `SafetyCategory` type.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				var seen []string
				for i, s := range googleArray(googleField(root, "safetySettings")) {
					c := googleField(s, "category").String()
					if slices.Contains(seen, c) {
						return fmt.Errorf("safetySettings[%d] repeats category %s", i, c)
					}
					seen = append(seen, c)
				}
				return nil
			},
			[]string{`{"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"OFF"},{"category":"HARM_CATEGORY_HATE_SPEECH","threshold":"OFF"}]}`},
			[]string{`{"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"OFF"},{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_NONE"}]}`}),

		googleGCRule("google.generate_content.service_tier",
			googleDiscoveryBoth+"#/schemas/GenerateContentRequest/properties/serviceTier/enum",
			"serviceTier: enum unspecified, standard, flex, priority",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEnum("serviceTier", googleField(root, "serviceTier"), []string{"unspecified", "standard", "flex", "priority"})
			},
			[]string{`{"serviceTier":"flex"}`, `{"service_tier":"priority"}`, `{}`},
			[]string{`{"serviceTier":"auto"}`, `{"serviceTier":"FLEX"}`}),

		googleGCRule("google.generate_content.labels",
			googleDiscoveryBeta+"#/schemas/GenerateContentRequest/properties/labels/description",
			"Labels must follow standard unified Cloud label requirements: - Label keys must start with a letter. - Label keys and values can be no longer than 63 characters (Unicode codepoints) and can only contain lowercase letters, numeric characters, underscores, and dashes. - International characters are allowed.",
			googleGCBeta,
			func(root gjson.Result, _ Request) error { return googleLabels(googleField(root, "labels")) },
			[]string{`{"labels":{"safety_identifier":"user_session_123","team":"book-club"}}`},
			[]string{`{"labels":{"Team":"books"}}`, `{"labels":{"1team":"books"}}`, `{"labels":{"team":"Book Club"}}`,
				`{"labels":{"team":"a123456789012345678901234567890123456789012345678901234567890123"}}`}),

		googleGCRule("google.generate_content.cached_content_name",
			googleDiscoveryBeta+"#/schemas/GenerateContentRequest/properties/cachedContent/description",
			"Optional. The name of the content cached to use as context to serve the prediction. Format: `cachedContents/{cachedContent}`",
			googleGCBeta,
			func(root gjson.Result, _ Request) error {
				c := googleField(root, "cachedContent")
				if googleSet(c) && (c.Type != gjson.String || !strings.HasPrefix(c.Str, "cachedContents/") || len(c.Str) == len("cachedContents/")) {
					return fmt.Errorf("cachedContent = %s, want cachedContents/{cachedContent}", c.Raw)
				}
				return nil
			},
			[]string{`{"cachedContent":"cachedContents/lamp-manual-1"}`},
			[]string{`{"cachedContent":"lamp-manual-1"}`, `{"cachedContent":"cachedContents/"}`}),

		googleGCRule("google.generate_content.model_name",
			googleDiscoveryBoth+"#/schemas/GenerateContentRequest/properties/model/description 与 #/resources/models/methods/generateContent/parameters/model/pattern",
			"Required. The name of the `Model` to use for generating the completion. Format: `models/{model}`. / pattern: ^models/[^/]+$",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				m := googleField(root, "model")
				if googleSet(m) && (m.Type != gjson.String || !googleModelNamePattern.MatchString(m.Str)) {
					return fmt.Errorf("model = %s, want models/{model}", m.Raw)
				}
				return nil
			},
			[]string{`{"model":"models/gemini-2.5-pro"}`, `{}`},
			[]string{`{"model":"gemini-2.5-pro"}`, `{"model":"models/gemini-2.5-pro/extra"}`}),

		googleGCRule("google.generate_content.video_metadata",
			googleDiscoveryBoth+"#/schemas/Part/properties/videoMetadata/description 与 #/schemas/VideoMetadata/properties/fps/description",
			"Optional. Video metadata. The metadata should only be specified while the video data is presented in inline_data or file_data. / fps: Optional. The frame rate of the video sent to the model. ... The fps range is (0.0, 24.0].",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, false, func(path string, p gjson.Result) error {
					vm := googleField(p, "videoMetadata")
					if !googleSet(vm) {
						return nil
					}
					if !googleSet(googleField(p, "inlineData")) && !googleSet(googleField(p, "fileData")) {
						return fmt.Errorf("%s.videoMetadata is set without inlineData or fileData", path)
					}
					if fps := googleField(vm, "fps"); googleSet(fps) && (fps.Type != gjson.Number || fps.Num <= 0 || fps.Num > 24) {
						return fmt.Errorf("%s.videoMetadata.fps = %s is outside (0.0, 24.0]", path, fps.Raw)
					}
					return nil
				})
			},
			[]string{`{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://example.com/meadow.mp4","mimeType":"video/mp4"},"videoMetadata":{"fps":2,"startOffset":"10s"}}]}]}`},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"meadow","videoMetadata":{"fps":2}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://example.com/meadow.mp4","mimeType":"video/mp4"},"videoMetadata":{"fps":0}}]}]}`,
				`{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://example.com/meadow.mp4","mimeType":"video/mp4"},"videoMetadata":{"fps":30}}]}]}`,
			}),

		googleGCRule("google.generate_content.generation_config_enums",
			googleDiscoveryBoth+"#/schemas/GenerationConfig/properties/mediaResolution/enum 与 #/schemas/GenerationConfig/properties/responseModalities/items/enum",
			"mediaResolution: enum MEDIA_RESOLUTION_UNSPECIFIED, MEDIA_RESOLUTION_LOW, MEDIA_RESOLUTION_MEDIUM, MEDIA_RESOLUTION_HIGH / responseModalities items: enum MODALITY_UNSPECIFIED, TEXT, IMAGE, AUDIO",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				gc := googleField(root, "generationConfig")
				if err := googleEnum("generationConfig.mediaResolution", googleField(gc, "mediaResolution"),
					[]string{"MEDIA_RESOLUTION_UNSPECIFIED", "MEDIA_RESOLUTION_LOW", "MEDIA_RESOLUTION_MEDIUM", "MEDIA_RESOLUTION_HIGH"}); err != nil {
					return err
				}
				for i, m := range googleArray(googleField(gc, "responseModalities")) {
					if err := googleEnum(fmt.Sprintf("generationConfig.responseModalities[%d]", i), m, []string{"MODALITY_UNSPECIFIED", "TEXT", "IMAGE", "AUDIO"}); err != nil {
						return err
					}
				}
				return nil
			},
			[]string{`{"generationConfig":{"mediaResolution":"MEDIA_RESOLUTION_LOW","responseModalities":["TEXT","IMAGE"]}}`},
			[]string{`{"generationConfig":{"mediaResolution":"low"}}`, `{"generationConfig":{"responseModalities":["TEXT","VIDEO"]}}`, `{"generationConfig":{"responseModalities":["text"]}}`}),

		googleGCRule("google.generate_content.image_config_enums",
			googleDiscoveryBeta+"#/schemas/ImageConfig/properties/{background,task} 与 #/schemas/ImageResponseFormat/properties/{mimeType,delivery}",
			"ImageConfig.background: enum BACKGROUND_UNSPECIFIED, AUTO, TRANSPARENT, OPAQUE / ImageConfig.task: enum TASK_UNSPECIFIED, UPSCALE, SVG_LAYERING / ImageResponseFormat.mimeType: enum MIME_TYPE_UNSPECIFIED, IMAGE_JPEG, IMAGE_PNG / ImageResponseFormat.delivery: enum DELIVERY_UNSPECIFIED, INLINE, URI",
			googleGCBeta,
			func(root gjson.Result, _ Request) error {
				gc := googleField(root, "generationConfig")
				if ic := googleField(gc, "imageConfig"); ic.IsObject() {
					if err := googleEnum("generationConfig.imageConfig.background", googleField(ic, "background"),
						[]string{"BACKGROUND_UNSPECIFIED", "AUTO", "TRANSPARENT", "OPAQUE"}); err != nil {
						return err
					}
					if err := googleEnum("generationConfig.imageConfig.task", googleField(ic, "task"),
						[]string{"TASK_UNSPECIFIED", "UPSCALE", "SVG_LAYERING"}); err != nil {
						return err
					}
				}
				if imgFmt := googleField(googleField(gc, "responseFormat"), "image"); imgFmt.IsObject() {
					if err := googleEnum("generationConfig.responseFormat.image.mimeType", googleField(imgFmt, "mimeType"),
						[]string{"MIME_TYPE_UNSPECIFIED", "IMAGE_JPEG", "IMAGE_PNG"}); err != nil {
						return err
					}
					if err := googleEnum("generationConfig.responseFormat.image.delivery", googleField(imgFmt, "delivery"),
						[]string{"DELIVERY_UNSPECIFIED", "INLINE", "URI"}); err != nil {
						return err
					}
				}
				return nil
			},
			[]string{
				`{"generationConfig":{"imageConfig":{"background":"TRANSPARENT","task":"SVG_LAYERING"},"responseFormat":{"image":{"mimeType":"IMAGE_PNG","delivery":"INLINE"}}}}`,
				`{"generationConfig":{"imageConfig":{"task":"UPSCALE"}}}`,
			},
			[]string{
				`{"generationConfig":{"imageConfig":{"background":"transparent"}}}`,
				`{"generationConfig":{"imageConfig":{"task":"upscale"}}}`,
				`{"generationConfig":{"responseFormat":{"image":{"mimeType":"image/png"}}}}`,
				`{"generationConfig":{"responseFormat":{"image":{"delivery":"inline"}}}}`,
			}),

		googleGCRule("google.generate_content.image_metadata",
			googleDiscoveryBeta+"#/schemas/Part/properties/imageMetadata 与 #/schemas/ImageMetadata/properties/referenceType",
			"Part.imageMetadata.referenceType: enum REFERENCE_TYPE_UNSPECIFIED, BASE_IMAGE, MASK",
			googleGCBeta,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, false, func(path string, p gjson.Result) error {
					if im := googleField(p, "imageMetadata"); im.IsObject() {
						return googleEnum(path+".imageMetadata.referenceType", googleField(im, "referenceType"),
							[]string{"REFERENCE_TYPE_UNSPECIFIED", "BASE_IMAGE", "MASK"})
					}
					return nil
				})
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"aW1n"},"imageMetadata":{"referenceType":"BASE_IMAGE"}},{"inlineData":{"mimeType":"image/png","data":"bWFzaw=="},"imageMetadata":{"referenceType":"MASK"}}]}]}`,
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"aW1n"},"imageMetadata":{"referenceType":"base_image"}}]}]}`,
			}),

		googleGCRule("google.generate_content.code_execution_parts",
			googleDiscoveryBoth+"#/schemas/ExecutableCode/properties/{language,code} 与 #/schemas/CodeExecutionResult/properties/outcome",
			"ExecutableCode.language: Required. Programming language of the `code`. enum LANGUAGE_UNSPECIFIED, PYTHON / ExecutableCode.code: Required. The code to be executed. / CodeExecutionResult.outcome: Required. Outcome of the code execution. enum OUTCOME_UNSPECIFIED, OUTCOME_OK, OUTCOME_FAILED, OUTCOME_DEADLINE_EXCEEDED",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				return googleEachPart(root, false, func(path string, p gjson.Result) error {
					if ec := googleField(p, "executableCode"); googleSet(ec) {
						lang := googleField(ec, "language")
						if !googleSet(lang) || googleField(ec, "code").Type != gjson.String {
							return fmt.Errorf("%s.executableCode needs language and code", path)
						}
						if err := googleEnum(path+".executableCode.language", lang, []string{"LANGUAGE_UNSPECIFIED", "PYTHON"}); err != nil {
							return err
						}
					}
					if cr := googleField(p, "codeExecutionResult"); googleSet(cr) {
						outcome := googleField(cr, "outcome")
						if !googleSet(outcome) {
							return fmt.Errorf("%s.codeExecutionResult.outcome is required", path)
						}
						return googleEnum(path+".codeExecutionResult.outcome", outcome, []string{"OUTCOME_UNSPECIFIED", "OUTCOME_OK", "OUTCOME_FAILED", "OUTCOME_DEADLINE_EXCEEDED"})
					}
					return nil
				})
			},
			[]string{`{"contents":[{"role":"model","parts":[{"executableCode":{"language":"PYTHON","code":"print(2+2)"}},{"codeExecutionResult":{"outcome":"OUTCOME_OK","output":"4"}}]}]}`},
			[]string{
				`{"contents":[{"role":"model","parts":[{"executableCode":{"code":"print(2+2)"}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"executableCode":{"language":"python","code":"print(2+2)"}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"codeExecutionResult":{"output":"4"}}]}]}`,
			}),

		googleGCRule("google.generate_content.server_tool_type",
			googleDiscoveryBoth+"#/schemas/ToolCall/properties/toolType 与 #/schemas/ToolResponse/properties/toolType",
			"ToolCall.toolType and ToolResponse.toolType include MEDIA_PROCESSING.",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				types := []string{"TOOL_TYPE_UNSPECIFIED", "GOOGLE_SEARCH_WEB", "GOOGLE_SEARCH_IMAGE", "URL_CONTEXT", "GOOGLE_MAPS", "FILE_SEARCH", "MEDIA_PROCESSING"}
				return googleEachPart(root, false, func(path string, p gjson.Result) error {
					for _, f := range []string{"toolCall", "toolResponse"} {
						t := googleField(p, f)
						if !googleSet(t) {
							continue
						}
						tt := googleField(t, "toolType")
						if !googleSet(tt) {
							return fmt.Errorf("%s.%s.toolType is required", path, f)
						}
						if err := googleEnum(path+"."+f+".toolType", tt, types); err != nil {
							return err
						}
					}
					return nil
				})
			},
			[]string{`{"contents":[{"role":"model","parts":[{"toolCall":{"toolType":"GOOGLE_SEARCH_WEB","id":"srv_1","args":{"query":"teapot history"}}},{"toolResponse":{"toolType":"GOOGLE_SEARCH_WEB","id":"srv_1","response":{}}}]}]}`},
			[]string{
				`{"contents":[{"role":"model","parts":[{"toolCall":{"id":"srv_1","args":{}}}]}]}`,
				`{"contents":[{"role":"model","parts":[{"toolResponse":{"toolType":"web_search","id":"srv_1"}}]}]}`,
			}),

		googleGCRule("google.generate_content.google_search_time_range",
			googleDiscoveryBoth+"#/schemas/GoogleSearch/properties/timeRangeFilter/description",
			"Optional. Filter search results to a specific time range. If customers set a start time, they must set an end time (and vice versa).",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				for i, t := range googleArray(googleField(root, "tools")) {
					tr := googlePath(t, "googleSearch", "timeRangeFilter")
					if googleSet(tr) && googleSet(googleField(tr, "startTime")) != googleSet(googleField(tr, "endTime")) {
						return fmt.Errorf("tools[%d].googleSearch.timeRangeFilter needs both startTime and endTime", i)
					}
				}
				return nil
			},
			[]string{`{"tools":[{"googleSearch":{"timeRangeFilter":{"startTime":"2026-01-01T00:00:00Z","endTime":"2026-02-01T00:00:00Z"}}}]}`, `{"tools":[{"googleSearch":{}}]}`},
			[]string{`{"tools":[{"googleSearch":{"timeRangeFilter":{"startTime":"2026-01-01T00:00:00Z"}}}]}`}),

		googleGCRule("google.generate_content.retrieval_lat_lng",
			googleDiscoveryBoth+"#/schemas/LatLng/properties/{latitude,longitude}/description",
			"latitude: The latitude in degrees. It must be in the range [-90.0, +90.0]. / longitude: The longitude in degrees. It must be in the range [-180.0, +180.0].",
			googleGCAll,
			func(root gjson.Result, _ Request) error {
				ll := googlePath(root, "toolConfig", "retrievalConfig", "latLng")
				if lat := googleField(ll, "latitude"); googleSet(lat) && (lat.Type != gjson.Number || lat.Num < -90 || lat.Num > 90) {
					return fmt.Errorf("toolConfig.retrievalConfig.latLng.latitude = %s is outside [-90, 90]", lat.Raw)
				}
				if lng := googleField(ll, "longitude"); googleSet(lng) && (lng.Type != gjson.Number || lng.Num < -180 || lng.Num > 180) {
					return fmt.Errorf("toolConfig.retrievalConfig.latLng.longitude = %s is outside [-180, 180]", lng.Raw)
				}
				return nil
			},
			[]string{`{"toolConfig":{"retrievalConfig":{"latLng":{"latitude":35.01,"longitude":135.77}}}}`},
			[]string{`{"toolConfig":{"retrievalConfig":{"latLng":{"latitude":135.77,"longitude":35.01}}}}`, `{"toolConfig":{"retrievalConfig":{"latLng":{"latitude":35.01,"longitude":181}}}}`}),

		googleGCRule("google.generate_content.speech_config_voice_exclusive",
			googleDiscoveryBeta+"#/schemas/SpeechConfig/properties/multiSpeakerVoiceConfig/description",
			"Optional. The configuration for the multi-speaker setup. It is mutually exclusive with the voice_config field.",
			googleGCBeta,
			func(root gjson.Result, _ Request) error {
				sc := googlePath(root, "generationConfig", "speechConfig")
				if googleSet(googleField(sc, "voiceConfig")) && googleSet(googleField(sc, "multiSpeakerVoiceConfig")) {
					return errors.New("generationConfig.speechConfig sets both voiceConfig and multiSpeakerVoiceConfig")
				}
				return nil
			},
			[]string{`{"generationConfig":{"speechConfig":{"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Kore"}}}}}`},
			[]string{`{"generationConfig":{"speechConfig":{"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Kore"}},"multiSpeakerVoiceConfig":{"speakerVoiceConfigs":[]}}}}`}),
	}
}

func googleFunctionResponseIDs(root gjson.Result, _ Request) error {
	contents := googleContents(root)
	var seen []string
	var answered []string
	for i, c := range contents {
		parts := googleArray(googleField(c, "parts"))
		for j, p := range parts {
			if id := googlePath(p, "functionResponse", "id"); id.Type == gjson.String && id.Str != "" {
				if !slices.Contains(seen, id.Str) {
					return fmt.Errorf("contents[%d].parts[%d].functionResponse.id = %q matches no earlier functionCall.id", i, j, id.Str)
				}
				if slices.Contains(answered, id.Str) {
					return fmt.Errorf("contents[%d].parts[%d].functionResponse.id = %q duplicates an earlier functionResponse.id", i, j, id.Str)
				}
				answered = append(answered, id.Str)
			}
		}
		var want []string
		for j, p := range parts {
			if id := googlePath(p, "functionCall", "id").String(); id != "" {
				if slices.Contains(seen, id) || slices.Contains(want, id) {
					return fmt.Errorf("contents[%d].parts[%d].functionCall.id = %q duplicates an earlier functionCall.id", i, j, id)
				}
				want = append(want, id)
			}
		}
		seen = append(seen, want...)
		if len(want) == 0 || i+1 >= len(contents) {
			continue
		}
		var got []string
		responses := false
		for _, p := range googleArray(googleField(contents[i+1], "parts")) {
			if fr := googleField(p, "functionResponse"); googleSet(fr) {
				responses = true
				got = append(got, googleField(fr, "id").String())
			}
		}
		if !responses {
			continue
		}
		for _, id := range want {
			if !slices.Contains(got, id) {
				return fmt.Errorf("contents[%d] answers functionCall id %q without a functionResponse carrying that id", i+1, id)
			}
		}
	}
	return nil
}

var (
	googleDocGemini1Pattern  = regexp.MustCompile(`(?i)^gemini-1(?:[.-]|$)`)
	googleDocGemini2Pattern  = regexp.MustCompile(`(?i)^gemini-2(?:[.-]|$)`)
	googleDocGeminiProLegacy = regexp.MustCompile(`(?i)^gemini-pro(?:-vision)?$`)
	googleDocRoboticsLegacy  = regexp.MustCompile(`(?i)^gemini-robotics-er-1\.5(?:[.-]|$)`)
)

func googleModelUsesGemini3Signatures(model string) bool {
	lower := strings.ToLower(model)
	if idx := strings.LastIndex(lower, "/"); idx >= 0 {
		lower = lower[idx+1:]
	}
	if !strings.HasPrefix(lower, "gemini-") {
		return false
	}
	return !googleDocGemini1Pattern.MatchString(lower) &&
		!googleDocGemini2Pattern.MatchString(lower) &&
		!googleDocGeminiProLegacy.MatchString(lower) &&
		!googleDocRoboticsLegacy.MatchString(lower)
}

func googleCurrentTurnSignatures(root gjson.Result, req Request) error {
	model := googleModel(req, root)
	if !googleModelUsesGemini3Signatures(model) {
		return nil
	}
	contents := googleContents(root)
	if contents == nil {
		return nil
	}
	start := -1
	for i := len(contents) - 1; i >= 0 && start < 0; i-- {
		if r := googleField(contents[i], "role").String(); r != "" && r != "user" {
			continue
		}
		for _, p := range googleArray(googleField(contents[i], "parts")) {
			if !googleSet(googleField(p, "functionResponse")) {
				start = i
				break
			}
		}
	}
	for i := start + 1; i < len(contents); i++ {
		if googleField(contents[i], "role").String() != "model" {
			continue
		}
		for j, p := range googleArray(googleField(contents[i], "parts")) {
			if !googleSet(googleField(p, "functionCall")) {
				continue
			}
			if googleField(p, "thoughtSignature").String() == "" {
				return fmt.Errorf("contents[%d].parts[%d] is the first functionCall of a step in the current turn and has no thoughtSignature (model %s)", i, j, model)
			}
			break
		}
	}
	return nil
}

func googleCountTokensRules() []Rule {
	return []Rule{
		googleRule("google.count_tokens.contents_exclusive",
			googleDiscoveryBoth+"#/schemas/CountTokensRequest/properties/generateContentRequest/description",
			"`Model`s/`Content`s and `generate_content_request`s are mutually exclusive. You can either send `Model` + `Content`s or a `generate_content_request`, but never both.",
			googleCountOnly,
			func(req Request) error {
				if googleSet(googleField(req.Body, "contents")) && googleSet(googleField(req.Body, "generateContentRequest")) {
					return errors.New("contents and generateContentRequest are both set")
				}
				return nil
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"count the teapots"}]}]}`,
				`{"generateContentRequest":{"model":"models/gemini-2.5-pro","contents":[{"role":"user","parts":[{"text":"count the teapots"}]}]}}`,
			},
			[]string{
				`{"contents":[{"role":"user","parts":[{"text":"count the teapots"}]}],"generateContentRequest":{"model":"models/gemini-2.5-pro","contents":[{"role":"user","parts":[{"text":"count the teapots"}]}]}}`,
				`{"contents":[{"role":"user","parts":[{"text":"count the teapots"}]}],"generate_content_request":{"model":"models/gemini-2.5-pro","contents":[]}}`,
			}),

		googleRule("google.count_tokens.generate_content_request_model",
			googleDiscoveryBoth+"#/schemas/GenerateContentRequest/properties/model/description",
			"Required. The name of the `Model` to use for generating the completion. Format: `models/{model}`.",
			googleCountOnly,
			func(req Request) error {
				g := googleField(req.Body, "generateContentRequest")
				if !googleSet(g) {
					return nil
				}
				if m := googleField(g, "model"); m.Type != gjson.String || !googleModelNamePattern.MatchString(m.Str) {
					return fmt.Errorf("generateContentRequest.model = %q, want models/{model}", m.String())
				}
				return nil
			},
			[]string{
				`{"generateContentRequest":{"model":"models/gemini-2.5-pro","contents":[{"role":"user","parts":[{"text":"count the teapots"}]}]}}`,
				`{"contents":[{"role":"user","parts":[{"text":"count the teapots"}]}]}`,
			},
			[]string{
				`{"generateContentRequest":{"contents":[{"role":"user","parts":[{"text":"count the teapots"}]}]}}`,
				`{"generateContentRequest":{"model":"gemini-2.5-pro","contents":[{"role":"user","parts":[{"text":"count the teapots"}]}]}}`,
			}),

		googleRule("google.count_tokens.generate_content_request_contents",
			googleDiscoveryBoth+"#/schemas/GenerateContentRequest/properties/contents/description",
			"Required. The content of the current conversation with the model.",
			googleCountOnly,
			func(req Request) error {
				g := googleField(req.Body, "generateContentRequest")
				if googleSet(g) && len(googleContents(g)) == 0 {
					return errors.New("generateContentRequest.contents is missing or empty")
				}
				return nil
			},
			[]string{`{"generateContentRequest":{"model":"models/gemini-2.5-pro","contents":[{"role":"user","parts":[{"text":"count the teapots"}]}]}}`},
			[]string{`{"generateContentRequest":{"model":"models/gemini-2.5-pro","systemInstruction":{"parts":[{"text":"be brief"}]}}}`}),
	}
}

func googleInteractionsRules() []Rule {
	modes := []string{"auto", "any", "none", "validated"}
	return []Rule{
		googleRule("google.interactions.required_fields",
			googleInteractionsBoth+"#/components/schemas/CreateModelInteractionParams/required 与 #/components/schemas/CreateAgentInteractionParams/required",
			"CreateModelInteractionParams.required: [input, model] / CreateAgentInteractionParams.required: [agent, input]",
			googleIxAll,
			func(req Request) error {
				if !googleSet(req.Body.Get("input")) {
					return errors.New("input is required")
				}
				if req.Body.Get("model").String() == "" && req.Body.Get("agent").String() == "" {
					return errors.New("model (or agent) is required")
				}
				return nil
			},
			[]string{`{"model":"gemini-2.5-flash","input":"describe the brass lamp"}`, `{"agent":"deep-research-preview","input":"history of teapots"}`},
			[]string{`{"model":"gemini-2.5-flash"}`, `{"input":"describe the brass lamp"}`}),

		googleRule("google.interactions.top_level_fields_v1beta",
			googleInteractionsBeta+"#/components/schemas/CreateModelInteractionParams/properties 与 #/components/schemas/CreateAgentInteractionParams/properties",
			"请求顶层字段是这两个 schema 的 properties;id、status、created、updated、environment_id 标 readOnly: true(Output only),不在请求里",
			googleIxBeta,
			func(req Request) error { return googleIxClosed("", req.Body, googleIxTopBeta) },
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","system_instruction":"be brief","stream":true,"store":false,"labels":{"team":"books"},"response_modalities":["text"]}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","id":"int_1"}`,
				`{"model":"gemini-2.5-flash","input":"teapot","temperature":0.4}`,
				`{"model":"gemini-2.5-flash","input":"teapot","contents":[]}`,
			}),

		googleRule("google.interactions.top_level_fields_v1",
			googleInteractionsV1+"#/components/schemas/CreateModelInteractionParams/properties 与 #/components/schemas/CreateAgentInteractionParams/properties",
			"请求顶层字段包括 continuation_token；id、status、created、updated 标 readOnly: true。response_modalities、response_mime_type、environment、webhook_config、labels 属于 v1beta。",
			googleIxV1,
			func(req Request) error { return googleIxClosed("", req.Body, googleIxTopV1) },
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","system_instruction":"be brief","stream":true,"store":false,"previous_interaction_id":"int_lamp_1"}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","labels":{"team":"books"}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","response_modalities":["text"]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","response_mime_type":"application/json"}`,
				`{"model":"gemini-2.5-flash","input":"teapot","status":"completed"}`,
			}),

		googleRule("google.interactions.generation_config_fields_v1beta",
			googleInteractionsBeta+"#/components/schemas/GenerationConfig/properties",
			"GenerationConfig.properties: temperature top_p seed stop_sequences tool_choice thinking_level thinking_summaries max_output_tokens image_config video_config transcription_config structured_speech_config(这个对象没有 additionalProperties: false,整个文件都没有:规则核对的是官方列出的成员,不是 schema 禁止的成员;官方 SDK python-genai 的 GenerationConfigParam 同样没有 top_k)",
			googleIxBeta,
			func(req Request) error {
				return googleIxClosed("generation_config", req.Body.Get("generation_config"), googleIxConfigBeta)
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"temperature":0.4,"top_p":0.9,"seed":7,"max_output_tokens":256,"thinking_level":"low"}}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"top_k":40}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"response_mime_type":"application/json"}}`,
			}),

		googleRule("google.interactions.generation_config_fields_v1",
			googleInteractionsV1+"#/components/schemas/GenerationConfig/properties",
			"GenerationConfig.properties: seed stop_sequences tool_choice thinking_level thinking_summaries max_output_tokens video_config(v1beta 才有的 temperature、top_p、image_config、transcription_config、structured_speech_config 不在其中)",
			googleIxV1,
			func(req Request) error {
				return googleIxClosed("generation_config", req.Body.Get("generation_config"), googleIxConfigV1)
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"seed":7,"max_output_tokens":256,"thinking_level":"low","stop_sequences":["END"]}}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"temperature":0.4}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"top_p":0.9}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"image_config":{"aspect_ratio":"1:1"}}}`,
			}),

		googleRule("google.interactions.generation_config_types",
			googleInteractionsBoth+"#/components/schemas/GenerationConfig/properties/{seed,max_output_tokens,stop_sequences,thinking_level,thinking_summaries}",
			"seed, max_output_tokens: int32 / stop_sequences: array of strings / thinking_level: minimal, low, medium, high (v1 also supports xhigh) / thinking_summaries: auto, none",
			googleIxAll,
			func(req Request) error {
				gc := req.Body.Get("generation_config")
				for _, f := range []string{"seed", "max_output_tokens"} {
					if v := gc.Get(f); googleSet(v) && !googleInt32(v) {
						return fmt.Errorf("generation_config.%s = %s is not an int32", f, v.Raw)
					}
				}
				if ss := gc.Get("stop_sequences"); googleSet(ss) {
					if !ss.IsArray() {
						return fmt.Errorf("generation_config.stop_sequences = %s is not an array", ss.Raw)
					}
					for i, s := range ss.Array() {
						if s.Type != gjson.String {
							return fmt.Errorf("generation_config.stop_sequences[%d] = %s is not a string", i, s.Raw)
						}
					}
				}
				levels := []string{"minimal", "low", "medium", "high"}
				if req.Endpoint == GeminiInteractionsV1 {
					levels = append(levels, "xhigh")
				}
				if err := googleEnum("generation_config.thinking_level", gc.Get("thinking_level"), levels); err != nil {
					return err
				}
				return googleEnum("generation_config.thinking_summaries", gc.Get("thinking_summaries"), []string{"auto", "none"})
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"seed":7,"max_output_tokens":256,"stop_sequences":["END"],"thinking_level":"minimal","thinking_summaries":"auto"}}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"seed":4294967296}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"max_output_tokens":"256"}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"stop_sequences":"END"}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"thinking_level":"HIGH"}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"thinking_level":"none"}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"thinking_summaries":"detailed"}}`,
			}),

		googleRule("google.interactions.tool_choice",
			googleInteractionsBoth+"#/components/schemas/GenerationConfig/properties/tool_choice 与 #/components/schemas/ToolChoiceConfig、#/components/schemas/AllowedTools",
			"tool_choice: oneOf [$ref ToolChoiceConfig, string enum auto, any, none, validated] / ToolChoiceConfig.properties: allowed_tools($ref AllowedTools) / AllowedTools.properties: mode(enum auto, any, none, validated), tools(array of string)",
			googleIxAll,
			func(req Request) error {
				tc := req.Body.Get("generation_config.tool_choice")
				switch {
				case !googleSet(tc):
					return nil
				case tc.Type == gjson.String:
					return googleEnum("generation_config.tool_choice", tc, modes)
				case !tc.IsObject():
					return fmt.Errorf("generation_config.tool_choice = %s is neither a mode nor a ToolChoiceConfig", tc.Raw)
				}
				if err := googleIxClosed("generation_config.tool_choice", tc, []string{"allowed_tools"}); err != nil {
					return err
				}
				at := tc.Get("allowed_tools")
				if err := googleIxClosed("generation_config.tool_choice.allowed_tools", at, []string{"mode", "tools"}); err != nil {
					return err
				}
				if err := googleEnum("generation_config.tool_choice.allowed_tools.mode", at.Get("mode"), modes); err != nil {
					return err
				}
				if tools := at.Get("tools"); googleSet(tools) {
					if !tools.IsArray() {
						return fmt.Errorf("generation_config.tool_choice.allowed_tools.tools = %s is not an array", tools.Raw)
					}
					for i, n := range tools.Array() {
						if n.Type != gjson.String {
							return fmt.Errorf("generation_config.tool_choice.allowed_tools.tools[%d] = %s is not a string", i, n.Raw)
						}
					}
				}
				return nil
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"tool_choice":"any"}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"tool_choice":{"allowed_tools":{"mode":"any","tools":["lookup_weather"]}}}}`,
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"tool_choice":"required"}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"tool_choice":{"type":"function","name":"lookup_weather"}}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"tool_choice":{"allowed_tools":{"mode":"ANY","tools":["lookup_weather"]}}}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","generation_config":{"tool_choice":{"allowed_tools":{"mode":"any","tools":"lookup_weather"}}}}`,
			}),

		googleRule("google.interactions.input_shape",
			googleInteractionsBoth+"#/components/schemas/InteractionsInput/oneOf、#/components/schemas/Step/oneOf 与 #/components/schemas/Content/oneOf",
			"InteractionsInput: oneOf [$ref Content, StepList(array of $ref Step), ContentList(array of $ref Content), string] / Step 各成员的 type: user_input, model_output, thought, function_call, function_result, code_execution_call, code_execution_result, url_context_call, url_context_result, google_search_call, google_search_result, mcp_server_tool_call, mcp_server_tool_result, file_search_call, file_search_result, google_maps_call, google_maps_result, processing_call, processing_result / Content 各成员的 type: text, image, audio, document, video",
			googleIxAll,
			func(req Request) error {
				input := req.Body.Get("input")
				switch {
				case !googleSet(input), input.Type == gjson.String:
					return nil
				case input.IsObject():
					if typ := input.Get("type").String(); !googleIxIsContent(typ) {
						return fmt.Errorf("input.type = %q is not a content type", typ)
					}
					return nil
				case !input.IsArray():
					return fmt.Errorf("input = %s is not a string, a content block or a list", input.Raw)
				}
				steps, blocks := 0, 0
				for i, it := range input.Array() {
					typ := it.Get("type").String()
					switch {
					case googleIxIsStep(typ):
						steps++
					case googleIxIsContent(typ):
						blocks++
					default:
						return fmt.Errorf("input[%d].type = %q is neither a step type nor a content type", i, typ)
					}
				}
				if steps > 0 && blocks > 0 {
					return errors.New("input mixes steps and content blocks in one list")
				}
				return nil
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":"describe the brass lamp"}`,
				`{"model":"gemini-2.5-flash","input":{"type":"text","text":"describe the brass lamp"}}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"text","text":"describe"},{"type":"image","data":"iVBORw0KGgo=","mime_type":"image/png"}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"text","text":"weather?"}]},{"type":"function_call","id":"call_lamp_1","name":"lookup_weather","arguments":{}},{"type":"function_result","call_id":"call_lamp_1","result":"clear"}]}`,
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"role":"user","content":"describe the brass lamp"}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"message","role":"user","content":[{"type":"text","text":"lamp"}]}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"text","text":"lamp"}]},{"type":"text","text":"and the teapot"}]}`,
				`{"model":"gemini-2.5-flash","input":{"type":"user_input","content":[{"type":"text","text":"lamp"}]}}`,
				`{"model":"gemini-2.5-flash","input":42}`,
			}),

		googleRule("google.interactions.step_required_fields",
			googleInteractionsBoth+"#/components/schemas/{FunctionCallStep,FunctionResultStep,CodeExecutionCallStep,CodeExecutionResultStep,UrlContextCallStep,UrlContextResultStep,GoogleSearchCallStep,GoogleSearchResultStep,GoogleMapsCallStep,GoogleMapsResultStep,FileSearchCallStep,FileSearchResultStep,McpServerToolCallStep,McpServerToolResultStep,ProcessingCallStep,ProcessingResultStep}/required",
			"FunctionCallStep.required: [arguments, id, name, type] / FunctionResultStep.required: [call_id, result, type] / CodeExecutionCallStep、UrlContextCallStep、GoogleSearchCallStep: [arguments, id, type] / CodeExecutionResultStep、UrlContextResultStep、GoogleSearchResultStep、GoogleMapsResultStep、McpServerToolResultStep: [call_id, result, type] / GoogleMapsCallStep、FileSearchCallStep、ProcessingCallStep: [id, type] / FileSearchResultStep、ProcessingResultStep: [call_id, type] / McpServerToolCallStep: [arguments, id, name, server_name, type]",
			googleIxAll,
			func(req Request) error {
				return googleIxSteps(req.Body, func(path string, step gjson.Result) error {
					for _, f := range googleIxStepRequired[step.Get("type").String()] {
						if !googleSet(step.Get(f)) {
							return fmt.Errorf("%s (%s) has no %s", path, step.Get("type").String(), f)
						}
					}
					return nil
				})
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"text","text":"weather?"}]},{"type":"thought","signature":"c2lnLXRlYXBvdA=="},{"type":"function_call","id":"call_lamp_1","name":"lookup_weather","arguments":{}},{"type":"function_result","call_id":"call_lamp_1","result":"clear"}]}`,
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"function_call","name":"lookup_weather","arguments":{}}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"function_call","id":"call_lamp_1","name":"lookup_weather"}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"function_result","result":"clear"}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"function_result","call_id":"call_lamp_1"}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"google_search_call","id":"gs_1"}]}`,
			}),

		googleRule("google.interactions.function_call_fields",
			googleInteractionsBoth+"#/components/schemas/FunctionCallStep/properties/{name,arguments,id}",
			"name: type string(Required. The name of the tool to call.)/ arguments: type object(Required. The arguments to pass to the function.)/ id: type string(Required. A unique ID for this specific tool call.)",
			googleIxAll,
			func(req Request) error {
				return googleIxSteps(req.Body, func(path string, step gjson.Result) error {
					if step.Get("type").String() != "function_call" {
						return nil
					}
					if a := step.Get("arguments"); googleSet(a) && !a.IsObject() {
						return fmt.Errorf("%s.arguments must be a JSON object, got %s", path, a.Raw)
					}
					for _, f := range []string{"id", "name"} {
						if v := step.Get(f); googleSet(v) && (v.Type != gjson.String || v.Str == "") {
							return fmt.Errorf("%s.%s = %s is not a non-empty string", path, f, v.Raw)
						}
					}
					return nil
				})
			},
			[]string{`{"model":"gemini-2.5-flash","input":[{"type":"function_call","id":"call_lamp_1","name":"lookup_weather","arguments":{"city":"Kyoto"}}]}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"function_call","id":"call_lamp_1","name":"lookup_weather","arguments":"{\"city\":\"Kyoto\"}"}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"function_call","id":"","name":"lookup_weather","arguments":{}}]}`,
			}),

		googleRule("google.interactions.function_result_shape",
			googleInteractionsBoth+"#/components/schemas/FunctionResultStep/properties/{result,call_id}",
			"result: string, object or content list (text/image in v1beta, all five content types in v1). call_id: required string matching the function call.",
			googleIxAll,
			func(req Request) error {
				return googleIxFunctionResults(req.Body, func(path string, fr gjson.Result) error {
					if id := fr.Get("call_id"); googleSet(id) && (id.Type != gjson.String || id.Str == "") {
						return fmt.Errorf("%s.call_id = %s is not a non-empty string", path, id.Raw)
					}
					r := fr.Get("result")
					switch {
					case !googleSet(r), r.Type == gjson.String, r.IsObject():
						return nil
					case !r.IsArray():
						return fmt.Errorf("%s.result = %s is not a string, an object or a content list", path, r.Raw)
					}
					for i, b := range r.Array() {
						typ := b.Get("type").String()
						if typ != "text" && typ != "image" && !(req.Endpoint == GeminiInteractionsV1 && googleIxIsContent(typ)) {
							return fmt.Errorf("%s.result[%d].type = %q is unsupported", path, i, typ)
						}
					}
					return nil
				})
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"function_result","call_id":"call_lamp_1","name":"lookup_weather","result":[{"type":"text","text":"clear"},{"type":"image","data":"iVBORw0KGgo=","mime_type":"image/png"}]}],"previous_interaction_id":"int_lamp_1"}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"function_result","call_id":"call_lamp_1","result":{"sky":"clear"}}],"previous_interaction_id":"int_lamp_1"}`,
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"function_result","call_id":"call_lamp_1","result":42}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"function_result","call_id":"call_lamp_1","result":[{"type":"archive","uri":"https://example.com/lamp.zip"}]}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"function_result","call_id":7,"result":"clear"}]}`,
			}),

		googleRule("google.interactions.function_result_call_id_matches",
			googleInteractionsBoth+"#/components/schemas/FunctionResultStep/properties/call_id/description",
			"Required. ID to match the ID from the function call block.(带 previous_interaction_id 时调用在上一个 interaction 里,不在 input 里核对)",
			googleIxAll,
			func(req Request) error {
				if req.Body.Get("previous_interaction_id").String() != "" {
					return nil
				}
				var ids []string
				for _, it := range googleArray(req.Body.Get("input")) {
					if it.Get("type").String() == "function_call" {
						ids = append(ids, it.Get("id").String())
					}
				}
				return googleIxFunctionResults(req.Body, func(path string, fr gjson.Result) error {
					if id := fr.Get("call_id").String(); id != "" && !slices.Contains(ids, id) {
						return fmt.Errorf("%s.call_id = %q matches no function_call id in input", path, id)
					}
					return nil
				})
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"function_call","id":"call_lamp_1","name":"lookup_weather","arguments":{}},{"type":"function_result","call_id":"call_lamp_1","result":"clear"}]}`,
				`{"model":"gemini-2.5-flash","previous_interaction_id":"int_lamp_1","input":[{"type":"function_result","call_id":"call_lamp_1","result":"clear"}]}`,
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"function_call","id":"call_lamp_1","name":"lookup_weather","arguments":{}},{"type":"function_result","call_id":"call_book_9","result":"clear"}]}`,
			}),

		googleRule("google.interactions.step_content_types",
			googleInteractionsBoth+"#/components/schemas/UserInputStep/properties/content、#/components/schemas/ModelOutputStep/properties/content、#/components/schemas/ThoughtStep/properties/summary 与 #/components/schemas/Content/oneOf;https://ai.google.dev/gemini-api/docs/function-calling(stateless 样例里 function_result 是 input 的顶层步骤)",
			"UserInputStep.content / ModelOutputStep.content / ThoughtStep.summary: type array, items $ref Content / Content: oneOf [AudioContent, DocumentContent, ImageContent, TextContent, VideoContent](function_result 是 Step 的成员 FunctionResultStep,不是 Content 的成员)",
			googleIxAll,
			func(req Request) error {
				return googleIxSteps(req.Body, func(path string, step gjson.Result) error {
					key := ""
					switch step.Get("type").String() {
					case "user_input", "model_output":
						key = "content"
					case "thought":
						key = "summary"
					default:
						return nil
					}
					list := step.Get(key)
					if googleSet(list) && !list.IsArray() {
						return fmt.Errorf("%s.%s = %s is not a content list", path, key, list.Raw)
					}
					for i, b := range googleArray(list) {
						if typ := b.Get("type").String(); !googleIxIsContent(typ) {
							return fmt.Errorf("%s.%s[%d].type = %q is not a content type", path, key, i, typ)
						}
					}
					return nil
				})
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"text","text":"weather?"},{"type":"image","data":"iVBORw0KGgo=","mime_type":"image/png"}]},{"type":"thought","summary":[{"type":"text","text":"checking the sky"}]},{"type":"model_output","content":[{"type":"text","text":"clear"}]}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"function_call","id":"call_lamp_1","name":"lookup_weather","arguments":{}},{"type":"function_result","call_id":"call_lamp_1","result":"clear"}]}`,
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"function_call","id":"call_lamp_1","name":"lookup_weather","arguments":{}},{"type":"user_input","content":[{"type":"function_result","call_id":"call_lamp_1","result":"clear"}]}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":"weather?"}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"model_output","content":[{"type":"function_call","id":"call_lamp_1","name":"lookup_weather","arguments":{}}]}]}`,
			}),

		googleRule("google.interactions.text_content_text",
			googleInteractionsBoth+"#/components/schemas/TextContent/required",
			"TextContent.required: [text, type](text: type string,Required. The text content.)",
			googleIxAll,
			func(req Request) error {
				return googleIxContents(req.Body, func(path string, b gjson.Result) error {
					if b.Get("type").String() == "text" && b.Get("text").Type != gjson.String {
						return fmt.Errorf("%s is a text block without text", path)
					}
					return nil
				})
			},
			[]string{`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"text","text":"weather?"}]}]}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"text"}]}]}`,
				`{"model":"gemini-2.5-flash","input":{"type":"text","content":"weather?"}}`,
			}),

		googleRule("google.interactions.content_mime_type_v1beta",
			googleInteractionsBeta+"#/components/schemas/{ImageContent,AudioContent,DocumentContent,VideoContent}/properties/mime_type/enum",
			"ImageContent.mime_type: enum image/png, image/jpeg, image/webp, image/heic, image/heif, image/gif, image/bmp, image/tiff / AudioContent.mime_type: enum audio/wav, audio/mp3, audio/aiff, audio/aac, audio/ogg, audio/flac, audio/mpeg, audio/m4a, audio/l16, audio/opus, audio/alaw, audio/mulaw, audio/webm / DocumentContent.mime_type: enum application/pdf, text/csv 与 Office / OpenDocument 的十种类型 / VideoContent.mime_type: enum video/mp4, video/mpeg, video/mpg, video/mov, video/avi, video/x-flv, video/webm, video/wmv, video/3gpp",
			googleIxBeta,
			func(req Request) error {
				return googleIxContentMIME(req.Body, googleIxDocMIMEBeta, googleIxVideoMIMEBeta)
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"image","data":"iVBORw0KGgo=","mime_type":"image/png"},{"type":"document","uri":"https://example.com/lamp.docx","mime_type":"application/vnd.openxmlformats-officedocument.wordprocessingml.document"}]}]}`,
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"image","data":"iVBORw0KGgo=","mime_type":"image/svg+xml"}]}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"document","data":"aGVsbG8=","mime_type":"text/plain"}]}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"video","uri":"https://example.com/meadow.jp2","mime_type":"video/jpeg2000"}]}]}`,
			}),

		googleRule("google.interactions.content_mime_type_v1",
			googleInteractionsV1+"#/components/schemas/{ImageContent,AudioContent,DocumentContent,VideoContent}/properties/mime_type/enum",
			"DocumentContent.mime_type accepts PDF, CSV, Office and OpenDocument MIME types. VideoContent.mime_type includes video/jpeg2000.",
			googleIxV1,
			func(req Request) error { return googleIxContentMIME(req.Body, googleIxDocMIMEV1, googleIxVideoMIMEV1) },
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"image","data":"iVBORw0KGgo=","mime_type":"image/png"},{"type":"document","uri":"https://example.com/lamp.pdf","mime_type":"application/pdf"}]}]}`,
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"document","uri":"https://example.com/lamp.zip","mime_type":"application/zip"}]}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"audio","data":"AAAA","mime_type":"audio/x-wav"}]}]}`,
			}),

		googleRule("google.interactions.bytes_base64",
			googleInteractionsBoth+"#/components/schemas/{ImageContent,AudioContent,DocumentContent,VideoContent}/properties/data 与 #/components/schemas/ThoughtStep/properties/signature",
			"data: type string, format byte / ThoughtStep.signature: type string, format byte(A signature hash for backend validation.)",
			googleIxAll,
			func(req Request) error {
				if err := googleIxContents(req.Body, func(path string, b gjson.Result) error {
					if d := b.Get("data"); b.Get("type").String() != "text" && googleSet(d) && (d.Type != gjson.String || !googleBase64(d.Str)) {
						return fmt.Errorf("%s.data is not base64", path)
					}
					return nil
				}); err != nil {
					return err
				}
				return googleIxSteps(req.Body, func(path string, step gjson.Result) error {
					if s := step.Get("signature"); step.Get("type").String() == "thought" && googleSet(s) && (s.Type != gjson.String || !googleBase64(s.Str)) {
						return fmt.Errorf("%s.signature is not base64", path)
					}
					return nil
				})
			},
			[]string{`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"image","data":"iVBORw0KGgo=","mime_type":"image/png"}]},{"type":"thought","signature":"c2lnLXRlYXBvdA=="}]}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"image","data":"data:image/png;base64,iVBORw0KGgo=","mime_type":"image/png"}]}]}`,
				`{"model":"gemini-2.5-flash","input":[{"type":"thought","signature":"not base64 at all!"}]}`,
			}),

		googleRule("google.interactions.media_resolution",
			googleInteractionsBoth+"#/components/schemas/MediaResolution/enum(ImageContent 与 VideoContent 的 properties/resolution)",
			"MediaResolution: enum low, medium, high, ultra_high",
			googleIxAll,
			func(req Request) error {
				return googleIxContents(req.Body, func(path string, b gjson.Result) error {
					if typ := b.Get("type").String(); typ != "image" && typ != "video" && !(typ == "document" && req.Endpoint == GeminiInteractionsV1) {
						return nil
					}
					return googleEnum(path+".resolution", b.Get("resolution"), []string{"low", "medium", "high", "ultra_high"})
				})
			},
			[]string{`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"image","data":"iVBORw0KGgo=","mime_type":"image/png","resolution":"high"}]}]}`},
			[]string{`{"model":"gemini-2.5-flash","input":[{"type":"user_input","content":[{"type":"image","data":"iVBORw0KGgo=","mime_type":"image/png","resolution":"MEDIA_RESOLUTION_HIGH"}]}]}`}),

		googleRule("google.interactions.tool_types_v1beta",
			googleInteractionsBeta+"#/components/schemas/Tool/oneOf",
			"Tool: oneOf [CodeExecution, ComputerUse, FileSearch, Function, GoogleMaps, GoogleSearch, McpServer, UrlContext](type: code_execution, computer_use, file_search, function, google_maps, google_search, mcp_server, url_context)",
			googleIxBeta,
			func(req Request) error {
				return googleIxToolTypes(req.Body, []string{"code_execution", "computer_use", "file_search", "function", "google_maps", "google_search", "mcp_server", "url_context"})
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"type":"function","name":"lookup_weather","parameters":{"type":"object"}},{"type":"computer_use","environment":"browser"},{"type":"google_search"}]}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"type":"web_search"}]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"functionDeclarations":[{"name":"lookup_weather"}]}]}`,
			}),

		googleRule("google.interactions.tool_types_v1",
			googleInteractionsV1+"#/components/schemas/Tool/oneOf",
			"Tool: oneOf [CodeExecution, ComputerUse, FileSearch, Function, GoogleMaps, GoogleSearch, McpServer, UrlContext]",
			googleIxV1,
			func(req Request) error {
				return googleIxToolTypes(req.Body, []string{"code_execution", "computer_use", "file_search", "function", "google_maps", "google_search", "mcp_server", "url_context"})
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"type":"function","name":"lookup_weather","parameters":{"type":"object"}},{"type":"url_context"}]}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"type":"unknown"}]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"type":"retrieval"}]}`,
			}),

		googleRule("google.interactions.tool_fields",
			googleInteractionsBoth+"#/components/schemas/{Function,GoogleSearch,CodeExecution,UrlContext,FileSearch,GoogleMaps,McpServer,ComputerUse}/properties 与 #/components/schemas/GoogleSearch/properties/search_types/items/enum",
			"Function.properties: type, name, description, parameters / GoogleSearch.properties: type, search_types(items enum web_search, image_search)/ CodeExecution、UrlContext: type / FileSearch: type, file_search_store_names, top_k, metadata_filter / GoogleMaps: type, enable_widget, latitude, longitude / McpServer: type, name, url, headers, allowed_tools / ComputerUse: type, environment, excluded_predefined_functions, enable_prompt_injection_detection, disabled_safety_policies",
			googleIxAll,
			func(req Request) error {
				for i, t := range googleArray(req.Body.Get("tools")) {
					fields, ok := googleIxToolFields[t.Get("type").String()]
					if t.Get("type").String() == "computer_use" && req.Endpoint != GeminiInteractionsV1 {
						fields += " excludedPredefinedFunctions"
					}
					if !ok {
						continue
					}
					path := fmt.Sprintf("tools[%d]", i)
					if err := googleIxClosed(path, t, strings.Fields(fields)); err != nil {
						return err
					}
					if t.Get("type").String() == "function" {
						if n := t.Get("name"); googleSet(n) && n.Type != gjson.String {
							return fmt.Errorf("%s.name = %s is not a string", path, n.Raw)
						}
					}
					for j, st := range googleArray(t.Get("search_types")) {
						if err := googleEnum(fmt.Sprintf("%s.search_types[%d]", path, j), st, []string{"web_search", "image_search"}); err != nil {
							return err
						}
					}
				}
				return nil
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"type":"function","name":"lookup_weather","description":"helper","parameters":{"type":"object","properties":{"city":{"type":"string"}}}},{"type":"google_search","search_types":["web_search"]}]}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"type":"function","name":"lookup_weather","strict":true}]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"type":"function","function":{"name":"lookup_weather"}}]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"type":"function","name":"lookup_weather","input_schema":{"type":"object"}}]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","tools":[{"type":"google_search","search_types":["news_search"]}]}`,
			}),

		googleRule("google.interactions.system_instruction_string",
			googleInteractionsBoth+"#/components/schemas/CreateModelInteractionParams/properties/system_instruction",
			"system_instruction: type string(System instruction for the interaction.)",
			googleIxAll,
			func(req Request) error {
				if si := req.Body.Get("system_instruction"); googleSet(si) && si.Type != gjson.String {
					return fmt.Errorf("system_instruction = %s is not a string", si.Raw)
				}
				return nil
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","system_instruction":"be brief"}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","system_instruction":{"parts":[{"text":"be brief"}]}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","system_instruction":[{"type":"text","text":"be brief"}]}`,
			}),

		googleRule("google.interactions.response_format",
			googleInteractionsBoth+"#/components/schemas/CreateModelInteractionParams/properties/response_format 与 #/components/schemas/TextResponseFormat/properties/{mime_type,schema}",
			"response_format: oneOf [$ref ResponseFormat, ResponseFormatList(array of $ref ResponseFormat)] / TextResponseFormat.mime_type: enum application/json, text/plain / TextResponseFormat.schema: type object,The JSON schema that the output should conform to. Only applicable when mime_type is application/json.",
			googleIxAll,
			func(req Request) error {
				rf := req.Body.Get("response_format")
				var entries []gjson.Result
				switch {
				case !googleSet(rf):
					return nil
				case rf.IsObject():
					entries = []gjson.Result{rf}
				case rf.IsArray():
					entries = rf.Array()
				default:
					return fmt.Errorf("response_format = %s is neither a format nor a list of formats", rf.Raw)
				}
				for i, e := range entries {
					if !e.IsObject() {
						return fmt.Errorf("response_format[%d] = %s is not an object", i, e.Raw)
					}
					if e.Get("type").String() != "text" {
						continue
					}
					if err := googleEnum(fmt.Sprintf("response_format[%d].mime_type", i), e.Get("mime_type"), []string{"application/json", "text/plain"}); err != nil {
						return err
					}
					s := e.Get("schema")
					if !googleSet(s) {
						continue
					}
					if !s.IsObject() {
						return fmt.Errorf("response_format[%d].schema = %s is not an object", i, s.Raw)
					}
					if e.Get("mime_type").String() != "application/json" {
						return fmt.Errorf("response_format[%d].schema is set with mime_type %q", i, e.Get("mime_type").String())
					}
				}
				return nil
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","response_format":[{"type":"text","mime_type":"application/json","schema":{"type":"object","properties":{"summary":{"type":"string"}}}}]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","response_format":{"type":"text","mime_type":"text/plain"}}`,
				`{"model":"gemini-2.5-flash","input":"teapot","response_format":[{"type":"audio"}]}`,
			},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","response_format":[{"type":"text","schema":{"type":"object"}}]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","response_format":[{"type":"text","mime_type":"text/plain","schema":{"type":"object"}}]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","response_format":[{"type":"text","mime_type":"application/xml"}]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","response_format":"json"}`,
			}),

		googleRule("google.interactions.service_tier",
			googleInteractionsBoth+"#/components/schemas/ServiceTier/enum",
			"ServiceTier: enum flex, standard, priority",
			googleIxAll,
			func(req Request) error {
				return googleEnum("service_tier", req.Body.Get("service_tier"), []string{"flex", "standard", "priority"})
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","service_tier":"flex"}`},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","service_tier":"auto"}`, `{"model":"gemini-2.5-flash","input":"teapot","service_tier":"default"}`}),

		googleRule("google.interactions.safety_settings",
			googleInteractionsBoth+"#/components/schemas/SafetySetting(required、properties/threshold/enum、properties/method/enum)与 #/components/schemas/HarmCategory/enum",
			"SafetySetting.required: [threshold, type] / type($ref HarmCategory): enum hate_speech, dangerous_content, harassment, sexually_explicit, jailbreak / threshold: enum block_low_and_above, block_medium_and_above, block_only_high, off / method: enum severity, probability",
			googleIxAll,
			func(req Request) error {
				for i, s := range googleArray(req.Body.Get("safety_settings")) {
					path := fmt.Sprintf("safety_settings[%d]", i)
					if !googleSet(s.Get("type")) || !googleSet(s.Get("threshold")) {
						return fmt.Errorf("%s needs type and threshold", path)
					}
					if err := googleEnum(path+".type", s.Get("type"), []string{"hate_speech", "dangerous_content", "harassment", "sexually_explicit", "jailbreak"}); err != nil {
						return err
					}
					if err := googleEnum(path+".threshold", s.Get("threshold"), []string{"block_low_and_above", "block_medium_and_above", "block_only_high", "off"}); err != nil {
						return err
					}
					if err := googleEnum(path+".method", s.Get("method"), []string{"severity", "probability"}); err != nil {
						return err
					}
				}
				return nil
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","safety_settings":[{"type":"harassment","threshold":"block_only_high","method":"severity"}]}`},
			[]string{
				`{"model":"gemini-2.5-flash","input":"teapot","safety_settings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}]}`,
				`{"model":"gemini-2.5-flash","input":"teapot","safety_settings":[{"type":"harassment","threshold":"block_none"}]}`,
			}),

		googleRule("google.interactions.boolean_flags",
			googleInteractionsBoth+"#/components/schemas/CreateModelInteractionParams/properties/{stream,store,background}",
			"stream, store, background: type boolean(Input only.)",
			googleIxAll,
			func(req Request) error {
				for _, f := range []string{"stream", "store", "background"} {
					if v := req.Body.Get(f); googleSet(v) && !v.IsBool() {
						return fmt.Errorf("%s = %s is not a boolean", f, v.Raw)
					}
				}
				return nil
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","stream":true,"store":false}`},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","stream":"true"}`, `{"model":"gemini-2.5-flash","input":"teapot","store":0}`}),

		googleRule("google.interactions.store_background",
			googleInteractionsDoc,
			"If you don't want this, you can set `store=false` in your request. ... However, note that `store=false` is incompatible with background execution and prevents using `previous_interaction_id` for subsequent turns.",
			googleIxAll,
			func(req Request) error {
				if store := req.Body.Get("store"); store.IsBool() && !store.Bool() && req.Body.Get("background").Bool() {
					return errors.New("store=false is set together with background=true")
				}
				return nil
			},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","store":false}`, `{"model":"gemini-2.5-flash","input":"teapot","background":true}`, `{"model":"gemini-2.5-flash","input":"teapot","store":true,"background":true}`},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","store":false,"background":true}`}),

		googleRule("google.interactions.labels",
			googleInteractionsBeta+"#/components/schemas/CreateModelInteractionParams/properties/labels/description",
			"Label keys and values can be no longer than 63 characters (Unicode codepoints) and can only contain lowercase letters, numeric characters, underscores, and dashes. International characters are allowed. Label values are optional. Label keys must start with a letter.",
			googleIxBeta,
			func(req Request) error { return googleLabels(req.Body.Get("labels")) },
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","labels":{"team":"book-club","note":""}}`},
			[]string{`{"model":"gemini-2.5-flash","input":"teapot","labels":{"Team":"books"}}`, `{"model":"gemini-2.5-flash","input":"teapot","labels":{"team":"Book Club"}}`}),
	}
}

func googleIxFunctionResults(body gjson.Result, fn func(path string, fr gjson.Result) error) error {
	for i, it := range googleArray(body.Get("input")) {
		switch it.Get("type").String() {
		case "function_result":
			if err := fn(fmt.Sprintf("input[%d]", i), it); err != nil {
				return err
			}
		case "user_input":
			for j, b := range googleArray(it.Get("content")) {
				if b.Get("type").String() == "function_result" {
					if err := fn(fmt.Sprintf("input[%d].content[%d]", i, j), b); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func googleIxToolTypes(body gjson.Result, types []string) error {
	tools := body.Get("tools")
	if googleSet(tools) && !tools.IsArray() {
		return fmt.Errorf("tools = %s is not an array", tools.Raw)
	}
	for i, t := range googleArray(tools) {
		if typ := t.Get("type"); typ.Type != gjson.String || !slices.Contains(types, typ.Str) {
			return fmt.Errorf("tools[%d].type = %q is not a tool type of this API version", i, typ.String())
		}
	}
	return nil
}
