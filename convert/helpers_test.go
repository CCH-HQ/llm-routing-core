// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// engine is the default conversion engine shared by all tests in this package.
var engine = convert.NewDefault()

type speechCanonical struct {
	voice, language, instructions, outputFormat string
	speed                                       *float64
	sampleRate                                  int
	providerOptions                             map[string]string
}

func (s speechCanonical) request(text string) *composite.Request {
	opts := v4.SpeechModelCallOptions{Text: text, Speed: s.speed}
	for _, f := range []struct {
		value  string
		target **string
	}{{s.voice, &opts.Voice}, {s.language, &opts.Language}, {s.instructions, &opts.Instructions}, {s.outputFormat, &opts.OutputFormat}} {
		if f.value != "" {
			*f.target = structure.Ptr(f.value)
		}
	}
	for namespace, raw := range s.providerOptions {
		if opts.ProviderOptions == nil {
			opts.ProviderOptions = map[string]json.RawMessage{}
		}
		opts.ProviderOptions[namespace] = json.RawMessage(raw)
	}
	req := &composite.Request{Kind: composite.KindSpeech, Speech: &composite.SpeechRequest{SpeechModelCallOptions: opts}}
	if s.outputFormat != "" {
		out := &ext.AudioOutputRequest{Format: structure.Ptr(s.outputFormat)}
		if s.sampleRate > 0 {
			out.SampleRate = structure.Ptr(int64(s.sampleRate))
		}
		req.Speech.Ext = &composite.RequestExt{AudioOutputRequest: out}
	}
	return req
}

func normalizeJSON(s string) string {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}
