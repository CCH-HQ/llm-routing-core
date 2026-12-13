package protocol

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
)

func TestEnvelopeBuild_AnthropicMinimal(t *testing.T) {
	body := []byte(`{"model":"claude-3-5-sonnet","stream":true,"max_tokens":256,"messages":[{"role":"user","content":"hi"}]}`)
	env, err := Build(body, ProtocolAnthropic)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if env.Model != "claude-3-5-sonnet" {
		t.Errorf("Model = %q, want claude-3-5-sonnet", env.Model)
	}
	if !env.Stream {
		t.Errorf("Stream = false, want true")
	}
	if env.SessionID != "" {
		t.Errorf("SessionID = %q, anthropic without metadata.user_id should be empty", env.SessionID)
	}
	if env.ToolHints.HasToolCalls {
		t.Errorf("ToolHints.HasToolCalls = true, want false (no tools)")
	}
	if env.ProtocolIn != ProtocolAnthropic {
		t.Errorf("ProtocolIn = %q, want anthropic", env.ProtocolIn)
	}
}

func TestEnvelopeBuild_AnthropicWithMetadataAndTools(t *testing.T) {
	body := []byte(`{
		"model":"claude-3-5-sonnet",
		"stream":false,
		"max_tokens":1024,
		"messages":[{"role":"user","content":"hi"}],
		"metadata":{"user_id":"user-abc-123"},
		"tools":[
			{"name":"search","description":"web search"},
			{"name":"calc","description":"calculator"}
		]
	}`)
	env, err := Build(body, ProtocolAnthropic)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if env.SessionID != "user-abc-123" {
		t.Errorf("SessionID = %q, want user-abc-123 (from metadata.user_id)", env.SessionID)
	}
	if !env.ToolHints.HasToolCalls {
		t.Errorf("ToolHints.HasToolCalls = false, want true")
	}
	if len(env.ToolHints.ToolNames) != 2 {
		t.Fatalf("ToolNames len = %d, want 2; got=%v", len(env.ToolHints.ToolNames), env.ToolHints.ToolNames)
	}
	if env.ToolHints.ToolNames[0] != "search" || env.ToolHints.ToolNames[1] != "calc" {
		t.Errorf("ToolNames = %v, want [search calc]", env.ToolHints.ToolNames)
	}
}

func TestEnvelopeBuild_OpenAICompat(t *testing.T) {
	body := []byte(`{"model":"gpt-4o-mini","stream":true,"user":"customer-7","messages":[{"role":"user","content":"hi"}]}`)
	env, err := Build(body, ProtocolOpenAICompat)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if env.Model != "gpt-4o-mini" {
		t.Errorf("Model = %q", env.Model)
	}
	if !env.Stream {
		t.Errorf("Stream = false")
	}
	if env.SessionID != "customer-7" {
		t.Errorf("SessionID = %q, want customer-7 (user field)", env.SessionID)
	}
}

func TestEnvelopeBuild_OpenAIResponsesPreviousRespIDWins(t *testing.T) {
	body := []byte(`{
		"model":"gpt-5",
		"stream":false,
		"input":"hi",
		"previous_response_id":"resp-prev-9",
		"prompt_cache_key":"pck-fallback"
	}`)
	env, err := Build(body, ProtocolOpenAIResponses)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if env.SessionID != "resp-prev-9" {
		t.Errorf("SessionID = %q, want previous_response_id wins over prompt_cache_key", env.SessionID)
	}
}

func TestEnvelopeBuild_OpenAIResponsesPromptCacheKeyFallback(t *testing.T) {
	body := []byte(`{"model":"gpt-5","stream":false,"input":"hi","prompt_cache_key":"pck-only"}`)
	env, err := Build(body, ProtocolOpenAIResponses)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if env.SessionID != "pck-only" {
		t.Errorf("SessionID = %q, want prompt_cache_key fallback", env.SessionID)
	}
}

func TestEnvelopeBuild_GeminiContents(t *testing.T) {
	body := []byte(`{
		"contents":[{"role":"user","parts":[{"text":"hi"}]}],
		"metadata":{"user_id":"gemini-user-42"},
		"tools":[{"functionDeclarations":[{"name":"fn_a"}]}]
	}`)
	env, err := Build(body, ProtocolGemini)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	if env.Model != "" {
		t.Errorf("Model = %q, want empty (gemini model lives in URL)", env.Model)
	}
	if env.SessionID != "gemini-user-42" {
		t.Errorf("SessionID = %q", env.SessionID)
	}
}

func TestEnvelopeBuild_MissingFieldsZeroValues(t *testing.T) {
	body := []byte(`{"foo":"bar"}`)
	env, err := Build(body, ProtocolAnthropic)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if env.Model != "" || env.Stream || env.SessionID != "" || env.ToolHints.HasToolCalls {
		t.Errorf("expected all envelope routing fields empty, got %+v", env)
	}
}

func TestEnvelopeBuild_MalformedJSONReturnsError(t *testing.T) {
	for _, body := range []string{
		`{`,
		`{not json`,
		`{"a":}`,
		``,
	} {
		_, err := Build([]byte(body), ProtocolAnthropic)
		if err == nil {
			t.Errorf("Build(%q) expected error, got nil", body)
		}
	}
}

func TestEnvelopeBuild_ByteByteEqualToSonicReadback(t *testing.T) {
	type tc struct {
		name     string
		body     string
		protocol Protocol
	}
	cases := []tc{
		{"anthropic", `{"model":"claude-3-5-sonnet","stream":true,"max_tokens":256,"metadata":{"user_id":"u1"}}`, ProtocolAnthropic},
		{"openaicompat", `{"model":"gpt-4o","stream":false,"user":"u2","messages":[]}`, ProtocolOpenAICompat},
		{"openairesponses", `{"model":"gpt-5","stream":true,"input":"hi","previous_response_id":"r1"}`, ProtocolOpenAIResponses},
		{"gemini", `{"contents":[{"role":"user","parts":[]}],"metadata":{"user_id":"g1"}}`, ProtocolGemini},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, err := Build([]byte(c.body), c.protocol)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}

			var probe struct {
				Model              string `json:"model"`
				Stream             bool   `json:"stream"`
				User               string `json:"user"`
				PreviousResponseID string `json:"previous_response_id"`
				PromptCacheKey     string `json:"prompt_cache_key"`
				Metadata           struct {
					UserID string `json:"user_id"`
				} `json:"metadata"`
			}
			if err := sonic.Unmarshal([]byte(c.body), &probe); err != nil {
				t.Fatalf("sonic.Unmarshal: %v", err)
			}
			if env.Model != probe.Model {
				t.Errorf("Model mismatch: build=%q sonic=%q", env.Model, probe.Model)
			}
			if env.Stream != probe.Stream {
				t.Errorf("Stream mismatch: build=%v sonic=%v", env.Stream, probe.Stream)
			}
			// session expected per-protocol:
			var wantSession string
			switch c.protocol {
			case ProtocolOpenAIResponses:
				if probe.PreviousResponseID != "" {
					wantSession = probe.PreviousResponseID
				} else {
					wantSession = probe.PromptCacheKey
				}
			case ProtocolOpenAICompat:
				wantSession = probe.User
			case ProtocolAnthropic, ProtocolGemini:
				wantSession = probe.Metadata.UserID
			}
			if env.SessionID != wantSession {
				t.Errorf("SessionID mismatch: build=%q want=%q", env.SessionID, wantSession)
			}
		})
	}
}

func TestEnvelopeBuild_StreamStringCoercion(t *testing.T) {
	body := []byte(`{"model":"m","stream":"true"}`)
	env, err := Build(body, ProtocolAnthropic)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !env.Stream {
		t.Errorf("Stream = false, want true (string 'true' coerced)")
	}
}

func TestEnvelopeBuild_ToolHintsFromOpenAILegacyFunctions(t *testing.T) {
	body := []byte(`{"model":"gpt-3.5","functions":[{"name":"fn1"}]}`)
	env, err := Build(body, ProtocolOpenAICompat)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !env.ToolHints.HasToolCalls {
		t.Errorf("ToolHints.HasToolCalls = false, want true (functions array)")
	}
}

func TestEnvelopeBuild_ToolHintsCapEnforced(t *testing.T) {
	const flood = 1000
	body := []byte(`{"model":"m","tools":[`)
	for i := 0; i < flood; i++ {
		if i > 0 {
			body = append(body, ',')
		}
		body = append(body, []byte(fmt.Sprintf(`{"name":"tool%d"}`, i))...)
	}
	body = append(body, []byte(`]}`)...)

	env, err := Build(body, ProtocolOpenAICompat)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !env.ToolHints.HasToolCalls {
		t.Fatal("HasToolCalls = false, want true with 1000 tools")
	}
	if len(env.ToolHints.ToolNames) > 256 {
		t.Fatalf("ToolNames = %d, want <= 256 (cap enforced)", len(env.ToolHints.ToolNames))
	}
	if len(env.ToolHints.ToolNames) < 256 {
		t.Fatalf("ToolNames = %d, want exactly 256 (1000 tools should saturate cap)", len(env.ToolHints.ToolNames))
	}
}

func TestEnvelopeBuild_DoesNotMutateInputBody(t *testing.T) {
	original := []byte(`{"model":"m","stream":true,"tools":[{"name":"x"}],"metadata":{"user_id":"u"}}`)

	clone := make([]byte, len(original))
	copy(clone, original)
	if _, err := Build(original, ProtocolAnthropic); err != nil {
		t.Fatalf("Build: %v", err)
	}
	if string(original) != string(clone) {
		t.Errorf("Build mutated input; got=%q want=%q", original, clone)
	}
}

// BenchmarkEnvelopeBuild handles benchmark envelope build.
func BenchmarkEnvelopeBuild(b *testing.B) {
	smallBody := []byte(strings.ReplaceAll(`{
		"model":"claude-3-5-sonnet-20241022",
		"stream":true,
		"max_tokens":2048,
		"temperature":0.7,
		"top_p":0.95,
		"system":"You are a helpful assistant.",
		"messages":[
			{"role":"user","content":"Please describe in detail the system architecture."},
			{"role":"assistant","content":"Sure. The architecture consists of..."},
			{"role":"user","content":"And what about scalability?"}
		],
		"metadata":{"user_id":"user-bench-001"},
		"tools":[
			{"name":"search","description":"web search","input_schema":{"type":"object"}},
			{"name":"calc","description":"calculator","input_schema":{"type":"object"}},
			{"name":"weather","description":"get weather","input_schema":{"type":"object"}}
		],
		"x_unknown":"some unknown vendor field"
	}`, "\t", ""))

	largeBodyBuilder := strings.Builder{}
	largeBodyBuilder.WriteString(`{"model":"claude-3-5-sonnet-20241022","stream":true,"max_tokens":4096,"system":"You are a helpful assistant.","metadata":{"user_id":"user-bench-001"},"messages":[`)
	chunk := strings.Repeat("Long historical conversation content to simulate realistic body size. ", 8)
	for i := 0; i < 24; i++ {
		if i > 0 {
			largeBodyBuilder.WriteString(",")
		}
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		_, _ = fmt.Fprintf(&strBuilderWrap{&largeBodyBuilder}, `{"role":"%s","content":"%s"}`, role, chunk)
	}
	largeBodyBuilder.WriteString(`],"tools":[{"name":"search","description":"web search","input_schema":{"type":"object"}},{"name":"calc","description":"calculator","input_schema":{"type":"object"}}]}`)
	largeBody := []byte(largeBodyBuilder.String())

	cases := []struct {
		name string
		body []byte
	}{
		{"small_body", smallBody},
		{"large_body_16k", largeBody},
	}

	for _, c := range cases {
		b.Run(c.name+"/gjson", func(b *testing.B) {
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				env, err := Build(c.body, ProtocolAnthropic)
				if err != nil {
					b.Fatal(err)
				}
				_ = env
			}
		})

		b.Run(c.name+"/sonic_baseline", func(b *testing.B) {

			type probe struct {
				Model    string `json:"model"`
				Stream   bool   `json:"stream"`
				Metadata struct {
					UserID string `json:"user_id"`
				} `json:"metadata"`
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			}
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var p probe
				if err := sonic.Unmarshal(c.body, &p); err != nil {
					b.Fatal(err)
				}
				env := &RequestEnvelope{
					ProtocolIn: ProtocolAnthropic,
					Model:      p.Model,
					Stream:     p.Stream,
					SessionID:  p.Metadata.UserID,
				}
				env.ToolHints.HasToolCalls = len(p.Tools) > 0
				for _, t := range p.Tools {
					env.ToolHints.ToolNames = append(env.ToolHints.ToolNames, t.Name)
				}
			}
		})
	}
}

type strBuilderWrap struct{ *strings.Builder }

func (w *strBuilderWrap) Write(p []byte) (int, error) { return w.Builder.Write(p) }
