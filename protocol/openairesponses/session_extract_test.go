package openairesponses

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeRequest_PromptCacheKeyPopulatesCanonicalCache(t *testing.T) {
	body := []byte(`{
		"model": "gpt-test",
		"input": [{"role":"user","content":[{"type":"input_text","text":"hi"}]}],
		"prompt_cache_key": "019e25ce-a7f3-7103-9d3b-45c349164c16",
		"stream": true
	}`)
	req, err := NewAdapter().DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	const want = "019e25ce-a7f3-7103-9d3b-45c349164c16"
	if req.Cache.PromptCacheKey != want {
		t.Fatalf("Cache.PromptCacheKey = %q, want %q", req.Cache.PromptCacheKey, want)
	}

	if req.Session.PreviousResponseID == want {
		t.Fatalf("prompt_cache_key was misclassified as previous_response_id")
	}
}

func TestEncodeRequest_PromptCacheKeyRoundTrip(t *testing.T) {
	req := &canonical.Request{
		Model: "gpt-test",
		Cache: canonical.CanonicalCache{PromptCacheKey: "019e25ce-a7f3-7103-9d3b-45c349164c16"},
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}}},
		},
	}
	body, err := NewAdapter().EncodeRequest(req)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var raw struct {
		PromptCacheKey string `json:"prompt_cache_key"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, string(body))
	}
	if !strings.EqualFold(raw.PromptCacheKey, "019e25ce-a7f3-7103-9d3b-45c349164c16") {
		t.Fatalf("encoded prompt_cache_key = %q, want session UUID", raw.PromptCacheKey)
	}
}

func TestRequestStorePresenceRoundTrip(t *testing.T) {
	tests := []struct {
		name      string
		storeJSON string
		want      *bool
	}{
		{name: "omitted"},
		{name: "explicit true", storeJSON: `,"store":true`, want: boolPtr(true)},
		{name: "explicit false", storeJSON: `,"store":false`, want: boolPtr(false)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(`{"model":"gpt-test","input":"hi"` + tt.storeJSON + `}`)
			req, err := NewAdapter().DecodeRequest(body, http.Header{})
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			if _, exists := req.ProviderScopedFields["provider.openai.store"]; exists {
				t.Fatal("store must be promoted to canonical session semantics")
			}
			if tt.want == nil {
				if req.Session.Store != nil {
					t.Fatalf("Session.Store = %v, want omitted", *req.Session.Store)
				}
				if req.Presence.Contains("session.store") {
					t.Fatal("omitted store must not create a presence fact")
				}
			} else if req.Session.Store == nil || *req.Session.Store != *tt.want {
				t.Fatalf("Session.Store = %v, want %v", req.Session.Store, *tt.want)
			} else {
				wantKind := canonical.PresenceKindFalse
				if *tt.want {
					wantKind = canonical.PresenceKindTrue
				}
				if !req.Presence.ContainsKind("session.store", wantKind) {
					t.Fatalf("session.store presence = %+v, want %s", req.Presence, wantKind)
				}
			}

			encoded, err := NewAdapter().EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &obj); err != nil {
				t.Fatalf("decode encoded request: %v", err)
			}
			rawStore, present := obj["store"]
			if tt.want == nil {
				if present {
					t.Fatalf("encoded store = %s, want omitted", rawStore)
				}
				return
			}
			if !present {
				t.Fatal("encoded store omitted, want explicit value")
			}
			var got bool
			if err := json.Unmarshal(rawStore, &got); err != nil {
				t.Fatalf("decode encoded store: %v", err)
			}
			if got != *tt.want {
				t.Fatalf("encoded store = %v, want %v", got, *tt.want)
			}
		})
	}
}

func boolPtr(v bool) *bool { return &v }
