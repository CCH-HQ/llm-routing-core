// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestDecodeStepsPreservesModelOutputAudioContent(t *testing.T) {
	c, err := convert.NewDefault().Codec(codecID)
	if err != nil {
		t.Fatal(err)
	}
	resp, _, err := c.DecodeResponse(structure.Call{
		Model:    model,
		Endpoint: createKey,
	}, &structure.Wire{
		Body: []byte(`{
			"id": "v1_audio_1",
			"object": "interaction",
			"status": "completed",
			"steps": [{
				"type": "model_output",
				"content": [
					{"type": "text", "text": "Spoken answer"},
					{"type": "audio", "data": "UklGRg=="}
				]
			}]
		}`),
	})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Language == nil || len(resp.Language.Content) != 2 {
		t.Fatalf("expected 2 decoded content parts (text + audio), got %+v", resp.Language)
	}
	audio := resp.Language.Content[1]
	if audio.Type != v4.LanguageModelContentTypeFile || structure.Deref(audio.MediaType) != "audio/wav" || audio.Data == nil || audio.Data.Data != "UklGRg==" {
		t.Fatalf("unexpected decoded audio part: %+v", audio)
	}

	// Verify round-trip back through EncodeResponse preserves the audio block in steps[].content[].
	wire, _, err := c.EncodeResponse(structure.Call{Model: model, Endpoint: createKey}, &composite.Response{
		Kind:     composite.KindLanguage,
		Language: resp.Language,
	})
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	redecoded, _, err := c.DecodeResponse(structure.Call{Model: model, Endpoint: createKey}, wire)
	if err != nil {
		t.Fatalf("re-DecodeResponse: %v", err)
	}
	if len(redecoded.Language.Content) != 2 || structure.Deref(redecoded.Language.Content[1].MediaType) != "audio/wav" {
		t.Fatalf("audio lost on EncodeResponse -> DecodeResponse round-trip: %+v", redecoded.Language.Content)
	}
}
