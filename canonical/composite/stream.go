// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"encoding/json"
	"time"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

type StreamEvent struct {
	v4.LanguageModelStreamPart
	Ext *StreamExt `json:"ext,omitempty"`

	WireReceivedAt time.Time `json:"-"`

	RawEventType string `json:"-"`

	RawData json.RawMessage `json:"-"`

	RawFrame []byte `json:"-"`

	RawFrameComment bool `json:"-"`

	RawFrameSibling bool `json:"-"`

	UsageSemantics UsageSemantics `json:"-"`

	UsageDelta *Usage `json:"-"`

	Interrupted bool `json:"-"`

	ToolNamespace string `json:"-"`
}

type UsageSemantics string

const (
	UsageIncremental        UsageSemantics = ""
	UsageCumulativeSnapshot UsageSemantics = "cumulative_snapshot"
)

// Usage handles usage.
func (e *StreamEvent) Usage() (Usage, bool) {
	var u Usage
	ok := false
	if e.LanguageModelStreamPart.Usage != nil {
		u.Tokens = deepCopy(*e.LanguageModelStreamPart.Usage)
		ok = true
	}
	if e.Ext != nil && e.Ext.UsageExtension != nil {
		u.Ext = deepCopy(*e.Ext.UsageExtension)
		ok = true
	}
	return u, ok
}

// SetUsage handles set usage.
func (e *StreamEvent) SetUsage(u Usage) {
	tokens := deepCopy(u.Tokens)
	e.LanguageModelStreamPart.Usage = &tokens
	if extUsageUnset(u.Ext) {
		if e.Ext != nil {
			e.Ext.UsageExtension = nil
		}
		return
	}
	if e.Ext == nil {
		e.Ext = &StreamExt{}
	}
	x := deepCopy(u.Ext)
	e.Ext.UsageExtension = &x
}

// Clone handles clone.
func (e *StreamEvent) Clone() *StreamEvent {
	if e == nil {
		return nil
	}
	c := deepCopy(*e)
	return &c
}

// Validate validates validate invariants.
func (e *StreamEvent) Validate() error {
	if e == nil {
		return nil
	}
	if err := check("stream part", &e.LanguageModelStreamPart); err != nil {
		return err
	}
	return check("stream part.ext", e.Ext)
}
