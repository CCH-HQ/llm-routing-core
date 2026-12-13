package protocol

import (
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

func ReadsRequestOnDemand(ep *catgen.Endpoint, adapter Adapter, body []byte) bool {
	if !onDemandEndpoint(ep, adapter) {
		return false
	}
	idx := jsondoc.Scan(body)
	if !idx.Valid() {
		return false
	}
	return ReadsDocumentOnDemand(ep, adapter, jsondoc.NewIndexed(body, idx))
}

func ReadsDocumentOnDemand(ep *catgen.Endpoint, adapter Adapter, doc *jsondoc.Doc) bool {
	if !onDemandEndpoint(ep, adapter) || doc == nil {
		return false
	}
	root := doc.Root()
	if !root.IsObject() || doc.Index().Duplicate() {
		return false
	}
	return adapter.(OnDemandRequestReader).ReadsDocOnDemand(root)
}

// DocRoot handles doc root.
func DocRoot(body []byte) jsondoc.Value {
	idx := jsondoc.Scan(body)
	if !idx.Valid() {
		return jsondoc.Value{}
	}
	return jsondoc.NewIndexed(body, idx).Root()
}

func onDemandEndpoint(ep *catgen.Endpoint, adapter Adapter) bool {
	if ep == nil || ep.EndpointType != catgen.EndpointTypeIDConversation || catalog.TransportOf(ep) == catalog.TransportWebSocket {
		return false
	}
	_, ok := adapter.(OnDemandRequestReader)
	return ok
}
