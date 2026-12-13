// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import "testing"

func TestMiniMaxVideoSubmitContentSignal(t *testing.T) {
	keys := []string{
		"minimax.video.generate", "minimax.video.generate~v2", "minimax.video.prompt", "minimax.video.remix",
		"baiduvod.video.generate", "baiduvod.video.generate~aksk", "baiduvod.video.generate~v2", "baiduvod.video.generate~v2_aksk",
		"baiduvod.video.prompt", "baiduvod.video.prompt~aksk", "baiduvod.video.remix", "baiduvod.video.remix~aksk",
	}
	cases := []struct {
		body string
		want BodyVerdict
	}{
		{`{"task_id":"tsk-a1b2c3d4e5f6g7h8","base_resp":{"status_code":0,"status_msg":"success"}}`, BodyContent},
		{`{"task_id":"424010985738629"}`, BodyContent},
		{`{"task_id":"","base_resp":{"status_code":2013,"status_msg":"invalid params, model is required"}}`, BodyError},
		{`{"base_resp":{"status_code":1008,"status_msg":"insufficient balance"}}`, BodyError},
	}
	for _, key := range keys {
		ep := MustEndpoint(key)
		for _, c := range cases {
			if got := ClassifyBody(&ep.ContentSignal, []byte(c.body)); got != c.want {
				t.Errorf("%s: %s classified %v, want %v", key, c.body, got, c.want)
			}
		}
	}
}
