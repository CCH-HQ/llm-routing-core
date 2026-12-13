// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var hostileAnthropicRequest = []byte("{\"model\":\"claude-x\",\"max_tokens\":64,\"system\":[{\"type\":\"text\",\"text\":\"be <brief> & kind\"," +
	"\"cache_control\": { \"type\" : \"ephemeral\" }}],\"messages\":[" +
	"{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":\"run <script>alert(1)</script> \u2028 \u2029 中文 \xff\"," +
	"\"cache_control\" :{\"type\": \"ephemeral\", \"ttl\": \"1h\"}}]}," +
	"{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"calling\"},{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"Bash\"," +
	"\"input\": {  \"command\" : \"echo '<a> & <b>'\",\n\t\"opts\": [ 1, 2 ,3 ], \"nested\": {\"x\": \"\\u003c\"} }}]}," +
	"{\"role\":\"user\",\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":\"toolu_1\",\"content\":[{\"type\":\"text\",\"text\":\"<a> & <b>\\n\u2028done\"}]," +
	"\"cache_control\": {\"type\":\"ephemeral\"}},{\"type\":\"text\",\"text\":\"next\"}]}]}")

func TestTrustedEncodingIsCanonical(t *testing.T) {
	e := NewDefault()
	src, err := e.Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	targets := map[string]string{
		"openai_chat":             "messages",
		"openai_responses":        "input",
		"google_generate_content": "contents",
		"anthropic_messages":      "messages",
	}
	endpoints := map[string]string{
		"anthropic_messages":      "anthropic.conversation.anthropic_messages.create",
		"openai_chat":             "openai.conversation.chat_completions.create",
		"openai_responses":        "openai.conversation.responses.create",
		"google_generate_content": "google.conversation.gemini_generate_content.create",
	}
	for codecID, field := range targets {
		t.Run(codecID, func(t *testing.T) {
			req, _, err := src.DecodeRequest(structure.Call{Model: "claude-x", Endpoint: endpoints["anthropic_messages"], ClientCodec: "anthropic_messages"},
				&structure.Wire{Body: hostileAnthropicRequest, Header: http.Header{}})
			if err != nil {
				t.Fatal(err)
			}
			c, err := e.Codec(codecID)
			if err != nil {
				t.Fatal(err)
			}
			wire, _, err := c.EncodeRequest(structure.Call{Model: "claude-x", Endpoint: endpoints[codecID], ClientCodec: "anthropic_messages"}, req)
			if err != nil {
				t.Fatal(err)
			}
			got := []byte(gjson.GetBytes(wire.Body, field).Raw)
			if len(got) == 0 {
				t.Fatalf("%s has no %s: %s", codecID, field, wire.Body)
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, got); err != nil {
				t.Fatalf("%s %s is not valid JSON: %v\n%s", codecID, field, err, got)
			}
			if !bytes.Equal(got, compact.Bytes()) {
				t.Fatalf("%s %s is not compact:\n got %s\nwant %s", codecID, field, got, compact.Bytes())
			}
		})
	}
}

func TestPromptIsReadOnlyByStructureFunctions(t *testing.T) {
	typedKey := map[rulesgen.MappingSurface]string{rulesgen.MappingSurfaceRequest: "prompt", rulesgen.MappingSurfaceResponse: "content"}
	for i := range rulesgen.Mappings {
		m := &rulesgen.Mappings[i]
		key, ok := typedKey[m.Surface]
		if !ok {
			continue
		}
		structural := m.Rule.Kind == rulesgen.RuleKindStructure && (m.Inverse == nil || m.Inverse.Kind == rulesgen.RuleKindStructure)
		var probe any = m
		if structural {
			probe = []any{m.Rule, m.Inverse}
		}
		raw, err := json.Marshal(probe)
		if err != nil {
			t.Fatal(err)
		}
		for _, suffix := range []string{`"`, `.`, `[`, `#`} {
			if ref := `"` + key + suffix; bytes.Contains(raw, []byte(ref)) {
				t.Errorf("mapping %s references the canonical %s outside a structure function (%s)", m.Key, key, ref)
			}
		}
	}
}
