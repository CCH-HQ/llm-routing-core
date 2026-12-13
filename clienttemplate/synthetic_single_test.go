// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/clienttemplate/derive"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

func TestSyntheticHistoryItemsAllFiveEndpoints(t *testing.T) {
	fixtures := []struct {
		name      string
		file      string
		idPrefix  string
		wantRole  string
		wantReply string
	}{
		{"anthropic", "anthropic_claudecode.json", "msg_", "assistant", "Slicing with text[::-1] reverses a string."},
		{"openai_responses", "responses_codex.json", "msg_", "assistant", "15% of 240 is 36."},
		{"openai_chat", "chat_completions.json", "chatcmpl-", "assistant", "HTTP 429 means Too Many Requests."},
		{"gemini", "gemini_generate.json", "gem_", "model", "A kibibyte is 1024 bytes."},
		{"google_interactions", "google_interactions.json", "inter_", "model", "Use git reset --soft HEAD~1."},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			in := loadFixture(t, fx.file)
			tpl, _, err := Infer(in)
			if err != nil {
				t.Fatalf("Infer(%s): %v", fx.file, err)
			}

			items1, err := SyntheticHistoryItems(tpl, 1, fx.wantReply, 12345)
			if err != nil {
				t.Fatalf("SyntheticHistoryItems(%s): %v", fx.name, err)
			}
			if len(items1) == 0 {
				t.Fatalf("expected non-empty history items for %s", fx.name)
			}

			// Deterministic for identical (seed, turnNum, replyText).
			items1Again, err := SyntheticHistoryItems(tpl, 1, fx.wantReply, 12345)
			if err != nil {
				t.Fatalf("SyntheticHistoryItems repeat: %v", err)
			}
			if string(items1[0]) != string(items1Again[0]) {
				t.Fatalf("expected deterministic output:\n got: %s\nwant: %s", items1[0], items1Again[0])
			}

			joined := string(items1[0])
			if strings.Contains(joined, "preview") {
				t.Fatalf("synthetic history must not contain 'preview' placeholder: %s", joined)
			}
			if !strings.Contains(joined, fx.wantReply) {
				t.Fatalf("synthetic history missing reply text %q: %s", fx.wantReply, joined)
			}

			// Verify authentic seed-derived IDs in syntheticResponseBody.
			rawResp, err := syntheticResponseBody(tpl.EndpointID, 1, fx.wantReply, 12345)
			if err != nil {
				t.Fatalf("syntheticResponseBody: %v", err)
			}
			if strings.Contains(string(rawResp), "preview") {
				t.Fatalf("synthetic response body must not contain 'preview': %s", rawResp)
			}

			// For Responses, ensure output message carries id, annotations, and logprobs.
			if tpl.EndpointID == EndpointOpenAIResponses {
				var doc map[string]any
				if err := json.Unmarshal(rawResp, &doc); err != nil {
					t.Fatalf("unmarshal responses synthetic body: %v", err)
				}
				if id, _ := doc["id"].(string); !strings.HasPrefix(id, "resp_") {
					t.Fatalf("expected resp_ prefix on response id, got %q", id)
				}
				outArr, _ := doc["output"].([]any)
				if len(outArr) != 1 {
					t.Fatalf("expected 1 output item, got %d", len(outArr))
				}
				msg, _ := outArr[0].(map[string]any)
				if msgID, _ := msg["id"].(string); !strings.HasPrefix(msgID, "msg_") {
					t.Fatalf("expected msg_ prefix on output item id, got %q", msgID)
				}
				contentArr, _ := msg["content"].([]any)
				blk, _ := contentArr[0].(map[string]any)
				if _, ok := blk["annotations"]; !ok {
					t.Fatalf("expected annotations array on output_text block")
				}
				if _, ok := blk["logprobs"]; !ok {
					t.Fatalf("expected logprobs array on output_text block")
				}

				// Different turns/seeds yield distinct IDs.
				items2, err := SyntheticHistoryItems(tpl, 2, fx.wantReply, 12345)
				if err != nil {
					t.Fatalf("SyntheticHistoryItems turn 2: %v", err)
				}
				if string(items1[0]) == string(items2[0]) && strings.Contains(string(items1[0]), `"id"`) {
					t.Fatalf("expected distinct synthetic IDs across turns: %s", items1[0])
				}
			}
		})
	}
}

func TestRenderSingleDeliveryWithSyntheticHistoryAndFallback(t *testing.T) {
	t.Run("Anthropic history mode single-shot multi-turn uses Turn2Body, alternating messages, and first-user billing fingerprint", func(t *testing.T) {
		in := loadFixture(t, "anthropic_claudecode.json")
		tpl, _, err := Infer(in)
		if err != nil {
			t.Fatalf("Infer: %v", err)
		}

		prompts := []string{
			"What's a quick way to reverse a string in Python?",
			"What is 15% of 240?",
			"By the way, what is your knowledge cutoff date? Please answer with the month and year.",
		}
		replies := []string{
			"The shortest way is slicing: `text[::-1]`.",
			"15% of 240 is 36.",
		}

		h1, err := SyntheticHistoryItems(tpl, 1, replies[0], 42)
		if err != nil {
			t.Fatalf("SyntheticHistoryItems(1): %v", err)
		}
		h2, err := SyntheticHistoryItems(tpl, 2, replies[1], 42)
		if err != nil {
			t.Fatalf("SyntheticHistoryItems(2): %v", err)
		}

		rendered, err := Render(tpl, RenderInput{
			Model:     "claude-sonnet-4-6",
			Prompts:   prompts,
			Delivery:  DeliverySingle,
			History:   [][]json.RawMessage{h1, h2},
			TurnIndex: 1, // Even when caller passes TurnIndex: 1, effective turn must be len(prompts)=3.
			Seed:      42,
		})
		if err != nil {
			t.Fatalf("Render: %v", err)
		}

		doc, err := jsondoc.New(rendered.Body)
		if err != nil {
			t.Fatalf("rendered body invalid JSON: %v", err)
		}
		msgs := doc.Root().Get("messages")
		wantTotal := len(tpl.Conversation.PrefixItems) + 5 + 2*len(tpl.Conversation.BetweenItems) + len(tpl.Conversation.SuffixItems)
		if !msgs.IsArray() || msgs.Len() != wantTotal {
			t.Fatalf("expected %d messages (prefix+5 turns+between+suffix), got len=%d body=%s", wantTotal, msgs.Len(), string(rendered.Body))
		}
		wantRoles := []string{"user", "assistant", "user", "assistant", "user"}
		wantSubstrs := []string{prompts[0], replies[0], prompts[1], replies[1], prompts[2]}
		cursor := 0
		for entry := range msgs.Elements() {
			if cursor >= len(wantRoles) {
				break
			}
			if !strings.Contains(string(entry.Raw()), wantSubstrs[cursor]) {
				continue
			}
			if gotRole := entry.Get("role").Str(); gotRole != wantRoles[cursor] {
				t.Fatalf("conversation item %d (%q) role = %q, want %q", cursor, wantSubstrs[cursor], gotRole, wantRoles[cursor])
			}
			cursor++
		}
		if cursor != len(wantRoles) {
			t.Fatalf("expected all 5 alternating conversation turns in order, matched %d/%d in body=%s", cursor, len(wantRoles), string(rendered.Body))
		}

		// Verify Claude Code billing fingerprint matches first user message (P1).
		if len(tpl.Derived) > 0 {
			sysVal, ok := lookupPointer(doc.Root(), tpl.Derived[0].Pointer)
			if !ok {
				t.Fatalf("derived pointer %s missing", tpl.Derived[0].Pointer)
			}
			m, ok := derive.FindClaudeCodeBillingFingerprint(sysVal.Str())
			if !ok {
				t.Fatalf("billing fingerprint missing in %q", sysVal.Str())
			}
			expectedFP := derive.ClaudeCodeBillingFingerprint(prompts[0], m.Version)
			if m.Fingerprint != expectedFP {
				t.Fatalf("billing fingerprint=%q want %q (from first user prompt)", m.Fingerprint, expectedFP)
			}
		}

		// Without History, DeliverySingle must preserve existing multi-prompt repetition behavior (1 user entry, no assistant entries).
		renderedNoHist, err := Render(tpl, RenderInput{
			Model:    "claude-sonnet-4-6",
			Prompts:  prompts,
			Delivery: DeliverySingle,
			Seed:     42,
		})
		if err != nil {
			t.Fatalf("Render without history: %v", err)
		}
		docNoHist, err := jsondoc.New(renderedNoHist.Body)
		if err != nil {
			t.Fatalf("invalid JSON without history: %v", err)
		}
		for entry := range docNoHist.Root().Get("messages").Elements() {
			if entry.Get("role").Str() == "assistant" {
				t.Fatalf("DeliverySingle without history must not inject assistant messages: %s", string(renderedNoHist.Body))
			}
		}
	})

	t.Run("Continuation mode keeps existing single-delivery behavior even if History is passed", func(t *testing.T) {
		in := loadFixture(t, "responses_previous_id.json")
		tpl, _, err := Infer(in)
		if err != nil {
			t.Fatalf("Infer: %v", err)
		}
		if tpl.Mode != ModeContinuation {
			t.Fatalf("expected continuation mode, got %q", tpl.Mode)
		}
		rendered, err := Render(tpl, RenderInput{
			Model:    "gpt-5.4",
			Prompts:  []string{"First", "Second"},
			Delivery: DeliverySingle,
			History:  [][]json.RawMessage{{json.RawMessage(`"resp_abc"`)}},
			Seed:     7,
		})
		if err != nil {
			t.Fatalf("Render continuation single: %v", err)
		}
		bodyStr := string(rendered.Body)
		if strings.Contains(bodyStr, "previous_response_id") {
			t.Fatalf("continuation mode DeliverySingle must not set previous_response_id: %s", bodyStr)
		}
		if !strings.Contains(bodyStr, "First") || !strings.Contains(bodyStr, "Second") {
			t.Fatalf("continuation mode DeliverySingle missing prompts: %s", bodyStr)
		}
	})
}
