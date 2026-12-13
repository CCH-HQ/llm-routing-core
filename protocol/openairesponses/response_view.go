package openairesponses

import (
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

var _ protocol.ResponseViewReader = (*Adapter)(nil)

var responsesResponseViewSpec = jsonfacts.Names("output")

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	f := jsonfacts.CollectDoc(protocol.DocRoot(body), responsesResponseViewSpec)
	return &rawview.Request{Messages: responsesInputView(f.Get("output"))}
}
