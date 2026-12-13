package openaicompat

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestNamedSSEFramesRoundTripWithoutCanonicalContentFallback(t *testing.T) {
	tests := []struct {
		name        string
		eventName   string
		data        string
		wantNeutral bool
	}{
		{
			name:      "audio speech delta",
			eventName: "speech.audio.delta",
			data:      `{"type":"speech.audio.delta","audio":"UklGRg=="}`,
		},
		{
			name:      "audio transcript delta",
			eventName: "transcript.text.delta",
			data:      `{"type":"transcript.text.delta","delta":"hello"}`,
		},
		{
			name:      "image generation partial",
			eventName: "image_generation.partial_image",
			data:      `{"type":"image_generation.partial_image","b64_json":"iVBOR"}`,
		},
		{
			name:      "image edit partial",
			eventName: "image_edit.partial_image",
			data:      `{"type":"image_edit.partial_image","b64_json":"iVBOR"}`,
		},
		{
			name:        "unknown lifecycle remains raw neutral carrier",
			eventName:   "provider.lifecycle",
			data:        `{"type":"provider.lifecycle","state":"warming"}`,
			wantNeutral: true,
		},
	}

	adapter := NewAdapter()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			decoded, err := adapter.DecodeStreamEvent(tt.eventName, []byte(tt.data))
			if err != nil {
				t.Fatalf("DecodeStreamEvent() error = %v", err)
			}
			if len(decoded) != 1 {
				t.Fatalf("decoded events = %d, want 1", len(decoded))
			}
			if tt.wantNeutral && decoded[0].Type != canonical.StreamEventPing {
				t.Fatalf("decoded type = %q, want neutral raw carrier", decoded[0].Type)
			}

			decoded[0].SourceProtocol = adapter.Name()

			encoded, err := protocol.EncodeStreamEvents(adapter, decoded[0])
			if err != nil {
				t.Fatalf("EncodeStreamEvents() error = %v", err)
			}
			if len(encoded) != 1 {
				t.Fatalf("encoded events = %d, want 1", len(encoded))
			}
			if encoded[0].EventName != tt.eventName {
				t.Fatalf("encoded event name = %q, want %q", encoded[0].EventName, tt.eventName)
			}
			if !bytes.Equal(encoded[0].Data, []byte(tt.data)) {
				t.Fatalf("encoded data = %q, want %q", encoded[0].Data, tt.data)
			}
		})
	}
}

func TestOpenAIAudioMultipartPartsCloneCanonicalValue(t *testing.T) {
	root := openAIAudioMultipartParts{
		{Name: "model", Data: []byte("gpt-4o-transcribe")},
		{Name: "file", FileName: "audio.wav", ContentType: "audio/wav", Data: []byte("RIFF-root")},
	}
	clone, ok := root.CloneCanonicalValue().(openAIAudioMultipartParts)
	if !ok {
		t.Fatalf("CloneCanonicalValue() type = %T, want openAIAudioMultipartParts", root.CloneCanonicalValue())
	}

	clone[0].Name = "clone-model"
	clone[0].Data[0] = 'X'
	clone[1].Data[0] = 'X'
	if root[0].Name != "model" || string(root[0].Data) != "gpt-4o-transcribe" || string(root[1].Data) != "RIFF-root" {
		t.Fatalf("multipart clone mutation leaked to root: %+v", root)
	}
}

func TestOptionalSSERequestsRoundTripStreamSelectors(t *testing.T) {
	tests := []struct {
		name          string
		path          string
		body          func(*testing.T) ([]byte, string)
		wantJSONField string
		wantJSONValue any
		wantFormField string
		wantFormValue string
	}{
		{
			name: "audio speech uses stream_format sse",
			path: "/v1/audio/speech",
			body: func(*testing.T) ([]byte, string) {
				return []byte(`{"model":"gpt-4o-mini-tts","input":"hello","voice":"alloy","stream_format":"sse"}`), "application/json"
			},
			wantJSONField: "stream_format",
			wantJSONValue: "sse",
		},
		{
			name: "audio transcription uses multipart stream true",
			path: "/v1/audio/transcriptions",
			body: func(t *testing.T) ([]byte, string) {
				return buildOptionalStreamMultipart(t, map[string]string{
					"model":  "gpt-4o-transcribe",
					"stream": "true",
				}, "file", "audio.wav", "audio/wav", []byte("RIFF-audio"))
			},
			wantFormField: "stream",
			wantFormValue: "true",
		},
		{
			name: "image generation uses json stream true",
			path: "/v1/images/generations",
			body: func(*testing.T) ([]byte, string) {
				return []byte(`{"model":"gpt-image-1","prompt":"hello","stream":true}`), "application/json"
			},
			wantJSONField: "stream",
			wantJSONValue: true,
		},
		{
			name: "image edit uses multipart stream true",
			path: "/v1/images/edits",
			body: func(t *testing.T) ([]byte, string) {
				return buildOptionalStreamMultipart(t, map[string]string{
					"model":  "gpt-image-1",
					"prompt": "make it blue",
					"stream": "true",
				}, "image", "input.png", "image/png", []byte("png-data"))
			},
			wantFormField: "stream",
			wantFormValue: "true",
		},
	}

	adapter := NewAdapter()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, contentType := tt.body(t)
			headers := http.Header{
				"Content-Type":           []string{contentType},
				"X-Gateway-Request-Path": []string{tt.path},
			}
			req, err := adapter.DecodeRequest(body, headers)
			if err != nil {
				t.Fatalf("DecodeRequest() error = %v", err)
			}
			if !req.Stream {
				t.Fatalf("Request.Stream = false, want true for %s", tt.path)
			}

			encoded, err := adapter.EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest() error = %v", err)
			}
			if tt.wantJSONField != "" {
				var got map[string]any
				if err := json.Unmarshal(encoded, &got); err != nil {
					t.Fatalf("encoded JSON = %q: %v", encoded, err)
				}
				if got[tt.wantJSONField] != tt.wantJSONValue {
					t.Fatalf("encoded %s = %#v, want %#v", tt.wantJSONField, got[tt.wantJSONField], tt.wantJSONValue)
				}
				return
			}

			encodedContentType := adapter.OutboundHeaders(req).Get("Content-Type")
			fields := readOptionalStreamMultipartFields(t, encoded, encodedContentType)
			if fields[tt.wantFormField] != tt.wantFormValue {
				t.Fatalf("encoded multipart %s = %q, want %q", tt.wantFormField, fields[tt.wantFormField], tt.wantFormValue)
			}
		})
	}
}

func TestOptionalSSESelectorsEncodeFromCanonicalStreamFlag(t *testing.T) {
	tests := []struct {
		name          string
		operationID   string
		wantJSONField string
		wantJSONValue any
		wantFormField string
		wantFormValue string
	}{
		{name: "audio speech", operationID: "audio.speech", wantJSONField: "stream_format", wantJSONValue: "sse"},
		{name: "audio transcription", operationID: "audio.transcribe", wantFormField: "stream", wantFormValue: "true"},
		{name: "image generation", operationID: "image.generate", wantJSONField: "stream", wantJSONValue: true},
		{name: "image edit", operationID: "image.edit", wantFormField: "stream", wantFormValue: "true"},
	}

	adapter := NewAdapter()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &canonical.Request{OperationID: tt.operationID, Model: "test-model", Stream: true}
			encoded, err := adapter.EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest() error = %v", err)
			}
			if tt.wantJSONField != "" {
				var got map[string]any
				if err := json.Unmarshal(encoded, &got); err != nil {
					t.Fatalf("encoded JSON = %q: %v", encoded, err)
				}
				if got[tt.wantJSONField] != tt.wantJSONValue {
					t.Fatalf("encoded %s = %#v, want %#v", tt.wantJSONField, got[tt.wantJSONField], tt.wantJSONValue)
				}
				return
			}
			fields := readOptionalStreamMultipartFields(t, encoded, adapter.OutboundHeaders(req).Get("Content-Type"))
			if fields[tt.wantFormField] != tt.wantFormValue {
				t.Fatalf("encoded multipart %s = %q, want %q", tt.wantFormField, fields[tt.wantFormField], tt.wantFormValue)
			}
		})
	}
}

func TestAudioSpeechEncodeDoesNotRetainSSESelectorWhenStreamIsDisabled(t *testing.T) {
	adapter := NewAdapter()
	req, err := adapter.DecodeRequest(
		[]byte(`{"model":"gpt-4o-mini-tts","input":"hello","voice":"alloy","stream_format":"sse"}`),
		http.Header{"X-Gateway-Request-Path": []string{"/v1/audio/speech"}},
	)
	if err != nil {
		t.Fatalf("DecodeRequest() error = %v", err)
	}
	req.Stream = false
	encoded, err := adapter.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest() error = %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatalf("encoded JSON = %q: %v", encoded, err)
	}
	if got["stream_format"] == "sse" {
		t.Fatalf("encoded stream_format = sse after canonical Stream=false: %s", encoded)
	}
}

func buildOptionalStreamMultipart(
	t *testing.T,
	fields map[string]string,
	fileField string,
	filename string,
	contentType string,
	fileData []byte,
) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatalf("WriteField(%s): %v", name, err)
		}
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", `form-data; name="`+fileField+`"; filename="`+filename+`"`)
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatalf("CreatePart(%s): %v", fileField, err)
	}
	if _, err := part.Write(fileData); err != nil {
		t.Fatalf("write %s: %v", fileField, err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("multipart close: %v", err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func readOptionalStreamMultipartFields(t *testing.T, body []byte, contentType string) map[string]string {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatalf("ParseMediaType(%q): %v", contentType, err)
	}
	if mediaType != "multipart/form-data" || params["boundary"] == "" {
		t.Fatalf("Content-Type = %q, want multipart/form-data with boundary", contentType)
	}
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	fields := map[string]string{}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("NextPart(): %v", err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			t.Fatalf("ReadAll(%s): %v", part.FormName(), err)
		}
		if part.FileName() == "" {
			fields[part.FormName()] = string(data)
		}
	}
	return fields
}
