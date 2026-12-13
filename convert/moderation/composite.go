// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package moderation

import (
	"fmt"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func int64Ptr(n int64) *int64 {
	if n == 0 {
		return nil
	}
	return &n
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// RequestToComposite handles request to composite.
func RequestToComposite(req *Request, model string) *composite.Request {
	payload := ext.ModerationRequest{
		Inputs:        req.Inputs,
		Multimodal:    req.Multimodal,
		Conversations: req.Conversations,
		Contextual:    strPtr(req.Contextual),
		Metadata:      req.Metadata,
		Queries:       req.Queries,
	}
	if payload.Inputs == nil {
		payload.Inputs = []string{}
	}
	if req.Single {
		single := true
		payload.Single = &single
	}
	payload.ImageInputs = int64Ptr(int64(req.ImageInputs))
	return &composite.Request{Kind: composite.KindModeration, Model: model, Moderation: &composite.ModerationRequest{ModerationRequest: payload}}
}

// RequestFromComposite handles request from composite.
func RequestFromComposite(req *composite.Request) (*Request, error) {
	if req.Kind != composite.KindModeration || req.Moderation == nil {
		return nil, fmt.Errorf("moderation: request of kind %s has no moderation payload", req.Kind)
	}
	p := req.Moderation
	out := &Request{
		ImageInputs:   int(deref(p.ImageInputs)),
		Multimodal:    p.Multimodal,
		Conversations: p.Conversations,
		Contextual:    str(p.Contextual),
		Metadata:      p.Metadata,
		Queries:       p.Queries,
	}
	if len(p.Inputs) > 0 {
		out.Inputs = append([]string(nil), p.Inputs...)
	}
	if p.Single != nil {
		out.Single = *p.Single
	}
	return out, nil
}

// ResponseToComposite handles response to composite.
func ResponseToComposite(resp *Response) *composite.Response {
	payload := composite.ModerationResponse{ModerationResult: ext.ModerationResult{Results: make([]ext.ModerationVerdict, 0, len(resp.Results))}}
	for _, v := range resp.Results {
		payload.Results = append(payload.Results, ext.ModerationVerdict{
			Flagged:                   v.Flagged,
			Categories:                v.Categories,
			CategoryScores:            v.CategoryScores,
			CategoryAppliedInputTypes: v.CategoryAppliedInputTypes,
		})
	}
	u := resp.Usage
	usage := ext.ModerationResultUsage{
		InputTokens:     int64Ptr(u.InputTokens),
		OutputTokens:    int64Ptr(u.OutputTokens),
		TotalTokens:     int64Ptr(u.TotalTokens),
		CacheReadTokens: int64Ptr(u.CacheReadTokens),
		ReasoningTokens: int64Ptr(u.ReasoningTokens),
	}
	if usage != (ext.ModerationResultUsage{}) {
		payload.Usage = &usage
	}
	x := &composite.ResponseExt{}
	if resp.ID != "" || resp.Model != "" {
		x.ResponseFacts = &ext.ResponseFacts{ResponseID: strPtr(resp.ID), ModelID: strPtr(resp.Model)}
	}
	extra := ext.UsageExtension{
		AudioInputTokens:  int64Ptr(u.InputAudioTokens),
		AudioOutputTokens: int64Ptr(u.OutputAudioTokens),
		ImageInputTokens:  int64Ptr(u.ImageInputTokens),
		ImageOutputTokens: int64Ptr(u.ImageOutputTokens),
	}
	if extra.AudioInputTokens != nil || extra.AudioOutputTokens != nil || extra.ImageInputTokens != nil || extra.ImageOutputTokens != nil {
		x.UsageExtension = &extra
	}
	if x.ResponseFacts != nil || x.UsageExtension != nil {
		payload.Ext = x
	}
	return &composite.Response{Kind: composite.KindModeration, Moderation: &payload}
}

// ResponseFromComposite handles response from composite.
func ResponseFromComposite(r *composite.Response) (*Response, error) {
	if r.Kind != composite.KindModeration || r.Moderation == nil {
		return nil, fmt.Errorf("moderation: response of kind %s has no moderation payload", r.Kind)
	}
	p := r.Moderation
	out := &Response{Results: make([]Verdict, 0, len(p.Results))}
	for _, v := range p.Results {
		out.Results = append(out.Results, Verdict{
			Flagged:                   v.Flagged,
			Categories:                v.Categories,
			CategoryScores:            v.CategoryScores,
			CategoryAppliedInputTypes: v.CategoryAppliedInputTypes,
		})
	}
	if u := p.Usage; u != nil {
		out.Usage = Usage{
			InputTokens:     deref(u.InputTokens),
			OutputTokens:    deref(u.OutputTokens),
			TotalTokens:     deref(u.TotalTokens),
			CacheReadTokens: deref(u.CacheReadTokens),
			ReasoningTokens: deref(u.ReasoningTokens),
		}
	}
	if x := p.Ext; x != nil {
		if f := x.ResponseFacts; f != nil {
			out.ID, out.Model = str(f.ResponseID), str(f.ModelID)
		}
		if e := x.UsageExtension; e != nil {
			out.Usage.InputAudioTokens = deref(e.AudioInputTokens)
			out.Usage.OutputAudioTokens = deref(e.AudioOutputTokens)
			out.Usage.ImageInputTokens = deref(e.ImageInputTokens)
			out.Usage.ImageOutputTokens = deref(e.ImageOutputTokens)
		}
	}
	return out, nil
}
