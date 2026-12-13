// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package reasoningeffort provides reasoningeffort primitives.
package reasoningeffort

import (
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
	"github.com/CCH-HQ/llm-routing-core/protocol/fallbackcatalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/reasoningfallback"
)

const LevelAuto = "auto"

type Effort struct {
	Level string
	Raw   string
}

const (
	adapterOpenAIChat      = "openaicompat"
	adapterOpenAIResponses = "openairesponses"
	adapterAnthropic       = "anthropic"
	adapterGemini          = "gemini"
	adapterInteractions    = "google_interactions"
)

const maxRawValueRunes = 64

var (
	resolverOnce sync.Once
	resolver     *reasoningfallback.Resolver
	resolverErr  error
)

func budgetResolver() (*reasoningfallback.Resolver, error) {
	resolverOnce.Do(func() {
		catalog, err := fallbackcatalog.Reasoning()
		if err != nil {
			resolverErr = fmt.Errorf("reasoningeffort: load embedded reasoning catalog: %w", err)
			return
		}
		resolver, resolverErr = reasoningfallback.NewResolver(catalog.Capabilities, catalog.Fallbacks, catalog.Profiles)
		if resolverErr != nil {
			resolverErr = fmt.Errorf("reasoningeffort: build reasoning resolver: %w", resolverErr)
		}
	})
	return resolver, resolverErr
}

// FromRequest handles from request.
func FromRequest(adapterName string, body []byte) (Effort, error) {
	idx := jsondoc.Scan(body)
	if !idx.Valid() {
		return Effort{}, nil
	}
	return FromDoc(adapterName, jsondoc.NewIndexed(body, idx).Root())
}

// FromDoc handles from doc.
func FromDoc(adapterName string, root jsondoc.Value) (Effort, error) {
	return FromMembers(adapterName, root.Get)
}

type Members func(name string) jsondoc.Value

// FromMembers handles from members.
func FromMembers(adapterName string, members Members) (Effort, error) {
	switch adapterName {
	case adapterOpenAIChat:
		return effortField(members, "reasoning_effort"), nil
	case adapterOpenAIResponses:
		return responsesEffort(members), nil
	case adapterAnthropic:
		return anthropicEffort(members)
	case adapterGemini:
		return geminiEffort(members)
	case adapterInteractions:

		return effortField(members, "generation_config.thinking_level"), nil
	default:
		return Effort{}, nil
	}
}

func at(members Members, path string) gjson.Result {
	names := strings.Split(path, ".")
	v := members(names[0]).Path(names[1:]...)
	if !v.Exists() {
		return gjson.Result{}
	}
	return gjson.Parse(jsonview.Of(v.Raw()))
}

func atMany(members Members, paths ...string) []gjson.Result {
	out := make([]gjson.Result, len(paths))
	for i, p := range paths {
		out[i] = at(members, p)
	}
	return out
}

// TopLevelFields handles top level fields.
func TopLevelFields(adapterName string) []string {
	switch adapterName {
	case adapterOpenAIChat:
		return []string{"reasoning_effort"}
	case adapterOpenAIResponses:
		return []string{"reasoning"}
	case adapterAnthropic:
		return []string{"thinking", "output_config"}
	case adapterGemini:
		return []string{"generationConfig", "generation_config"}
	case adapterInteractions:
		return []string{"generation_config"}
	default:
		return nil
	}
}

func effortField(members Members, path string) Effort {
	value := at(members, path)
	if !value.Exists() || value.Type == gjson.Null {
		return Effort{}
	}
	return Effort{Level: canonical.NormalizeEffort(value.String()), Raw: rawPair(path, value)}
}

// responsesEffort reads reasoning.effort of an OpenAI Responses body. Persistent reasoning (canonical.IsPersistentReasoning)
// is the level canonical.EffortPersistent: it is not a level of the effort scale, but the request did choose its
// reasoning mode.
func responsesEffort(members Members) Effort {
	effort := at(members, "reasoning.effort")
	effortText := ""
	if effort.Type == gjson.String {
		effortText = effort.Str
	}
	if !canonical.IsPersistentReasoning(effortText, at(members, "reasoning.experimental")) {
		return effortField(members, "reasoning.effort")
	}
	persistent := at(members, "reasoning.experimental.persistent")
	paths := []string{"reasoning.effort", "reasoning.experimental.persistent"}
	values := []gjson.Result{effort, persistent}
	if deadline := persistent.Get("deadline"); deadline.Exists() {
		paths[1], values[1] = "reasoning.experimental.persistent.deadline", deadline
	}
	return Effort{Level: canonical.EffortPersistent, Raw: rawPairs(paths, values)}
}

func anthropicEffort(members Members) (Effort, error) {
	values := atMany(members, "thinking.type", "thinking.budget_tokens", "output_config.effort")
	paths := []string{"thinking.type", "thinking.budget_tokens", "output_config.effort"}
	raw := rawPairs(paths, values)
	if raw == "" {
		return Effort{}, nil
	}
	thinkingType, budget, effort := values[0], values[1], values[2]
	if level := canonical.NormalizeEffort(effort.String()); effort.Exists() && level != "" {
		return Effort{Level: level, Raw: raw}, nil
	}
	switch strings.TrimSpace(thinkingType.String()) {
	case "disabled":
		return Effort{Level: canonical.EffortNone, Raw: raw}, nil
	case "adaptive":
		return Effort{Level: LevelAuto, Raw: raw}, nil
	case "enabled":
		if budget.Exists() && budget.Type == gjson.Number {
			level, err := budgetLevel(adapterAnthropic, int(budget.Int()))
			return Effort{Level: level, Raw: raw}, err
		}
	}
	return Effort{Raw: raw}, nil
}

func geminiGenerationConfig(members Members) []byte {
	config, snake := members("generationConfig"), members("generation_config")
	configStart, _ := config.Span()
	snakeStart, _ := snake.Span()
	if snake.Exists() && (!config.Exists() || config.Kind() == jsondoc.Null || (snake.Kind() != jsondoc.Null && snakeStart > configStart)) {
		config = snake
	}
	if !config.Exists() {
		return nil
	}
	return googlegeneratecontent.CamelGenerationConfigMember(config.Raw())
}

// GeminiThinkingBudget handles gemini thinking budget.
func GeminiThinkingBudget(members Members) (int64, bool) {
	budget := gjson.GetBytes(geminiGenerationConfig(members), "thinkingConfig.thinkingBudget")
	if budget.Exists() && budget.Type == gjson.Number {
		return budget.Int(), true
	}
	return 0, false
}

func geminiEffort(members Members) (Effort, error) {
	values := gjson.GetManyBytes(geminiGenerationConfig(members), "thinkingConfig.thinkingLevel", "thinkingConfig.thinkingBudget")
	raw := rawPairs([]string{"thinkingConfig.thinkingLevel", "thinkingConfig.thinkingBudget"}, values)
	if raw == "" {
		return Effort{}, nil
	}
	level, budget := values[0], values[1]
	if normalized := canonical.NormalizeEffort(level.String()); level.Exists() && normalized != "" {
		return Effort{Level: normalized, Raw: raw}, nil
	}
	if budget.Exists() && budget.Type == gjson.Number {
		switch n := int(budget.Int()); {
		case n == 0:
			return Effort{Level: canonical.EffortNone, Raw: raw}, nil
		case n < 0:
			return Effort{Level: LevelAuto, Raw: raw}, nil
		default:
			normalized, err := budgetLevel(adapterGemini, n)
			return Effort{Level: normalized, Raw: raw}, err
		}
	}
	return Effort{Raw: raw}, nil
}

// BudgetLevel handles budget level.
func BudgetLevel(adapterName string, budget int) (string, error) {
	return budgetLevel(adapterName, budget)
}

func budgetLevel(adapterName string, budget int) (string, error) {
	r, err := budgetResolver()
	if err != nil {
		return "", err
	}
	target, err := reasoningfallback.ResolveRuntimeTarget(reasoningfallback.RuntimeTargetInput{AdapterName: adapterName})
	if err != nil {
		return "", fmt.Errorf("reasoningeffort: resolve %s catalog target: %w", adapterName, err)
	}
	effort, _, ok := r.BudgetEffort(target, budget)
	if !ok {
		return "", fmt.Errorf("reasoningeffort: catalog has no budget thresholds for %s", adapterName)
	}
	return canonical.NormalizeEffort(effort), nil
}

func rawPairs(paths []string, values []gjson.Result) string {
	parts := make([]string, 0, len(values))
	for i, value := range values {
		if !value.Exists() || value.Type == gjson.Null {
			continue
		}
		parts = append(parts, rawPair(paths[i], value))
	}
	return strings.Join(parts, "; ")
}

func rawPair(path string, value gjson.Result) string {
	text := value.Raw
	if value.Type == gjson.String {
		text = value.Str
		if utf8.RuneCountInString(text) > maxRawValueRunes {
			text = string([]rune(text)[:maxRawValueRunes]) + "…"
		}
	}
	return path + "=" + text
}
