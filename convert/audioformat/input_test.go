// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package audioformat

import (
	"errors"
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestPropertyTranscriptionInputCarriesBytesOrAddress(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		audio := rapid.SliceOfN(rapid.Byte(), 0, 64).Draw(t, "audio")
		address := rapid.SampledFrom([]string{"", "https://media.example.com/lamp.wav", "https://media.example.com/books/teapot.mp3?sig=1"}).Draw(t, "address")
		opts := ext.TranscriptionOptions{}
		if address != "" {
			opts.AudioURL = structure.Ptr(address)
		}
		doc := &structure.Doc{JSON: []byte("{}")}
		err := SetTranscriptionInput(doc, audio, "audio/wav", "lamp.wav", opts)
		if len(audio) == 0 && address == "" {
			if err == nil {
				t.Fatalf("a request with neither audio nor an address was accepted")
			}
			return
		}
		if err != nil {
			t.Fatalf("SetTranscriptionInput: %v", err)
		}
		in, err := ReadTranscriptionInput(doc)
		if err != nil {
			t.Fatalf("ReadTranscriptionInput: %v", err)
		}
		if string(in.Audio) != string(audio) || in.AudioURL() != address || in.HasAudio() != (len(audio) > 0) {
			t.Fatalf("read back audio=%d bytes address=%q, want %d bytes and %q", len(in.Audio), in.AudioURL(), len(audio), address)
		}
		if doc.Get("audio").Exists() != (len(audio) > 0) {
			t.Fatalf("canonical audio presence = %v for %d bytes", doc.Get("audio").Exists(), len(audio))
		}
		var unsupported *structure.UnsupportedError
		got, err := in.RequireAudio("the upload-only format")
		if len(audio) > 0 {
			if err != nil || string(got) != string(audio) {
				t.Fatalf("RequireAudio = %d bytes, %v", len(got), err)
			}
		} else if !errors.As(err, &unsupported) || unsupported.Field != "audio" {
			t.Fatalf("RequireAudio on an address-only request = %v, want an UnsupportedError on audio", err)
		}
		link, err := in.RequireAudioURL("the address-only format")
		if address != "" {
			if err != nil || link != address {
				t.Fatalf("RequireAudioURL = %q, %v", link, err)
			}
		} else if !errors.As(err, &unsupported) || unsupported.Field != "audioUrl" {
			t.Fatalf("RequireAudioURL without an address = %v, want an UnsupportedError on audioUrl", err)
		}
	})
}
