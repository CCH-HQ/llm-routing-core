package openaicompat

import (
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

var _ protocol.ResponseViewReader = (*Adapter)(nil)

var (
	openAIChatResponseViewSpec = jsonfacts.Names("choices")
	openAIChatChoiceViewSpec   = jsonfacts.Names("message")
)

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	f := jsonfacts.CollectDoc(protocol.DocRoot(body), openAIChatResponseViewSpec)
	view := &rawview.Request{}
	rawview.ElementsOf(f.Get("choices"), func(choice jsondoc.Value) bool {
		cf := jsonfacts.CollectDoc(choice, openAIChatChoiceViewSpec)
		readOpenAIChatMessageView(view, cf.Get("message"))
		return true
	})
	return view
}
