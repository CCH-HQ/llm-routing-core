package anthropic

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeRequest_MetadataUserIDEmbeddedJSONExposesSessionID(t *testing.T) {
	body := []byte(`{
		"model": "claude-sonnet-4-5",
		"max_tokens": 64000,
		"messages": [{"role":"user","content":"hi"}],
		"metadata": {
			"user_id": "{\"device_id\":\"075fa31c725e5f3e78890e27784bc30ce85e732ce7a89d19bf45c58d362f7660\",\"account_uuid\":\"\",\"session_id\":\"fa56e802-c64b-47d0-83e9-5bd64ef6a60e\"}"
		}
	}`)
	req, err := NewAdapter().DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	const want = "fa56e802-c64b-47d0-83e9-5bd64ef6a60e"
	got := firstNonEmptyContract(req.Session.ID, req.PrivateParams.SessionID, req.Metadata["session_id"])
	if got != want {
		t.Fatalf("extracted session id = %q, want %q (from metadata.user_id embedded JSON)", got, want)
	}
}

func TestDecodeRequest_MetadataUserIDPlainStringIsNotConfusedAsSession(t *testing.T) {
	body := []byte(`{
		"model":"claude-sonnet-4-5",
		"max_tokens":1024,
		"messages":[{"role":"user","content":"hi"}],
		"metadata":{"user_id":"plain-user-id-not-json"}
	}`)
	req, err := NewAdapter().DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if req.Session.ID != "" || req.PrivateParams.SessionID != "" || req.Metadata["session_id"] != "" {
		t.Fatalf("non-JSON metadata.user_id wrongly populated session: session=%q private=%q metadata=%q",
			req.Session.ID, req.PrivateParams.SessionID, req.Metadata["session_id"])
	}
}

func TestDecodeRequest_ContainerIsNotSessionID(t *testing.T) {
	body := []byte(`{
		"model":"claude-sonnet-4-5",
		"max_tokens":1024,
		"messages":[{"role":"user","content":"hi"}],
		"container":"container_abc"
	}`)
	req, err := NewAdapter().DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if req.Session.ID == "container_abc" {
		t.Fatalf("container value was mapped to Session.ID; container is a code-execution sandbox handle, not a session affinity key")
	}
}

func TestDecodeRequest_ContainerObjectAccepted(t *testing.T) {
	body := []byte(`{
		"model":"claude-sonnet-4-5",
		"max_tokens":1024,
		"messages":[{"role":"user","content":"hi"}],
		"container":{"id":"container_abc","skills":[{"type":"anthropic","skill_id":"xlsx","version":"latest"}]}
	}`)
	if _, err := NewAdapter().DecodeRequest(body, http.Header{}); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

func TestEncodeRequest_DoesNotEmitContainerFromSessionID(t *testing.T) {
	req := &canonical.Request{
		Model:     "claude-sonnet-4-5",
		MaxTokens: 1024,
		Session:   canonical.CanonicalSession{ID: "fa56e802-c64b-47d0-83e9-5bd64ef6a60e"},
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}},
		},
	}
	body, err := NewAdapter().EncodeRequest(req)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if v, ok := raw["container"]; ok && v != nil && v != "" {
		t.Fatalf("encoded container = %v, want absent: Session.ID must NOT be written back to container", v)
	}
}

func firstNonEmptyContract(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
