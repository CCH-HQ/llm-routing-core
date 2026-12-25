package openairesponses

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func collectToolResults(t *testing.T, req *canonical.Request) []canonical.ToolResult {
	t.Helper()
	var out []canonical.ToolResult
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeToolResult && block.ToolResult != nil {
				out = append(out, *block.ToolResult)
			}
		}
	}
	return out
}

func TestDecodeRequest_FunctionCallOutput_ArrayOutput(t *testing.T) {
	a := NewAdapter()

	body := []byte(`{
		"model": "gpt-5",
		"input": [
			{"role":"user","content":"Run the script"},
			{"type":"function_call","call_id":"call_xxx","name":"shell","arguments":"{\"command\":\"./run.sh\"}"},
			{"type":"function_call_output","call_id":"call_xxx","output":[{"type":"input_text","text":"Script completed\n"},{"type":"input_text","text":"exit code 0"}]}
		]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest 对数组形态 output 报错（应成功）: %v", err)
	}

	toolResults := collectToolResults(t, req)
	if len(toolResults) != 1 {
		t.Fatalf("toolResults 数 = %d，want 1；messages=%+v", len(toolResults), req.Messages)
	}
	if toolResults[0].ToolCallID != "call_xxx" {
		t.Fatalf("ToolCallID = %q，want call_xxx", toolResults[0].ToolCallID)
	}
	want := "Script completed\nexit code 0"
	if toolResults[0].Content != want {
		t.Fatalf("Content = %q，want %q（文本 part 直接串联）", toolResults[0].Content, want)
	}
}

func TestDecodeRequest_FunctionCallOutput_StringOutput_Regression(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model": "gpt-4o-mini",
		"input": [
			{"role":"user","content":"Run echo"},
			{"type":"function_call","call_id":"call_str","name":"shell","arguments":"{}"},
			{"type":"function_call_output","call_id":"call_str","output":"plain string output\n"}
		]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	toolResults := collectToolResults(t, req)
	if len(toolResults) != 1 {
		t.Fatalf("toolResults 数 = %d，want 1", len(toolResults))
	}
	if toolResults[0].Content != "plain string output\n" {
		t.Fatalf("Content = %q，want %q", toolResults[0].Content, "plain string output\n")
	}
}

func TestDecodeRequest_FunctionCallOutput_ArrayWithImagePart(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model": "gpt-4o",
		"input": [
			{"role":"user","content":"Take a screenshot"},
			{"type":"function_call","call_id":"call_img","name":"screenshot","arguments":"{}"},
			{"type":"function_call_output","call_id":"call_img","output":[{"type":"input_text","text":"screenshot taken: "},{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo="},{"type":"input_text","text":"done"}]}
		]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest 对含 input_image part 的数组 output 报错（应降级成功）: %v", err)
	}

	toolResults := collectToolResults(t, req)
	if len(toolResults) != 1 {
		t.Fatalf("toolResults 数 = %d，want 1", len(toolResults))
	}
	want := "screenshot taken: \ndone"
	if toolResults[0].Content != want {
		t.Fatalf("Content = %q，want %q（含媒体时文本 part 以换行拼接）", toolResults[0].Content, want)
	}
	parts := toolResults[0].Parts
	if len(parts) != 3 || parts[0].Text != "screenshot taken: " || parts[1].Type != canonical.ContentTypeImage || parts[2].Text != "done" {
		t.Fatalf("Parts = %+v，want [text image text]", parts)
	}
	if parts[1].Image == nil || parts[1].Image.URL != "data:image/png;base64,iVBORw0KGgo=" {
		t.Fatalf("image part = %+v", parts[1].Image)
	}
}

func TestDecodeRequest_FunctionCallOutput_EmptyArray(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model": "gpt-4o",
		"input": [
			{"role":"user","content":"Do nothing"},
			{"type":"function_call","call_id":"call_empty","name":"noop","arguments":"{}"},
			{"type":"function_call_output","call_id":"call_empty","output":[]}
		]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest 对空数组 output 报错（应成功）: %v", err)
	}

	toolResults := collectToolResults(t, req)
	if len(toolResults) != 1 {
		t.Fatalf("toolResults 数 = %d，want 1", len(toolResults))
	}
	if toolResults[0].ToolCallID != "call_empty" {
		t.Fatalf("ToolCallID = %q，want call_empty", toolResults[0].ToolCallID)
	}
	if toolResults[0].Content != "" {
		t.Fatalf("Content = %q，want 空串", toolResults[0].Content)
	}
}

func TestEncodeRequest_FunctionCallOutput_StringWireRegression(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{
				Role: canonical.RoleTool,
				Content: []canonical.ContentBlock{
					{
						Type: canonical.ContentTypeToolResult,
						ToolResult: &canonical.ToolResult{
							ToolCallID: "call_wire",
							Content:    "joined text output",
						},
					},
				},
			},
		},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v body=%s", err, encoded)
	}

	var found bool
	for _, item := range raw.Input {
		var probe struct {
			Type   string          `json:"type"`
			CallID string          `json:"call_id"`
			Output json.RawMessage `json:"output"`
		}
		if err := json.Unmarshal(item, &probe); err != nil {
			continue
		}
		if probe.Type != "function_call_output" {
			continue
		}
		found = true
		if probe.CallID != "call_wire" {
			t.Fatalf("call_id = %q，want call_wire；encoded=%s", probe.CallID, encoded)
		}

		var asString string
		if err := json.Unmarshal(probe.Output, &asString); err != nil {
			t.Fatalf("出站 output 不是 JSON string 形态: %v raw=%s", err, probe.Output)
		}
		if asString != "joined text output" {
			t.Fatalf("output = %q，want joined text output", asString)
		}
	}
	if !found {
		t.Fatalf("未找到 function_call_output item；encoded=%s", encoded)
	}
}

func TestDecodeEncode_FunctionCallOutput_ArrayRoundtrip(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model": "gpt-4o",
		"input": [
			{"type":"function_call","call_id":"call_rt","name":"shell","arguments":"{}"},
			{"type":"function_call_output","call_id":"call_rt","output":[{"type":"input_text","text":"part1 "},{"type":"input_text","text":"part2"}]}
		]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest（重编码数组形态 decode 结果）: %v", err)
	}

	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v body=%s", err, encoded)
	}
	var found bool
	for _, item := range raw.Input {
		var probe struct {
			Type   string `json:"type"`
			CallID string `json:"call_id"`
			Output string `json:"output"`
		}
		if err := json.Unmarshal(item, &probe); err != nil {
			continue
		}
		if probe.Type != "function_call_output" {
			continue
		}
		found = true
		if probe.Output != "part1 part2" {
			t.Fatalf("重编码 output = %q，want part1 part2", probe.Output)
		}
	}
	if !found {
		t.Fatalf("未找到 function_call_output item；encoded=%s", encoded)
	}
}

func TestFunctionCallOutputArrayNonTextPartsArePreserved(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"model":"gpt-mock-1","input":[
		{"type":"function_call","call_id":"c1","name":"screenshot","arguments":"{}"},
		{"type":"function_call_output","call_id":"c1","output":[
			{"type":"input_text","text":"took a shot"},
			{"type":"input_image","image_url":"data:image/png;base64,aW1n"},
			{"type":"input_file","filename":"report.pdf","file_id":"f_1"}
		]}
	]}`)
	req, err := a.DecodeRequest(body, nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	results := collectToolResults(t, req)
	if len(results) != 1 {
		t.Fatalf("toolResults 数 = %d，want 1", len(results))
	}
	result := results[0]
	if result.Content != "took a shot" {
		t.Fatalf("Content = %q，want took a shot", result.Content)
	}
	if len(result.Parts) != 3 || result.Parts[1].Type != canonical.ContentTypeImage || result.Parts[2].Type != canonical.ContentTypeDocument {
		t.Fatalf("Parts = %+v，want [text image document]", result.Parts)
	}
	if doc := result.Parts[2].Document; doc == nil || doc.Name != "report.pdf" || doc.FileID != "f_1" {
		t.Fatalf("document part = %+v", result.Parts[2].Document)
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var out struct {
		Input []struct {
			Type   string          `json:"type"`
			Output json.RawMessage `json:"output"`
		} `json:"input"`
	}
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, item := range out.Input {
		if item.Type != "function_call_output" {
			continue
		}
		var parts []map[string]string
		if err := json.Unmarshal(item.Output, &parts); err != nil {
			t.Fatalf("output 不是数组形态: %s", item.Output)
		}
		if len(parts) != 3 ||
			parts[0]["type"] != "input_text" || parts[0]["text"] != "took a shot" ||
			parts[1]["type"] != "input_image" || parts[1]["image_url"] != "data:image/png;base64,aW1n" ||
			parts[2]["type"] != "input_file" || parts[2]["file_id"] != "f_1" || parts[2]["filename"] != "report.pdf" {
			t.Fatalf("re-encoded output = %s", item.Output)
		}
		return
	}
	t.Fatalf("未找到 function_call_output: %s", encoded)
}

func TestFunctionCallOutput_InputAudioRoundtrip(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"model":"gpt-5","input":[
		{"type":"function_call","call_id":"c_audio","name":"record_clip","arguments":"{}"},
		{"type":"function_call_output","call_id":"c_audio","output":[
			{"type":"input_text","text":"recorded audio clip"},
			{"type":"input_audio","input_audio":{"data":"UklGRiQAAABXQVZF","format":"wav"}}
		]}
	]}`)
	req, err := a.DecodeRequest(body, nil)
	if err != nil {
		t.Fatalf("DecodeRequest input_audio in function_call_output: %v", err)
	}
	results := collectToolResults(t, req)
	if len(results) != 1 {
		t.Fatalf("toolResults count = %d, want 1", len(results))
	}
	parts := results[0].Parts
	if len(parts) != 2 || parts[0].Type != canonical.ContentTypeText || parts[1].Type != canonical.ContentTypeDocument {
		t.Fatalf("Parts = %+v, want [text document(audio)]", parts)
	}
	doc := parts[1].Document
	if doc == nil || doc.Data != "UklGRiQAAABXQVZF" || doc.MediaType != "audio/wav" {
		t.Fatalf("audio document = %+v, want data=UklGRiQAAABXQVZF media_type=audio/wav", doc)
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var out struct {
		Input []struct {
			Type   string          `json:"type"`
			Output json.RawMessage `json:"output"`
		} `json:"input"`
	}
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("unmarshal encoded: %v", err)
	}
	for _, item := range out.Input {
		if item.Type != "function_call_output" {
			continue
		}
		var outParts []struct {
			Type       string `json:"type"`
			Text       string `json:"text,omitempty"`
			InputAudio *struct {
				Data   string `json:"data"`
				Format string `json:"format"`
			} `json:"input_audio,omitempty"`
		}
		if err := json.Unmarshal(item.Output, &outParts); err != nil {
			t.Fatalf("output is not array: %s", item.Output)
		}
		if len(outParts) != 2 ||
			outParts[0].Type != "input_text" || outParts[0].Text != "recorded audio clip" ||
			outParts[1].Type != "input_audio" || outParts[1].InputAudio == nil ||
			outParts[1].InputAudio.Data != "UklGRiQAAABXQVZF" || outParts[1].InputAudio.Format != "wav" {
			t.Fatalf("re-encoded output = %s", item.Output)
		}
		return
	}
	t.Fatalf("missing function_call_output in %s", encoded)
}
