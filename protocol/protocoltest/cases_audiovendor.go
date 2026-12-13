// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func audioVendorCases() []ConversionCase {
	samples := map[string]string{
		"elevenlabs":       `{"language_code":"en","language_probability":0.98,"text":"hello","words":[{"text":"hello","type":"word","start":0,"end":0.5,"logprob":0}]}`,
		"deepgram":         `{"metadata":{"duration":0.5,"channels":1},"results":{"channels":[{"alternatives":[{"transcript":"hello","confidence":0.9,"words":[]}]}]}}`,
		"volcspeech":       `{"audio_info":{"duration":500},"result":{"text":"你好","utterances":[{"text":"你好","start_time":0,"end_time":500,"definite":true,"words":[]}]}}`,
		"assemblyai":       `{"id":"5551722-f677-48a6-9287-39c0aafd9ac1","status":"completed","text":"hello","audio_duration":1,"words":[{"text":"hello","start":0,"end":500,"confidence":0.9}]}`,
		"google_cloud_tts": `{"audioContent":"UklGRiQAAABXQVZFZm10IBAAAAABAAEAQB8AAIA+AAACABAAZGF0YQAAAAA="}`,
		"google_cloud_stt": `{"results":[{"alternatives":[{"transcript":"hello","confidence":0.98,"words":[{"word":"hello","startOffset":"0.000s","endOffset":"0.500s"}]}],"languageCode":"en-US"}],"metadata":{"totalBilledDuration":"1.000s"}}`,
		"polly":            "ID3\x04\x00\x00\x00\x00\x00\x00",
	}
	var out []ConversionCase
	for _, p := range []string{"assemblyai", "deepgram", "elevenlabs", "google_cloud_stt", "google_cloud_tts", "polly", "volcspeech"} {
		out = append(out,
			ConversionCase{
				Name: p + "/decode_request/unsupported", Protocol: p, Direction: DirDecodeRequest,
				Field: "DecodeRequest 拒绝", SourceRef: "vendorformat/base.go(音频请求由端点目录识别)",
				WireBody: `{"text":"x"}`, WantErr: true,
			},
			ConversionCase{
				Name: p + "/encode_request/unsupported", Protocol: p, Direction: DirEncodeRequest,
				Field: "EncodeRequest 拒绝", SourceRef: "audiovendor/adapter.go(跨格式请求由 pkg/convert 编码)",
				NewRequest: func() *canonical.Request { return &canonical.Request{Model: "m"} },
				WantErr:    true,
			},
			ConversionCase{
				Name: p + "/decode_response/shallow", Protocol: p, Direction: DirDecodeResponse,
				Field: "同格式响应原样透传", SourceRef: "audiovendor/adapter.go",
				WireBody: samples[p],
				CheckResponse: func(t *testing.T, resp *canonical.Response) {
					assert.True(t, resp.Shallow)
					assert.Equal(t, canonical.Usage{}, resp.Usage)
				},
			},
			ConversionCase{
				Name: p + "/encode_response/unsupported", Protocol: p, Direction: DirEncodeResponse,
				Field: "EncodeResponse 拒绝", SourceRef: "audiovendor/adapter.go(跨格式响应由 pkg/convert 编码)",
				NewResponse: func() *canonical.Response { return &canonical.Response{} },
				WantErr:     true,
			},
		)
	}
	return out
}
