// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package falvideo_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
)

const endpoint = "fal.video.generate~app4"

func TestRoundTrip(t *testing.T) {
	body := `{"prompt":"a red fox in snow","image_url":"https://example.com/fox.png","aspect_ratio":"16:9","duration":"5s","seed":9,"negative_prompt":"blur","cfg_scale":0.5}`
	formattest.JSONEqual(t, body, string(formattest.RoundTrip(t, endpoint, "fal-ai/kling-video/v2.5-turbo/pro", body)))
}

func TestCrossFormat(t *testing.T) {
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"waves","seconds":"8","size":"1280x720"}`)
	wire, _ := formattest.MustEncode(t, endpoint, "fal-ai/kling-video/v2.5-turbo/pro", "openai_video", req)
	formattest.JSONEqual(t, `{"prompt":"waves","duration":"8s","resolution":"720p"}`, string(wire.Body))
}
