// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	gc "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var discoveryEndpoints = []string{docrules.GeminiGenerateContent, docrules.GeminiGenerateContentV1, docrules.GeminiGenerateContentVertex}

func discoveryCall(endpoint string) structure.Call {
	return structure.Call{Endpoint: endpoint, Model: "gemini-3-pro-preview", ClientCodec: "google_generate_content"}
}

// An empty expectation means that the member must be absent, including null.
func checkDiscoveryField(t *testing.T, obj gjson.Result, path, want string) {
	t.Helper()
	v := obj.Get(path)
	if want == "" && v.Exists() || want != "" && (!v.Exists() || v.String() != want) {
		t.Errorf("%s = %s, want %q in %s", path, v.Raw, want, obj.Raw)
	}
}

func TestDiscoveryGenerateRequest(t *testing.T) {
	const input = `{
		"cache_control":{"mode":"OFF"},
		"generation_config":{"image_config":{"task":"UPSCALE","background":"OPAQUE"},"speech_config":{"text_normalization":"DISABLED"},"audio_transcription_config":{"source_text":"sample"},"response_format":{"image":{"mime_type":"IMAGE_PNG"}},"thinking_config":{"thinking_level":"XHIGH"}},
		"tools":[{"computer_use":{"environment":"ENVIRONMENT_BROWSER","enable_prompt_injection_detection":false,"excluded_predefined_functions":["click_at"]}}],
		"contents":[{"role":"user","parts":[{"inline_data":{"mime_type":"video/mp4","data":"YQ==","display_name":"v.mp4"},"video_metadata":{"content_layers":["FRAMES"],"start_offset":"2s"},"media_processing":"STATIC"}, {"inline_data":{"mime_type":"image/png","data":"Yg=="},"image_metadata":{"reference_type":"MASK"}}, {"inline_data":{"mime_type":"audio/wav","data":"Yw=="},"audio_metadata":{"end_offset":"4s"},"audio_transcription":{"language_code":"fr","text":"bonjour"}}]},
		{"role":"model","parts":[{"function_call":{"id":"c1","name":"read","args":{"sheet_index":99}},"thought_signature":"c2ln"}]},
		{"role":"user","parts":[{"function_response":{"id":"c1","name":"read","response":{"content":"book","file_data":{"display_name":"caller"}},"parts":[{"file_data":{"mime_type":"text/csv","file_uri":"https://example.org/rows.csv","display_name":"rows.csv"},"spreadsheet_metadata":{"sheet_index":0,"visible_cells":"A1:B2","content_layers":["FORMULAS"]}},{"inline_data":{"mime_type":"application/pdf","data":"ZA==","display_name":"pages.pdf"},"document_metadata":{"start_page":1,"end_page":3,"content_layers":["PAGE_TEXT"]}}]}}]}]}`
	c := geminiCodec(t)
	req, _, err := c.DecodeRequest(discoveryCall(docrules.GeminiGenerateContent), &structure.Wire{Body: []byte(input)})
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range discoveryEndpoints {
		t.Run(endpoint, func(t *testing.T) {
			w, _, err := c.EncodeRequest(discoveryCall(endpoint), req)
			if err != nil {
				t.Fatal(err)
			}
			body := gjson.ParseBytes(w.Body)
			beta, vertex := endpoint == docrules.GeminiGenerateContent, gc.IsVertexEndpoint(endpoint)
			if gc.FitsEndpoint(endpoint, []byte(input)) != beta {
				t.Error("incorrect native fit for mixed beta features")
			}
			if !gc.FitsEndpoint(endpoint, w.Body) {
				t.Errorf("projected request does not fit: %s", w.Body)
			}
			for path, val := range map[string]string{
				"generationConfig.imageConfig.task":                    "UPSCALE",
				"generationConfig.imageConfig.background":              "OPAQUE",
				"generationConfig.speechConfig.textNormalization":      "DISABLED",
				"generationConfig.audioTranscriptionConfig.sourceText": "sample",
				"generationConfig.responseFormat.image.mimeType":       "IMAGE_PNG",
				"contents.0.parts.1.imageMetadata.referenceType":       "MASK",
				"contents.0.parts.2.audioTranscription.languageCode":   "fr",
			} {
				if !beta {
					val = ""
				}
				checkDiscoveryField(t, body, path, val)
			}
			const result = "contents.2.parts.0.functionResponse."
			for path, val := range map[string]string{
				"cacheControl.mode": "OFF",
				"contents.0.parts.0.videoMetadata.contentLayers.0":  "FRAMES",
				"contents.0.parts.2.audioMetadata.endOffset":        "4s",
				result + "parts.0.spreadsheetMetadata.sheetIndex":   "0",
				result + "parts.0.spreadsheetMetadata.visibleCells": "A1:B2",
				result + "parts.1.documentMetadata.contentLayers.0": "PAGE_TEXT",
			} {
				if vertex {
					val = ""
				}
				checkDiscoveryField(t, body, path, val)
			}
			name, level := "v.mp4", "XHIGH"
			if endpoint == docrules.GeminiGenerateContentV1 {
				name = ""
			}
			if vertex {
				level = "HIGH"
			}
			for path, val := range map[string]string{
				"contents.0.parts.0.inlineData.displayName":          name,
				"generationConfig.thinkingConfig.thinkingLevel":      level,
				"tools.0.computerUse.enablePromptInjectionDetection": "false",
				"tools.0.computerUse.excludedPredefinedFunctions.0":  "click_at",
				"contents.1.parts.0.functionCall.args.sheet_index":   "99",
				result + "response.file_data.display_name":           "caller",
				result + "parts.0.fileData.fileUri":                  "https://example.org/rows.csv",
				result + "parts.0.fileData.displayName":              "rows.csv",
				result + "parts.1.inlineData.displayName":            "pages.pdf",
				"contents.0.parts.0.videoMetadata.startOffset":       "2s",
				"contents.0.parts.0.mediaProcessing":                 "STATIC",
			} {
				checkDiscoveryField(t, body, path, val)
			}
		})
	}
}

func TestDiscoveryGenerateVersionBoundaries(t *testing.T) {
	c := geminiCodec(t)
	for _, tc := range []struct {
		name, member, path   string
		beta, stable, vertex string
	}{
		{"image PNG", `"generation_config":{"response_format":{"image":{"mime_type":"IMAGE_PNG"}}}`, "generationConfig.responseFormat.image.mimeType", "IMAGE_PNG", "", ""},
		{"image JPEG", `"generation_config":{"response_format":{"image":{"mime_type":"IMAGE_JPEG"}}}`, "generationConfig.responseFormat.image.mimeType", "IMAGE_JPEG", "IMAGE_JPEG", "IMAGE_JPEG"},
		{"cache off", `"cache_control":{"mode":"OFF"}`, "cacheControl.mode", "OFF", "OFF", ""},
		{"thinking xhigh", `"generation_config":{"thinking_config":{"thinking_level":"XHIGH"}}`, "generationConfig.thinkingConfig.thinkingLevel", "XHIGH", "XHIGH", "HIGH"},
		{"thinking high", `"generation_config":{"thinking_config":{"thinking_level":"HIGH"}}`, "generationConfig.thinkingConfig.thinkingLevel", "HIGH", "HIGH", "HIGH"},
		{"image background", `"generation_config":{"image_config":{"background":"TRANSPARENT"}}`, "generationConfig.imageConfig.background", "TRANSPARENT", "", ""},
		{"image task", `"generation_config":{"image_config":{"task":"SVG_LAYERING"}}`, "generationConfig.imageConfig.task", "SVG_LAYERING", "", ""},
		{"speech normalization", `"generation_config":{"speech_config":{"text_normalization":"AUTO"}}`, "generationConfig.speechConfig.textNormalization", "AUTO", "", ""},
		{"transcription source", `"generation_config":{"audio_transcription_config":{"source_text":"q"}}`, "generationConfig.audioTranscriptionConfig.sourceText", "q", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := []byte(`{"contents":[{"role":"user","parts":[{"text":"test"}]}],` + tc.member + `}`)
			req, _, err := c.DecodeRequest(discoveryCall(docrules.GeminiGenerateContent), &structure.Wire{Body: input})
			if err != nil {
				t.Fatal(err)
			}
			for i, endpoint := range discoveryEndpoints {
				want := []string{tc.beta, tc.stable, tc.vertex}[i]
				if gc.FitsEndpoint(endpoint, input) != (want == tc.beta) {
					t.Errorf("FitsEndpoint(%s) disagrees with %s projection", endpoint, tc.path)
				}
				wire, _, err := c.EncodeRequest(discoveryCall(endpoint), req)
				if err != nil {
					t.Fatal(err)
				}
				checkDiscoveryField(t, gjson.ParseBytes(wire.Body), tc.path, want)
			}
		})
	}
}

const discoveryResponse = `{"candidates":[{"index":0,"content":{"role":"model","parts":[
	{"fileData":{"fileUri":"https://example.org/pages.pdf","mimeType":"application/pdf","displayName":"pages.pdf"},"documentMetadata":{"startPage":2,"endPage":4},"thoughtSignature":"c2ln"},
	{"inlineData":{"data":"YQ==","mimeType":"image/png"},"imageMetadata":{"referenceType":"BASE_IMAGE"}},
	{"functionResponse":{"name":"read","id":"r","response":{"my_field":3},"parts":[{"inlineData":{"data":"Yg==","mimeType":"audio/wav","displayName":"sound.wav"},"audioMetadata":{"startOffset":"1s"}}]}},
	{"toolCall":{"id":"m","toolType":"MEDIA_PROCESSING","args":{"my_arg":1}}},
	{"toolResponse":{"id":"m","toolType":"MEDIA_PROCESSING","response":{"my_result":2}}}]},
	"groundingAttributions":[{"content":{"parts":[{"inlineData":{"data":"YQ==","mimeType":"image/png"},"imageMetadata":{"referenceType":"MASK"}},{"fileData":{"fileUri":"https://example.org/doc.pdf","mimeType":"application/pdf"},"documentMetadata":{"startPage":3}}]}}],"finishReason":"STOP"}]}`

func checkDiscoveryResponse(t *testing.T, endpoint string, parts []gjson.Result, attrs gjson.Result) {
	t.Helper()
	vertex, beta := gc.IsVertexEndpoint(endpoint), endpoint == docrules.GeminiGenerateContent
	wantParts := 5
	if vertex {
		wantParts = 3
	}
	if len(parts) != wantParts {
		t.Fatalf("got %d parts, want %d: %v", len(parts), wantParts, parts)
	}
	page, offset, img, name := "2", "1s", "BASE_IMAGE", "pages.pdf"
	if vertex {
		page, offset = "", ""
	}
	if !beta {
		img = ""
	}
	if !beta && !vertex {
		name = ""
	}
	checkDiscoveryField(t, parts[0], "fileData.displayName", name)
	checkDiscoveryField(t, parts[0], "fileData.fileUri", "https://example.org/pages.pdf")
	checkDiscoveryField(t, parts[0], "thoughtSignature", "c2ln")
	checkDiscoveryField(t, parts[0], "documentMetadata.startPage", page)
	checkDiscoveryField(t, parts[1], "imageMetadata.referenceType", img)
	checkDiscoveryField(t, parts[2], "functionResponse.parts.0.inlineData.displayName", "sound.wav")
	checkDiscoveryField(t, parts[2], "functionResponse.parts.0.audioMetadata.startOffset", offset)
	checkDiscoveryField(t, parts[2], "functionResponse.response.my_field", "3")
	if vertex {
		if attrs.Exists() {
			t.Errorf("unexpected groundingAttributions: %s", attrs.Raw)
		}
		return
	}
	checkDiscoveryField(t, parts[3], "toolCall.toolType", "MEDIA_PROCESSING")
	checkDiscoveryField(t, parts[3], "toolCall.args.my_arg", "1")
	checkDiscoveryField(t, parts[4], "toolResponse.response.my_result", "2")
	checkDiscoveryField(t, attrs, "0.content.parts.1.documentMetadata.startPage", "3")
	mask := ""
	if beta {
		mask = "MASK"
	}
	checkDiscoveryField(t, attrs, "0.content.parts.0.imageMetadata.referenceType", mask)
}

func TestDiscoveryGenerateResponse(t *testing.T) {
	c := geminiCodec(t)
	// A trailing signature belongs to the previous file. Its media settings must survive the merge.
	input := strings.Replace(discoveryResponse, `,"thoughtSignature":"c2ln"}`, `},{"text":"","thoughtSignature":"c2ln"}`, 1)
	resp, _, err := c.DecodeResponse(discoveryCall(docrules.GeminiGenerateContent), &structure.Wire{Body: []byte(input)})
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range discoveryEndpoints {
		t.Run(endpoint, func(t *testing.T) {
			w, _, err := c.EncodeResponse(discoveryCall(endpoint), resp)
			if err != nil {
				t.Fatal(err)
			}
			cand := gjson.GetBytes(w.Body, "candidates.0")
			checkDiscoveryResponse(t, endpoint, cand.Get("content.parts").Array(), cand.Get("groundingAttributions"))
		})
	}
}

func TestDiscoveryGenerateStream(t *testing.T) {
	c := geminiCodec(t)
	in := discoveryCall(docrules.GeminiGenerateContent)
	in.Streaming = true
	d, err := c.NewStreamDecoder(in)
	if err != nil {
		t.Fatal(err)
	}
	var events []*composite.StreamEvent
	candidate := gjson.Get(discoveryResponse, "candidates.0")
	for i, part := range candidate.Get("content.parts").Array() {
		chunk := map[string]any{"content": map[string]any{"role": "model", "parts": []json.RawMessage{json.RawMessage(part.Raw)}}}
		if i == 0 {
			chunk["groundingAttributions"] = json.RawMessage(candidate.Get("groundingAttributions").Raw)
		}
		frame, err := json.Marshal(map[string]any{"candidates": []any{chunk}})
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := d.Decode(structure.Frame{Data: frame})
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, decoded...)
	}
	finished, err := d.Decode(structure.Frame{Data: []byte(`{"candidates":[{"finishReason":"STOP"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	events = append(events, finished...)
	tail, err := d.Close()
	if err != nil {
		t.Fatal(err)
	}
	events = append(events, tail...)
	for _, endpoint := range discoveryEndpoints {
		t.Run(endpoint, func(t *testing.T) {
			out := discoveryCall(endpoint)
			out.Streaming = true
			e, err := c.NewStreamEncoder(out)
			if err != nil {
				t.Fatal(err)
			}
			var parts []gjson.Result
			var attrs gjson.Result
			finishes := 0
			for _, ev := range events {
				frames, err := e.Encode(ev)
				if err != nil {
					t.Fatal(err)
				}
				for _, frame := range frames {
					cand := gjson.GetBytes(frame.Data, "candidates.0")
					if cand.Get("finishReason").Exists() {
						finishes++
						checkDiscoveryField(t, cand, "finishReason", "STOP")
						checkDiscoveryField(t, cand, "content.parts.0", `{"text":""}`)
					} else {
						parts = append(parts, cand.Get("content.parts").Array()...)
					}
					if a := cand.Get("groundingAttributions"); a.Exists() {
						attrs = a
					}
				}
			}
			if finishes != 1 {
				t.Fatalf("got %d finish frames", finishes)
			}
			checkDiscoveryResponse(t, endpoint, parts, attrs)
		})
	}
}

func TestTransparentBackgroundEnforcesImagePNGAndParameterizedSVGNotDoubleBilled(t *testing.T) {
	c := geminiCodec(t)

	// background=TRANSPARENT with omitted responseFormat.image.mimeType sets IMAGE_PNG on beta endpoint.
	inOmitted := []byte(`{"contents":[{"role":"user","parts":[{"text":"sticker"}]}],"generation_config":{"image_config":{"background":"TRANSPARENT"}}}`)
	req, _, err := c.DecodeRequest(discoveryCall(docrules.GeminiGenerateContent), &structure.Wire{Body: inOmitted})
	if err != nil {
		t.Fatal(err)
	}
	wire, _, err := c.EncodeRequest(discoveryCall(docrules.GeminiGenerateContent), req)
	if err != nil {
		t.Fatal(err)
	}
	checkDiscoveryField(t, gjson.ParseBytes(wire.Body), "generationConfig.imageConfig.background", "TRANSPARENT")
	checkDiscoveryField(t, gjson.ParseBytes(wire.Body), "generationConfig.responseFormat.image.mimeType", "IMAGE_PNG")

	// background=TRANSPARENT with IMAGE_JPEG coerces to IMAGE_PNG with lossy audit.
	inJPEG := []byte(`{"contents":[{"role":"user","parts":[{"text":"sticker"}]}],"generation_config":{"image_config":{"background":"TRANSPARENT"},"response_format":{"image":{"mime_type":"IMAGE_JPEG"}}}}`)
	reqJPEG, _, err := c.DecodeRequest(discoveryCall(docrules.GeminiGenerateContent), &structure.Wire{Body: inJPEG})
	if err != nil {
		t.Fatal(err)
	}
	wireJPEG, auditJPEG, err := c.EncodeRequest(discoveryCall(docrules.GeminiGenerateContent), reqJPEG)
	if err != nil {
		t.Fatal(err)
	}
	checkDiscoveryField(t, gjson.ParseBytes(wireJPEG.Body), "generationConfig.responseFormat.image.mimeType", "IMAGE_PNG")
	if len(auditJPEG) == 0 {
		t.Fatalf("expected lossy audit for IMAGE_JPEG coercion under TRANSPARENT background")
	}

	// Parameterized image/svg+xml; charset=utf-8 must not be double-billed alongside PNG preview.
	respBody := []byte(`{"candidates":[{"index":0,"content":{"role":"model","parts":[` +
		`{"inlineData":{"mimeType":"image/svg+xml; charset=utf-8","data":"PHN2ZyB3aWR0aD0iMTAiIGhlaWdodD0iMTAiLz4="}},` +
		`{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2dIAAAAASUVORK5CYII="}}` +
		`]},"finishReason":"STOP"}]}`)
	resp, _, err := c.DecodeResponse(discoveryCall(docrules.GeminiGenerateContent), &structure.Wire{Body: respBody})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := resp.Usage()
	if u.Ext.ImageOutputCount == nil || *u.Ext.ImageOutputCount != 1 {
		t.Fatalf("parameterized SVG ImageOutputCount = %v, want 1", u.Ext.ImageOutputCount)
	}
}
