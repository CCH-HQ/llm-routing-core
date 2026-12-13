// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

type Request struct {
	Kind ModelKind

	Model string

	Language      *LanguageRequest
	Embedding     *EmbeddingRequest
	Image         *ImageRequest
	Speech        *SpeechRequest
	Transcription *TranscriptionRequest
	Video         *VideoRequest
	Decision      *DecisionRequest
	Model3D       *Model3DRequest
	Reranking     *RerankingRequest
	Moderation    *ModerationRequest
}

type LanguageRequest struct {
	v4.LanguageModelCallOptions
	Prompt []Message   `json:"prompt"`
	Ext    *RequestExt `json:"ext,omitempty"`
}

type EmbeddingRequest struct {
	v4.EmbeddingModelCallOptions
	Ext *RequestExt `json:"ext,omitempty"`
}

type ImageRequest struct {
	v4.ImageModelCallOptions
	Ext *RequestExt `json:"ext,omitempty"`
}

type SpeechRequest struct {
	v4.SpeechModelCallOptions
	Ext *RequestExt `json:"ext,omitempty"`
}

type TranscriptionRequest struct {
	v4.TranscriptionModelCallOptions
	Ext *RequestExt `json:"ext,omitempty"`
}

type VideoRequest struct {
	v4.VideoModelCallOptions
	Ext *RequestExt `json:"ext,omitempty"`
}

type DecisionRequest struct {
	v4.DecisionModelCallOptions
	Ext *RequestExt `json:"ext,omitempty"`
}

type Model3DRequest struct {
	ext.Model3DRequest
	Ext *RequestExt `json:"ext,omitempty"`
}

type RerankingRequest struct {
	v4.RerankingModelCallOptions
	Ext *RequestExt `json:"ext,omitempty"`
}

type ModerationRequest struct {
	ext.ModerationRequest
	Ext *RequestExt `json:"ext,omitempty"`
}

func (r *Request) payloads() []struct {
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
func (r *Request) Payload() (any, error) {
	for _, p := range r.payloads() {
		if p.kind == r.Kind {
			if !p.set {
				return nil, fmt.Errorf("request(kind=%s): payload is not set", r.Kind)
			}
			return p.v, nil
		}
	}
	return nil, fmt.Errorf("request.kind: unknown value %q", r.Kind)
}

// MarshalPayload handles marshal payload.
func (r *Request) MarshalPayload() ([]byte, error) {
	p, err := r.Payload()
	if err != nil {
		return nil, err
	}
	return marshalPayload(p)
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(kind ModelKind, model string, payload []byte) (*Request, error) {
	r := &Request{Kind: kind, Model: model}
	var target any
	switch kind {
	case KindLanguage:
		r.Language = &LanguageRequest{}
		target = r.Language
	case KindEmbedding:
		r.Embedding = &EmbeddingRequest{}
		target = r.Embedding
	case KindImage:
		r.Image = &ImageRequest{}
		target = r.Image
	case KindSpeech:
		r.Speech = &SpeechRequest{}
		target = r.Speech
	case KindTranscription:
		r.Transcription = &TranscriptionRequest{}
		target = r.Transcription
	case KindVideo:
		r.Video = &VideoRequest{}
		target = r.Video
	case KindDecision:
		r.Decision = &DecisionRequest{}
		target = r.Decision
	case KindModel3D:
		r.Model3D = &Model3DRequest{}
		target = r.Model3D
	case KindReranking:
		r.Reranking = &RerankingRequest{}
		target = r.Reranking
	case KindModeration:
		r.Moderation = &ModerationRequest{}
		target = r.Moderation
	default:
		return nil, fmt.Errorf("request.kind: unknown value %q", kind)
	}
	if err := json.Unmarshal(payload, target); err != nil {
		return nil, fmt.Errorf("request(kind=%s): %w", kind, err)
	}
	return r, nil
}

// Ext handles ext.
func (r *Request) Ext() (*RequestExt, error) {
	var slot **RequestExt
	switch r.Kind {
	case KindLanguage:
		slot = extSlot(r.Language, func(p *LanguageRequest) **RequestExt { return &p.Ext })
	case KindEmbedding:
		slot = extSlot(r.Embedding, func(p *EmbeddingRequest) **RequestExt { return &p.Ext })
	case KindImage:
		slot = extSlot(r.Image, func(p *ImageRequest) **RequestExt { return &p.Ext })
	case KindSpeech:
		slot = extSlot(r.Speech, func(p *SpeechRequest) **RequestExt { return &p.Ext })
	case KindTranscription:
		slot = extSlot(r.Transcription, func(p *TranscriptionRequest) **RequestExt { return &p.Ext })
	case KindVideo:
		slot = extSlot(r.Video, func(p *VideoRequest) **RequestExt { return &p.Ext })
	case KindDecision:
		slot = extSlot(r.Decision, func(p *DecisionRequest) **RequestExt { return &p.Ext })
	case KindModel3D:
		slot = extSlot(r.Model3D, func(p *Model3DRequest) **RequestExt { return &p.Ext })
	case KindReranking:
		slot = extSlot(r.Reranking, func(p *RerankingRequest) **RequestExt { return &p.Ext })
	case KindModeration:
		slot = extSlot(r.Moderation, func(p *ModerationRequest) **RequestExt { return &p.Ext })
	default:
		return nil, fmt.Errorf("request.kind: unknown value %q", r.Kind)
	}
	if slot == nil {
		return nil, fmt.Errorf("request(kind=%s): payload is not set", r.Kind)
	}
	if *slot == nil {
		*slot = &RequestExt{}
	}
	return *slot, nil
}

func extSlot[P any, E any](p *P, field func(*P) **E) **E {
	if p == nil {
		return nil
	}
	return field(p)
}

// Clone handles clone.
func (r *Request) Clone() *Request {
	if r == nil {
		return nil
	}
	c := deepCopy(*r)
	return &c
}

// Validate validates validate invariants.
func (r *Request) Validate() error {
	if r == nil {
		return errors.New("request: nil")
	}
	if !r.Kind.Valid() {
		return fmt.Errorf("request.kind: unknown value %q", r.Kind)
	}
	for _, p := range r.payloads() {
		switch {
		case p.kind == r.Kind && !p.set:
			return fmt.Errorf("request(kind=%s): payload is not set", r.Kind)
		case p.kind != r.Kind && p.set:
			return fmt.Errorf("request(kind=%s): payload for kind %s is also set", r.Kind, p.kind)
		case p.kind == r.Kind:
			if err := check("request", p.v); err != nil {
				return err
			}
		}
	}
	return nil
}

// Validate validates validate invariants.
func (r *LanguageRequest) Validate() error {
	if r == nil {
		return nil
	}
	if r.LanguageModelCallOptions.Prompt != nil {
		return errors.New("language request: the embedded V4 prompt must stay nil; use Prompt")
	}
	if r.Prompt == nil {
		return errors.New("language request.prompt: required")
	}
	opts := r.LanguageModelCallOptions
	opts.Prompt = v4.LanguageModelPrompt{}
	if err := check("language request", &opts); err != nil {
		return err
	}
	if err := checkEach("language request.prompt", r.Prompt); err != nil {
		return err
	}
	return check("language request.ext", r.Ext)
}

// CallOptions handles call options.
func (r *LanguageRequest) CallOptions() (v4.LanguageModelCallOptions, error) {
	opts := deepCopy(r.LanguageModelCallOptions)
	opts.Prompt = make(v4.LanguageModelPrompt, len(r.Prompt))
	for i, m := range r.Prompt {
		vm, err := m.V4()
		if err != nil {
			return v4.LanguageModelCallOptions{}, fmt.Errorf("prompt[%d]: %w", i, err)
		}
		opts.Prompt[i] = vm
	}
	return opts, nil
}

// LanguageRequestFromCallOptions handles language request from call options.
func LanguageRequestFromCallOptions(o v4.LanguageModelCallOptions) (*LanguageRequest, error) {
	r := &LanguageRequest{LanguageModelCallOptions: deepCopy(o)}
	r.LanguageModelCallOptions.Prompt = nil
	r.Prompt = make([]Message, len(o.Prompt))
	for i, m := range o.Prompt {
		cm, err := MessageFromV4(m)
		if err != nil {
			return nil, fmt.Errorf("prompt[%d]: %w", i, err)
		}
		r.Prompt[i] = cm
	}
	return r, nil
}

// Validate validates validate invariants.
func (r *EmbeddingRequest) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("embedding request", &r.EmbeddingModelCallOptions); err != nil {
		return err
	}
	return check("embedding request.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *ImageRequest) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("image request", &r.ImageModelCallOptions); err != nil {
		return err
	}
	return check("image request.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *SpeechRequest) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("speech request", &r.SpeechModelCallOptions); err != nil {
		return err
	}
	return check("speech request.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *TranscriptionRequest) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("transcription request", &r.TranscriptionModelCallOptions); err != nil {
		return err
	}
	return check("transcription request.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *VideoRequest) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("video request", &r.VideoModelCallOptions); err != nil {
		return err
	}
	return check("video request.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *DecisionRequest) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("decision request", &r.DecisionModelCallOptions); err != nil {
		return err
	}
	return check("decision request.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *Model3DRequest) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("model3d request", &r.Model3DRequest); err != nil {
		return err
	}
	return check("model3d request.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *RerankingRequest) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("reranking request", &r.RerankingModelCallOptions); err != nil {
		return err
	}
	return check("reranking request.ext", r.Ext)
}

// Validate validates validate invariants.
func (r *ModerationRequest) Validate() error {
	if r == nil {
		return nil
	}
	if err := check("moderation request", &r.ModerationRequest); err != nil {
		return err
	}
	return check("moderation request.ext", r.Ext)
}
