package protocol

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

// stubAdapter is a minimal Adapter used only for registry tests.
type stubAdapter struct {
	name string
}

func (s *stubAdapter) Name() string { return s.name }
func (s *stubAdapter) Capabilities() Capabilities {
	return Capabilities{Buffered: true, Streaming: true}
}
func (s *stubAdapter) DecodeRequest(_ []byte, _ http.Header) (*canonical.Request, error) {
	return nil, nil
}
func (s *stubAdapter) EncodeRequest(_ *canonical.Request) ([]byte, error) { return nil, nil }
func (s *stubAdapter) EncodeResponse(_ *canonical.Response) ([]byte, error) {
	return nil, nil
}
func (s *stubAdapter) DecodeResponse(_ []byte, _ http.Header) (*canonical.Response, error) {
	return nil, nil
}
func (s *stubAdapter) DecodeStreamEvent(_ string, _ []byte) ([]*canonical.StreamEvent, error) {
	return nil, nil
}
func (s *stubAdapter) EncodeStreamEvent(_ *canonical.StreamEvent) (string, []byte, error) {
	return "", nil, nil
}
func (s *stubAdapter) OutboundPath(_ canonical.Operation) string { return "" }
func (s *stubAdapter) OutboundHeaders(_ *canonical.Request) http.Header {
	return nil
}
func (s *stubAdapter) EncodeError(_ int, _ ClientError) ([]byte, error) { return nil, nil }

func TestCheckErrorStatus(t *testing.T) {
	for _, status := range []int{400, 451, 599} {
		if err := CheckErrorStatus(status); err != nil {
			t.Fatalf("CheckErrorStatus(%d) = %v, want nil", status, err)
		}
	}
	for _, status := range []int{0, 200, 399, 600} {
		if err := CheckErrorStatus(status); err == nil {
			t.Fatalf("CheckErrorStatus(%d) = nil, want error", status)
		}
	}
}

func TestDetect_PathBased(t *testing.T) {
	r := NewRegistry()

	tests := []struct {
		path string
		body []byte
		want string
	}{
		{path: "/v1/messages", body: []byte(`{"messages":[]}`), want: "anthropic"},
		{path: "/v1/messages/count_tokens", body: []byte(`{}`), want: "anthropic"},
		{path: "/v1/chat/completions", body: []byte(`{"messages":[]}`), want: "openaicompat"},
		{path: "/v1/chat/completions/", body: []byte(`{"messages":[]}`), want: "openaicompat"},
		{path: "/v1/responses", body: []byte(`{"input":"hello"}`), want: "openairesponses"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got, err := r.Detect(tt.path, tt.body)
			if err != nil {
				t.Fatalf("Detect(%q): %v", tt.path, err)
			}
			if got != tt.want {
				t.Fatalf("Detect(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestDetect_BodyCannotCreateIdentityOutsideCatalog(t *testing.T) {
	r := NewRegistry()

	tests := []struct {
		name string
		body string
	}{
		{
			name: "system field -> anthropic",
			body: `{"system":"You are helpful","messages":[]}`,
		},
		{
			name: "input field -> openairesponses",
			body: `{"input":"Hello"}`,
		},
		{
			name: "contents field -> gemini",
			body: `{"contents":[{"parts":[{"text":"hi"}]}]}`,
		},
		{
			name: "messages plus chat field -> openaicompat",
			body: `{"messages":[{"role":"user","content":"hi"}],"response_format":{"type":"text"}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := r.Detect("/unknown", []byte(tt.body))
			if err == nil {
				t.Fatalf("Detect = %q, want unsupported Catalog path", got)
			}
			if !strings.Contains(err.Error(), "cannot detect protocol") {
				t.Fatalf("error = %q, want 'cannot detect protocol'", err.Error())
			}
		})
	}

	t.Run("unknown path and empty body returns error", func(t *testing.T) {
		_, err := r.Detect("/unknown", nil)
		if err == nil {
			t.Fatal("expected error for unknown path with no body")
		}
		if !strings.Contains(err.Error(), "cannot detect protocol") {
			t.Fatalf("error = %q, want 'cannot detect protocol'", err.Error())
		}
	})

	t.Run("messages-only body returns ambiguous error", func(t *testing.T) {
		_, err := r.Detect("/unknown", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
		if err == nil {
			t.Fatal("expected error for weak messages-only body")
		}
		if !strings.Contains(err.Error(), "cannot detect protocol") {
			t.Fatalf("error = %q, want 'cannot detect protocol'", err.Error())
		}
	})
}

func TestRegisterAndGet(t *testing.T) {
	r := NewRegistry()

	adapter := &stubAdapter{name: "test-adapter"}
	r.Register("test-adapter", adapter)

	got, ok := r.Get("test-adapter")
	if !ok {
		t.Fatal("Get returned false for registered adapter")
	}
	if got.Name() != "test-adapter" {
		t.Fatalf("Name() = %q, want %q", got.Name(), "test-adapter")
	}

	_, ok = r.Get("nonexistent")
	if ok {
		t.Fatal("Get returned true for nonexistent adapter")
	}
}
