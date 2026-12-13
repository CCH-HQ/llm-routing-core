// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package elevenlabsspeech_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// BE-045: JSON null speed / instructions must not serialize `"voice_settings": {"speed": null}` (ElevenLabs 422).
func TestEncodeRequestNullSpeedOmitsVoiceSettings(t *testing.T) {
	codec, err := convert.NewDefault().Codec("elevenlabs_speech")
	require.NoError(t, err)
	req, err := composite.DecodeRequest(composite.KindSpeech, "eleven_v3", []byte(`{"text":"hi","voice":"voice123","speed":null,"instructions":null}`))
	require.NoError(t, err)
	wire, warnings, err := codec.EncodeRequest(structure.Call{Endpoint: "elevenlabs.audio.speech", Model: "eleven_v3", WriteModel: true}, req)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(wire.Body, "voice_settings").Exists(), "null speed leaked voice_settings: %s", wire.Body)
	for _, w := range warnings {
		require.NotEqual(t, "instructions", w.Feature, "null instructions must not warn")
	}

	req, err = composite.DecodeRequest(composite.KindSpeech, "eleven_v3", []byte(`{"text":"hi","voice":"voice123","speed":1.1}`))
	require.NoError(t, err)
	wire, _, err = codec.EncodeRequest(structure.Call{Endpoint: "elevenlabs.audio.speech", Model: "eleven_v3", WriteModel: true}, req)
	require.NoError(t, err)
	require.InDelta(t, 1.1, gjson.GetBytes(wire.Body, "voice_settings.speed").Float(), 1e-9)
}
