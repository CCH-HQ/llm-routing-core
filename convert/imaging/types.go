// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package imaging provides imaging primitives.
package imaging

import (
	"encoding/json"
	"time"
)

type Request struct {
	Model string

	Stream      bool
	StreamFalse bool

	Operation string

	ClientFormat string
	Image        *Params

	Audit DecodeAudit
}

type Params struct {
	Prompt         string
	NegativePrompt string

	N           *int
	Size        string
	AspectRatio string

	Resolution string
	Quality    string
	Style      string

	ResponseFormat string
	Background     string

	OutputFormat      string
	OutputCompression *int
	Moderation        string
	User              string
	Seed              *int64
	InputFidelity     string

	PartialImages    *int
	PersonGeneration string
	Sources          []Ref
	Mask             *Ref
	MaskMode         string
	EditMode         string
	Watermark        *bool
	PromptExtend     *bool

	Task                 string
	Complexity           string
	FrameCount           *int
	FrameDurationMs      *int
	SVGModel             string
	LayerDecomposition   *bool
	LayerMaxImages       *int
	LayerTextRecognition *bool

	Extras map[string]json.RawMessage
}

// OutputCount handles output count.
func (p *Params) OutputCount() int {
	if p == nil || p.N == nil || *p.N <= 0 {
		return 1
	}
	return *p.N
}

type Ref struct {
	MIMEType string
	Filename string
	Data     []byte
	Source   string
}

type Response struct {
	Model              string
	ID                 string
	ProviderResponseID string
	Operation          string

	Created  int64
	Resource Resource

	Content []Content
	Usage   Usage

	Unbilled map[string]int64

	Audit    []AuditEntry
	Extracts []Extract

	ResponseFormat string

	ProviderMetadata    json.RawMessage
	SafetyIdentifier    string
	PromptFilterResults json.RawMessage
}

type Resource struct {
	ID     string
	Status string
}

type Content struct {
	Image *Image
	Text  string
}

type Image struct {
	URL       string
	Data      string
	MediaType string
	Width     int
	Height    int

	RevisedPrompt        string
	Quality              string
	Size                 string
	Background           string
	OutputFormat         string
	Action               string
	ExpiresAt            *time.Time
	FileOutput           json.RawMessage
	StorageError         json.RawMessage
	ContentFilterResults json.RawMessage

	ZIndex          *int
	LayerRole       string
	BoundingBox     json.RawMessage
	TextRecognition json.RawMessage
}

// Images handles images.
func (r *Response) Images() []Image {
	var out []Image
	for _, c := range r.Content {
		if c.Image != nil {
			out = append(out, *c.Image)
		}
	}
	return out
}

type DecodeAudit struct {
	UnknownFields []UnknownField
	Presence      []PresenceFact
	Extracts      []Extract

	ProviderScoped map[string]json.RawMessage

	DuplicateKeys bool
}

type UnknownField struct {
	WirePath string
	WireName string
	Value    json.RawMessage
}

type PresenceFact struct {
	Mapping  string
	WirePath string
	Kind     string
}

type Extract struct {
	Mapping  string
	WirePath string
}

type AuditEntry struct {
	Kind     string
	WirePath string
	WireName string
	Reason   string
}

const (
	AuditLossy             = "lossy"
	AuditImageNotDelivered = "image_not_delivered"
)

// Auditor defines the interface for auditor.
type Auditor interface {
	AuditLossy(path, reason string)
}

type AuditRecorder struct {
	Entries []AuditEntry
}

// AuditLossy handles audit lossy.
func (r *AuditRecorder) AuditLossy(path, reason string) {
	r.Entries = append(r.Entries, AuditEntry{Kind: AuditLossy, WirePath: path, Reason: reason})
}

// Unsupported handles unsupported.
func (r *AuditRecorder) Unsupported(feature, details string) {
	r.Entries = append(r.Entries, AuditEntry{Kind: "unsupported", WirePath: feature, Reason: details})
}
