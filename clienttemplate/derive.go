// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"github.com/CCH-HQ/llm-routing-core/clienttemplate/derive"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

const derivedKindClaudeCodeBilling = "claude_code_billing_fingerprint"

// inferDerivedRules scans non-entry body fields for deterministically derived
// values such as Claude Code's x-anthropic-billing-header fingerprint.
func inferDerivedRules(
	adapter endpointAdapter,
	doc1, doc2 *jsondoc.Doc,
	prompt1, prompt2 string,
	conv ConversationSpec,
) []DerivedRule {
	entriesKey := adapter.EntriesKey()
	firstUserText1 := derive.FirstUserTextAnthropic(doc1.Bytes())
	firstPromptBlock1 := firstPromptBlockText(conv.Turn1Current, prompt1)
	turn2PromptBlock := firstPromptBlockText(conv.Turn2Current, prompt2)

	var rules []DerivedRule
	var walk func(v1, v2 jsondoc.Value, ptr string)
	walk = func(v1, v2 jsondoc.Value, ptr string) {
		switch v1.Kind() {
		case jsondoc.String:
			s1 := v1.Str()
			m1, ok1 := derive.FindClaudeCodeBillingFingerprint(s1)
			if !ok1 {
				return
			}
			source, matched := matchBillingSource(m1.Version, m1.Fingerprint, firstUserText1, firstPromptBlock1, prompt1)
			if !matched {
				return
			}
			scope := "first_turn"
			rec2 := m1.Fingerprint
			if v2.Exists() && v2.IsString() {
				if m2, ok2 := derive.FindClaudeCodeBillingFingerprint(v2.Str()); ok2 {
					rec2 = m2.Fingerprint
					if m2.Fingerprint != m1.Fingerprint {
						// Check if Turn 2 hashed Turn 2's prompt instead of Turn 1's.
						if derive.ClaudeCodeBillingFingerprint(turn2PromptBlock, m2.Version) == m2.Fingerprint {
							scope = "current_turn"
							source = "first_prompt_block"
						} else if derive.ClaudeCodeBillingFingerprint(prompt2, m2.Version) == m2.Fingerprint {
							scope = "current_turn"
							source = "first_prompt"
						}
					}
				}
			}
			rules = append(rules, DerivedRule{
				Kind:           derivedKindClaudeCodeBilling,
				Pointer:        ptr,
				Version:        m1.Version,
				Source:         source,
				Scope:          scope,
				FingerprintPos: m1.Start,
				FingerprintLen: m1.End - m1.Start,
				RecordedTurn1:  m1.Fingerprint,
				RecordedTurn2:  rec2,
			})
		case jsondoc.Object:
			for k, c1 := range v1.Members() {
				if ptr == "" && k == entriesKey {
					continue
				}
				var c2 jsondoc.Value
				if v2.IsObject() {
					c2 = v2.Get(k)
				}
				walk(c1, c2, joinPointer(ptr, k))
			}
		case jsondoc.Array:
			i := 0
			for c1 := range v1.Elements() {
				var c2 jsondoc.Value
				if v2.IsArray() {
					c2 = v2.Index(i)
				}
				walk(c1, c2, joinIndexPointer(ptr, i))
				i++
			}
		}
	}
	walk(doc1.Root(), doc2.Root(), "")
	return rules
}

func firstPromptBlockText(form UserTurnForm, prompt string) string {
	if len(form.Slots) == 0 {
		return prompt
	}
	return joinPromptParts(form.Slots[0].Parts, prompt)
}

func matchBillingSource(version, wantFP, firstUserText, firstPromptBlock, prompt string) (string, bool) {
	if firstUserText != "" && derive.ClaudeCodeBillingFingerprint(firstUserText, version) == wantFP {
		return "first_user_text", true
	}
	if firstPromptBlock != "" && derive.ClaudeCodeBillingFingerprint(firstPromptBlock, version) == wantFP {
		return "first_prompt_block", true
	}
	if prompt != "" && derive.ClaudeCodeBillingFingerprint(prompt, version) == wantFP {
		return "first_prompt", true
	}
	return "", false
}

// applyDerivedRules recomputes derived values (such as Claude Code billing
// fingerprints) on the rendered request body via jsondoc splicing.
func applyDerivedRules(t *Template, body []byte, prompts []string) ([]byte, error) {
	if len(t.Derived) == 0 {
		return body, nil
	}
	doc, err := jsondoc.New(body)
	if err != nil {
		return nil, err
	}
	var edits []byteEdit
	for _, rule := range t.Derived {
		if rule.Kind != derivedKindClaudeCodeBilling {
			continue
		}
		target, ok := lookupPointer(doc.Root(), rule.Pointer)
		if !ok || !target.IsString() {
			continue
		}
		curStr := target.Str()
		m, ok := derive.FindClaudeCodeBillingFingerprint(curStr)
		if !ok {
			continue
		}
		inputText := resolveDerivedBillingInput(t, body, prompts, rule)
		newFP := derive.ClaudeCodeBillingFingerprint(inputText, m.Version)
		if newFP == m.Fingerprint {
			// Byte-exact no-op when fingerprint is unchanged!
			continue
		}
		updatedStr := curStr[:m.Start] + newFP + curStr[m.End:]
		start, end := target.Span()
		edits = append(edits, byteEdit{
			start: start,
			end:   end,
			data:  marshalJSONString(updatedStr),
		})
	}
	if len(edits) == 0 {
		return body, nil
	}
	out, _, err := applyByteEdits(doc, edits)
	return out, err
}

func resolveDerivedBillingInput(t *Template, renderedBody []byte, prompts []string, rule DerivedRule) string {
	switch rule.Source {
	case "first_user_text":
		if txt := derive.FirstUserTextAnthropic(renderedBody); txt != "" {
			return txt
		}
	case "first_prompt_block":
		if rule.Scope == "current_turn" && len(prompts) > 1 {
			return firstPromptBlockText(t.Conversation.Turn2Current, prompts[len(prompts)-1])
		}
		if len(prompts) > 0 {
			return firstPromptBlockText(t.Conversation.Turn1Current, prompts[0])
		}
	case "first_prompt":
		if rule.Scope == "current_turn" && len(prompts) > 0 {
			return prompts[len(prompts)-1]
		}
		if len(prompts) > 0 {
			return prompts[0]
		}
	}
	if len(prompts) > 0 {
		return prompts[0]
	}
	return ""
}
