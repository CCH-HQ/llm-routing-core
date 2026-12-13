// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package vendorformat provides vendorformat primitives.
package vendorformat

import (
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

type Base struct {
	FormatName string
}

// Name returns the stable identifier of this component.
func (b Base) Name() string { return b.FormatName }

// Capabilities handles capabilities.
func (b Base) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{Buffered: true}
}

// DecodeRequest decodes request from wire format.
func (b Base) DecodeRequest(_ []byte, _ http.Header) (*canonical.Request, error) {
	return nil, b.unsupported("request decoding")
}

// EncodeRequest encodes request into wire format.
func (b Base) EncodeRequest(_ *canonical.Request) ([]byte, error) {
	return nil, b.unsupported("request encoding")
}

// DecodeStreamEvent decodes stream event from wire format.
func (b Base) DecodeStreamEvent(_ string, _ []byte) ([]*canonical.StreamEvent, error) {
	return nil, b.unsupported("streaming")
}

// EncodeStreamEvent encodes stream event into wire format.
func (b Base) EncodeStreamEvent(_ *canonical.StreamEvent) (string, []byte, error) {
	return "", nil, b.unsupported("streaming")
}

// OutboundPath handles outbound path.
func (b Base) OutboundPath(_ canonical.Operation) string { return "" }

// OutboundHeaders handles outbound headers.
func (b Base) OutboundHeaders(_ *canonical.Request) http.Header { return http.Header{} }

func (b Base) unsupported(what string) error {
	return routingerr.New(routingerr.KindNotImplemented, b.FormatName+" format has no "+what)
}
