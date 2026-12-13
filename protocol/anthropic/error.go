package anthropic

import (
	"encoding/json"

	anthropicmessages "github.com/CCH-HQ/llm-routing-core/convert/anthropic_messages"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type errorEnvelope struct {
	Type  string      `json:"type"`
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	return json.Marshal(errorEnvelope{
		Type:  "error",
		Error: errorDetail{Type: anthropicmessages.HTTPErrorType(statusCode, clientError.Type), Message: clientError.Message},
	})
}
