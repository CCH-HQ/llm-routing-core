package canonical

import (
	"strings"

	"github.com/tidwall/gjson"
)

const (
	EffortNone    = "none"
	EffortMinimal = "minimal"
	EffortLow     = "low"
	EffortMedium  = "medium"
	EffortHigh    = "high"
	EffortXHigh   = "xhigh"
	EffortMax     = "max"
)

// NormalizeEffort handles normalize effort.
func NormalizeEffort(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	lower := strings.ToLower(value)
	switch lower {
	case EffortNone, EffortMinimal, EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax:
		return lower
	default:
		return ""
	}
}

// Effort values of OpenAI persistent reasoning. The Responses API turns persistent reasoning on with
// reasoning.experimental.persistent (plus the clock tool) and reasoning.effort omitted; Codex clients select it as the
// effort "persistent" and send it as "disabled". Neither is a level of the effort scale: they must reach an OpenAI
// Responses upstream verbatim and are never mapped to a nearby level.
const (
	EffortPersistent         = "persistent"
	EffortPersistentDisabled = "disabled"
)

// IsPersistentReasoningEffort reports whether value selects OpenAI persistent reasoning.
func IsPersistentReasoningEffort(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case EffortPersistent, EffortPersistentDisabled:
		return true
	default:
		return false
	}
}

// IsPersistentReasoning reports whether an OpenAI Responses reasoning setting selects persistent reasoning: the
// official reasoning.experimental.persistent object (ExperimentalReasoningParam; an experimental object without it is
// not persistent reasoning), or an effort a client sends to select it (IsPersistentReasoningEffort). effort is
// reasoning.effort and experimental is reasoning.experimental, on the wire or as the reasoningExperimental provider
// option that carries it. Every reader of persistent reasoning (effort facts and logs, Responses-only admission, the
// Responses encoder, request overrides) uses this predicate.
func IsPersistentReasoning(effort string, experimental gjson.Result) bool {
	return IsPersistentReasoningEffort(effort) || experimental.Get("persistent").IsObject()
}

// OpenAIResponsesEndpoint reports whether an endpoint of the codec and providerOptions namespace is an OpenAI Responses
// endpoint: codec openai_responses with namespace openai or unknown. Only these run the OpenAI Responses-only features
// (persistent reasoning, clock / video_read, video references and items); Responses-format endpoints of other vendors
// read their own namespace and do not.
func OpenAIResponsesEndpoint(codec, namespace string) bool {
	return codec == "openai_responses" && (namespace == "" || namespace == "openai")
}

// ResponsesOnlyFeature is one OpenAI Responses-only feature of a request: the client field and why no other format
// carries it.
type ResponsesOnlyFeature struct {
	Field  string
	Reason string
}

// ResponsesOnlyFeatures are the OpenAI Responses-only features of a request (Request.ResponsesOnly). AnyFormat is the
// first one that no other format can carry; Recompose is the first one that re-encoding loses even for an OpenAI
// Responses upstream (the request survives only when forwarded unchanged).
type ResponsesOnlyFeatures struct {
	AnyFormat *ResponsesOnlyFeature
	Recompose *ResponsesOnlyFeature
}

func IsKnownEffort(value string) bool {
	switch value {
	case EffortNone, EffortMinimal, EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax:
		return true
	default:
		return false
	}
}
