// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"math"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func TestMediaTaskBoundsPredictedVideoCountAndOverflowsCleanly(t *testing.T) {
	// 1. Huge client N must not OOM-allocate segments.
	u := predict(t, "openai.video.generate", videoReq("sora-2", func(v *composite.VideoRequest) {
		v.N = 1_000_000_000
	}))
	if len(u.Ext.VideoOutputs) != int(maxPredictedVideoOutputs) {
		t.Fatalf("VideoOutputs len = %d, want capped %d", len(u.Ext.VideoOutputs), maxPredictedVideoOutputs)
	}

	// 2. Ark video token prediction with huge resolution/duration saturates positive instead of wrapping negative.
	arkU := predict(t, "ark.video.generate", videoReq("doubao-seedance-2-0", func(v *composite.VideoRequest) {
		v.Resolution = ptr("100000000x100000000")
		v.Duration = seconds("1000000")
		v.N = 100
	}))
	if arkU.Tokens.OutputTokens.Total == nil || *arkU.Tokens.OutputTokens.Total != math.MaxInt64 {
		t.Fatalf("arkVideo OutputTokens.Total = %v, want MaxInt64", arkU.Tokens.OutputTokens.Total)
	}

	// 3. rational/scaled rejects exponent bombs and saturates >int64 values cleanly.
	if _, ok := rational(gjson.Parse(`"1e100000000"`)); ok {
		t.Fatal("rational accepted 1e100000000 exponent bomb")
	}
	if n, ok := scaled(gjson.Parse(`"1e30"`), 1000); !ok || n != math.MaxInt64 {
		t.Fatalf("scaled(1e30, 1000) = (%d, %v), want (MaxInt64, true)", n, ok)
	}

	// 4. falImageResult preserves 128-bit intermediate precision and saturates on >MaxInt64 megapixelMillis.
	snapExact := falImageResult(gjson.Parse(`{"images":[{"url":"https://cdn.example/a.png","width":4294967296,"height":4294967296}]}`))
	if snapExact.Usage == nil || snapExact.Usage.Ext.ImageOutputMegapixelMillis == nil || *snapExact.Usage.Ext.ImageOutputMegapixelMillis != 18446744073709552 {
		t.Fatalf("falImageResult 2^32x2^32 ImageOutputMegapixelMillis = %v, want 18446744073709552", snapExact.Usage)
	}
	snap := falImageResult(gjson.Parse(`{"images":[{"url":"https://cdn.example/a.png","width":1099511627776,"height":1099511627776}]}`))
	if snap.Usage == nil || snap.Usage.Ext.ImageOutputMegapixelMillis == nil || *snap.Usage.Ext.ImageOutputMegapixelMillis != math.MaxInt64 {
		t.Fatalf("falImageResult ImageOutputMegapixelMillis = %v, want MaxInt64", snap.Usage)
	}

	// 5. arkSnapshot ignores negative completion_tokens instead of emitting negative output or inflated input tokens.
	arkSnap := arkSnapshot(gjson.Parse(`{"status":"succeeded","content":{"video_url":"https://cdn.example/v.mp4"},"duration":5,"resolution":"1280x720","usage":{"completion_tokens":-10,"total_tokens":0}}`))
	if arkSnap.Usage != nil && arkSnap.Usage.Tokens.OutputTokens.Total != nil && *arkSnap.Usage.Tokens.OutputTokens.Total < 0 {
		t.Fatalf("arkSnapshot recorded negative OutputTokens: %+v", arkSnap.Usage)
	}
	if arkSnap.Usage != nil && arkSnap.Usage.Tokens.InputTokens.Total != nil {
		t.Fatalf("arkSnapshot inflated InputTokens from negative completion_tokens: %+v", arkSnap.Usage)
	}

	// 6. replicateImageClient.EncodeCallback requires non-empty TaskID, and minimaxSpeechAsyncClient guards non-finite usage_characters.
	rep := replicateImageClient{clientEndpoint{"replicate.image.generate"}}
	if _, err := rep.EncodeCallback(composite.MediaTask{
		Status: ext.TaskStatus{State: ext.TaskStatusStateSucceeded},
	}, ClientLinks{}); err == nil {
		t.Fatal("replicateImageClient.EncodeCallback expected error when TaskID is empty")
	}

	mm := minimaxSpeechAsyncClient{clientEndpoint{"minimax.audio.speech~async"}}
	ans, err := mm.EncodeTask(AnswerSubmit, composite.MediaTask{
		Task:   ext.MediaTask{Prompt: ptr("hello")},
		Params: map[string]any{"usage_characters": 1e30},
	}, ClientLinks{TaskID: "task_1"})
	if err != nil {
		t.Fatalf("minimaxSpeechAsyncClient.EncodeTask: %v", err)
	}
	if got := gjson.GetBytes(ans.Body, "usage_characters").Int(); got != math.MaxInt64 {
		t.Fatalf("minimax usage_characters = %d, want MaxInt64", got)
	}
}
