// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func TestAliyunYikeVideoTaskCodec(t *testing.T) {
	codec, err := Lookup("aliyun_yike.video.generate")
	require.NoError(t, err)

	// Submit success
	id, snap, err := codec.DecodeSubmit(Response{
		Status: 200,
		Body:   []byte(`{"JobId":"ag_vid_001","RequestId":"req-1"}`),
	})
	require.NoError(t, err)
	require.Equal(t, "ag_vid_001", id)
	require.Equal(t, ext.TaskStatusStateQueued, snap.Status.State)
	require.Equal(t, "Created", snap.UpstreamStatus)

	// Submit POP error must wrap ErrSubmitRejected so async holds are released immediately
	_, _, err = codec.DecodeSubmit(Response{
		Status: 400,
		Body:   []byte(`{"Code":"InvalidParameter","Message":"Model is required","RequestId":"req-err"}`),
	})
	require.Error(t, err)
	require.ErrorIs(t, err, ErrSubmitRejected)
	require.Contains(t, err.Error(), "InvalidParameter")

	bound := Bound{PublicID: "task_123", UpstreamTaskID: "ag_vid_001"}

	// Poll call encoding
	pollCall, err := codec.EncodeStatus(bound)
	require.NoError(t, err)
	require.Equal(t, "aliyun_yike.video.get", pollCall.EndpointKey)
	require.Equal(t, "ag_vid_001", pollCall.Query.Get("JobId"))

	// Cancel call encoding
	cancelCall, err := codec.EncodeCancel(bound)
	require.NoError(t, err)
	require.Equal(t, "aliyun_yike.video.cancel", cancelCall.EndpointKey)
	require.Equal(t, "ag_vid_001", cancelCall.Query.Get("JobId"))

	// Queuing -> Executing -> Finished (JSON-stringified Output)
	snap, err = codec.DecodeStatus(bound, Response{
		Status: 200,
		Body:   []byte(`{"RequestId":"r2","VideoGenerationJob":{"JobId":"ag_vid_001","Status":"Queuing"}}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateQueued, snap.Status.State)

	snap, err = codec.DecodeStatus(bound, Response{
		Status: 200,
		Body:   []byte(`{"RequestId":"r3","VideoGenerationJob":{"JobId":"ag_vid_001","Status":"Executing"}}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateRunning, snap.Status.State)

	snap, err = codec.DecodeStatus(bound, Response{
		Status: 200,
		Body: []byte(`{
			"RequestId": "r4",
			"VideoGenerationJob": {
				"JobId": "ag_vid_001",
				"Status": "Finished",
				"Resolution": "720P",
				"AspectRatio": "16:9",
				"Duration": "5",
				"Output": "{\"Medias\":[{\"MediaId\":\"m_1\",\"OutputUrl\":\"https://oss.example.com/out.mp4\"}]}"
			}
		}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateSucceeded, snap.Status.State)
	require.Len(t, snap.Assets, 1)
	require.Equal(t, ext.MediaAssetRoleVideo, snap.Assets[0].Role)
	require.Equal(t, "https://oss.example.com/out.mp4", *snap.Assets[0].UpstreamURL)
	require.NotNil(t, snap.Assets[0].DurationMillis)
	require.Equal(t, int64(5000), *snap.Assets[0].DurationMillis)
	require.NotNil(t, snap.Assets[0].Width)
	require.Equal(t, int64(1280), *snap.Assets[0].Width)
	require.Equal(t, int64(720), *snap.Assets[0].Height)
	require.NotNil(t, snap.Usage)

	// Failed
	snap, err = codec.DecodeStatus(bound, Response{
		Status: 200,
		Body:   []byte(`{"RequestId":"r5","VideoGenerationJob":{"JobId":"ag_vid_001","Status":"Failed","ErrorMessage":"Content policy violation"}}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateFailed, snap.Status.State)
	require.Equal(t, "Content policy violation", *snap.Status.ErrorMessage)
	require.Equal(t, ext.TaskStatusFailureClassContentRejected, *snap.Status.FailureClass)

	// Canceled
	snap, err = codec.DecodeStatus(bound, Response{
		Status: 200,
		Body:   []byte(`{"RequestId":"r6","VideoGenerationJob":{"JobId":"ag_vid_001","Status":"Canceled"}}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateCancelled, snap.Status.State)
}

func TestAliyunYikeImageTaskCodec(t *testing.T) {
	codec, err := Lookup("aliyun_yike.image.generate")
	require.NoError(t, err)

	id, snap, err := codec.DecodeSubmit(Response{
		Status: 200,
		Body:   []byte(`{"JobId":"ag_img_001","RequestId":"req-img-1"}`),
	})
	require.NoError(t, err)
	require.Equal(t, "ag_img_001", id)
	require.Equal(t, ext.TaskStatusStateQueued, snap.Status.State)

	_, _, err = codec.DecodeSubmit(Response{
		Status: 400,
		Body:   []byte(`{"Code":"InvalidParameter.Model","Message":"unknown image model","RequestId":"req-img-err"}`),
	})
	require.ErrorIs(t, err, ErrSubmitRejected)
	require.Contains(t, err.Error(), "InvalidParameter.Model")

	bound := Bound{PublicID: "task_img_1", UpstreamTaskID: "ag_img_001"}

	pollCall, err := codec.EncodeStatus(bound)
	require.NoError(t, err)
	require.Equal(t, "aliyun_yike.image.get", pollCall.EndpointKey)
	require.Equal(t, "ag_img_001", pollCall.Query.Get("JobId"))

	cancelCall, err := codec.EncodeCancel(bound)
	require.NoError(t, err)
	require.Equal(t, "aliyun_yike.image.cancel", cancelCall.EndpointKey)
	require.Equal(t, "ag_img_001", cancelCall.Query.Get("JobId"))

	// Finished with 2 images in JSON-stringified Output
	snap, err = codec.DecodeStatus(bound, Response{
		Status: 200,
		Body: []byte(`{
			"RequestId": "req-img-2",
			"ImageGenerationJob": {
				"JobId": "ag_img_001",
				"Status": "Finished",
				"Resolution": "2K",
				"AspectRatio": "16:9",
				"Output": "{\"Medias\":[{\"MediaId\":\"i1\",\"OutputUrl\":\"https://oss.example.com/1.png\"},{\"MediaId\":\"i2\",\"OutputUrl\":\"https://oss.example.com/2.png\"}]}"
			}
		}`),
	})
	require.NoError(t, err)
	require.Equal(t, ext.TaskStatusStateSucceeded, snap.Status.State)
	require.Len(t, snap.Assets, 2)
	require.Equal(t, ext.MediaAssetRoleImage, snap.Assets[0].Role)
	require.Equal(t, "https://oss.example.com/1.png", *snap.Assets[0].UpstreamURL)
	require.Equal(t, "https://oss.example.com/2.png", *snap.Assets[1].UpstreamURL)
	require.NotNil(t, snap.Usage)
	require.Equal(t, int64(2), *snap.Usage.Ext.ImageOutputCount)
}
