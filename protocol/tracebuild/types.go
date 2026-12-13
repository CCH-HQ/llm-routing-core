// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package tracebuild provides tracebuild primitives.
package tracebuild

import "encoding/json"

const Schema = "cchp.trace.v1"

type Input struct {
	CatalogEndpointID string

	Protocol            string
	Request             []byte
	RequestContentType  string
	Response            []byte
	ResponseContentType string

	Frames []byte

	Stream     *Stream
	StatusCode int
}

type Coverage string

const (
	CoverageFull       Coverage = "full"
	CoverageStructured Coverage = "structured"
	CoverageTimeline   Coverage = "timeline"
	CoverageRaw        Coverage = "raw"
)

type BlockType string

const (
	BlockSystem             BlockType = "system"
	BlockUserInput          BlockType = "user_input"
	BlockAssistantText      BlockType = "assistant_text"
	BlockThinking           BlockType = "thinking"
	BlockToolDefinition     BlockType = "tool_definition"
	BlockToolCall           BlockType = "tool_call"
	BlockToolResult         BlockType = "tool_result"
	BlockWebSearchCall      BlockType = "web_search_call"
	BlockWebSearchResult    BlockType = "web_search_result"
	BlockImage              BlockType = "image"
	BlockAudio              BlockType = "audio"
	BlockVideo              BlockType = "video"
	BlockFile               BlockType = "file"
	BlockCitation           BlockType = "citation"
	BlockRefusal            BlockType = "refusal"
	BlockError              BlockType = "error"
	BlockEmbedding          BlockType = "embedding"
	BlockModerationResult   BlockType = "moderation_result"
	BlockEvaluationQuestion BlockType = "evaluation_question"
	BlockEvaluationAnswer   BlockType = "evaluation_answer"
	BlockRerankResult       BlockType = "rerank_result"
	BlockTaskStatus         BlockType = "task_status"
	BlockModel3D            BlockType = "model3d"
	BlockParameters         BlockType = "parameters"
	BlockToolAddition       BlockType = "tool_addition"
	BlockAgentMessage       BlockType = "agent_message"
	BlockCompaction         BlockType = "compaction"
	BlockCompactionTrigger  BlockType = "compaction_trigger"
	BlockMessageFields      BlockType = "message_fields"
	BlockResponseFields     BlockType = "response_fields"
	BlockUnknown            BlockType = "unknown"
)

type Block struct {
	Type      BlockType       `json:"type"`
	Role      string          `json:"role,omitempty"`
	Text      string          `json:"text,omitempty"`
	Name      string          `json:"name,omitempty"`
	ID        string          `json:"id,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	Output    json.RawMessage `json:"output,omitempty"`
	Redacted  bool            `json:"redacted,omitempty"`
	Encrypted bool            `json:"encrypted,omitempty"`
	MediaType string          `json:"mediaType,omitempty"`
	Query     string          `json:"query,omitempty"`
	Sources   []Source        `json:"sources,omitempty"`
	Path      string          `json:"path"`
	Meta      map[string]any  `json:"meta,omitempty"`

	ProviderFields []ProviderField `json:"providerFields,omitempty"`
}

type ProviderField struct {
	Direction string `json:"direction"`

	WirePath string `json:"wirePath"`

	MappingName string `json:"mappingName"`

	DisplayName string `json:"displayName"`

	ValueType string `json:"valueType"`

	Value json.RawMessage `json:"value,omitempty"`
}

type UnknownField struct {
	Direction string          `json:"direction"`
	WirePath  string          `json:"wirePath"`
	Reason    string          `json:"reason"`
	ValueType string          `json:"valueType"`
	Value     json.RawMessage `json:"value,omitempty"`
}

type Source struct {
	URL   string `json:"url,omitempty"`
	Title string `json:"title,omitempty"`
	Text  string `json:"text,omitempty"`
}

type Usage struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	TotalTokens      int64 `json:"totalTokens"`
	ReasoningTokens  int64 `json:"reasoningTokens,omitempty"`
	CacheReadTokens  int64 `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64 `json:"cacheWriteTokens,omitempty"`
}

type Event struct {
	Index     int             `json:"index"`
	At        string          `json:"at,omitempty"`
	Direction string          `json:"direction"`
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Binary    bool            `json:"binary,omitempty"`
	Size      int             `json:"size"`
	Path      string          `json:"path"`
	Data      json.RawMessage `json:"data,omitempty"`
}

type FieldNote struct {
	Direction     string          `json:"direction"`
	WirePath      string          `json:"wirePath"`
	SemanticField string          `json:"semanticField"`
	Value         json.RawMessage `json:"value,omitempty"`
}

type Trace struct {
	Schema    string `json:"schema"`
	Operation string `json:"operation,omitempty"`

	Endpoint   string      `json:"endpoint,omitempty"`
	Format     string      `json:"format,omitempty"`
	Coverage   Coverage    `json:"coverage"`
	Model      string      `json:"model,omitempty"`
	StopReason string      `json:"stopReason,omitempty"`
	Usage      *Usage      `json:"usage,omitempty"`
	Request    []Block     `json:"request"`
	Response   []Block     `json:"response"`
	Events     []Event     `json:"events,omitempty"`
	Fields     []FieldNote `json:"fields,omitempty"`

	ProviderFields []ProviderField `json:"providerFields,omitempty"`

	UnknownFields []UnknownField `json:"unknownFields,omitempty"`
	Warnings      []string       `json:"warnings,omitempty"`
}
