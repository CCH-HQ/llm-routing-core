package anthropic

import (
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

var _ protocol.ResponseViewReader = (*Adapter)(nil)

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	return &rawview.Request{Messages: []rawview.Message{anthropicMessageView(protocol.DocRoot(body))}}
}
