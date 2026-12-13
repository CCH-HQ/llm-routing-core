// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	GoogleCloudTTSSpeech        = "google.audio.speech~cloud_tts"
	GoogleCloudSTTTranscribe    = "google.audio.transcribe~cloud_stt"
	GoogleDiscoveryEngineRerank = "google.rerank.create~discovery_engine"
	GoogleModelArmorModeration  = "google.moderation.create~model_armor"
	GoogleVertexImagen          = "google.image.generate~vertex"
)

const (
	googleCloudTTSDoc   = "https://cloud.google.com/text-to-speech/docs/reference/rest/v1/text/synthesize"
	googleCloudTTSQuota = "https://cloud.google.com/text-to-speech/quotas"
	googleCloudSTTDoc   = "https://cloud.google.com/speech-to-text/v2/docs/reference/rest/v2/projects.locations.recognizers/recognize"
	googleRankDoc       = "https://cloud.google.com/generative-ai-app-builder/docs/ranking"
	googleModelArmorDoc = "https://docs.cloud.google.com/model-armor/reference/rest/v1/projects.locations.templates/sanitizeUserPrompt"
	googleImagenDoc     = "https://docs.cloud.google.com/vertex-ai/generative-ai/docs/model-reference/imagen-api"
)

func init() {
	Register(googleCloudServiceRules()...)
}

func googleCloudServiceRules() []Rule {
	audioEncodings := []string{"LINEAR16", "MP3", "OGG_OPUS", "MULAW", "ALAW", "PCM", "M4A"}

	return []Rule{

		googleRule("google.cloud_tts.synthesize_request",
			googleCloudTTSDoc+" & "+googleCloudTTSQuota,
			"The input size is limited to 5000 bytes; languageCode must not include a script tag; audioEncoding is required; speakingRate in the range [0.25, 2.0].",
			[]string{GoogleCloudTTSSpeech},
			func(req Request) error {
				root := req.Body
				inp := root.Get("input")
				if !inp.IsObject() {
					return errors.New("input object is required")
				}
				sources := 0
				for _, k := range []string{"text", "ssml", "markup", "multiSpeakerMarkup"} {
					if inp.Get(k).Exists() {
						sources++
					}
				}
				if sources != 1 {
					return fmt.Errorf("input must set exactly one of text, ssml, markup, or multiSpeakerMarkup; got %d", sources)
				}
				if t := inp.Get("text"); t.Exists() && len(t.String()) > 5000 {
					return fmt.Errorf("input.text is %d bytes, maximum is 5000", len(t.String()))
				}
				if p := inp.Get("prompt"); p.Exists() && len(p.String()) > 4000 {
					return fmt.Errorf("input.prompt is %d bytes, maximum is 4000", len(p.String()))
				}
				lang := strings.TrimSpace(root.Get("voice.languageCode").String())
				if lang == "" {
					return errors.New("voice.languageCode is required")
				}
				for i, sub := range strings.Split(lang, "-") {
					if i > 0 && len(sub) == 4 {
						return fmt.Errorf("voice.languageCode %q must not contain 4-letter ISO 15924 script subtag %q", lang, sub)
					}
				}
				enc := root.Get("audioConfig.audioEncoding").String()
				if !slices.Contains(audioEncodings, enc) {
					return fmt.Errorf("audioConfig.audioEncoding %q not in %v", enc, audioEncodings)
				}
				if sp := root.Get("audioConfig.speakingRate"); sp.Exists() {
					if sp.Type != gjson.Number || sp.Float() < 0.25 || sp.Float() > 2.0 {
						return fmt.Errorf("audioConfig.speakingRate %s outside [0.25, 2.0]", sp.Raw)
					}
				}
				return nil
			},
			[]string{`{"input":{"text":"Hello"},"voice":{"languageCode":"en-US","name":"en-US-Chirp3-HD-Kore"},"audioConfig":{"audioEncoding":"LINEAR16","speakingRate":1.0}}`},
			[]string{
				`{"input":{"text":"` + strings.Repeat("a", 5001) + `"},"voice":{"languageCode":"en-US"},"audioConfig":{"audioEncoding":"MP3"}}`,
				`{"input":{"text":"Hi"},"voice":{"languageCode":"zh-Hans-CN"},"audioConfig":{"audioEncoding":"MP3"}}`,
				`{"input":{"text":"Hi"},"voice":{"languageCode":"en-US"},"audioConfig":{"audioEncoding":"MP3","speakingRate":3.5}}`,
				`{"input":{"text":"Hi"},"voice":{"languageCode":"en-US"},"audioConfig":{"audioEncoding":"FLAC"}}`,
			}),

		googleRule("google.cloud_stt.recognize_request",
			googleCloudSTTDoc,
			"audio_source must set exactly one of content (base64) or uri (gs://bucket/object); config.languageCodes is required.",
			[]string{GoogleCloudSTTTranscribe},
			func(req Request) error {
				root := req.Body
				hasContent := root.Get("content").Exists()
				hasURI := root.Get("uri").Exists()
				if hasContent == hasURI {
					return errors.New("exactly one of content or uri must be set")
				}
				if hasContent {
					raw := root.Get("content").String()
					decoded, err := base64.StdEncoding.DecodeString(raw)
					if err != nil {
						return fmt.Errorf("content is not valid base64: %w", err)
					}
					if len(decoded) > 10*1024*1024 {
						return fmt.Errorf("content decoded size %d exceeds 10 MiB", len(decoded))
					}
				}
				if hasURI && !strings.HasPrefix(root.Get("uri").String(), "gs://") {
					return fmt.Errorf("uri %q must start with gs://", root.Get("uri").String())
				}
				langs := root.Get("config.languageCodes")
				if !langs.IsArray() || len(langs.Array()) == 0 {
					return errors.New("config.languageCodes must be a non-empty array")
				}
				if root.Get("config.autoDecodingConfig").Exists() && root.Get("config.explicitDecodingConfig").Exists() {
					return errors.New("autoDecodingConfig and explicitDecodingConfig are mutually exclusive")
				}
				return nil
			},
			[]string{
				`{"config":{"model":"chirp_2","languageCodes":["en-US"],"autoDecodingConfig":{}},"content":"UklGRg=="}`,
				`{"config":{"model":"chirp_2","languageCodes":["auto"],"autoDecodingConfig":{}},"uri":"gs://my-bucket/sample.flac"}`,
			},
			[]string{
				`{"config":{"model":"chirp_2","languageCodes":["en-US"]},"uri":"https://example.com/sample.wav"}`,
				`{"config":{"model":"chirp_2","languageCodes":["en-US"]},"content":"UklGRg==","uri":"gs://my-bucket/sample.flac"}`,
				`{"config":{"model":"chirp_2","languageCodes":[]},"content":"UklGRg=="}`,
			}),

		googleRule("google.discovery_engine.rank_request",
			googleRankDoc,
			"A maximum of 1000 records per RankRequest; at least one of title or content must be set on each record.",
			[]string{GoogleDiscoveryEngineRerank},
			func(req Request) error {
				root := req.Body
				if !root.Get("query").Exists() || root.Get("query").Type != gjson.String {
					return errors.New("query string is required")
				}
				recs := root.Get("records")
				if !recs.IsArray() || len(recs.Array()) == 0 || len(recs.Array()) > 1000 {
					return fmt.Errorf("records must be a non-empty array of at most 1000 items")
				}
				seen := map[string]bool{}
				for i, r := range recs.Array() {
					id := r.Get("id").String()
					if id == "" || seen[id] {
						return fmt.Errorf("records[%d].id %q must be non-empty and unique", i, id)
					}
					seen[id] = true
					if r.Get("title").String() == "" && r.Get("content").String() == "" {
						return fmt.Errorf("records[%d] must set non-empty title or content", i)
					}
				}
				if topN := root.Get("topN"); topN.Exists() && (topN.Type != gjson.Number || topN.Int() <= 0) {
					return fmt.Errorf("topN %s must be a positive integer", topN.Raw)
				}
				return nil
			},
			[]string{`{"model":"semantic-ranker-default@latest","query":"rust","records":[{"id":"0","content":"systems language"}],"topN":1}`},
			[]string{
				`{"query":"rust","records":[]}`,
				`{"query":"rust","records":[{"id":"0","content":""}]}`,
				`{"query":"rust","records":[{"id":"0","content":"a"},{"id":"0","content":"b"}]}`,
			}),

		googleRule("google.model_armor.sanitize_request",
			googleModelArmorDoc,
			"userPromptData is required and must set exactly one of text or byteItem.",
			[]string{GoogleModelArmorModeration},
			func(req Request) error {
				item := req.Body.Get("userPromptData")
				if !item.IsObject() {
					return errors.New("userPromptData object is required")
				}
				hasText := item.Get("text").Exists() && item.Get("text").Type == gjson.String
				hasBytes := item.Get("byteItem").IsObject()
				if hasText == hasBytes {
					return errors.New("userPromptData must set exactly one of text or byteItem")
				}
				return nil
			},
			[]string{`{"userPromptData":{"text":"check this user prompt"}}`},
			[]string{
				`{}`,
				`{"userPromptData":{}}`,
				`{"userPromptData":{"text":"hi","byteItem":{"byteDataType":"PDF","byteData":"JVBERi0="}}}`,
			}),

		googleRule("google.imagen.seed_watermark",
			googleImagenDoc,
			"seed accepted integer values: 1 - 2147483647; you must set addWatermark: false to use this field.",
			[]string{GoogleVertexImagen},
			func(req Request) error {
				seed := req.Body.Get("parameters.seed")
				if !seed.Exists() {
					return nil
				}
				if seed.Type != gjson.Number || seed.Int() < 1 || seed.Int() > 2147483647 {
					return fmt.Errorf("parameters.seed %s outside [1, 2147483647]", seed.Raw)
				}
				wm := req.Body.Get("parameters.addWatermark")
				if !wm.IsBool() || wm.Bool() {
					return errors.New("parameters.addWatermark must be explicitly false when parameters.seed is set")
				}
				return nil
			},
			[]string{`{"instances":[{"prompt":"a lantern"}],"parameters":{"seed":42,"addWatermark":false}}`},
			[]string{
				`{"instances":[{"prompt":"a lantern"}],"parameters":{"seed":42}}`,
				`{"instances":[{"prompt":"a lantern"}],"parameters":{"seed":42,"addWatermark":true}}`,
				`{"instances":[{"prompt":"a lantern"}],"parameters":{"seed":0,"addWatermark":false}}`,
			}),
	}
}
