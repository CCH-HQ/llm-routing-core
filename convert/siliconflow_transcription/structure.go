// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package siliconflowtranscription provides siliconflowtranscription primitives.
package siliconflowtranscription

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const pkgPath = "pkg/convert/siliconflow_transcription."

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	in, err := audioformat.ReadTranscriptionInput(c)
	if err != nil {
		return err
	}
	if err := in.RejectTranslation("SiliconFlow /v1/audio/transcriptions"); err != nil {
		return err
	}
	audio, err := in.RequireAudio("SiliconFlow /v1/audio/transcriptions")
	if err != nil {
		return err
	}
	form := &structure.Form{}
	form.AddFile("file", structure.FormFile{Filename: in.Filename(), MediaType: in.MediaType, Data: audio})
	if x.Call.Model != "" {
		form.Add("model", x.Call.Model)
	}
	_ = in.PrimaryLanguage(x, "SiliconFlow transcription", true)
	if in.Prompt() != "" {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "prompt", Details: "SiliconFlow transcription does not accept a prompt; omitted."})
	}
	if in.Diarize() {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "diarize", Details: "SiliconFlow transcription does not support speaker diarization; omitted."})
	}
	if len(in.Options.TimestampGranularities) > 0 {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "timestampGranularities", Details: "SiliconFlow transcription returns text only without timestamps."})
	}
	x.Wire.Form = form
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	if x.Wire.Form == nil {
		return fmt.Errorf("siliconflow transcription request requires multipart form")
	}
	files := x.Wire.Form.Files("file")
	if len(files) == 0 || len(files[0].Data) == 0 {
		return fmt.Errorf("siliconflow transcription request requires file")
	}
	f := files[0]
	return audioformat.SetTranscriptionInput(x.Canonical, f.Data, f.MediaType, f.Filename, ext.TranscriptionOptions{})
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	w := gjson.ParseBytes(x.Wire.Body)
	if w.Get("text").Type != gjson.String {
		return fmt.Errorf("siliconflow transcription response: text is required")
	}
	return audioformat.SetTranscript(x.Canonical, audioformat.Transcript{Text: w.Get("text").String()})
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	t := audioformat.ReadTranscript(x.Canonical)
	return audioformat.SetJSON(x.Wire, map[string]string{"text": t.Text})
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
