package openairesponses

import (
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
)

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	return openaicompat.EncodeErrorEnvelope(statusCode, clientError)
}
