// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/imaging"
	openaitranscription "github.com/CCH-HQ/llm-routing-core/convert/openai_transcription"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func TestPropertyWhisperCompatTimestampGranularitiesAndGPTGate(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		gran := rapid.SampledFrom([][]string{{"word"}, {"segment"}, {"word", "segment"}}).Draw(rt, "gran")
		withPO := rapid.Bool().Draw(rt, "with_po")
		lang := rapid.SampledFrom([]string{"en", "zh", "de"}).Draw(rt, "lang")

		compat := rapid.SampledFrom([]struct {
			endpoint string
			model    string
		}{
			{"groq.audio.transcribe", "whisper-large-v3"},
			{"groq.audio.transcribe", "whisper-large-v3-turbo"},
			{"together.audio.transcribe", "openai/whisper-large-v3"},
			{"openai.audio.transcribe", "whisper-1"},
		}).Draw(rt, "compat")

		canonMap := map[string]any{
			"audio":     "UklGRg==",
			"mediaType": "audio/wav",
			"ext": map[string]any{
				"TranscriptionOptions": map[string]any{
					"language":               lang,
					"timestampGranularities": gran,
				},
			},
		}
		if withPO {
			canonMap["providerOptions"] = map[string]any{
				"openai": map[string]any{
					"timestampGranularities": gran,
					"temperature":            0,
				},
			}
		}
		rawCanon, _ := json.Marshal(canonMap)
		x := &structure.Exchange{
			Call:      structure.Call{Model: compat.model, Endpoint: compat.endpoint},
			Canonical: &structure.Doc{JSON: rawCanon},
			Wire:      &structure.Wire{},
		}
		if err := openaitranscription.EncodeRequest(x); err != nil {
			rt.Fatalf("EncodeRequest(%s/%s): %v", compat.endpoint, compat.model, err)
		}
		fields := map[string][]string{}
		for _, f := range x.Wire.Form.Fields {
			fields[f.Name] = append(fields[f.Name], f.Value)
		}
		if len(fields["timestamp_granularities[]"]) != len(gran) {
			rt.Fatalf("%s/%s (withPO=%v) timestamp_granularities[] = %v, want %v", compat.endpoint, compat.model, withPO, fields["timestamp_granularities[]"], gran)
		}
		if len(fields["response_format"]) == 0 || fields["response_format"][0] != "verbose_json" {
			rt.Fatalf("%s/%s (withPO=%v) response_format = %v, want [verbose_json]", compat.endpoint, compat.model, withPO, fields["response_format"])
		}

		gptModel := rapid.SampledFrom([]string{
			"gpt-transcribe",
			"gpt-4o-transcribe",
			"gpt-4o-transcribe-2025-12-15",
			"gpt-4o-mini-transcribe-2025-12-15",
		}).Draw(rt, "gpt_model")
		gx := &structure.Exchange{
			Call:      structure.Call{Model: gptModel, Endpoint: "openai.audio.transcribe"},
			Canonical: &structure.Doc{JSON: rawCanon},
			Wire:      &structure.Wire{},
		}
		if err := openaitranscription.EncodeRequest(gx); err != nil {
			rt.Fatalf("EncodeRequest(%s): %v", gptModel, err)
		}
		gFields := map[string][]string{}
		for _, f := range gx.Wire.Form.Fields {
			gFields[f.Name] = append(gFields[f.Name], f.Value)
		}
		if len(gFields["timestamp_granularities[]"]) != 0 {
			rt.Fatalf("%s must omit timestamp_granularities[], got %v", gptModel, gFields["timestamp_granularities[]"])
		}
		if withPO && (len(gFields["response_format"]) != 1 || gFields["response_format"][0] != "json") {
			rt.Fatalf("%s response_format = %v, want [json]", gptModel, gFields["response_format"])
		}
	})
}

func TestPropertyImageUserAndSafetyIdentifierMatrix(t *testing.T) {
	oaiEp, err := imaging.ForEndpoint("openai.image.generate")
	if err != nil {
		t.Fatal(err)
	}
	azV1Ep, err := imaging.ForEndpoint("azure.image.generate")
	if err != nil {
		t.Fatal(err)
	}
	azDatedEp, err := imaging.ForEndpoint("azure.image.generate~dated")
	if err != nil {
		t.Fatal(err)
	}
	xaiEp, err := imaging.ForEndpoint("xai.image.generate")
	if err != nil {
		t.Fatal(err)
	}

	rapid.Check(t, func(rt *rapid.T) {
		legacyUser := "usr_" + rapid.StringMatching(`[a-z0-9]{4,12}`).Draw(rt, "user")
		safetyID := "saf_" + rapid.StringMatching(`[a-z0-9]{4,12}`).Draw(rt, "safety_id")
		prompt := pbtText(rt, "img_prompt")

		rawBody, _ := json.Marshal(map[string]any{
			"model":             "gpt-image-1",
			"prompt":            prompt,
			"user":              legacyUser,
			"safety_identifier": safetyID,
		})
		req, err := oaiEp.DecodeRequest(rawBody, http.Header{"Content-Type": {"application/json"}}, "gpt-image-1")
		if err != nil {
			rt.Fatalf("DecodeRequest: %v", err)
		}

		for _, ep := range []*imaging.Endpoint{oaiEp, azV1Ep} {
			rec := &imaging.AuditRecorder{}
			outWire, err := ep.EncodeRequest(req, rec)
			if err != nil {
				rt.Fatalf("EncodeRequest(%s): %v", ep.Catalog().Key, err)
			}
			if len(rec.Entries) != 0 {
				rt.Fatalf("%s unexpected lossy audit entries: %+v", ep.Catalog().Key, rec.Entries)
			}
			if gjson.GetBytes(outWire.Body, "user").String() != legacyUser || gjson.GetBytes(outWire.Body, "safety_identifier").String() != safetyID {
				rt.Fatalf("%s failed to preserve both user & safety_identifier: %s", ep.Catalog().Key, outWire.Body)
			}
		}

		datedRec := &imaging.AuditRecorder{}
		datedWire, err := azDatedEp.EncodeRequest(req, datedRec)
		if err != nil {
			rt.Fatalf("EncodeRequest(azure~dated): %v", err)
		}
		if gjson.GetBytes(datedWire.Body, "user").String() != legacyUser || gjson.GetBytes(datedWire.Body, "safety_identifier").Exists() {
			rt.Fatalf("azure~dated unexpected user/safety_identifier output: %s", datedWire.Body)
		}
		if len(datedRec.Entries) == 0 {
			rt.Fatalf("azure~dated must record lossy audit for dropped safety_identifier")
		}

		xaiRec := &imaging.AuditRecorder{}
		xaiWire, err := xaiEp.EncodeRequest(req, xaiRec)
		if err != nil {
			rt.Fatalf("EncodeRequest(xai): %v", err)
		}
		if gjson.GetBytes(xaiWire.Body, "user").String() != safetyID {
			rt.Fatalf("xai user = %q, want safety_identifier %q", gjson.GetBytes(xaiWire.Body, "user").String(), safetyID)
		}
		if len(xaiRec.Entries) == 0 {
			rt.Fatalf("xai must record lossy audit when safety_identifier overrides distinct user")
		}
	})
}

type crossFormatAuditor struct {
	lossy int
}

func (a *crossFormatAuditor) AuditLossy(string, string)       { a.lossy++ }
func (a *crossFormatAuditor) AuditTransformed(string, string) {}

func TestPropertyXAIImageSizeAISDKVsCrossFormat(t *testing.T) {
	oaiEp, err := imaging.ForEndpoint("openai.image.generate")
	if err != nil {
		t.Fatal(err)
	}
	xaiEp, err := imaging.ForEndpoint("xai.image.generate")
	if err != nil {
		t.Fatal(err)
	}

	rapid.Check(t, func(rt *rapid.T) {
		szSpec := rapid.SampledFrom([]struct {
			size      string
			wantRatio string
			want2K    bool
		}{
			{"1024x1024", "1:1", false},
			{"1536x1024", "3:2", true},
			{"1024x1536", "2:3", true},
		}).Draw(rt, "sz")

		oaiBytes, _ := json.Marshal(map[string]any{
			"model":  "gpt-image-1",
			"prompt": pbtText(rt, "sz_prompt"),
			"size":   szSpec.size,
		})
		decReq, _, err := pbtCodec(rt, "openai_image").DecodeRequest(
			structure.Call{Model: "gpt-image-1", Endpoint: "openai.image.generate", ClientCodec: "openai_image"},
			newEmptyWire(oaiBytes),
		)
		if err != nil {
			rt.Fatalf("DecodeRequest openai_image: %v", err)
		}
		aiWire, warnings, err := pbtCodec(rt, "xai_image").EncodeRequest(
			structure.Call{Model: "grok-imagine-image-2.0", Endpoint: "xai.image.generate", ClientCodec: "openai_image"},
			decReq,
		)
		if err != nil {
			rt.Fatalf("EncodeRequest xai_image (AI SDK mode): %v", err)
		}
		if gjson.GetBytes(aiWire.Bytes(), "aspect_ratio").Exists() {
			rt.Fatalf("AI SDK mode xai_image must NOT synthesize aspect_ratio from size=%s: %s", szSpec.size, aiWire.Bytes())
		}
		sawSizeWarn := false
		for _, w := range warnings {
			if w.Feature == "size" {
				sawSizeWarn = true
			}
		}
		if !sawSizeWarn {
			rt.Fatalf("AI SDK mode xai_image expected size warning, got %+v", warnings)
		}

		imReq, err := oaiEp.DecodeRequest(oaiBytes, http.Header{"Content-Type": {"application/json"}}, "grok-imagine-image-2.0")
		if err != nil {
			rt.Fatalf("imaging DecodeRequest: %v", err)
		}
		gwWire, err := xaiEp.EncodeRequest(imReq, &crossFormatAuditor{})
		if err != nil {
			rt.Fatalf("imaging EncodeRequest(xai): %v", err)
		}
		if gotRatio := gjson.GetBytes(gwWire.Body, "aspect_ratio").String(); gotRatio != szSpec.wantRatio {
			rt.Fatalf("cross-format xai aspect_ratio for %s = %q, want %q", szSpec.size, gotRatio, szSpec.wantRatio)
		}
		if szSpec.want2K && gjson.GetBytes(gwWire.Body, "resolution").String() != "2k" {
			rt.Fatalf("cross-format xai resolution for %s = %q, want 2k", szSpec.size, gjson.GetBytes(gwWire.Body, "resolution").String())
		}
	})
}

func TestPropertyImageToConversationOpenAIResponsesToolSynthesis(t *testing.T) {
	adapter := openairesponses.NewAdapter()

	rapid.Check(t, func(rt *rapid.T) {
		size := rapid.SampledFrom([]string{"1024x1024", "1024x1536", "1536x1024", "auto"}).Draw(rt, "size")
		quality := rapid.SampledFrom([]string{"low", "medium", "high", "auto"}).Draw(rt, "quality")
		bg := rapid.SampledFrom([]string{"transparent", "opaque", "auto"}).Draw(rt, "bg")
		outFmt := rapid.SampledFrom([]string{"png", "webp", "jpeg"}).Draw(rt, "out_fmt")
		comp := rapid.IntRange(10, 100).Draw(rt, "comp")
		mod := rapid.SampledFrom([]string{"low", "auto"}).Draw(rt, "mod")
		maskID := "file-" + rapid.StringMatching(`[a-zA-Z0-9]{6,12}`).Draw(rt, "mask_id")
		prompt := pbtText(rt, "resp_img_prompt")

		req := &canonical.Request{
			Model: "gpt-5",
			Messages: []canonical.Message{
				{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: prompt}}},
			},
			Image: &canonical.ImageRequest{
				Prompt:            prompt,
				Size:              size,
				Quality:           quality,
				Background:        bg,
				OutputFormat:      outFmt,
				OutputCompression: &comp,
				Moderation:        mod,
				Mask:              &canonical.MediaRef{Kind: canonical.MediaKindImage, SourcePath: maskID},
			},
		}
		wire, err := adapter.EncodeRequest(req)
		if err != nil {
			rt.Fatalf("openairesponses.EncodeRequest: %v", err)
		}
		tools := gjson.GetBytes(wire, "tools").Array()
		if len(tools) != 1 {
			rt.Fatalf("expected 1 synthesized tool, got %d (%s)", len(tools), wire)
		}
		tl := tools[0]
		wantBG := bg
		if bg == "transparent" && outFmt == "jpeg" {
			wantBG = ""
		}
		if tl.Get("type").String() != "image_generation" ||
			tl.Get("size").String() != size ||
			tl.Get("quality").String() != quality ||
			tl.Get("background").String() != wantBG ||
			tl.Get("output_format").String() != outFmt ||
			int(tl.Get("output_compression").Int()) != comp ||
			tl.Get("moderation").String() != mod ||
			tl.Get("input_image_mask.file_id").String() != maskID {
			rt.Fatalf("synthesized image_generation tool mismatch: %s", tl.Raw)
		}

		req.Tools = []canonical.Tool{{Type: canonical.ImageGenerationToolType}}
		wire2, err := adapter.EncodeRequest(req)
		if err != nil {
			rt.Fatalf("openairesponses.EncodeRequest(existing): %v", err)
		}
		if got := len(gjson.GetBytes(wire2, "tools").Array()); got != 1 {
			rt.Fatalf("expected idempotent 1 tool, got %d (%s)", got, wire2)
		}
	})
}

func TestPropertyVertexImagenSampleCountClampAndPNGQualityOmission(t *testing.T) {
	oaiEp, err := imaging.ForEndpoint("openai.image.generate")
	if err != nil {
		t.Fatal(err)
	}
	vertexEp, err := imaging.ForEndpoint("google.image.generate~vertex")
	if err != nil {
		t.Fatal(err)
	}

	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(0, 8).Draw(rt, "n")
		comp := rapid.IntRange(50, 95).Draw(rt, "comp")
		inMap := map[string]any{
			"model":              "gpt-image-1",
			"prompt":             pbtText(rt, "imagen_prompt"),
			"output_format":      "png",
			"output_compression": comp,
		}
		if n > 0 {
			inMap["n"] = n
		}
		raw, _ := json.Marshal(inMap)
		req, err := oaiEp.DecodeRequest(raw, http.Header{"Content-Type": {"application/json"}}, "imagen-4.0-generate-001")
		if err != nil {
			rt.Fatalf("DecodeRequest: %v", err)
		}
		rec := &imaging.AuditRecorder{}
		outWire, err := vertexEp.EncodeRequest(req, rec)
		if err != nil {
			rt.Fatalf("EncodeRequest(vertex imagen): %v", err)
		}
		doc := gjson.ParseBytes(outWire.Body)
		gotCount := int(doc.Get("parameters.sampleCount").Int())
		wantCount := 1
		if n >= 1 && n <= 4 {
			wantCount = n
		} else if n > 4 {
			wantCount = 4
		}
		if gotCount != wantCount {
			rt.Fatalf("vertex imagen sampleCount for n=%d: got %d, want %d (%s)", n, gotCount, wantCount, outWire.Body)
		}
		if doc.Get("parameters.outputOptions.compressionQuality").Exists() {
			rt.Fatalf("vertex imagen PNG must omit compressionQuality: %s", outWire.Body)
		}
	})
}
