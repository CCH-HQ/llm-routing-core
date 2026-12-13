// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

type Response struct {
	Kind ModelKind

	Language      *LanguageResponse
	Embedding     *EmbeddingResponse
	Image         *ImageResponse
	Speech        *SpeechResponse
	Transcription *TranscriptionResponse
	Video         *VideoResponse
	Decision      *DecisionResponse
	Model3D       *Model3DResponse
	Reranking     *RerankingResponse
	Moderation    *ModerationResponse
}

type LanguageResponse struct {
	v4.LanguageModelGenerateResult
	Content []Content    `json:"content"`
	Ext     *ResponseExt `json:"ext,omitempty"`
}

type Content struct {
	v4.LanguageModelContent
	Ext *PartExt `json:"ext,omitempty"`
}

type EmbeddingResponse struct {
	v4.EmbeddingModelResult
	Ext *ResponseExt `json:"ext,omitempty"`
}

type ImageResponse struct {
	v4.ImageModelResult
	Ext *ResponseExt `json:"ext,omitempty"`
}

type SpeechResponse struct {
	v4.SpeechModelResult
	Ext *ResponseExt `json:"ext,omitempty"`
}

type TranscriptionResponse struct {
	v4.TranscriptionModelResult
	Ext *ResponseExt `json:"ext,omitempty"`
}

type VideoResponse struct {
	v4.VideoModelResult
	Ext *ResponseExt `json:"ext,omitempty"`
}

type DecisionResponse struct {
	v4.DecisionModelResult
	Ext *ResponseExt `json:"ext,omitempty"`
}

type Model3DResponse struct {
	ext.Model3DResult
	Ext *ResponseExt `json:"ext,omitempty"`
}

type RerankingResponse struct {
	v4.RerankingModelResult
	Ext *ResponseExt `json:"ext,omitempty"`
}

type ModerationResponse struct {
	ext.ModerationResult
	Ext *ResponseExt `json:"ext,omitempty"`
}

func (r *Response) payloads() []struct {
	kind ModelKind
	set  bool
	v    any
} {
	return []struct {
		kind ModelKind
		set  bool
		v    any
	}{
		{KindLanguage, r.Language != nil, r.Language},
		{KindEmbedding, r.Embedding != nil, r.Embedding},
		{KindImage, r.Image != nil, r.Image},
		{KindSpeech, r.Speech != nil, r.Speech},
		{KindTranscription, r.Transcription != nil, r.Transcription},
		{KindVideo, r.Video != nil, r.Video},
		{KindDecision, r.Decision != nil, r.Decision},
		{KindModel3D, r.Model3D != nil, r.Model3D},
		{KindReranking, r.Reranking != nil, r.Reranking},
		{KindModeration, r.Moderation != nil, r.Moderation},
	}
}

// Payload handles payload.
func (r *Response) Payload() (any, error) {
	for _, p := range r.payloads() {
		if p.kind == r.Kind {
			if !p.set {
				return nil, fmt.Errorf("response(kind=%s): payload is not set", r.Kind)
			}
			return p.v, nil
		}
	}
	return nil, fmt.Errorf("response.kind: unknown value %q", r.Kind)
}

// MarshalPayload handles marshal payload.
func (r *Response) MarshalPayload() ([]byte, error) {
	p, err := r.Payload()
	if err != nil {
		return nil, err
	}
	return marshalPayload(p)
}

func marshalPayload(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(kind ModelKind, payload []byte) (*Response, error) {
	r := &Response{Kind: kind}
	var target any
	switch kind {
	case KindLanguage:
		r.Language = &LanguageResponse{}
		target = r.Language
	case KindEmbedding:
		r.Embedding = &EmbeddingResponse{}
		target = r.Embedding
	case KindImage:
		r.Image = &ImageResponse{}
		target = r.Image
	case KindSpeech:
		r.Speech = &SpeechResponse{}
		target = r.Speech
	case KindTranscription:
		r.Transcription = &TranscriptionResponse{}
		target = r.Transcription
	case KindVideo:
		r.Video = &VideoResponse{}
		target = r.Video
	case KindDecision:
		r.Decision = &DecisionResponse{}
		target = r.Decision
	case KindModel3D:
		r.Model3D = &Model3DResponse{}
		target = r.Model3D
	case KindReranking:
		r.Reranking = &RerankingResponse{}
		target = r.Reranking
	case KindModeration:
		r.Moderation = &ModerationResponse{}
		target = r.Moderation
	default:
		return nil, fmt.Errorf("response.kind: unknown value %q", kind)
	}
	if err := json.Unmarshal(payload, target); err != nil {
		return nil, fmt.Errorf("response(kind=%s): %w", kind, err)
	}
	return r, nil
}

// Ext handles ext.
func (r *Response) Ext() (*ResponseExt, error) {
	var slot **ResponseExt
	switch r.Kind {
	case KindLanguage:
		slot = extSlot(r.Language, func(p *LanguageResponse) **ResponseExt { return &p.Ext })
	case KindEmbedding:
		slot = extSlot(r.Embedding, func(p *EmbeddingResponse) **ResponseExt { return &p.Ext })
	case KindImage:
		slot = extSlot(r.Image, func(p *ImageResponse) **ResponseExt { return &p.Ext })
	case KindSpeech:
		slot = extSlot(r.Speech, func(p *SpeechResponse) **ResponseExt { return &p.Ext })
	case KindTranscription:
		slot = extSlot(r.Transcription, func(p *TranscriptionResponse) **ResponseExt { return &p.Ext })
	case KindVideo:
		slot = extSlot(r.Video, func(p *VideoResponse) **ResponseExt { return &p.Ext })
	case KindDecision:
		slot = extSlot(r.Decision, func(p *DecisionResponse) **ResponseExt { return &p.Ext })
	case KindModel3D:
		slot = extSlot(r.Model3D, func(p *Model3DResponse) **ResponseExt { return &p.Ext })
	case KindReranking:
		slot = extSlot(r.Reranking, func(p *RerankingResponse) **ResponseExt { return &p.Ext })
	case KindModeration:
		slot = extSlot(r.Moderation, func(p *ModerationResponse) **ResponseExt { return &p.Ext })
	default:
		return nil, fmt.Errorf("response.kind: unknown value %q", r.Kind)
	}
	if slot == nil {
		return nil, fmt.Errorf("response(kind=%s): payload is not set", r.Kind)
	}
	if *slot == nil {
		*slot = &ResponseExt{}
	}
	return *slot, nil
}

// Usage handles usage.
func (r *Response) Usage() (Usage, error) {
	var u Usage
	e, err := r.Ext()
	if err != nil {
		return u, err
	}
	if e.UsageExtension != nil {
		u.Ext = deepCopy(*e.UsageExtension)
	}
	switch r.Kind {
	case KindLanguage:
		u.Tokens = deepCopy(r.Language.Usage)
	case KindEmbedding:
		if eu := r.Embedding.Usage; eu != nil {
			u.Tokens.InputTokens.Total = ptr(eu.Tokens)
		}
	case KindImage:
		if iu := r.Image.Usage; iu != nil {
			u.Tokens.InputTokens.Total = clonePtr(iu.InputTokens)
			u.Tokens.OutputTokens.Total = clonePtr(iu.OutputTokens)
		}
	case KindSpeech:
		u.Tokens.Raw = cloneRaw(r.Speech.Usage)
	case KindTranscription:
		u.Tokens.Raw = cloneRaw(r.Transcription.Usage)
	case KindDecision:
		if du := r.Decision.Usage; du != nil {
			u.Tokens.InputTokens.Total = clonePtr(du.InputTokens)
			u.Tokens.OutputTokens.Total = clonePtr(du.OutputTokens)
		}
		if f := e.DecisionResultFacts; f != nil {
			u.Tokens.InputTokens.CacheRead = clonePtr(f.CacheReadTokens)
			u.Tokens.InputTokens.CacheWrite = clonePtr(f.CacheWriteTokens)
			u.Tokens.OutputTokens.Reasoning = clonePtr(f.ReasoningTokens)
		}
	case KindReranking:

		if rr := e.RerankResult; rr != nil {
			u.Tokens.InputTokens.Total = clonePtr(rr.InputTokens)
		}
	case KindModeration:

		if mu := r.Moderation.Usage; mu != nil {
			u.Tokens.InputTokens.Total = clonePtr(mu.InputTokens)
			u.Tokens.InputTokens.CacheRead = clonePtr(mu.CacheReadTokens)
			u.Tokens.OutputTokens.Total = clonePtr(mu.OutputTokens)
			u.Tokens.OutputTokens.Reasoning = clonePtr(mu.ReasoningTokens)
		}
	}
	return u, nil
}

// SetUsage handles set usage.
func (r *Response) SetUsage(u Usage) error {
	e, err := r.Ext()
	if err != nil {
		return err
	}
	in, out := u.Tokens.InputTokens, u.Tokens.OutputTokens
	switch r.Kind {
	case KindLanguage:
		r.Language.Usage = deepCopy(u.Tokens)
	case KindEmbedding:
		if err := tokenFieldsAllowed("embedding", u.Tokens, true, false); err != nil {
			return err
		}
		r.Embedding.Usage = nil
		if in.Total != nil {
			r.Embedding.Usage = &v4.EmbeddingModelResultUsage{Tokens: *in.Total}
		}
	case KindImage:
		if err := tokenFieldsAllowed("image", u.Tokens, true, true); err != nil {
			return err
		}
		r.Image.Usage = nil
		if in.Total != nil || out.Total != nil {
			r.Image.Usage = &v4.ImageModelUsage{
				InputTokens:  clonePtr(in.Total),
				OutputTokens: clonePtr(out.Total),
				TotalTokens:  ptr(deref(in.Total) + deref(out.Total)),
			}
		}
	case KindSpeech, KindTranscription, KindVideo, KindModel3D:
		if err := tokenFieldsAllowed(string(r.Kind), u.Tokens, false, false); err != nil {
			return err
		}
		switch r.Kind {
		case KindSpeech:
			r.Speech.Usage = cloneRaw(u.Tokens.Raw)
		case KindTranscription:
			r.Transcription.Usage = cloneRaw(u.Tokens.Raw)
		}
	case KindDecision:

		if in.NoCache != nil && *in.NoCache != deref(in.Total)-deref(in.CacheRead)-deref(in.CacheWrite) {
			return fmt.Errorf("decision usage: inputTokens.noCache %d does not follow from total, cacheRead and cacheWrite", *in.NoCache)
		}
		if out.Text != nil && *out.Text != deref(out.Total)-deref(out.Reasoning) {
			return fmt.Errorf("decision usage: outputTokens.text %d does not follow from total and reasoning", *out.Text)
		}
		r.Decision.Usage = nil
		if in.Total != nil || out.Total != nil {
			r.Decision.Usage = &v4.DecisionModelResultUsage{InputTokens: clonePtr(in.Total), OutputTokens: clonePtr(out.Total)}
		}
		facts := &ext.DecisionResultFacts{CacheReadTokens: clonePtr(in.CacheRead), CacheWriteTokens: clonePtr(in.CacheWrite), ReasoningTokens: clonePtr(out.Reasoning)}
		if e.DecisionResultFacts != nil {
			facts.Confidence = e.DecisionResultFacts.Confidence
		}
		e.DecisionResultFacts = facts
		if facts.Confidence == nil && facts.CacheReadTokens == nil && facts.CacheWriteTokens == nil && facts.ReasoningTokens == nil {
			e.DecisionResultFacts = nil
		}
	case KindReranking:
		if err := tokenFieldsAllowed("reranking", u.Tokens, true, false); err != nil {
			return err
		}
		if in.Total != nil && e.RerankResult == nil {
			e.RerankResult = &ext.RerankResult{}
		}
		if e.RerankResult != nil {
			e.RerankResult.InputTokens = clonePtr(in.Total)
		}
	case KindModeration:

		if nonZeroPtr(in.NoCache) || nonZeroPtr(in.CacheWrite) || nonZeroPtr(out.Text) {
			return fmt.Errorf("moderation usage: the moderation result has no noCache, cacheWrite or text token breakdown")
		}
		var total *int64
		if r.Moderation.Usage != nil {
			total = r.Moderation.Usage.TotalTokens
		}
		r.Moderation.Usage = nil
		if in.Total != nil || out.Total != nil || in.CacheRead != nil || out.Reasoning != nil {
			if total == nil {
				total = ptr(deref(in.Total) + deref(out.Total))
			}
			r.Moderation.Usage = &ext.ModerationResultUsage{
				InputTokens:     clonePtr(in.Total),
				OutputTokens:    clonePtr(out.Total),
				TotalTokens:     total,
				CacheReadTokens: clonePtr(in.CacheRead),
				ReasoningTokens: clonePtr(out.Reasoning),
			}
		}
	}
	e.UsageExtension = nil
	if !extUsageUnset(u.Ext) {
		x := deepCopy(u.Ext)
		e.UsageExtension = &x
	}
	return nil
}

func tokenFieldsAllowed(kind string, u v4.LanguageModelUsage, inputTotal, outputTotal bool) error {
	in, out := u.InputTokens, u.OutputTokens
	switch {
	case nonZeroPtr(in.NoCache) || nonZeroPtr(in.CacheRead) || nonZeroPtr(in.CacheWrite) || nonZeroPtr(out.Text) || nonZeroPtr(out.Reasoning):
		return fmt.Errorf("%s usage: the V4 %s result has no token breakdown", kind, kind)
	case !inputTotal && nonZeroPtr(in.Total):
		return fmt.Errorf("%s usage: the V4 %s result has no input tokens", kind, kind)
	case !outputTotal && nonZeroPtr(out.Total):
		return fmt.Errorf("%s usage: the V4 %s result has no output tokens", kind, kind)
	}
	return nil
}

func nonZeroPtr(p *int64) bool { return p != nil && *p != 0 }

func extUsageUnset(x ext.UsageExtension) bool {
	v := reflect.ValueOf(x)
	for _, i := range extUsageFields {
		if !v.Field(i).IsNil() {
			return false
		}
	}
	return x.VideoOutputs == nil && x.ImageOutputCountBySizeQuality == nil && x.Unbilled == nil
}

// Clone handles clone.
func (r *Response) Clone() *Response {
	if r == nil {
		return nil
	}
	c := deepCopy(*r)
	return &c
}

// Validate validates validate invariants.
func (r *Response) Validate() error {
	if r == nil {
		return errors.New("response: nil")
	}
	if !r.Kind.Valid() {
		return fmt.Errorf("response.kind: unknown value %q", r.Kind)
	}
	for _, p := range r.payloads() {
		switch {
		case p.kind == r.Kind && !p.set:
			return fmt.Errorf("response(kind=%s): payload is not set", r.Kind)
		case p.kind != r.Kind && p.set:
			return fmt.Errorf("response(kind=%s): payload for kind %s is also set", r.Kind, p.kind)
		case p.kind == r.Kind:
			if err := check("response", p.v); err != nil {
				return err
			}
		}
	}
	return nil
}

// Validate validates validate invariants.
func (r *LanguageResponse) Validate() error {
	if r == nil {
		return nil
	}
	if r.LanguageModelGenerateResult.Content != nil {
		return errors.New("language response: the embedded V4 content must stay nil; use Content")
	}
	if r.Content == nil {
		return errors.New("language response.content: required")
	}
	res := r.LanguageModelGenerateResult
	res.Content = []v4.LanguageModelContent{}
	if err := check("language response", &res); err != nil {
		return err
	}
	if err := checkEach("language response.content", r.Content); err != nil {
		return err
	}
	return check("language response.ext", r.Ext)
}

// Validate validates validate invariants.
func (c *Content) Validate() error {
	if c == nil {
		return nil
	}
	if err := check("content", &c.LanguageModelContent); err != nil {
		return err
	}
	return check("content.ext", c.Ext)
}

// GenerateResult handles generate result.
func (r *LanguageResponse) GenerateResult() v4.LanguageModelGenerateResult {
	res := deepCopy(r.LanguageModelGenerateResult)
	res.Content = make([]v4.LanguageModelContent, len(r.Content))
	for i, c := range r.Content {
		res.Content[i] = deepCopy(c.LanguageModelContent)
	}
	return res
}

// LanguageResponseFromGenerateResult handles language response from generate result.
func LanguageResponseFromGenerateResult(res v4.LanguageModelGenerateResult) *LanguageResponse {
	r := &LanguageResponse{LanguageModelGenerateResult: deepCopy(res)}
	r.LanguageModelGenerateResult.Content = nil
	r.Content = make([]Content, len(res.Content))
	for i, c := range res.Content {
		r.Content[i] = Content{LanguageModelContent: deepCopy(c)}
	}
	return r
}

// Validate validates validate invariants.
func (r *EmbeddingResponse) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("embedding response", &r.EmbeddingModelResult); err != nil {
		return err
	}
	return check("embedding response.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *ImageResponse) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("image response", &r.ImageModelResult); err != nil {
		return err
	}
	return check("image response.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *SpeechResponse) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("speech response", &r.SpeechModelResult); err != nil {
		return err
	}
	return check("speech response.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *TranscriptionResponse) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("transcription response", &r.TranscriptionModelResult); err != nil {
		return err
	}
	return check("transcription response.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *VideoResponse) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("video response", &r.VideoModelResult); err != nil {
		return err
	}
	return check("video response.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *DecisionResponse) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("decision response", &r.DecisionModelResult); err != nil {
		return err
	}
	return check("decision response.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *Model3DResponse) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("model3d response", &r.Model3DResult); err != nil {
		return err
	}
	return check("model3d response.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *RerankingResponse) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("reranking response", &r.RerankingModelResult); err != nil {
		return err
	}
	return check("reranking response.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *ModerationResponse) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("moderation response", &r.ModerationResult); err != nil {
		return err
	}
	return check("moderation response.ext", r.Ext)
}

func ptr[T any](v T) *T { return &v }

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func clonePtr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	return ptr(*p)
}

func cloneRaw(b json.RawMessage) json.RawMessage {
	if b == nil {
		return nil
	}
	return append(json.RawMessage(nil), b...)
}
