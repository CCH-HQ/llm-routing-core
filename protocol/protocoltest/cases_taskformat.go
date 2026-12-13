// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func taskFormatCases() []ConversionCase {
	samples := map[string]string{
		"luma":      `{"id":"d1968551-6113-4b46-b567-09210c2e79b0","state":"queued","created_at":"2024-09-04T20:20:08.123Z"}`,
		"tripo":     `{"code":0,"data":{"task_id":"1ec04ced-4b87-44f6-a296-beee80777941"}}`,
		"meshy":     `{"result":"018a210d-8ba4-705c-b111-1f1776f7f578"}`,
		"hunyuan3d": `{"Response":{"JobId":"1357237233311637504","RequestId":"173f8c3b-d559-4e17-aac7-4e42303773ac"}}`,
		"rodin":     `{"error":null,"message":"Submitted.","uuid":"123e4567-e89b-12d3-a456-426614174000","jobs":{"uuids":["a1"],"subscription_key":"key"}}`,
	}
	var out []ConversionCase
	for _, p := range []string{"hunyuan3d", "luma", "meshy", "rodin", "tripo"} {
		body := samples[p]
		out = append(out,
			ConversionCase{
				Name: p + "/decode_request/unsupported", Protocol: p, Direction: DirDecodeRequest,
				Field: "DecodeRequest 拒绝", SourceRef: "vendorformat/base.go(任务请求由端点目录识别)",
				WireBody: `{"prompt":"x"}`, WantErr: true,
			},
			ConversionCase{
				Name: p + "/encode_request/unsupported", Protocol: p, Direction: DirEncodeRequest,
				Field: "EncodeRequest 拒绝", SourceRef: "taskformat/taskformat.go(跨格式请求由 pkg/convert 编码)",
				NewRequest: func() *canonical.Request { return &canonical.Request{Model: "m"} },
				WantErr:    true,
			},
			ConversionCase{
				Name: p + "/decode_response/task_object_is_shallow", Protocol: p, Direction: DirDecodeResponse,
				Field: "任务对象原样透传", SourceRef: "taskformat/taskformat.go",
				WireBody: body,
				CheckResponse: func(t *testing.T, resp *canonical.Response) {
					assert.True(t, resp.Shallow)
					assert.Equal(t, canonical.Usage{}, resp.Usage)
				},
			},
			ConversionCase{
				Name: p + "/decode_response/not_an_object", Protocol: p, Direction: DirDecodeResponse,
				Field: "响应体不是 JSON 对象", SourceRef: "taskformat/taskformat.go",
				WireBody: `["x"]`, WantErr: true,
			},
			ConversionCase{
				Name: p + "/encode_response/unsupported", Protocol: p, Direction: DirEncodeResponse,
				Field: "EncodeResponse 拒绝", SourceRef: "taskformat/taskformat.go(跨格式任务对象由客户端任务编解码生成)",
				NewResponse: func() *canonical.Response { return &canonical.Response{} },
				WantErr:     true,
			},
		)
	}
	return out
}
