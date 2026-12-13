// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

var providerFieldDisplayNames = map[string]string{
	"provider.anthropic.context_management": "Context management",
	"provider.anthropic.diagnostics":        "Prompt cache diagnostics",
	"provider.anthropic.inference_geo":      "Inference region",
	"provider.anthropic.top_k":              "Top-K sampling",

	"provider.openai.audio":                "Audio output",
	"provider.openai.background":           "Background mode",
	"provider.openai.client_metadata":      "Client metadata",
	"provider.openai.context_management":   "Context management",
	"provider.openai.frequency_penalty":    "Frequency penalty",
	"provider.openai.function_call":        "Function call (legacy)",
	"provider.openai.functions":            "Functions (legacy)",
	"provider.openai.include":              "Included outputs",
	"provider.openai.logit_bias":           "Logit bias",
	"provider.openai.logprobs":             "Log probabilities",
	"provider.openai.max_tool_calls":       "Max tool calls",
	"provider.openai.modalities":           "Output modalities",
	"provider.openai.n":                    "Number of choices",
	"provider.openai.parallel_tool_calls":  "Parallel tool calls",
	"provider.openai.prediction":           "Predicted output",
	"provider.openai.presence_penalty":     "Presence penalty",
	"provider.openai.prompt":               "Prompt template",
	"provider.openai.prompt_cache_options": "Prompt cache options",
	"provider.openai.safety_identifier":    "Safety identifier",
	"provider.openai.seed":                 "Seed",
	"provider.openai.store":                "Store response",
	"provider.openai.stream_options":       "Stream options",
	"provider.openai.top_logprobs":         "Top log probabilities",
	"provider.openai.truncation":           "Truncation",
	"provider.openai.user":                 "End-user ID",
	"provider.openai.verbosity":            "Verbosity",

	"provider.openai.item.metadata":                "Item metadata",
	"provider.openai.item.phase":                   "Message phase",
	"provider.openai.item.status":                  "Item status",
	"provider.openai.item.async":                   "Async call",
	"provider.openai.item.caller":                  "Caller",
	"provider.openai.item.name":                    "Tool name",
	"provider.openai.item.namespace":               "Tool namespace",
	"provider.openai.item.encrypted_content":       "Encrypted content",
	"provider.openai.item.encrypted_function_args": "Encrypted function arguments",

	"provider.openai.item.internal_chat_message_metadata_passthrough": "Client item metadata",

	"provider.google.candidate_count":               "Candidate count",
	"provider.google.enable_enhanced_civic_answers": "Enhanced civic answers",
	"provider.google.frequency_penalty":             "Frequency penalty",
	"provider.google.image_config":                  "Image config",
	"provider.google.logprobs":                      "Log probabilities",
	"provider.google.media_resolution":              "Media resolution",
	"provider.google.presence_penalty":              "Presence penalty",
	"provider.google.response_logprobs":             "Response log probabilities",
	"provider.google.response_modalities":           "Response modalities",
	"provider.google.safety_settings":               "Safety settings",
	"provider.google.seed":                          "Seed",
	"provider.google.speech_config":                 "Speech config",
	"provider.google.top_k":                         "Top-K sampling",
}

func providerField(direction, wirePath, mappingName string, value gjson.Result) ProviderField {
	display, ok := providerFieldDisplayNames[mappingName]
	if !ok {
		display = mappingName
	}
	return ProviderField{
		Direction:   direction,
		WirePath:    wirePath,
		MappingName: mappingName,
		DisplayName: display,
		ValueType:   valueType(value),
		Value:       previewRaw(value),
	}
}

func warnUndisplayedProviderFields(t *Trace) {
	missing := map[string]struct{}{}
	collect := func(fields []ProviderField) {
		for _, f := range fields {
			if _, ok := providerFieldDisplayNames[f.MappingName]; !ok {
				missing[f.MappingName] = struct{}{}
			}
		}
	}
	collect(t.ProviderFields)
	for _, blocks := range [][]Block{t.Request, t.Response} {
		for _, b := range blocks {
			collect(b.ProviderFields)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(missing)) {
		t.Warnings = append(t.Warnings, fmt.Sprintf("tracebuild: provider-scoped field %q has no display name; shown by its mapping name", name))
	}
}

func valueType(v gjson.Result) string {
	switch {
	case !v.Exists():
		return ""
	case v.IsObject():
		return "object"
	case v.IsArray():
		return "array"
	}
	switch v.Type {
	case gjson.String:
		return "string"
	case gjson.Number:
		return "number"
	case gjson.True, gjson.False:
		return "boolean"
	default:
		return "null"
	}
}

var auditIndexPattern = regexp.MustCompile(`\[(\d+)\]`)

func auditPathGJSON(wirePath string) (string, bool) {
	rest, ok := strings.CutPrefix(wirePath, "$.")
	if !ok || rest == "" {
		return "", false
	}
	return auditIndexPattern.ReplaceAllString(rest, ".$1"), true
}

func requestFieldFacts(t *Trace, adapter protocol.Adapter, body []byte) {
	req, err := adapter.DecodeRequest(body, nil)
	if err != nil {
		t.Warnings = append(t.Warnings, "decode request: "+err.Error())
		return
	}
	for _, entry := range req.FieldAudit {
		if entry.FieldClass != canonical.FieldClassProviderScoped || entry.MappingName == "" {
			continue
		}
		var value gjson.Result
		if path, ok := auditPathGJSON(entry.WirePath); ok {
			value = gjson.GetBytes(body, path)
		}
		t.ProviderFields = append(t.ProviderFields, providerField("request", entry.WirePath, entry.MappingName, value))
	}
	for _, unknown := range req.UnknownFields {
		var value gjson.Result
		if path, ok := auditPathGJSON(unknown.WirePath); ok {
			value = gjson.GetBytes(body, path)
		}
		t.UnknownFields = append(t.UnknownFields, UnknownField{
			Direction: "request",
			WirePath:  unknown.WirePath,
			Reason:    unknown.Reason,
			ValueType: valueType(value),
			Value:     previewRaw(value),
		})
	}
}

func itemProviderFields(direction, itemType string, item gjson.Result, wireBase string) []ProviderField {
	mappings := openairesponses.ItemProviderScopedKeys(itemType)
	if direction == "response" {
		mappings = openairesponses.OutputItemProviderScopedKeys(itemType)
	}
	keys := make([]string, 0, len(mappings))
	for key := range mappings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out []ProviderField
	for _, key := range keys {
		value := item.Get(key)
		if !value.Exists() {
			continue
		}
		out = append(out, providerField(direction, wireBase+"."+key, mappings[key], value))
	}
	return out
}
