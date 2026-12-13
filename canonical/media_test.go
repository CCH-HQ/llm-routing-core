package canonical

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode"
)

func TestMediaRefIsValidRejectsInlineAndBodyRefCoexistence(t *testing.T) {
	ref := MediaRef{
		Kind:    MediaKindImage,
		Inline:  []byte("abc"),
		BodyRef: &BodyRef{SpoolPath: "/tmp/foo", SizeBytes: 1024},
	}
	if ref.IsValid() {
		t.Fatal("MediaRef with both Inline and BodyRef must be invalid")
	}
}

func TestMediaRefIsValidAllowsEitherOrNeither(t *testing.T) {
	cases := []MediaRef{
		{Kind: MediaKindImage}, // empty placeholder
		{Kind: MediaKindImage, Inline: []byte("data")},
		{Kind: MediaKindImage, BodyRef: &BodyRef{SpoolPath: "/tmp/x"}},
		{Kind: MediaKindFile, SourcePath: "/audit/only"},
	}
	for i, ref := range cases {
		if !ref.IsValid() {
			t.Fatalf("case %d: ref %+v should be valid", i, ref)
		}
	}
}

func TestMediaRefIsEmptyDistinguishesPlaceholderFromBackedRef(t *testing.T) {
	empty := MediaRef{Kind: MediaKindImage, SourcePath: "/audit/only"}
	if !empty.IsEmpty() {
		t.Fatal("MediaRef without Inline/BodyRef must be empty")
	}
	withInline := MediaRef{Kind: MediaKindImage, Inline: []byte("x")}
	if withInline.IsEmpty() {
		t.Fatal("MediaRef with Inline must not be empty")
	}
	withBody := MediaRef{Kind: MediaKindImage, BodyRef: &BodyRef{}}
	if withBody.IsEmpty() {
		t.Fatal("MediaRef with BodyRef must not be empty")
	}
}

func TestMediaRefRoundTripPreservesFields(t *testing.T) {
	original := MediaRef{
		Kind:       MediaKindAudio,
		MIMEType:   "audio/wav",
		Filename:   "voice.wav",
		SizeBytes:  4096,
		Inline:     []byte("\x00\x01\x02"),
		SourcePath: "/spool/v1",
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var round MediaRef
	if err := json.Unmarshal(data, &round); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(original, round) {
		t.Fatalf("round-trip diff: %+v vs %+v", original, round)
	}
}

func TestMediaRefBodyRefRoundTrip(t *testing.T) {
	original := MediaRef{
		Kind:    MediaKindVideo,
		BodyRef: &BodyRef{SpoolPath: "/spool/video.mp4", SizeBytes: 16 * 1024 * 1024, SHA256: "abc123"},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var round MediaRef
	if err := json.Unmarshal(data, &round); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if round.BodyRef == nil ||
		round.BodyRef.SpoolPath != original.BodyRef.SpoolPath ||
		round.BodyRef.SizeBytes != original.BodyRef.SizeBytes ||
		round.BodyRef.SHA256 != original.BodyRef.SHA256 {
		t.Fatalf("BodyRef round-trip diff: %+v vs %+v", original.BodyRef, round.BodyRef)
	}
}

func TestBodyRefHoldsNoByteFields(t *testing.T) {
	ty := reflect.TypeOf(BodyRef{})
	for i := 0; i < ty.NumField(); i++ {
		f := ty.Field(i)
		switch f.Type.Kind() {
		case reflect.Slice:
			if f.Type.Elem().Kind() == reflect.Uint8 {
				t.Fatalf("BodyRef.%s is []byte; BodyRef must reference data by path, not hold bytes", f.Name)
			}
		case reflect.Interface:
			t.Fatalf("BodyRef.%s is interface; refuse io.Reader / io.ReadCloser embedding (BodyRef is a value type, transport is hot-path concern)", f.Name)
		case reflect.Pointer:

		}
	}
}

func TestExtrasTypeIsRawMessageMap(t *testing.T) {
	ty := reflect.TypeOf((*Extras)(nil)).Elem()
	if ty.Kind() != reflect.Map {
		t.Fatalf("Extras kind = %v, want map", ty.Kind())
	}
	if ty.Key().Kind() != reflect.String {
		t.Fatalf("Extras key = %v, want string", ty.Key().Kind())
	}
	want := reflect.TypeOf(json.RawMessage(nil))
	if !ty.Elem().AssignableTo(want) {
		t.Fatalf("Extras value type = %v, want json.RawMessage", ty.Elem())
	}
}

func TestMediaKindValuesAreLowerCase(t *testing.T) {
	for _, k := range []MediaKind{MediaKindImage, MediaKindAudio, MediaKindVideo, MediaKindFile} {
		s := string(k)
		if s == "" {
			t.Fatalf("MediaKind has empty value")
		}
		for _, r := range s {
			if r < 'a' || r > 'z' {
				t.Fatalf("MediaKind %q contains non-lowercase-ascii rune %q", s, r)
			}
		}
		if strings.ToLower(s) != s || strings.IndexFunc(s, unicode.IsSpace) != -1 {
			t.Fatalf("MediaKind %q must be lowercase no-whitespace", s)
		}
	}
}
