// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

type RequestExt struct {
	ReasoningConfig    *ext.ReasoningConfig    `json:"ReasoningConfig,omitempty"`
	MultiChoiceRequest *ext.MultiChoiceRequest `json:"MultiChoiceRequest,omitempty"`
	CacheFacts         *ext.CacheFacts         `json:"CacheFacts,omitempty"`
	SessionFacts       *ext.SessionFacts       `json:"SessionFacts,omitempty"`
	GatewayFacts       *ext.GatewayFacts       `json:"GatewayFacts,omitempty"`
	TokenCountRequest  *ext.TokenCountRequest  `json:"TokenCountRequest,omitempty"`
	Audit              *ext.Audit              `json:"Audit,omitempty"`

	ClientCallback *ext.ClientCallback `json:"ClientCallback,omitempty"`

	TaskRef *ext.TaskRef `json:"TaskRef,omitempty"`

	MediaRef []ext.MediaRef `json:"MediaRef,omitempty"`

	VideoGenerationOptions *ext.VideoGenerationOptions `json:"VideoGenerationOptions,omitempty"`

	ImageGenerationOptions *ext.ImageGenerationOptions `json:"ImageGenerationOptions,omitempty"`

	DecisionFacts *ext.DecisionFacts `json:"DecisionFacts,omitempty"`

	EmbeddingOptions *ext.EmbeddingOptions `json:"EmbeddingOptions,omitempty"`

	RerankOptions *ext.RerankOptions `json:"RerankOptions,omitempty"`

	AudioOutputRequest *ext.AudioOutputRequest `json:"AudioOutputRequest,omitempty"`

	TranscriptionOptions *ext.TranscriptionOptions `json:"TranscriptionOptions,omitempty"`
}

// Validate validates validate invariants.
func (e *RequestExt) Validate() error {
	if e == nil {
		return nil
	}
	for _, c := range []struct {
		path string
		v    any
	}{
		{"ext.ReasoningConfig", e.ReasoningConfig},
		{"ext.MultiChoiceRequest", e.MultiChoiceRequest},
		{"ext.CacheFacts", e.CacheFacts},
		{"ext.SessionFacts", e.SessionFacts},
		{"ext.GatewayFacts", e.GatewayFacts},
		{"ext.TokenCountRequest", e.TokenCountRequest},
		{"ext.Audit", e.Audit},
		{"ext.ClientCallback", e.ClientCallback},
		{"ext.TaskRef", e.TaskRef},
		{"ext.VideoGenerationOptions", e.VideoGenerationOptions},
		{"ext.ImageGenerationOptions", e.ImageGenerationOptions},
		{"ext.DecisionFacts", e.DecisionFacts},
		{"ext.EmbeddingOptions", e.EmbeddingOptions},
		{"ext.RerankOptions", e.RerankOptions},
		{"ext.AudioOutputRequest", e.AudioOutputRequest},
		{"ext.TranscriptionOptions", e.TranscriptionOptions},
	} {
		if err := check(c.path, c.v); err != nil {
			return err
		}
	}
	return checkEach("ext.MediaRef", e.MediaRef)
}

type ResponseExt struct {
	UsageExtension      *ext.UsageExtension      `json:"UsageExtension,omitempty"`
	ResponseFacts       *ext.ResponseFacts       `json:"ResponseFacts,omitempty"`
	MultiChoiceResponse *ext.MultiChoiceResponse `json:"MultiChoiceResponse,omitempty"`
	AudioOutput         *ext.AudioOutput         `json:"AudioOutput,omitempty"`
	TokenCountResult    *ext.TokenCountResult    `json:"TokenCountResult,omitempty"`
	Audit               *ext.Audit               `json:"Audit,omitempty"`

	MediaTask  *ext.MediaTask   `json:"MediaTask,omitempty"`
	TaskStatus *ext.TaskStatus  `json:"TaskStatus,omitempty"`
	MediaAsset []ext.MediaAsset `json:"MediaAsset,omitempty"`

	DecisionResultFacts *ext.DecisionResultFacts `json:"DecisionResultFacts,omitempty"`

	SessionFacts *ext.SessionFacts `json:"SessionFacts,omitempty"`
	CacheFacts   *ext.CacheFacts   `json:"CacheFacts,omitempty"`
	GatewayFacts *ext.GatewayFacts `json:"GatewayFacts,omitempty"`

	EmbeddingVectors *ext.EmbeddingVectors `json:"EmbeddingVectors,omitempty"`

	RerankResult *ext.RerankResult `json:"RerankResult,omitempty"`

	ImageResponseText []ext.ImageResponseText `json:"ImageResponseText,omitempty"`

	TranscriptionDetail *ext.TranscriptionDetail `json:"TranscriptionDetail,omitempty"`
}

// Validate validates validate invariants.
func (e *ResponseExt) Validate() error {
	if e == nil {
		return nil
	}
	for _, c := range []struct {
		path string
		v    any
	}{
		{"ext.UsageExtension", e.UsageExtension},
		{"ext.ResponseFacts", e.ResponseFacts},
		{"ext.MultiChoiceResponse", e.MultiChoiceResponse},
		{"ext.AudioOutput", e.AudioOutput},
		{"ext.TokenCountResult", e.TokenCountResult},
		{"ext.Audit", e.Audit},
		{"ext.MediaTask", e.MediaTask},
		{"ext.TaskStatus", e.TaskStatus},
		{"ext.DecisionResultFacts", e.DecisionResultFacts},
		{"ext.SessionFacts", e.SessionFacts},
		{"ext.CacheFacts", e.CacheFacts},
		{"ext.GatewayFacts", e.GatewayFacts},
		{"ext.EmbeddingVectors", e.EmbeddingVectors},
		{"ext.RerankResult", e.RerankResult},
		{"ext.TranscriptionDetail", e.TranscriptionDetail},
	} {
		if err := check(c.path, c.v); err != nil {
			return err
		}
	}
	return checkEach("ext.MediaAsset", e.MediaAsset)
}

type StreamExt struct {
	UsageExtension     *ext.UsageExtension     `json:"UsageExtension,omitempty"`
	ResponseFacts      *ext.ResponseFacts      `json:"ResponseFacts,omitempty"`
	StreamPosition     *ext.StreamPosition     `json:"StreamPosition,omitempty"`
	StreamSubEvent     []ext.StreamSubEvent    `json:"StreamSubEvent,omitempty"`
	BinaryDelta        *ext.BinaryDelta        `json:"BinaryDelta,omitempty"`
	ItemIdentity       *ext.ItemIdentity       `json:"ItemIdentity,omitempty"`
	Citation           []ext.Citation          `json:"Citation,omitempty"`
	ReasoningSignature *ext.ReasoningSignature `json:"ReasoningSignature,omitempty"`
	ServerToolCall     *ext.ServerToolCall     `json:"ServerToolCall,omitempty"`
	ServerToolResult   *ext.ServerToolResult   `json:"ServerToolResult,omitempty"`
	AudioOutput        *ext.AudioOutput        `json:"AudioOutput,omitempty"`
	Audit              *ext.Audit              `json:"Audit,omitempty"`

	MediaAsset *ext.MediaAsset `json:"MediaAsset,omitempty"`
}

// Validate validates validate invariants.
func (e *StreamExt) Validate() error {
	if e == nil {
		return nil
	}
	for _, c := range []struct {
		path string
		v    any
	}{
		{"ext.UsageExtension", e.UsageExtension},
		{"ext.ResponseFacts", e.ResponseFacts},
		{"ext.StreamPosition", e.StreamPosition},
		{"ext.BinaryDelta", e.BinaryDelta},
		{"ext.ItemIdentity", e.ItemIdentity},
		{"ext.ReasoningSignature", e.ReasoningSignature},
		{"ext.ServerToolCall", e.ServerToolCall},
		{"ext.ServerToolResult", e.ServerToolResult},
		{"ext.AudioOutput", e.AudioOutput},
		{"ext.Audit", e.Audit},
		{"ext.MediaAsset", e.MediaAsset},
	} {
		if err := check(c.path, c.v); err != nil {
			return err
		}
	}
	if err := checkEach("ext.StreamSubEvent", e.StreamSubEvent); err != nil {
		return err
	}
	return checkEach("ext.Citation", e.Citation)
}

type MessageExt struct {
	MessageSource *ext.MessageSource `json:"MessageSource,omitempty"`

	SystemBlock *ext.SystemBlock `json:"SystemBlock,omitempty"`
}

// Validate validates validate invariants.
func (e *MessageExt) Validate() error {
	if e == nil {
		return nil
	}
	if err := check("ext.MessageSource", e.MessageSource); err != nil {
		return err
	}
	return check("ext.SystemBlock", e.SystemBlock)
}

type PartExt struct {
	ItemIdentity       *ext.ItemIdentity       `json:"ItemIdentity,omitempty"`
	Citation           []ext.Citation          `json:"Citation,omitempty"`
	ReasoningSignature *ext.ReasoningSignature `json:"ReasoningSignature,omitempty"`
	ServerToolCall     *ext.ServerToolCall     `json:"ServerToolCall,omitempty"`
	ServerToolResult   *ext.ServerToolResult   `json:"ServerToolResult,omitempty"`
	AudioOutput        *ext.AudioOutput        `json:"AudioOutput,omitempty"`
}

// Validate validates validate invariants.
func (e *PartExt) Validate() error {
	if e == nil {
		return nil
	}
	for _, c := range []struct {
		path string
		v    any
	}{
		{"ext.ItemIdentity", e.ItemIdentity},
		{"ext.ReasoningSignature", e.ReasoningSignature},
		{"ext.ServerToolCall", e.ServerToolCall},
		{"ext.ServerToolResult", e.ServerToolResult},
		{"ext.AudioOutput", e.AudioOutput},
	} {
		if err := check(c.path, c.v); err != nil {
			return err
		}
	}
	return checkEach("ext.Citation", e.Citation)
}
