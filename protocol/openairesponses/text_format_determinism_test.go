package openairesponses

import (
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeRequestTextFormatIsDeterministic(t *testing.T) {
	adapter := NewAdapter()
	bodies := []string{
		`{"model":"m","input":"hi","text":{"format":{"Format":[],"format":{"type":"json_object"}}}}`,
		`{"model":"m","input":"hi","text":{"format":{"format":{"type":"json_object"},"Format":[]}}}`,
		`{"model":"m","input":"hi","text":{"format":{"Format":{"type":"text"},"format":{"type":"json_object"}}}}`,
	}
	for _, body := range bodies {
		first, err := adapter.DecodeRequest([]byte(body), http.Header{})
		if err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
		for i := 0; i < 200; i++ {
			again, err := adapter.DecodeRequest([]byte(body), http.Header{})
			if err != nil {
				t.Fatalf("decode %s: %v", body, err)
			}
			if !sameResponseFormat(first.ResponseFormat, again.ResponseFormat) {
				t.Fatalf("decode %s run %d: ResponseFormat %+v, first run %+v", body, i, again.ResponseFormat, first.ResponseFormat)
			}
		}
	}
}

func sameResponseFormat(a, b *canonical.ResponseFormat) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Type == b.Type && a.Name == b.Name && a.Strict == b.Strict && len(a.Schema) == len(b.Schema)
}
