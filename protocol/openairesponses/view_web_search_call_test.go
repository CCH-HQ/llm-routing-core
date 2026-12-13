package openairesponses

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

var responsesWebSearchCallViewBodies = []string{
	`{"model":"m","input":[{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"q"}}]}`,
	`{"model":"m","input":[{"role":"user","content":"hi"},{"type":"web_search_call","id":"ws_1","status":"completed"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`,
	`{"model":"m","input":[{"type":"reasoning","summary":[],"id":"rs_1"},{"type":"web_search_call","id":"ws_2","status":"completed"}]}`,
	`{"model":"m","input":{"type":"web_search_call","id":"ws_3","status":"completed"}}`,
	`{"model":"m","input":[{"type":"web_search_call","id":1,"role":2,"content":3}]}`,
	`{"model":"m","input":[{"type":"web_search_call","content":[{"type":"input_image","image_url":"https://example.com/a.png"}]}]}`,
}

func TestRequestViewWebSearchCallInputMatchesDecode(t *testing.T) {
	adapter := NewAdapter()
	for _, body := range responsesWebSearchCallViewBodies {
		if diff := protocoltest.CompareRequestView(adapter, []byte(body), nil, openairesponsesViewOptions); diff != "" {
			t.Error(diff)
		}
	}
}
