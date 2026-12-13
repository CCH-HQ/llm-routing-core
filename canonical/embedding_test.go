package canonical

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"testing"
)

func TestEmbeddingRequestRoundTripPreservesMultimodalInput(t *testing.T) {
	dims := 768
	original := EmbeddingRequest{
		Inputs: []EmbeddingInput{
			{Parts: []ContentBlock{{Type: ContentTypeText, Text: "hello"}, {Type: ContentTypeImage, Image: &ImageContent{Data: "aW1n", MediaType: "image/png"}}}},
			{TokenIDs: []int64{1, 2, 3}, InputType: EmbeddingInputDocument},
		},
		InputType:    EmbeddingInputQuery,
		Dimensions:   &dims,
		ValueTypes:   []EmbeddingValueType{EmbeddingValueInt8},
		WireEncoding: EmbeddingWireBase64,
		User:         "user-a",
		Extras:       Extras{"vendor_specific": json.RawMessage(`{"foo":1}`)},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var round EmbeddingRequest
	if err := json.Unmarshal(data, &round); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(round.Inputs) != 2 || round.Inputs[0].Parts[0].Text != "hello" || round.Inputs[0].Parts[1].Image == nil {
		t.Fatalf("inputs lost: %+v", round.Inputs)
	}
	if len(round.Inputs[1].TokenIDs) != 3 || round.EffectiveInputType(1) != EmbeddingInputDocument || round.EffectiveInputType(0) != EmbeddingInputQuery {
		t.Fatalf("token input or input types lost: %+v", round)
	}
	if round.Dimensions == nil || *round.Dimensions != 768 || round.WireEncoding != EmbeddingWireBase64 || round.ValueTypes[0] != EmbeddingValueInt8 {
		t.Fatalf("scalar fields lost: %+v", round)
	}
	if string(round.Extras["vendor_specific"]) != `{"foo":1}` {
		t.Fatalf("extras = %+v", round.Extras)
	}
}

func TestEmbeddingRequestDimensionsDistinguishesUnsetFromZero(t *testing.T) {
	unset := EmbeddingRequest{}
	if unset.Dimensions != nil {
		t.Fatalf("default Dimensions = %v, want nil", unset.Dimensions)
	}
	zero := 0
	explicit := EmbeddingRequest{Dimensions: &zero}
	if explicit.Dimensions == nil || *explicit.Dimensions != 0 {
		t.Fatalf("explicit zero Dimensions = %v, want pointer to 0", explicit.Dimensions)
	}
}

func TestEmbeddingInputHelpers(t *testing.T) {
	req := &EmbeddingRequest{Inputs: []EmbeddingInput{
		{Parts: []ContentBlock{{Type: ContentTypeText, Text: "a"}, {Type: ContentTypeText, Text: "b"}}},
		{Parts: []ContentBlock{{Type: ContentTypeImage, Image: &ImageContent{URL: "https://x/1.png"}}}},
		{TokenIDs: []int64{9}},
	}}
	if got := req.TextInputs(); got[0] != "a\nb" || got[1] != "" || got[2] != "" {
		t.Fatalf("TextInputs = %q", got)
	}
	if !req.Inputs[0].TextOnly() || req.Inputs[1].TextOnly() || req.Inputs[2].TextOnly() {
		t.Fatal("TextOnly must be true only for text parts")
	}
	if req.Inputs[1].ImageCount() != 1 {
		t.Fatalf("ImageCount = %d", req.Inputs[1].ImageCount())
	}
	if types := req.RequestedValueTypes(); len(types) != 1 || types[0] != EmbeddingValueFloat {
		t.Fatalf("default value types = %v, want float", types)
	}
}

func TestFloat32Base64IsLittleEndian(t *testing.T) {
	values := []float32{1, -2.5, 0.125}
	encoded := EncodeFloat32Base64(values)
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}

	if len(raw) != 12 || raw[0] != 0x00 || raw[1] != 0x00 || raw[2] != 0x80 || raw[3] != 0x3f {
		t.Fatalf("bytes = % x", raw)
	}
	decoded, err := DecodeFloat32Base64(encoded)
	if err != nil {
		t.Fatal(err)
	}
	for i := range values {
		if math.Float32bits(decoded[i]) != math.Float32bits(values[i]) {
			t.Fatalf("decoded[%d] = %v, want %v", i, decoded[i], values[i])
		}
	}
	if _, err := DecodeFloat32Base64(base64.StdEncoding.EncodeToString([]byte{1, 2, 3})); err == nil {
		t.Fatal("3 bytes must not decode as float32 values")
	}
}

func TestEmbeddingVectorValueTypesAndDimensions(t *testing.T) {
	v := EmbeddingVector{Float: []float32{1, 2, 3}, Int8: []int8{1, 2, 3}}
	if !v.HasValueType(EmbeddingValueFloat) || !v.HasValueType(EmbeddingValueInt8) || v.HasValueType(EmbeddingValueBinary) {
		t.Fatalf("HasValueType wrong for %+v", v)
	}
	if v.Dimensions() != 3 {
		t.Fatalf("Dimensions = %d", v.Dimensions())
	}
	if (EmbeddingVector{Ubinary: []uint8{0xff, 0x01}}).Dimensions() != 16 {
		t.Fatal("packed binary vectors carry 8 dimensions per byte")
	}
}

func TestRequestMarksExtractedEmbeddingFields(t *testing.T) {
	req := &Request{}
	req.MarkPresent("embedding.dimensions", "$.dimensions", PresenceKindZero)
	req.MarkPresent("embedding.encoding_format", "$.encoding_format", PresenceKindEmptyString)
	if !req.Presence.ContainsKind("embedding.dimensions", PresenceKindZero) {
		t.Fatal("MarkPresent should record explicit zero")
	}
	if !req.Presence.ContainsKind("embedding.encoding_format", PresenceKindEmptyString) {
		t.Fatal("MarkPresent should record explicit empty string")
	}
	if !req.ExtractedMappings.Contains("embedding.dimensions") {
		t.Fatal("ExtractedMappings should record extracted mapping")
	}
}

func TestRerankRequestHelpers(t *testing.T) {
	req := &RerankRequest{
		Query:     TextRerankItem("q"),
		Documents: []RerankItem{TextRerankItem("a"), {Parts: []ContentBlock{{Type: ContentTypeImage, Image: &ImageContent{URL: "u"}}}}},
	}
	if got := req.DocumentTexts(); got[0] != "a" || got[1] != "" {
		t.Fatalf("DocumentTexts = %q", got)
	}
	if !req.Query.TextOnly() || req.Documents[1].TextOnly() {
		t.Fatal("TextOnly wrong")
	}
}
