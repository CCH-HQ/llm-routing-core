// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"fmt"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

var (
	_ protocol.StreamOpener             = (*streamEncoder)(nil)
	_ protocol.RawStreamFrameSuppressor = (*streamEncoder)(nil)
)

// OpenStream writes response.created and response.in_progress before any upstream frame was written. From then on the
// session owns the response: upstream frames passed through get its response id (and previous_response_id) and
// continue its sequence numbers, and the upstream's own opening events are not written again. A session that already
// wrote its first event returns nothing.
func (e *streamEncoder) OpenStream(model string) ([]protocol.EncodedStreamEvent, error) {
	if e == nil || e.createdEmitted {
		return nil, nil
	}
	if e.model == "" {
		e.model = model
	}
	created, err := emit("response.created", map[string]any{
		"type":            "response.created",
		"sequence_number": e.nextSeq(),
		"response":        e.responseSkeleton("in_progress", nil),
	})
	if err != nil {
		return nil, err
	}
	progress, err := e.inProgressEvent()
	if err != nil {
		return nil, err
	}
	e.createdEmitted = true
	e.opened = true
	return []protocol.EncodedStreamEvent{created, progress}, nil
}

// StreamProgress repeats response.in_progress on an opened response that has no output yet.
func (e *streamEncoder) StreamProgress() ([]protocol.EncodedStreamEvent, error) {
	if e == nil || !e.opened || e.terminalEmitted || e.current != nil || e.nextOutputIndex > 0 || len(e.outputsSnapshot) > 0 {
		return nil, nil
	}
	progress, err := e.inProgressEvent()
	if err != nil {
		return nil, err
	}
	return []protocol.EncodedStreamEvent{progress}, nil
}

func (e *streamEncoder) inProgressEvent() (protocol.EncodedStreamEvent, error) {
	return emit("response.in_progress", map[string]any{
		"type":            "response.in_progress",
		"sequence_number": e.nextSeq(),
		"response":        e.responseSkeleton("in_progress", nil),
	})
}

// SuppressRawStreamFrame reports the upstream's opening events on an opened session: the client already has them.
func (e *streamEncoder) SuppressRawStreamFrame(eventType string, data []byte) bool {
	if e == nil || !e.opened {
		return false
	}
	if eventType == "" {
		eventType = gjson.GetBytes(data, "type").String()
	}
	switch eventType {
	case "response.created", "response.queued", "response.in_progress":
		return true
	}
	return false
}

// renumberOpenedFrame gives an upstream frame passed through an opened session the session's next sequence number, so
// the client sees one gapless sequence across the opening events, failover and the upstream's own frames.
func (e *streamEncoder) renumberOpenedFrame(data []byte) ([]byte, error) {
	if e == nil || !e.opened || len(data) == 0 {
		return data, nil
	}
	if seq := gjson.GetBytes(data, "sequence_number"); seq.Type != gjson.Number {
		return data, nil
	}
	out, err := sjson.SetBytes(data, "sequence_number", e.nextSeq())
	if err != nil {
		return nil, fmt.Errorf("renumber sequence_number: %w", err)
	}
	return out, nil
}
