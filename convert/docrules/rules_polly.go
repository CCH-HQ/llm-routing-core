// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"fmt"
	"slices"
	"unicode/utf8"
)

const (
	AmazonPollySpeech = "amazon_polly.audio.speech"
)

func init() {
	Register(amazonPollyRules()...)
}

func pollyEx(body string) []Example {
	return []Example{{Endpoint: AmazonPollySpeech, Body: body}}
}

func amazonPollyRules() []Rule {
	validOutputFormats := []string{"json", "mp3", "ogg_opus", "ogg_vorbis", "pcm"}
	validEngines := []string{"standard", "neural", "long-form", "generative"}
	return []Rule{
		{
			ID:        "polly.speech.required_fields_and_bounds",
			Source:    "https://docs.aws.amazon.com/polly/latest/dg/API_SynthesizeSpeech.html & limits.html",
			Quote:     "OutputFormat: Required (json | mp3 | ogg_opus | ogg_vorbis | pcm). Text: Required, minimum length 1, maximum 6000 total characters. VoiceId: Required. LexiconNames: Maximum number of 5 items.",
			Endpoints: []string{AmazonPollySpeech},
			Check: func(r Request) error {
				txt := r.Body.Get("Text")
				if !txt.Exists() || utf8.RuneCountInString(txt.String()) < 1 || utf8.RuneCountInString(txt.String()) > 6000 {
					return fmt.Errorf("polly Text missing, empty, or exceeds 6000 chars")
				}
				voice := r.Body.Get("VoiceId")
				if !voice.Exists() || len(voice.String()) < 1 {
					return fmt.Errorf("polly VoiceId missing or empty")
				}
				of := r.Body.Get("OutputFormat")
				if !of.Exists() || !slices.Contains(validOutputFormats, of.String()) {
					return fmt.Errorf("polly OutputFormat %q invalid or missing", of.String())
				}
				if eng := r.Body.Get("Engine"); eng.Exists() && !slices.Contains(validEngines, eng.String()) {
					return fmt.Errorf("polly Engine %q invalid", eng.String())
				}
				if lex := r.Body.Get("LexiconNames"); lex.IsArray() && len(lex.Array()) > 5 {
					return fmt.Errorf("polly LexiconNames length %d > 5", len(lex.Array()))
				}
				return nil
			},
			Valid: pollyEx(`{"Text":"Hello from Amazon Polly","VoiceId":"Joanna","OutputFormat":"mp3","Engine":"neural"}`),
			Invalid: []Example{
				{Endpoint: AmazonPollySpeech, Body: `{"Text":"","VoiceId":"Joanna","OutputFormat":"mp3"}`},
				{Endpoint: AmazonPollySpeech, Body: `{"Text":"Hi","OutputFormat":"mp3"}`},
				{Endpoint: AmazonPollySpeech, Body: `{"Text":"Hi","VoiceId":"Joanna","OutputFormat":"wav"}`},
				{Endpoint: AmazonPollySpeech, Body: `{"Text":"Hi","VoiceId":"Joanna","OutputFormat":"mp3","LexiconNames":["a","b","c","d","e","f"]}`},
			},
		},
		{
			ID:        "polly.speech.sample_rate_by_format",
			Source:    "https://docs.aws.amazon.com/polly/latest/dg/API_SynthesizeSpeech.html#polly-SynthesizeSpeech-request-SampleRate",
			Quote:     "Valid values for mp3 and ogg_vorbis are 8000, 16000, 22050, and 24000. Valid values for pcm are 8000 and 16000. Valid values for ogg_opus are 8000, 16000, and 24000.",
			Endpoints: []string{AmazonPollySpeech},
			Check: func(r Request) error {
				sr := r.Body.Get("SampleRate")
				if !sr.Exists() || sr.String() == "" {
					return nil
				}
				switch r.Body.Get("OutputFormat").String() {
				case "pcm":
					if !slices.Contains([]string{"8000", "16000"}, sr.String()) {
						return fmt.Errorf("pcm SampleRate %q not in {8000, 16000}", sr.String())
					}
				case "ogg_opus":
					if !slices.Contains([]string{"8000", "16000", "24000"}, sr.String()) {
						return fmt.Errorf("ogg_opus SampleRate %q not in {8000, 16000, 24000}", sr.String())
					}
				case "mp3", "ogg_vorbis":
					if !slices.Contains([]string{"8000", "16000", "22050", "24000"}, sr.String()) {
						return fmt.Errorf("%s SampleRate %q not in {8000, 16000, 22050, 24000}", r.Body.Get("OutputFormat").String(), sr.String())
					}
				}
				return nil
			},
			Valid: []Example{
				{Endpoint: AmazonPollySpeech, Body: `{"Text":"Hi","VoiceId":"Joanna","OutputFormat":"pcm","SampleRate":"16000"}`},
				{Endpoint: AmazonPollySpeech, Body: `{"Text":"Hi","VoiceId":"Joanna","OutputFormat":"ogg_opus","SampleRate":"24000"}`},
			},
			Invalid: []Example{
				{Endpoint: AmazonPollySpeech, Body: `{"Text":"Hi","VoiceId":"Joanna","OutputFormat":"pcm","SampleRate":"24000"}`},
			},
		},
	}
}
