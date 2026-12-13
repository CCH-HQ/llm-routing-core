package gemini

import (
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

var _ protocol.ResponseViewReader = (*Adapter)(nil)

var (
	geminiResponseViewSpec  = jsonfacts.Names("candidates")
	geminiCandidateViewSpec = jsonfacts.Names("content")
)

// ReadResponseView handles read response view.
func (a *Adapter) ReadResponseView(body []byte) *rawview.Request {
	f := jsonfacts.CollectDoc(protocol.DocRoot(body), geminiResponseViewSpec)
	view := &rawview.Request{}
	rawview.ElementsOf(f.Get("candidates"), func(candidate jsondoc.Value) bool {
		cf := jsonfacts.CollectDoc(candidate, geminiCandidateViewSpec)
		view.Messages = append(view.Messages, geminiContentView(cf.Get("content")))
		return true
	})
	return view
}
