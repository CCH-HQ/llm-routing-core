package canonical

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestTokenCountRequestRoundTripPreservesTextsAndHint(t *testing.T) {
	original := TokenCountRequest{
		Texts: []ContentBlock{
			{Type: ContentTypeText, Text: "hello world"},
			{Type: ContentTypeText, Text: "second message"},
		},
		Model:        "gpt-4o",
		EndpointHint: "openai.chat_completions",
		Extras:       Extras{"include_system": json.RawMessage(`true`)},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var round TokenCountRequest
	if err := json.Unmarshal(data, &round); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(original, round) {
		t.Fatalf("round-trip diff: %+v vs %+v", original, round)
	}
}

func TestTokenCountRequestEmptyTextsValid(t *testing.T) {
	r := TokenCountRequest{Texts: []ContentBlock{}, Model: "any"}

	if len(r.Texts) != 0 || r.Model == "" {
		t.Fatalf("constructed = %+v", r)
	}
}
