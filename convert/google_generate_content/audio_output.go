// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// ApplyAudioOutput handles apply audio output.
func ApplyAudioOutput(x *structure.Exchange) error {
	cfg := x.Canonical.Get("ext.AudioOutputRequest")
	if !cfg.Exists() || cfg.Type == gjson.Null {
		return nil
	}
	wantsAudio := false
	for _, m := range cfg.Get("modalities").Array() {
		wantsAudio = wantsAudio || m.String() == string(ext.AudioOutputRequestModalitiesAudio)
	}
	if !wantsAudio {
		return nil
	}
	if err := x.Wire.Set("generationConfig.responseModalities", []string{"AUDIO"}); err != nil {
		return err
	}

	if voice := cfg.Get("voice").String(); voice != "" {
		return x.Wire.Set("generationConfig.speechConfig.voiceConfig.prebuiltVoiceConfig.voiceName", voice)
	}
	return nil
}

// DecodeAudioOutput decodes audio output from wire format.
func DecodeAudioOutput(x *structure.Exchange) error {
	gc := x.Wire.Get("generationConfig")
	modalities := gc.Get("responseModalities")
	if !modalities.Exists() || modalities.Type == gjson.Null {
		return nil
	}
	if !modalities.IsArray() {
		return fmt.Errorf("generationConfig.responseModalities: must be an array")
	}
	var out []ext.AudioOutputRequestModalities
	wantsAudio := false
	for i, m := range modalities.Array() {
		if m.Type != gjson.String {
			return fmt.Errorf("generationConfig.responseModalities[%d]: must be a string", i)
		}
		switch strings.ToUpper(strings.TrimSpace(m.Str)) {
		case "AUDIO":
			wantsAudio = true
			out = append(out, ext.AudioOutputRequestModalitiesAudio)
		case "TEXT":
			out = append(out, ext.AudioOutputRequestModalitiesText)
		}
	}
	if !wantsAudio {
		return nil
	}
	if err := x.Canonical.Set("ext.AudioOutputRequest.modalities", out); err != nil {
		return err
	}

	voice := gc.Get("speechConfig.voiceConfig.prebuiltVoiceConfig.voiceName").String()
	if voice == "" {
		return nil
	}
	return x.Canonical.Set("ext.AudioOutputRequest.voice", voice)
}
