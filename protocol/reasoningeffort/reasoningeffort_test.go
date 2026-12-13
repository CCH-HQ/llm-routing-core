// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package reasoningeffort

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func TestFromRequest(t *testing.T) {
	long := strings.Repeat("x", 80)
	cases := []struct {
		name    string
		adapter string
		body    string
		want    Effort
	}{
		{"chat effort", "openaicompat", `{"model":"gpt-5","messages":[],"reasoning_effort":"high"}`, Effort{"high", "reasoning_effort=high"}},
		{"chat effort case", "openaicompat", `{"reasoning_effort":"Minimal"}`, Effort{"minimal", "reasoning_effort=Minimal"}},
		{"chat unknown effort keeps raw", "openaicompat", `{"reasoning_effort":"ultra"}`, Effort{"", "reasoning_effort=ultra"}},
		{"chat long value truncated", "openaicompat", `{"reasoning_effort":"` + long + `"}`, Effort{"", "reasoning_effort=" + strings.Repeat("x", 64) + "…"}},
		{"chat null", "openaicompat", `{"reasoning_effort":null}`, Effort{}},
		{"chat without reasoning", "openaicompat", `{"model":"gpt-4o","messages":[]}`, Effort{}},
		{"responses effort", "openairesponses", `{"input":"hi","reasoning":{"effort":"xhigh","summary":"auto"}}`, Effort{"xhigh", "reasoning.effort=xhigh"}},
		{"responses summary only", "openairesponses", `{"reasoning":{"summary":"auto"}}`, Effort{}},
		{"responses persistent", "openairesponses", `{"reasoning":{"experimental":{"persistent":{"deadline":"24h"}}},"tools":[{"type":"clock"}]}`,
			Effort{"persistent", "reasoning.experimental.persistent.deadline=24h"}},
		{"responses codex persistent", "openairesponses", `{"reasoning":{"effort":"disabled","experimental":{"persistent":{"deadline":"24h"}}}}`,
			Effort{"persistent", "reasoning.effort=disabled; reasoning.experimental.persistent.deadline=24h"}},
		{"responses persistent effort only", "openairesponses", `{"reasoning":{"effort":"persistent"}}`, Effort{"persistent", "reasoning.effort=persistent"}},
		{"responses persistent without deadline", "openairesponses", `{"reasoning":{"experimental":{"persistent":{}}}}`,
			Effort{"persistent", "reasoning.experimental.persistent={}"}},
		{"chat disabled is not persistent", "openaicompat", `{"reasoning_effort":"disabled"}`, Effort{"", "reasoning_effort=disabled"}},
		{"responses experimental without persistent", "openairesponses", `{"reasoning":{"effort":"low","experimental":{}}}`, Effort{"low", "reasoning.effort=low"}},
		{"anthropic budget medium", "anthropic", `{"thinking":{"type":"enabled","budget_tokens":2048}}`, Effort{"medium", "thinking.type=enabled; thinking.budget_tokens=2048"}},
		{"anthropic budget low", "anthropic", `{"thinking":{"type":"enabled","budget_tokens":1024}}`, Effort{"low", "thinking.type=enabled; thinking.budget_tokens=1024"}},
		{"anthropic budget high", "anthropic", `{"thinking":{"type":"enabled","budget_tokens":10000}}`, Effort{"high", "thinking.type=enabled; thinking.budget_tokens=10000"}},
		{"anthropic budget xhigh", "anthropic", `{"thinking":{"type":"enabled","budget_tokens":32000}}`, Effort{"xhigh", "thinking.type=enabled; thinking.budget_tokens=32000"}},
		{"anthropic budget above table clamps", "anthropic", `{"thinking":{"type":"enabled","budget_tokens":64000}}`, Effort{"xhigh", "thinking.type=enabled; thinking.budget_tokens=64000"}},
		{"anthropic adaptive", "anthropic", `{"thinking":{"type":"adaptive"}}`, Effort{"auto", "thinking.type=adaptive"}},
		{"anthropic adaptive with effort", "anthropic", `{"thinking":{"type":"adaptive"},"output_config":{"effort":"max"}}`, Effort{"max", "thinking.type=adaptive; output_config.effort=max"}},
		{"anthropic disabled", "anthropic", `{"thinking":{"type":"disabled"}}`, Effort{"none", "thinking.type=disabled"}},
		{"anthropic effort only", "anthropic", `{"output_config":{"effort":"low"}}`, Effort{"low", "output_config.effort=low"}},
		{"anthropic enabled without budget", "anthropic", `{"thinking":{"type":"enabled"}}`, Effort{"", "thinking.type=enabled"}},
		{"anthropic without reasoning", "anthropic", `{"model":"claude","max_tokens":10,"messages":[]}`, Effort{}},
		{"gemini level", "gemini", `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}}}`, Effort{"high", "thinkingConfig.thinkingLevel=HIGH"}},
		{"gemini budget off", "gemini", `{"generationConfig":{"thinkingConfig":{"thinkingBudget":0}}}`, Effort{"none", "thinkingConfig.thinkingBudget=0"}},
		{"gemini dynamic budget", "gemini", `{"generationConfig":{"thinkingConfig":{"thinkingBudget":-1}}}`, Effort{"auto", "thinkingConfig.thinkingBudget=-1"}},
		{"gemini budget", "gemini", `{"generationConfig":{"thinkingConfig":{"thinkingBudget":8192}}}`, Effort{"high", "thinkingConfig.thinkingBudget=8192"}},
		{"gemini small budget", "gemini", `{"generationConfig":{"thinkingConfig":{"thinkingBudget":512}}}`, Effort{"low", "thinkingConfig.thinkingBudget=512"}},
		{"gemini unspecified level falls to budget", "gemini", `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"THINKING_LEVEL_UNSPECIFIED","thinkingBudget":4096}}}`, Effort{"medium", "thinkingConfig.thinkingLevel=THINKING_LEVEL_UNSPECIFIED; thinkingConfig.thinkingBudget=4096"}},
		{"gemini include thoughts only", "gemini", `{"generationConfig":{"thinkingConfig":{"includeThoughts":true}}}`, Effort{}},

		{"gemini budget in the SDK's spelling", "gemini", `{"generationConfig":{"maxOutputTokens":256,"thinkingConfig":{"include_thoughts":true,"thinking_budget":128}}}`, Effort{"low", "thinkingConfig.thinkingBudget=128"}},
		{"gemini level in proto field names", "gemini", `{"generationConfig":{"thinking_config":{"thinking_level":"HIGH"}}}`, Effort{"high", "thinkingConfig.thinkingLevel=HIGH"}},
		{"non-conversation adapter", "google_gemini_live", `{"reasoning_effort":"high"}`, Effort{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FromRequest(tc.adapter, []byte(tc.body))
			if err != nil {
				t.Fatalf("FromRequest: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}

			projected := []byte(`{}`)
			for _, field := range TopLevelFields(tc.adapter) {
				value := gjson.Get(tc.body, field)
				if !value.Exists() {
					continue
				}
				if projected, err = sjson.SetRawBytes(projected, field, []byte(value.Raw)); err != nil {
					t.Fatalf("project %s: %v", field, err)
				}
			}
			fromFields, err := FromRequest(tc.adapter, projected)
			if err != nil {
				t.Fatalf("FromRequest(projected): %v", err)
			}
			if fromFields != tc.want {
				t.Fatalf("projected body %s: got %+v, want %+v", projected, fromFields, tc.want)
			}
		})
	}
}

func TestFromRequestGeminiProtoFieldNames(t *testing.T) {
	for body, want := range map[string]Effort{
		`{"contents":[],"generation_config":{"thinking_config":{"thinking_budget":0}}}`:     {"none", "thinkingConfig.thinkingBudget=0"},
		`{"contents":[],"generation_config":{"thinkingConfig":{"thinkingLevel":"low"}}}`:    {"low", "thinkingConfig.thinkingLevel=low"},
		`{"contents":[],"generation_config":{"thinking_config":{"include_thoughts":true}}}`: {},
	} {
		got, err := FromRequest("gemini", []byte(body))
		if err != nil || got != want {
			t.Errorf("FromRequest(%s) = %+v, %v; want %+v", body, got, err, want)
		}
	}
}
