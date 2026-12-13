package gemini

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestFunctionResponsePartsRoundTrip(t *testing.T) {
	body := `{"contents":[
		{"role":"model","parts":[{"functionCall":{"name":"shot","args":{}}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"shot","response":{"output":"done"},"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}}]}]}`
	req, err := NewAdapter().DecodeRequest([]byte(body), nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	var result *canonical.ToolResult
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.ToolResult != nil {
				result = block.ToolResult
			}
		}
	}
	if result == nil || result.Content != `{"output":"done"}` || len(result.Parts) != 2 {
		t.Fatalf("tool result=%+v", result)
	}
	if img := result.Parts[1].Image; img == nil || img.Data != "iVBORw0KGgo=" || img.MediaType != "image/png" {
		t.Fatalf("image part=%+v", result.Parts[1])
	}

	encoded, err := NewAdapter().EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var out struct {
		Contents []struct {
			Parts []struct {
				FunctionResponse *struct {
					Response map[string]any `json:"response"`
					Parts    []struct {
						InlineData *struct {
							MimeType string `json:"mimeType"`
							Data     string `json:"data"`
						} `json:"inlineData"`
					} `json:"parts"`
				} `json:"functionResponse"`
			} `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	fr := out.Contents[1].Parts[0].FunctionResponse
	if fr == nil || fr.Response["output"] != "done" || len(fr.Parts) != 1 || fr.Parts[0].InlineData == nil ||
		fr.Parts[0].InlineData.Data != "iVBORw0KGgo=" || fr.Parts[0].InlineData.MimeType != "image/png" {
		t.Fatalf("functionResponse=%s", encoded)
	}
}
