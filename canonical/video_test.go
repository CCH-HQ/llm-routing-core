package canonical

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestVideoRequestRoundTripPreservesSyncFields(t *testing.T) {
	duration := int64(5_000)
	fps := 24
	seed := int64(42)
	original := VideoRequest{
		Prompt:         "a dog running on grass",
		DurationMillis: &duration,
		Resolution:     "1024x576",
		FPS:            &fps,
		AspectRatio:    "16:9",
		Seed:           &seed,
		SourceImage:    &MediaRef{Kind: MediaKindImage, MIMEType: "image/png", Inline: []byte("img")},
		User:           "user-b",
		Extras:         Extras{"sora_specific": json.RawMessage(`{"motion":"smooth"}`)},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var round VideoRequest
	if err := json.Unmarshal(data, &round); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(original, round) {
		t.Fatalf("round-trip diff: %+v vs %+v", original, round)
	}
}

func TestVideoRequestZeroDurationVsUnset(t *testing.T) {
	zero := int64(0)
	r := VideoRequest{DurationMillis: &zero}
	if r.DurationMillis == nil || *r.DurationMillis != 0 {
		t.Fatalf("explicit zero DurationMillis = %v", r.DurationMillis)
	}
	noset := VideoRequest{}
	if noset.DurationMillis != nil {
		t.Fatalf("default DurationMillis = %v, want nil", noset.DurationMillis)
	}
}

func TestVideoRequestSourceVideoSupportsBodyRefPath(t *testing.T) {
	r := VideoRequest{
		SourceVideo: &MediaRef{
			Kind:    MediaKindVideo,
			BodyRef: &BodyRef{SpoolPath: "/spool/clip.mp4", SizeBytes: 50 * 1024 * 1024},
		},
	}
	if !r.SourceVideo.IsValid() {
		t.Fatal("BodyRef-only SourceVideo should be valid")
	}
	if r.SourceVideo.IsEmpty() {
		t.Fatal("BodyRef-only SourceVideo must not be empty")
	}
	if len(r.SourceVideo.Inline) != 0 {
		t.Fatal("BodyRef path must not inline bytes")
	}
}
