// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package override

import (
	"slices"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
	"github.com/CCH-HQ/llm-routing-core/protocol/reasoningeffort"
)

const (
	protocolAnthropic  = "anthropic"
	protocolGemini     = "gemini"
	protocolOpenAIChat = "openaicompat"
)

// Signals captures top-level request signals consumed by model-routing and
// override condition evaluators: normalized reasoning effort, thinking token
// budget, and Anthropic speed preference.
type Signals struct {
	Effort    reasoningeffort.Effort
	EffortErr error
	Budget    int64
	HasBudget bool
	Speed     string
}

func reasoningBudgetPath(protocolName string) []string {
	switch protocolName {
	case protocolAnthropic:
		return []string{"thinking", "budget_tokens"}
	case protocolGemini:
		return []string{"generationConfig", "thinkingConfig", "thinkingBudget"}
	case protocolOpenAIChat:
		return []string{"reasoning", "max_tokens"}
	default:
		return nil
	}
}

// SignalMemberNames returns the top-level JSON object member names inspected by
// SignalsFromMembers for protocolName.
func SignalMemberNames(protocolName string) []string {
	names := slices.Clone(reasoningeffort.TopLevelFields(protocolName))
	if path := reasoningBudgetPath(protocolName); path != nil && !slices.Contains(names, path[0]) {
		names = append(names, path[0])
	}
	if protocolName == protocolAnthropic {
		names = append(names, "speed")
	}
	return names
}

// SignalsFromMembers extracts Signals from top-level JSON object members.
func SignalsFromMembers(protocolName string, members reasoningeffort.Members) Signals {
	var s Signals
	s.Effort, s.EffortErr = reasoningeffort.FromMembers(protocolName, members)
	if protocolName == protocolGemini {
		s.Budget, s.HasBudget = reasoningeffort.GeminiThinkingBudget(members)
	} else if path := reasoningBudgetPath(protocolName); path != nil {
		top := members(path[0])
		budgetActive := true
		if protocolName == protocolAnthropic {
			if typ := top.Path("type"); typ.Kind() == jsondoc.String {
				t := gjson.Parse(jsonview.Of(typ.Raw())).String()
				budgetActive = t == "" || t == "enabled"
			}
		}
		if v := top.Path(path[1:]...); budgetActive && v.Kind() == jsondoc.Number {
			s.Budget, s.HasBudget = gjson.Parse(jsonview.Of(v.Raw())).Int(), true
		}
	}
	if protocolName == protocolAnthropic {
		if raw := members("speed"); raw.Kind() == jsondoc.String {
			s.Speed = gjson.Parse(jsonview.Of(raw.Raw())).String()
		}
	}
	return s
}

// SignalsFromBody parses top-level routing signals from raw JSON request bytes.
func SignalsFromBody(protocolName string, rawBody []byte) Signals {
	doc, err := jsondoc.New(rawBody)
	if err != nil || doc.Root().Kind() != jsondoc.Object {
		return Signals{}
	}
	return SignalsFromMembers(protocolName, doc.Root().Get)
}
