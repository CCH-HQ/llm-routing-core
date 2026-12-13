package openaicompat

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestOpenAICompatDecodeVideoRequestFromPath(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"model":"sora-1","prompt":"a dog","duration_seconds":5,"resolution":"1024x576","aspect_ratio":"16:9","seed":42,"user":"u-1"}`)
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1/videos")

	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.OperationID != "video.generate" || req.InboundEndpointType != "video" {
		t.Fatalf("op/endpoint = %q/%q", req.OperationID, req.InboundEndpointType)
	}
	if req.Video == nil {
		t.Fatal("Video subrequest nil")
	}
	v := req.Video
	if v.Prompt != "a dog" || v.Resolution != "1024x576" || v.AspectRatio != "16:9" {
		t.Fatalf("video = %+v", v)
	}
	if v.DurationMillis == nil || *v.DurationMillis != 5_000 {
		t.Fatalf("DurationMillis = %v", v.DurationMillis)
	}
	if v.Seed == nil || *v.Seed != 42 {
		t.Fatalf("Seed = %v", v.Seed)
	}
	if v.User != "u-1" {
		t.Fatalf("user = %q", v.User)
	}
}

func TestOpenAICompatDecodeVideoBodyFirstRouting(t *testing.T) {

	a := NewAdapter()
	body := []byte(`{"model":"sora-1","prompt":"x","duration_seconds":3,"resolution":"512x288"}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.OperationID != "video.generate" {
		t.Fatalf("op = %q, want video.generate (body-first)", req.OperationID)
	}
}

func TestOpenAICompatDecodeVideoUnknownFieldsAudited(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"model":"sora-1","prompt":"x","duration_seconds":3,"vendor_x":1,"experimental_b":true}`)
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1/videos")

	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.UnknownFields) != 2 {
		t.Fatalf("unknown count = %d, want 2; got %+v", len(req.UnknownFields), req.UnknownFields)
	}
	names := map[string]bool{}
	for _, u := range req.UnknownFields {
		names[u.WireName] = true
		if u.EndpointType != "video" || u.Operation != "video.generate" {
			t.Fatalf("metadata = %+v", u)
		}
	}
	if !names["vendor_x"] || !names["experimental_b"] {
		t.Fatalf("missing keys: %+v", names)
	}
}

func TestOpenAICompatDecodeVideoPresenceMarksRecorded(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"model":"sora-1","prompt":"x","duration_seconds":0,"seed":0}`)
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1/videos")

	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	if !req.Presence.ContainsKind("video.duration_sec", canonical.PresenceKindZero) {
		t.Fatalf("PresenceKindZero for duration_sec missing: %+v", req.Presence.Entries)
	}
	if !req.Presence.ContainsKind("video.seed", canonical.PresenceKindZero) {
		t.Fatalf("PresenceKindZero for seed missing: %+v", req.Presence.Entries)
	}
}

func TestOpenAICompatEncodeVideoRequest(t *testing.T) {
	a := NewAdapter()

	dur := int64(4_200)
	seed := int64(99)
	req := &canonical.Request{
		Model:       "sora-1",
		OperationID: "video.generate",
		Video: &canonical.VideoRequest{
			Prompt:         "a dog running",
			DurationMillis: &dur,
			Resolution:     "1024x576",
			AspectRatio:    "16:9",
			Seed:           &seed,
			User:           "u-1",
		},
	}
	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var probe map[string]any
	if err := json.Unmarshal(body, &probe); err != nil {
		t.Fatalf("not JSON: %v; body=%s", err, body)
	}
	if probe["model"] != "sora-1" || probe["prompt"] != "a dog running" {
		t.Fatalf("encoded = %v", probe)
	}
	if d, ok := probe["duration_seconds"].(float64); !ok || int(d) != 5 {
		t.Fatalf("duration_seconds = %v", probe["duration_seconds"])
	}
	if probe["resolution"] != "1024x576" || probe["aspect_ratio"] != "16:9" {
		t.Fatalf("resolution/aspect_ratio missing: %v", probe)
	}
}

func TestOpenAICompatEncodeVideoSeedZeroPreserved(t *testing.T) {
	a := NewAdapter()
	zero := int64(0)
	req := &canonical.Request{
		Model: "sora-1",
		Video: &canonical.VideoRequest{Prompt: "x", Seed: &zero},
	}
	body, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if !strings.Contains(string(body), `"seed":0`) {
		t.Fatalf("seed=0 not preserved in encoding: %s", body)
	}
}

func TestOpenAICompatVideoDecodeEncodeRoundTrip(t *testing.T) {
	a := NewAdapter()
	original := []byte(`{"model":"sora-1","prompt":"hello","duration_seconds":5,"resolution":"1024x576","aspect_ratio":"16:9","fps":24,"seed":42,"user":"u"}`)
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1/videos")
	req, err := a.DecodeRequest(original, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	rewritten, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var got, want map[string]any
	if err := json.Unmarshal(rewritten, &got); err != nil {
		t.Fatalf("rewritten: %v", err)
	}
	if err := json.Unmarshal(original, &want); err != nil {
		t.Fatalf("original: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip diff:\n got: %v\nwant: %v", got, want)
	}
}

func TestOpenAICompatEncodeVideoMissingSubrequestErrors(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:       "sora-1",
		OperationID: "video.generate",
	}
	_, err := a.EncodeRequest(req)
	if err == nil {
		t.Fatal("expected error for missing Video subrequest")
	}
	if !strings.Contains(err.Error(), "Video") {
		t.Fatalf("error should mention Video: %v", err)
	}
}
