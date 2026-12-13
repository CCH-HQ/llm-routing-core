// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package siliconflowspeech_test

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestSiliconFlowSpeechBinaryResponseWire(t *testing.T) {
	t.Parallel()
	codec, err := convert.NewDefault().Codec("siliconflow_speech")
	if err != nil {
		t.Fatal(err)
	}
	reqWire := &structure.Wire{Body: []byte(`{"model":"FunAudioLLM/CosyVoice2-0.5B","input":"hello","voice":"FunAudioLLM/CosyVoice2-0.5B:alex","response_format":"pcm","sample_rate":24000}`)}
	call := structure.Call{Model: "FunAudioLLM/CosyVoice2-0.5B", Endpoint: "siliconflow.audio.speech", Request: reqWire}

	pcmBytes := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06}
	upWire := &structure.Wire{
		Binary: pcmBytes,
		Header: http.Header{"Content-Type": {"audio/pcm"}},
	}
	resp, _, err := codec.DecodeResponse(call, upWire)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}

	outWire, _, err := codec.EncodeResponse(call, resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if !bytes.Equal(outWire.Binary, pcmBytes) {
		t.Fatalf("outWire.Binary = %v, want %v", outWire.Binary, pcmBytes)
	}
	if got := outWire.Header.Get("Content-Type"); got != "audio/pcm" {
		t.Fatalf("Content-Type = %q, want audio/pcm (without ;rate parameter)", got)
	}
}
