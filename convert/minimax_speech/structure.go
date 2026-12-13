// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package minimaxspeech provides minimaxspeech primitives.
package minimaxspeech

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath       = "pkg/convert/minimax_speech."
	namespace     = "minimax"
	AsyncEndpoint = "minimax.audio.speech~async"
)

var formats = []string{"mp3", "pcm", "flac", "wav", "pcmu_raw", "pcmu_wav", "opus"}

var (
	sampleRates     = []int{8000, 16000, 22050, 24000, 32000, 44100}
	opusSampleRates = []int{8000, 12000, 16000, 24000, 48000}
)

var bodyOptions = []string{"voice_setting", "audio_setting", "pronunciation_dict", "timbre_weights", "voice_modify", "subtitle_enable", "aigc_watermark"}

var asyncBodyOptions = []string{"voice_setting", "audio_setting", "pronunciation_dict", "timbre_weights", "voice_modify"}

func upstreamAudio(want audioformat.SpeechOutput) (string, int) {
	switch want.Format {
	case audioformat.FormatMP3, audioformat.FormatFLAC:
		return want.Format, 0
	case audioformat.FormatPCM, audioformat.FormatWAV:
		rate := want.SampleRate
		if !slices.Contains(sampleRates, rate) {
			rate = audioformat.DefaultSampleRate
		}
		return want.Format, rate
	case audioformat.FormatOpus:
		rate := want.SampleRate
		if !slices.Contains(opusSampleRates, rate) {
			rate = audioformat.DefaultSampleRate
		}
		return audioformat.FormatOpus, rate
	case audioformat.FormatMulaw:
		return "pcmu_raw", 8000
	default:
		return audioformat.FormatPCM, audioformat.DefaultSampleRate
	}
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	c := x.Canonical
	po := c.Get("providerOptions." + namespace)
	async := x.Call.Endpoint == AsyncEndpoint
	voice := c.Get("voice").String()
	if voice == "" && !po.Get("voice_setting.voice_id").Exists() && !po.Get("timber_weights").Exists() && !po.Get("timbre_weights").Exists() {
		return &structure.UnsupportedError{Field: "voice", Reason: "MiniMax T2A needs a voice_id"}
	}
	want, generic := audioformat.RequestedSpeech(c)
	if !generic {
		return audioformat.UnsupportedFormat(want.Format)
	}
	format, rate := upstreamAudio(want)
	body := map[string]any{"text": c.Get("text").String()}
	if !async {
		body["output_format"] = "hex"
		body["stream"] = false
	}
	voiceSetting := map[string]any{}
	if voice != "" {
		voiceSetting["voice_id"] = voice
	}
	if v := c.Get("speed"); v.Exists() {
		voiceSetting["speed"] = json.RawMessage(v.Raw)
	}
	body["voice_setting"] = voiceSetting
	sampleRateKey := "sample_rate"
	if async {
		sampleRateKey = "audio_sample_rate"
	}
	audioSetting := map[string]any{"format": format, "channel": 1}
	if rate > 0 {
		audioSetting[sampleRateKey] = rate
	}
	body["audio_setting"] = audioSetting
	if v := c.Get("language"); v.Type == gjson.String {
		body["language_boost"] = v.Str
	}
	for k, v := range body {
		if err := x.Wire.Set(k, v); err != nil {
			return err
		}
	}
	allowed := bodyOptions
	if async {
		allowed = asyncBodyOptions
	}
	for _, k := range allowed {
		v := po.Get(k)
		if (!v.Exists() || v.Type == gjson.Null) && k == "timbre_weights" {
			v = po.Get("timber_weights")
		}
		if !v.Exists() || v.Type == gjson.Null {
			continue
		}
		if v.IsObject() {
			for name, member := range v.Map() {
				target := name
				if k == "audio_setting" {
					if async && name == "sample_rate" {
						target = "audio_sample_rate"
					} else if !async && name == "audio_sample_rate" {
						target = "sample_rate"
					}
				}
				if err := x.Wire.SetRaw(k+"."+target, []byte(member.Raw)); err != nil {
					return err
				}
			}
			continue
		}
		if err := x.Wire.SetRaw(k, []byte(v.Raw)); err != nil {
			return err
		}
	}
	if v := po.Get("language_boost"); v.Type == gjson.String {
		if err := x.Wire.Set("language_boost", v.Str); err != nil {
			return err
		}
	}
	if c.Get("instructions").Exists() {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "instructions", Details: "MiniMax T2A has no instructions field; use voice_setting.emotion through providerOptions.minimax."})
	}
	return nil
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	w, c := x.Wire, x.Canonical
	text := w.Get("text")
	if text.Type != gjson.String {
		if w.Get("text_file_id").Exists() {
			return &structure.UnsupportedError{Field: "text_file_id", Reason: "MiniMax text_file_id references a file uploaded to the MiniMax account and cannot be sent to another endpoint"}
		}
		return fmt.Errorf("text must be a string")
	}
	if of := w.Get("output_format"); of.Exists() && of.String() != "hex" {
		return &structure.UnsupportedError{Field: "output_format", Reason: "MiniMax T2A requests that ask for a download url can only go to MiniMax"}
	}
	if err := c.Set("text", text.Str); err != nil {
		return err
	}
	if v := w.Get("voice_setting.voice_id"); v.Type == gjson.String {
		if err := c.Set("voice", v.Str); err != nil {
			return err
		}
	}
	if v := w.Get("voice_setting.speed"); v.Type == gjson.Number {
		if err := c.SetRaw("speed", []byte(v.Raw)); err != nil {
			return err
		}
	}
	if v := w.Get("language_boost"); v.Type == gjson.String {
		if err := c.Set("language", v.Str); err != nil {
			return err
		}
	}
	rawFormat := "mp3"
	if v := w.Get("audio_setting.format"); v.Type == gjson.String {
		rawFormat = v.Str
	}
	if !slices.Contains(formats, rawFormat) {
		return fmt.Errorf("audio_setting.format %q is not a MiniMax format", rawFormat)
	}
	out := minimaxFormatOutput(rawFormat, readSampleRate(w))
	if err := audioformat.SetRequestedSpeech(c, out); err != nil {
		return err
	}
	opts := map[string]any{}
	for _, k := range append(bodyOptions, "language_boost") {
		if v := w.Get(k); v.Exists() && v.Type != gjson.Null {
			opts[k] = json.RawMessage(v.Raw)
		}
	}
	if _, has := opts["timbre_weights"]; !has {
		if v := w.Get("timber_weights"); v.Exists() && v.Type != gjson.Null {
			opts["timbre_weights"] = json.RawMessage(v.Raw)
		}
	}
	if len(opts) == 0 {
		return nil
	}
	return c.Set("providerOptions."+namespace, opts)
}

func readSampleRate(w *structure.Wire) int {
	if w == nil {
		return 0
	}
	rate := int(w.Get("audio_setting.audio_sample_rate").Int())
	if rate == 0 {
		rate = int(w.Get("audio_setting.sample_rate").Int())
	}
	return rate
}

func minimaxFormatOutput(rawFormat string, rate int) audioformat.SpeechOutput {
	switch rawFormat {
	case "pcmu_raw":
		return audioformat.SpeechOutput{Format: audioformat.FormatMulaw, SampleRate: 8000}
	case "pcmu_wav":
		return audioformat.SpeechOutput{Format: audioformat.FormatWAV, SampleRate: 8000}
	case audioformat.FormatPCM:
		if rate == 0 {
			rate = 32000
		}
		return audioformat.SpeechOutput{Format: audioformat.FormatPCM, SampleRate: rate}
	default:
		return audioformat.SpeechOutput{Format: rawFormat, SampleRate: rate}
	}
}

func requestedOutput(w *structure.Wire) audioformat.SpeechOutput {
	if w == nil {
		return audioformat.SpeechOutput{Format: audioformat.FormatMP3}
	}
	rawFormat := audioformat.FormatMP3
	if v := w.Get("audio_setting.format"); v.Type == gjson.String {
		rawFormat = v.Str
	}
	return minimaxFormatOutput(rawFormat, readSampleRate(w))
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	if len(x.Wire.Binary) > 0 {
		out := requestedOutput(x.Call.Request)
		mediaType := audioformat.UpstreamMediaType(x.Wire.Header.Get("Content-Type"), out)
		return audioformat.SetSpeechAudio(x.Canonical, x.Wire.Binary, mediaType)
	}
	w := gjson.ParseBytes(x.Wire.Body)
	if code := w.Get("base_resp.status_code"); code.Exists() && code.Int() != 0 {
		return fmt.Errorf("minimax t2a failed: status_code %d: %s", code.Int(), w.Get("base_resp.status_msg").String())
	}
	audio, err := hex.DecodeString(w.Get("data.audio").String())
	if err != nil {
		return fmt.Errorf("data.audio is not hex: %w", err)
	}
	out := requestedOutput(x.Call.Request)
	if f := w.Get("extra_info.audio_format"); f.Type == gjson.String && slices.Contains(formats, f.Str) {
		out.Format = f.Str
	}
	if r := w.Get("extra_info.audio_sample_rate"); r.Type == gjson.Number && r.Int() > 0 && (out.Format == audioformat.FormatPCM || out.Format == audioformat.FormatWAV) {
		out.SampleRate = int(r.Int())
	}
	if err := audioformat.SetSpeechAudio(x.Canonical, audio, out.MediaType()); err != nil {
		return err
	}
	if u := w.Get("extra_info"); u.IsObject() {
		return x.Canonical.SetRaw("usage", []byte(u.Raw))
	}
	return nil
}

type t2aData struct {
	Audio  string `json:"audio"`
	Status int    `json:"status"`
}

type t2aExtra struct {
	AudioLength     *int64 `json:"audio_length,omitempty"`
	AudioSampleRate int    `json:"audio_sample_rate,omitempty"`
	AudioSize       int    `json:"audio_size"`
	AudioFormat     string `json:"audio_format"`
	AudioChannel    int    `json:"audio_channel"`
	UsageCharacters *int64 `json:"usage_characters,omitempty"`
}

type t2aBaseResp struct {
	StatusCode int    `json:"status_code"`
	StatusMsg  string `json:"status_msg"`
}

type t2aResponse struct {
	Data      t2aData     `json:"data"`
	ExtraInfo t2aExtra    `json:"extra_info"`
	BaseResp  t2aBaseResp `json:"base_resp"`
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	audio, mediaType, err := audioformat.SpeechAudio(x.Canonical)
	if err != nil {
		return err
	}
	got, _ := audioformat.ParseMediaType(mediaType)
	extra := t2aExtra{AudioSize: len(audio), AudioFormat: got.Format, AudioChannel: 1, AudioSampleRate: got.SampleRate}
	if v := x.Canonical.Get("usage.audio_length"); v.Type == gjson.Number {
		extra.AudioLength = structure.Ptr(v.Int())
	}
	if v := x.Canonical.Get("usage.usage_characters"); v.Type == gjson.Number {
		extra.UsageCharacters = structure.Ptr(v.Int())
	}
	return audioformat.SetJSON(x.Wire, t2aResponse{
		Data:      t2aData{Audio: hex.EncodeToString(audio), Status: 2},
		ExtraInfo: extra,
		BaseResp:  t2aBaseResp{StatusCode: 0, StatusMsg: "success"},
	})
}

// Register handles register.
func Register(r *structure.Registry) {
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
}
