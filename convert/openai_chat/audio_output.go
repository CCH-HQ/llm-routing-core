// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const DefaultAudioFormat = "pcm16"

// ApplyAudioOutput handles apply audio output.
func ApplyAudioOutput(x *structure.Exchange) error {
	cfg := x.Canonical.Get("ext.AudioOutputRequest")
	if !cfg.Exists() || cfg.Type == gjson.Null {
		return nil
	}
	wantsAudio := false
	if m := cfg.Get("modalities"); m.Exists() {
		modalities := make([]string, 0, 2)
		for _, v := range m.Array() {
			modalities = append(modalities, v.String())
			wantsAudio = wantsAudio || v.String() == string(ext.AudioOutputRequestModalitiesAudio)
		}
		if err := x.Wire.Set("modalities", modalities); err != nil {
			return err
		}
	}
	voice, format := cfg.Get("voice").String(), cfg.Get("format").String()
	if wantsAudio && format == "" {
		format = DefaultAudioFormat
	}
	if voice == "" && format == "" {
		return nil
	}
	audio := map[string]string{}
	if voice != "" {
		audio["voice"] = voice
	}
	if format != "" {
		audio["format"] = format
	}
	return x.Wire.Set("audio", audio)
}

// DecodeAudioOutput decodes audio output from wire format.
func DecodeAudioOutput(x *structure.Exchange) error {
	m := x.Wire.Get("modalities")
	if !m.Exists() || m.Type == gjson.Null {
		return nil
	}
	if !m.IsArray() {
		return fmt.Errorf("modalities: must be an array of strings")
	}
	var modalities []ext.AudioOutputRequestModalities
	wantsAudio := false
	for i, v := range m.Array() {
		switch v.Type {
		case gjson.Null:
			continue
		case gjson.String:
		default:
			return fmt.Errorf("modalities[%d]: must be a string", i)
		}
		if modality := ext.AudioOutputRequestModalities(v.Str); modality.Valid() {
			modalities = append(modalities, modality)
			wantsAudio = wantsAudio || modality == ext.AudioOutputRequestModalitiesAudio
		}
	}
	if !wantsAudio {
		return nil
	}
	if err := x.Canonical.Set("ext.AudioOutputRequest.modalities", modalities); err != nil {
		return err
	}
	a := x.Wire.Get("audio")
	if !a.Exists() || a.Type == gjson.Null {
		return nil
	}
	if !a.IsObject() {
		return fmt.Errorf("audio: must be an object")
	}
	voice, err := audioVoice(a.Get("voice"))
	if err != nil {
		return err
	}
	if voice != "" {
		if err := x.Canonical.Set("ext.AudioOutputRequest.voice", voice); err != nil {
			return err
		}
	}
	switch v := a.Get("format"); {
	case !v.Exists() || v.Type == gjson.Null:
	case v.Type == gjson.String:
		if v.Str != "" {
			return x.Canonical.Set("ext.AudioOutputRequest.format", v.Str)
		}
	default:
		return fmt.Errorf("audio.format: must be a string")
	}
	return nil
}

func audioVoice(v gjson.Result) (string, error) {
	switch {
	case !v.Exists() || v.Type == gjson.Null:
		return "", nil
	case v.Type == gjson.String:
		return v.Str, nil
	case v.IsObject():
		id := v.Get("id")
		switch {
		case !id.Exists() || id.Type == gjson.Null:
			return "", nil
		case id.Type == gjson.String:
			return id.Str, nil
		}
		return "", fmt.Errorf("audio.voice.id: must be a string")
	}
	return "", fmt.Errorf("audio.voice: must be a voice name or a custom voice {\"id\": …}")
}
