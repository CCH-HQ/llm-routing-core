// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/imaging"
	"github.com/CCH-HQ/llm-routing-core/convert/mediatask"
	openaitranscription "github.com/CCH-HQ/llm-routing-core/convert/openai_transcription"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestPropertySiliconFlowSpeechBinaryAndParams(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		codec := pbtCodec(rt, "siliconflow_speech")
		audioLen := rapid.IntRange(4, 256).Draw(rt, "audio_len")
		rawAudio := make([]byte, audioLen)
		for i := range rawAudio {
			rawAudio[i] = byte(rapid.IntRange(0, 255).Draw(rt, fmt.Sprintf("b_%d", i)))
		}
		fmtSpec := rapid.SampledFrom([]struct {
			rf        string
			upCT      string
			wantPlain string
		}{
			{"mp3", "audio/mpeg; charset=binary", "audio/mpeg"},
			{"wav", "audio/wav; rate=24000", "audio/wav"},
			{"pcm", "audio/pcm; rate=24000", "audio/pcm"},
			{"opus", "audio/ogg; codecs=opus", "audio/ogg"},
		}).Draw(rt, "fmt")

		reqBody, err := json.Marshal(map[string]any{
			"model":           "FunAudioLLM/CosyVoice2-0.5B",
			"input":           pbtText(rt, "tts_text"),
			"voice":           "FunAudioLLM/CosyVoice2-0.5B:alex",
			"response_format": fmtSpec.rf,
		})
		if err != nil {
			rt.Fatal(err)
		}
		call := structure.Call{
			Model:    "FunAudioLLM/CosyVoice2-0.5B",
			Endpoint: "siliconflow.audio.speech",
			Request:  newEmptyWire(reqBody),
		}
		upWire := &structure.Wire{
			Binary: rawAudio,
			Header: http.Header{"Content-Type": {fmtSpec.upCT}},
		}
		resp, _, err := codec.DecodeResponse(call, upWire)
		if err != nil {
			rt.Fatalf("DecodeResponse(Wire.Binary len=%d, ct=%s): %v", len(rawAudio), fmtSpec.upCT, err)
		}
		outWire, _, err := codec.EncodeResponse(call, resp)
		if err != nil {
			rt.Fatalf("EncodeResponse: %v", err)
		}
		if !bytes.Equal(outWire.Binary, rawAudio) {
			rt.Fatalf("SiliconFlow binary mismatch: got %d bytes, want %d bytes", len(outWire.Binary), len(rawAudio))
		}
		if gotCT := outWire.Header.Get("Content-Type"); gotCT != fmtSpec.wantPlain {
			rt.Fatalf("SiliconFlow Content-Type = %q, want plain %q", gotCT, fmtSpec.wantPlain)
		}

		speed := rapid.Float64Range(0.05, 6.0).Draw(rt, "speed")
		useRefs := rapid.Bool().Draw(rt, "use_refs")
		openAIReq := map[string]any{
			"model": "gpt-4o-mini-tts",
			"input": pbtText(rt, "src_tts"),
			"voice": "anna",
			"speed": speed,
		}
		oaiBytes, _ := json.Marshal(openAIReq)
		decReq, _, err := pbtCodec(rt, "openai_speech").DecodeRequest(
			structure.Call{Model: "gpt-4o-mini-tts", Endpoint: "openai.audio.speech", ClientCodec: "openai_speech"},
			newEmptyWire(oaiBytes),
		)
		if err != nil {
			rt.Fatalf("decode openai_speech: %v", err)
		}
		if useRefs {
			decReq.Speech.ProviderOptions = map[string]json.RawMessage{
				"siliconflow": json.RawMessage(`{"references":[{"audio":"https://example.com/ref.mp3","text":"hello"}]}`),
			}
		}
		sfWire, _, err := codec.EncodeRequest(
			structure.Call{Model: "FunAudioLLM/CosyVoice2-0.5B", Endpoint: "siliconflow.audio.speech", ClientCodec: "openai_speech"},
			decReq,
		)
		if err != nil {
			rt.Fatalf("EncodeRequest siliconflow_speech: %v", err)
		}
		doc := gjson.ParseBytes(sfWire.Bytes())
		gotSpeed := doc.Get("speed").Float()
		if gotSpeed < 0.25 || gotSpeed > 4.0 {
			rt.Fatalf("siliconflow_speech speed %v out of [0.25, 4.0]", gotSpeed)
		}
		if useRefs && doc.Get("voice").String() != "" {
			rt.Fatalf("siliconflow_speech with references must set empty voice, got %q", doc.Get("voice").String())
		}
		if !useRefs && !strings.Contains(doc.Get("voice").String(), ":") {
			rt.Fatalf("siliconflow_speech preset voice must include <model>:<preset>, got %q", doc.Get("voice").String())
		}
	})
}

func TestPropertyGoogleCloudTTSInputXOR(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		codec := pbtCodec(rt, "google_cloud_tts")
		call := structure.Call{Model: "chirp-3-hd", Endpoint: "google.audio.speech~cloud_tts", ClientCodec: "google_cloud_tts"}
		txt := pbtText(rt, "tts_txt")
		ssml := "<speak>" + txt + "</speak>"

		bothBody, _ := json.Marshal(map[string]any{
			"input":       map[string]any{"text": txt, "ssml": ssml},
			"voice":       map[string]any{"languageCode": "en-US", "name": "en-US-Chirp3-HD-Charon"},
			"audioConfig": map[string]any{"audioEncoding": "MP3"},
		})
		if _, _, err := codec.DecodeRequest(call, newEmptyWire(bothBody)); err == nil {
			rt.Fatalf("google_cloud_tts DecodeRequest accepted both input.text and input.ssml: %s", bothBody)
		}

		emptyBody := []byte(`{"input":{},"voice":{"languageCode":"en-US"},"audioConfig":{"audioEncoding":"MP3"}}`)
		if _, _, err := codec.DecodeRequest(call, newEmptyWire(emptyBody)); err == nil {
			rt.Fatalf("google_cloud_tts DecodeRequest accepted empty SynthesisInput")
		}

		useSSML := rapid.Bool().Draw(rt, "use_ssml")
		inMap := map[string]any{"text": txt}
		if useSSML {
			inMap = map[string]any{"ssml": ssml}
		}
		validBody, _ := json.Marshal(map[string]any{
			"input":       inMap,
			"voice":       map[string]any{"languageCode": "en-US", "name": "en-US-Chirp3-HD-Charon"},
			"audioConfig": map[string]any{"audioEncoding": "MP3"},
		})
		req, _, err := codec.DecodeRequest(call, newEmptyWire(validBody))
		if err != nil {
			rt.Fatalf("DecodeRequest valid XOR(%v): %v", useSSML, err)
		}
		reWire, _, err := codec.EncodeRequest(call, req)
		if err != nil {
			rt.Fatalf("EncodeRequest valid XOR(%v): %v", useSSML, err)
		}
		reDoc := gjson.ParseBytes(reWire.Bytes())
		hasOutText := reDoc.Get("input.text").Exists()
		hasOutSSML := reDoc.Get("input.ssml").Exists()
		if hasOutText == hasOutSSML {
			rt.Fatalf("EncodeRequest violated input.text XOR input.ssml: %s", reWire.Bytes())
		}
	})
}

func TestPropertyModelArmorFailClosed(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		codec := pbtCodec(rt, "google_model_armor")
		call := structure.Call{Model: "template-default", Endpoint: "google.moderation.create~model_armor", ClientCodec: "google_model_armor"}

		inv := rapid.SampledFrom([]string{"FAILURE", "PARTIAL", "SUCCESS"}).Draw(rt, "invocation_result")
		matched := rapid.Bool().Draw(rt, "matched")
		matchState := "NO_MATCH_FOUND"
		if matched {
			matchState = "MATCH_FOUND"
		}
		conf := rapid.SampledFrom([]string{"LOW", "MEDIUM", "HIGH"}).Draw(rt, "confidence")
		respMap := map[string]any{
			"sanitizationResult": map[string]any{
				"invocationResult": inv,
				"filterMatchState": matchState,
				"filterResults": map[string]any{
					"pi_and_jailbreak": map[string]any{
						"piAndJailbreakFilterResult": map[string]any{
							"matchState":      matchState,
							"confidenceLevel": conf,
						},
					},
				},
			},
		}
		raw, _ := json.Marshal(respMap)
		resp, _, err := codec.DecodeResponse(call, newEmptyWire(raw))

		if inv == "FAILURE" || (inv != "SUCCESS" && !matched) {
			if err == nil {
				rt.Fatalf("Model Armor failed open for invocationResult=%q matchState=%q: got %+v", inv, matchState, resp)
			}
			return
		}
		if err != nil {
			rt.Fatalf("Model Armor unexpected error for invocationResult=%q matchState=%q: %v", inv, matchState, err)
		}
		if resp.Moderation == nil || len(resp.Moderation.Results) != 1 || resp.Moderation.Results[0].Flagged == nil {
			rt.Fatalf("Model Armor missing verdict: %+v", resp.Moderation)
		}
		if *resp.Moderation.Results[0].Flagged != matched {
			rt.Fatalf("Model Armor Flagged = %v, want %v", *resp.Moderation.Results[0].Flagged, matched)
		}
	})
}

func TestPropertyXAIImageAndDecimalAspectRatios(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		ratioStr := rapid.SampledFrom([]string{"9:19.5", "19.5:9", "16:9", "9:20", "20:9", "21:9", "5:2"}).Draw(rt, "ratio")
		cw, ch, ok := canonical.ParseAspectRatio(ratioStr)
		if !ok || cw <= 0 || ch <= 0 {
			rt.Fatalf("canonical.ParseAspectRatio(%q) = (%v, %v, %v)", ratioStr, cw, ch, ok)
		}
		iw, ih, iok := imaging.ParseAspectRatio(ratioStr)
		if !iok || iw != cw || ih != ch {
			rt.Fatalf("imaging.ParseAspectRatio(%q) = (%v, %v, %v), want (%v, %v, true)", ratioStr, iw, ih, iok, cw, ch)
		}

		codec := pbtCodec(rt, "xai_image")
		genModel := "grok-imagine-image"
		if ratioStr == "21:9" || ratioStr == "5:2" {
			genModel = "grok-imagine-image-2.0"
		}
		genCall := structure.Call{Model: genModel, Endpoint: "xai.image.generate", ClientCodec: "xai_image"}
		editCall := structure.Call{Model: "grok-imagine-image", Endpoint: "xai.image.edit", ClientCodec: "xai_image"}

		genBody, _ := json.Marshal(map[string]any{
			"model":        genModel,
			"prompt":       pbtText(rt, "xai_img_prompt"),
			"aspect_ratio": ratioStr,
		})
		genReq, _, err := codec.DecodeRequest(genCall, newEmptyWire(genBody))
		if err != nil {
			rt.Fatalf("DecodeRequest xai.image.generate(%s): %v", ratioStr, err)
		}
		genOut, _, err := codec.EncodeRequest(genCall, genReq)
		if err != nil {
			rt.Fatalf("EncodeRequest xai.image.generate(%s): %v", ratioStr, err)
		}
		if gotRatio := gjson.GetBytes(genOut.Bytes(), "aspect_ratio").String(); gotRatio != ratioStr {
			rt.Fatalf("xai.image.generate aspect_ratio = %q, want %q", gotRatio, ratioStr)
		}

		gsSrc := "gs://bucket-" + rapid.StringMatching(`[a-z0-9]{4,8}`).Draw(rt, "bucket") + "/in.png"
		gsEditBody, _ := json.Marshal(map[string]any{
			"model":  "grok-imagine-image",
			"prompt": "relight portrait",
			"image":  map[string]any{"url": gsSrc, "type": "image_url"},
		})
		gsReq, _, err := codec.DecodeRequest(editCall, newEmptyWire(gsEditBody))
		if err == nil {
			_, _, err = codec.EncodeRequest(editCall, gsReq)
		}
		if err == nil || !strings.Contains(err.Error(), "http(s) URL") {
			rt.Fatalf("xai.image.edit with %q expected non-HTTP scheme rejection, got %v", gsSrc, err)
		}

		fileID := "file_" + rapid.StringMatching(`[a-zA-Z0-9]{8,14}`).Draw(rt, "file_id")
		fidEditBody, _ := json.Marshal(map[string]any{
			"model":  "grok-imagine-image",
			"prompt": "adjust background",
			"image":  map[string]any{"file_id": fileID},
		})
		fidReq, _, err := codec.DecodeRequest(editCall, newEmptyWire(fidEditBody))
		if err != nil {
			rt.Fatalf("DecodeRequest xai file_id edit: %v", err)
		}
		fidOut, _, err := codec.EncodeRequest(editCall, fidReq)
		if err != nil {
			rt.Fatalf("EncodeRequest xai file_id edit: %v", err)
		}
		if gotFID := gjson.GetBytes(fidOut.Bytes(), "image.file_id").String(); gotFID != fileID {
			rt.Fatalf("xai.image.edit image.file_id = %q, want %q (%s)", gotFID, fileID, fidOut.Bytes())
		}

		badPub := rapid.SampledFrom([]any{"yes", 123, []int{1}}).Draw(rt, "bad_public_url")
		badStorageBody, _ := json.Marshal(map[string]any{
			"model":           "grok-imagine-image",
			"prompt":          "sunset",
			"storage_options": map[string]any{"public_url": badPub},
		})
		badReq, _, err := codec.DecodeRequest(genCall, newEmptyWire(badStorageBody))
		if err == nil {
			_, _, err = codec.EncodeRequest(genCall, badReq)
		}
		if err == nil {
			rt.Fatalf("xai.image.generate accepted non-bool storage_options.public_url=%v", badPub)
		}

		outFileID := "file_out_" + rapid.StringMatching(`[a-z0-9]{6,10}`).Draw(rt, "out_fid")
		storageErr := "s3 upload rate limited"
		respBody, _ := json.Marshal(map[string]any{
			"data": []any{
				map[string]any{
					"mime_type":     "image/png",
					"file_output":   map[string]any{"id": outFileID},
					"storage_error": storageErr,
				},
			},
			"usage": map[string]any{"cost_in_usd_ticks": int64(250_000_000)},
		})
		decResp, _, err := codec.DecodeResponse(genCall, newEmptyWire(respBody))
		if err != nil {
			rt.Fatalf("DecodeResponse xai pure file_output: %v", err)
		}
		reRespWire, _, err := codec.EncodeResponse(genCall, decResp)
		if err != nil {
			rt.Fatalf("EncodeResponse xai pure file_output: %v", err)
		}
		reRespDoc := gjson.ParseBytes(reRespWire.Bytes())
		if reRespDoc.Get("data.0.file_output.id").String() != outFileID || reRespDoc.Get("data.0.storage_error").String() != storageErr {
			rt.Fatalf("xai pure file_output/storage_error lost on round-trip: %s", reRespWire.Bytes())
		}
	})
}

func TestPropertyOpenAITranscriptionGPTTranscribeInvariants(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		lang := rapid.SampledFrom([]string{"en", "zh", "ja", "de", "fr"}).Draw(rt, "lang")
		kw := rapid.StringMatching(`[a-z]{4,10}`).Draw(rt, "kw")
		reqJSON, _ := json.Marshal(map[string]any{
			"audio":     "UklGRg==",
			"mediaType": "audio/wav",
			"providerOptions": map[string]any{
				"openai": map[string]any{
					"language":       lang,
					"keywords":       []string{kw},
					"responseFormat": rapid.SampledFrom([]string{"", "verbose_json", "json"}).Draw(rt, "rf"),
				},
			},
		})
		x := &structure.Exchange{
			Call:      structure.Call{Model: "gpt-transcribe", Endpoint: "openai.audio.transcribe"},
			Canonical: &structure.Doc{JSON: reqJSON},
			Wire:      &structure.Wire{},
		}
		if err := openaitranscription.EncodeRequest(x); err != nil {
			rt.Fatalf("openaitranscription.EncodeRequest: %v", err)
		}
		if x.Wire.Form == nil {
			rt.Fatalf("expected multipart form")
		}
		fields := map[string][]string{}
		for _, f := range x.Wire.Form.Fields {
			fields[f.Name] = append(fields[f.Name], f.Value)
		}
		if len(fields["language"]) > 0 {
			rt.Fatalf("gpt-transcribe emitted forbidden singular language=%v", fields["language"])
		}
		if len(fields["languages[]"]) != 1 || fields["languages[]"][0] != lang {
			rt.Fatalf("gpt-transcribe languages[] = %v, want [%s]", fields["languages[]"], lang)
		}
		if len(fields["response_format"]) != 1 || fields["response_format"][0] != "json" {
			rt.Fatalf("gpt-transcribe response_format = %v, want [json]", fields["response_format"])
		}
	})
}

func TestPropertyMediaTaskClientAuditInvariants(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
		pubID := "cchp_01JAKQ9V4G8E2N6X5W7Y3Z1T0R"
		links := mediatask.ClientLinks{
			TaskID:     pubID,
			ContentURL: func(i int) string { return fmt.Sprintf("https://gw.example.test/files/%d", i) },
			PreviewURL: func(int) string { return "" },
		}

		// 1) xAI video client
		xaiClient, err := mediatask.LookupClient("xai.video.generate")
		if err != nil {
			rt.Fatal(err)
		}
		ticks := int64(rapid.IntRange(0, 5_000_000_000).Draw(rt, "ticks"))
		model := "grok-imagine-video"
		op := "video.generate"
		idx0 := int64(0)
		mt := "video/mp4"
		doneTask := composite.MediaTask{
			Task:   ext.MediaTask{TaskID: &pubID, Model: &model, CreatedAt: &now, CompletedAt: &now, DeliveryMode: ext.MediaTaskDeliveryModeAsync, Kind: ext.MediaTaskKindVideo, Operation: &op},
			Status: ext.TaskStatus{State: ext.TaskStatusStateSucceeded},
			Assets: []ext.MediaAsset{{Index: &idx0, Role: ext.MediaAssetRoleVideo, MIMEType: &mt}},
		}
		if rapid.Bool().Draw(rt, "explicit_ticks") {
			doneTask.Params = map[string]any{"cost_in_usd_ticks": float64(ticks)}
		} else {
			ticks = 0
		}
		ans, err := xaiClient.EncodeTask(mediatask.AnswerGet, doneTask, links)
		if err != nil {
			rt.Fatalf("xai.video.generate EncodeTask(done): %v", err)
		}
		if !gjson.GetBytes(ans.Body, "usage.cost_in_usd_ticks").Exists() || gjson.GetBytes(ans.Body, "usage.cost_in_usd_ticks").Int() != ticks {
			rt.Fatalf("xai.video.generate usage.cost_in_usd_ticks mismatch: want %d in %s", ticks, ans.Body)
		}

		rej := ext.TaskStatusFailureClassContentRejected
		errMsg := "blocked by moderation"
		modTask := composite.MediaTask{
			Task:   ext.MediaTask{TaskID: &pubID, Model: &model, CreatedAt: &now, CompletedAt: &now, DeliveryMode: ext.MediaTaskDeliveryModeAsync, Kind: ext.MediaTaskKindVideo, Operation: &op},
			Status: ext.TaskStatus{State: ext.TaskStatusStateFailed, FailureClass: &rej, ErrorMessage: &errMsg},
		}
		modAns, err := xaiClient.EncodeTask(mediatask.AnswerGet, modTask, links)
		if err != nil {
			rt.Fatalf("xai.video.generate EncodeTask(failed): %v", err)
		}
		if gotCode := gjson.GetBytes(modAns.Body, "error.code").String(); gotCode != "invalid_argument" {
			rt.Fatalf("xai.video.generate content_rejected error.code = %q, want invalid_argument", gotCode)
		}

		// 2) fal client status & owner/app preservation
		falKey := rapid.SampledFrom([]string{"fal.video.generate", "fal.image.generate", "fal.model3d.generate"}).Draw(rt, "fal_key")
		falClient, err := mediatask.LookupClient(falKey)
		if err != nil {
			rt.Fatal(err)
		}
		owner := rapid.SampledFrom([]string{"tripo3d", "meshy", "xai", "fal-ai"}).Draw(rt, "owner")
		app := rapid.SampledFrom([]string{"trellis", "v6", "grok-imagine-image"}).Draw(rt, "app")
		falModel := owner + "/" + app + "/subpath"
		queuedTask := composite.MediaTask{
			Task:   ext.MediaTask{TaskID: &pubID, Model: &falModel, CreatedAt: &now, DeliveryMode: ext.MediaTaskDeliveryModeAsync, Kind: ext.MediaTaskKindVideo, Operation: &op},
			Status: ext.TaskStatus{State: ext.TaskStatusStateQueued},
		}
		subAns, err := falClient.EncodeTask(mediatask.AnswerSubmit, queuedTask, links)
		if err != nil {
			rt.Fatalf("%s EncodeTask(submit): %v", falKey, err)
		}
		if !strings.Contains(gjson.GetBytes(subAns.Body, "status_url").String(), owner+"/"+app) {
			rt.Fatalf("%s submit status_url = %q, lost %s/%s", falKey, gjson.GetBytes(subAns.Body, "status_url").String(), owner, app)
		}
		failTask := composite.MediaTask{
			Task:   ext.MediaTask{TaskID: &pubID, Model: &falModel, CreatedAt: &now, CompletedAt: &now, DeliveryMode: ext.MediaTaskDeliveryModeAsync, Kind: ext.MediaTaskKindVideo, Operation: &op},
			Status: ext.TaskStatus{State: ext.TaskStatusStateFailed, ErrorMessage: &errMsg},
		}
		falAns, err := falClient.EncodeTask(mediatask.AnswerGet, failTask, links)
		if err != nil {
			rt.Fatalf("%s EncodeTask(failed): %v", falKey, err)
		}
		if gotStatus := gjson.GetBytes(falAns.Body, "status").String(); gotStatus != "COMPLETED" {
			rt.Fatalf("%s failed task status = %q, want COMPLETED (never FAILED)", falKey, gotStatus)
		}
		if gjson.GetBytes(falAns.Body, "error").String() == "" {
			rt.Fatalf("%s failed task must populate error field: %s", falKey, falAns.Body)
		}
	})
}
