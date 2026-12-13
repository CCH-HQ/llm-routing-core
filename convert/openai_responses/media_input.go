// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	catalog "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Native audio and video input of the Responses API (official InputAudioUrlParam / InputAudioFileParam and
// VideoReferenceParam). An input_audio part carries exactly one source: a base64 data URL in audio_url (remote URLs
// are not accepted) or an uploaded file in file_id, with an optional format {type, sample_rate}; raw PCM requires the
// format and its sample rate. A video reference names a client-side video (execution client, video_id) or an uploaded
// file read by the service (execution server, file_id); the model reads it through the video_read tool.

// Provider option keys on file parts (providerOptions.<namespace>).
const (
	// audioFormatOption is the input_audio format: {type, sampleRate} (the AI SDK's providerOptions.openai.audioFormat).
	audioFormatOption = "audioFormat"
	// videoReferenceOption is the raw input_video_reference part; only a Responses upstream can carry it.
	videoReferenceOption = "videoReference"
)

// mediaTypeUnknownAudio stands for an uploaded audio file whose format the request does not state.
const mediaTypeUnknownAudio = "audio/*"

// mediaTypeVideoReference marks the file part that holds a video reference.
const mediaTypeVideoReference = "video/*"

// responsesAudioMediaType maps a media type onto the input_audio format types; "" when Responses has no such format.
func responsesAudioMediaType(mediaType string) string {
	base, _, _ := strings.Cut(mediaType, ";")
	switch strings.ToLower(strings.TrimSpace(base)) {
	case "audio/wav", "audio/wave", "audio/x-wav":
		return "audio/wav"
	case "audio/mpeg", "audio/mp3":
		return "audio/mpeg"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		return "audio/mp4"
	case "audio/webm":
		return "audio/webm"
	case "audio/ogg":
		return "audio/ogg"
	case "audio/pcm":
		return "audio/pcm"
	default:
		return ""
	}
}

type fileBuilder func(mt string, data v4.SharedFileData, filename string) composite.UserPart

// decodeInputAudio decodes an input_audio part: the Responses audio_url / file_id shape, or the older
// {input_audio: {data, format}} payload (wav / mp3) that the Chat Completions shape uses.
func (d Dialect) decodeInputAudio(path string, p gjson.Result, file fileBuilder) (composite.UserPart, bool, error) {
	format := p.Get("format")
	formatType := format.Get("type").String()
	if sr := format.Get("sample_rate"); formatType == "audio/pcm" && sr.Type == gjson.Number {
		// Other formats read the PCM sample rate from the media type (audio/pcm;rate=24000).
		formatType += ";rate=" + sr.Raw
	}
	var part composite.UserPart
	switch {
	case p.Get("audio_url").Type == gjson.String:
		mt, data, ok := structure.ParseDataURL(p.Get("audio_url").Str)
		if !ok {
			return composite.UserPart{}, false, &structure.UnsupportedError{Field: path + ".audio_url", Reason: "input_audio accepts a base64 data URL only"}
		}
		if formatType != "" {
			mt = formatType
		}
		part = file(mt, v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, "")
	case p.Get("file_id").Type == gjson.String:
		mt := formatType
		if mt == "" {
			mt = mediaTypeUnknownAudio
		}
		part = file(mt, v4.SharedFileData{Type: v4.SharedFileDataTypeReference, Reference: map[string]string{d.Namespace: p.Get("file_id").Str}}, "")
	default:
		mt := "audio/wav"
		if p.Get("input_audio.format").String() == "mp3" {
			mt = "audio/mpeg"
		}
		return file(mt, v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: p.Get("input_audio.data").String()}, ""), true, nil
	}
	if format.IsObject() {
		af := map[string]any{"type": format.Get("type").String()}
		if sr := format.Get("sample_rate"); sr.Type == gjson.Number {
			af["sampleRate"] = json.Number(sr.Raw)
		}
		opts, err := d.options(map[string]any{audioFormatOption: af})
		if err != nil {
			return composite.UserPart{}, false, err
		}
		part.ProviderOptions = opts
	}
	return part, true, nil
}

// decodeVideoReference keeps an input_video_reference part as a video file reference that carries the raw part; a
// Responses upstream gets the part back unchanged, every other format refuses it (admitOpenAIResponsesOnly).
func (d Dialect) decodeVideoReference(p gjson.Result, file fileBuilder) (composite.UserPart, bool, error) {
	id := p.Get("file_id").String()
	if id == "" {
		id = p.Get("video_id").String()
	}
	part := file(mediaTypeVideoReference, v4.SharedFileData{Type: v4.SharedFileDataTypeReference, Reference: map[string]string{d.Namespace: id}}, "")
	opts, err := d.options(map[string]any{videoReferenceOption: json.RawMessage(p.Raw)})
	if err != nil {
		return composite.UserPart{}, false, err
	}
	part.ProviderOptions = opts
	return part, true, nil
}

// endpointCarriesAudio reports whether a Responses endpoint accepts input_audio: only endpoints whose catalog entry
// carries the audio capability (OpenAI's own); Responses-format endpoints of other vendors document no audio input, so
// audio parts are refused there as before. An unknown endpoint (codec-level encodes) carries it.
func endpointCarriesAudio(endpoint string) bool {
	idx, ok := catalog.EndpointIndex[endpoint]
	if !ok {
		return true
	}
	return slices.Contains(catalog.Endpoints[idx].OperationCapabilities, catalog.OperationCapabilityAudio)
}

// encodeAudio writes an audio file part as input_audio. Remote audio URLs and media types without an input_audio
// format are refused; raw PCM needs its sample rate.
func (d Dialect) encodeAudio(data *v4.SharedFileData, mediaType string, po map[string]json.RawMessage) (map[string]any, error) {
	af := d.partOption(po, audioFormatOption)
	formatType := af.Get("type").String()
	if formatType == "" {
		formatType = responsesAudioMediaType(mediaType)
	}
	var format map[string]any
	switch {
	case formatType == "audio/pcm":
		rate := af.Get("sampleRate")
		if rate.Type != gjson.Number {
			if r, ok := pcmRate(mediaType); ok {
				rate = gjson.Parse(r)
			}
		}
		if rate.Type != gjson.Number {
			return nil, &structure.UnsupportedError{Field: "input_audio.format.sample_rate", Reason: "raw PCM audio needs its sample rate"}
		}
		format = map[string]any{"type": formatType, "sample_rate": json.Number(rate.Raw)}
	case formatType != "":
		format = map[string]any{"type": formatType}
	}
	switch data.Type {
	case v4.SharedFileDataTypeReference:
		id := data.Reference[d.Namespace]
		if id == "" {
			return nil, &structure.UnsupportedError{Field: "file", Reason: "the audio file was uploaded to another provider; OpenAI has no file ID for it"}
		}
		out := map[string]any{"type": "input_audio", "file_id": id}
		if format != nil {
			out["format"] = format
		}
		return out, nil
	case v4.SharedFileDataTypeData:
		if format == nil {
			return nil, &structure.UnsupportedError{Field: "file", Reason: "file part media type " + mediaType + " (input_audio accepts WAV, MP3, M4A, WebM, Ogg and raw PCM)"}
		}
		return map[string]any{"type": "input_audio", "audio_url": structure.DataURL(formatType, data.Data), "format": format}, nil
	default:
		return nil, &structure.UnsupportedError{Field: "file", Reason: "input_audio accepts base64 data or an uploaded file, not a remote URL"}
	}
}

// pcmRate reads the rate parameter of an audio/pcm media type (audio/pcm;rate=24000).
func pcmRate(mediaType string) (string, bool) {
	_, params, ok := strings.Cut(mediaType, ";")
	if !ok {
		return "", false
	}
	for _, kv := range strings.Split(params, ";") {
		k, v, _ := strings.Cut(strings.TrimSpace(kv), "=")
		if strings.EqualFold(k, "rate") && v != "" {
			return v, true
		}
	}
	return "", false
}
