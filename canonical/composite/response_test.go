// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

func TestResponse_LanguagePayload(t *testing.T) {
	r, err := DecodeResponse(KindLanguage, []byte(languageResponseJSON))
	if err != nil {
		t.Fatal(err)
	}
	if r.Language.LanguageModelGenerateResult.Content != nil {
		t.Fatal("embedded V4 content must stay nil")
	}
	if r.Language.Content[0].Ext.ItemIdentity.ItemID != "msg_1" {
		t.Fatalf("content ext: %+v", r.Language.Content[0].Ext)
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	out, err := r.MarshalPayload()
	if err != nil {
		t.Fatal(err)
	}
	semanticJSONEqual(t, []byte(languageResponseJSON), out)
	var tree map[string]any
	if err := json.Unmarshal(out, &tree); err != nil {
		t.Fatal(err)
	}
	if _, ok := tree["ext"].(map[string]any)["UsageExtension"].(map[string]any)["cacheWriteTokens5m"]; !ok {
		t.Fatal("ext.UsageExtension.cacheWriteTokens5m is not addressable in the payload JSON")
	}

	res := r.Language.GenerateResult()
	if err := res.Validate(); err != nil {
		t.Fatalf("V4 result: %v", err)
	}
	back := LanguageResponseFromGenerateResult(res)
	if len(back.Content) != 3 || back.Content[0].Ext != nil || back.LanguageModelGenerateResult.Content != nil {
		t.Fatalf("from V4: %+v", back)
	}
}

func TestResponse_Task(t *testing.T) {
	r, err := DecodeResponse(KindLanguage, []byte(languageResponseJSON))
	if err != nil {
		t.Fatal(err)
	}
	e, err := r.Ext()
	if err != nil {
		t.Fatal(err)
	}
	task, ok, err := e.Task()
	if err != nil || !ok {
		t.Fatalf("Task: %v %v", ok, err)
	}
	if task.Status.State != ext.TaskStatusStateSucceeded || task.Task.CreatedAt == nil || len(task.Assets) != 1 {
		t.Fatalf("task: %+v", task)
	}
	if *task.Assets[0].DurationMillisSource != ext.MeasureSourceProbe {
		t.Fatal("asset source marker lost")
	}
	if err := task.Validate(); err != nil {
		t.Fatal(err)
	}
	var other ResponseExt
	other.SetTask(task)
	again, _, _ := other.Task()
	if again.Task.TaskID == nil || *again.Task.TaskID != "cchp_01J" {
		t.Fatalf("SetTask: %+v", again)
	}
	half := ResponseExt{MediaTask: &ext.MediaTask{Kind: ext.MediaTaskKindImage, DeliveryMode: ext.MediaTaskDeliveryModeSync}}
	if _, _, err := half.Task(); err == nil {
		t.Fatal("a task without status must fail")
	}
}

func TestResponse_UsagePerKind(t *testing.T) {
	lang, err := DecodeResponse(KindLanguage, []byte(languageResponseJSON))
	if err != nil {
		t.Fatal(err)
	}
	u, err := lang.Usage()
	if err != nil {
		t.Fatal(err)
	}
	if *u.Tokens.InputTokens.CacheRead != 3 || *u.Ext.WebSearchCalls != 2 || u.VideoOutputMillis() != 8000 {
		t.Fatalf("language usage: %+v", u)
	}

	emb := &Response{Kind: KindEmbedding, Embedding: &EmbeddingResponse{EmbeddingModelResult: v4.EmbeddingModelResult{
		Embeddings: [][]float64{{0.1}}, Usage: &v4.EmbeddingModelResultUsage{Tokens: 42}, Warnings: []v4.SharedWarning{},
	}}}
	u, err = emb.Usage()
	if err != nil || u.Tokens.InputTokens.Total == nil || *u.Tokens.InputTokens.Total != 42 {
		t.Fatalf("embedding usage: %+v %v", u, err)
	}
	if err := emb.SetUsage(u); err != nil || emb.Embedding.Usage.Tokens != 42 {
		t.Fatalf("embedding SetUsage: %v", err)
	}
	u.Tokens.OutputTokens.Total = ptr[int64](1)
	if err := emb.SetUsage(u); err == nil {
		t.Fatal("embedding has no output tokens; SetUsage must fail")
	}

	img := &Response{Kind: KindImage, Image: &ImageResponse{}}
	if err := img.SetUsage(Usage{Tokens: v4.LanguageModelUsage{
		InputTokens:  v4.LanguageModelUsageInputTokens{Total: ptr[int64](10)},
		OutputTokens: v4.LanguageModelUsageOutputTokens{Total: ptr[int64](20)},
	}, Ext: ext.UsageExtension{ImageOutputCount: ptr[int64](2)}}); err != nil {
		t.Fatal(err)
	}
	if *img.Image.Usage.TotalTokens != 30 || *img.Image.Ext.UsageExtension.ImageOutputCount != 2 {
		t.Fatalf("image SetUsage: %+v %+v", img.Image.Usage, img.Image.Ext)
	}

	speech := &Response{Kind: KindSpeech, Speech: &SpeechResponse{}}
	if err := speech.SetUsage(Usage{Ext: ext.UsageExtension{SpeechInputChars: ptr[int64](120)}}); err != nil {
		t.Fatal(err)
	}
	if err := speech.SetUsage(Usage{Tokens: v4.LanguageModelUsage{InputTokens: v4.LanguageModelUsageInputTokens{Total: ptr[int64](5)}}}); err == nil ||
		!strings.Contains(err.Error(), "no input tokens") {
		t.Fatalf("speech tokens must be rejected: %v", err)
	}
	if speech.Speech.Ext.UsageExtension == nil || *speech.Speech.Ext.UsageExtension.SpeechInputChars != 120 {
		t.Fatal("a rejected SetUsage must leave the previous usage in place")
	}

	dec := &Response{Kind: KindDecision, Decision: &DecisionResponse{
		DecisionModelResult: v4.DecisionModelResult{Answers: map[string]v4.DecisionModelAnswer{}, Warnings: []v4.SharedWarning{}},
		Ext:                 &ResponseExt{DecisionResultFacts: &ext.DecisionResultFacts{Confidence: map[string]float64{"q0": 0.9}}},
	}}
	if err := dec.SetUsage(Usage{Tokens: v4.LanguageModelUsage{
		InputTokens:  v4.LanguageModelUsageInputTokens{Total: ptr[int64](7), CacheRead: ptr[int64](2), NoCache: ptr[int64](5)},
		OutputTokens: v4.LanguageModelUsageOutputTokens{Total: ptr[int64](3), Reasoning: ptr[int64](1)},
	}}); err != nil {
		t.Fatal(err)
	}
	if *dec.Decision.Usage.InputTokens != 7 || *dec.Decision.Usage.OutputTokens != 3 ||
		*dec.Decision.Ext.DecisionResultFacts.CacheReadTokens != 2 || *dec.Decision.Ext.DecisionResultFacts.ReasoningTokens != 1 ||
		dec.Decision.Ext.DecisionResultFacts.Confidence["q0"] != 0.9 {
		t.Fatalf("decision SetUsage: %+v %+v", dec.Decision.Usage, dec.Decision.Ext.DecisionResultFacts)
	}
	u, err = dec.Usage()
	if err != nil || *u.Tokens.InputTokens.CacheRead != 2 || *u.Tokens.InputTokens.Total != 7 || *u.Tokens.OutputTokens.Reasoning != 1 {
		t.Fatalf("decision usage: %+v %v", u, err)
	}
	if err := dec.SetUsage(Usage{Tokens: v4.LanguageModelUsage{InputTokens: v4.LanguageModelUsageInputTokens{Total: ptr[int64](7), NoCache: ptr[int64](6)}}}); err == nil {
		t.Fatal("a noCache count that does not follow from the total must be rejected")
	}
}
