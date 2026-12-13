// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	catalog "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// OpenAIResponsesCodec is the only format that carries the OpenAI Responses-only features below.
const OpenAIResponsesCodec = "openai_responses"

// responsesOnlyItems are Responses input items with no counterpart in any other format: the video_read tool's calls
// and results (official VideoInputItemParam) and the persistent-reasoning clock and deadline items.
var responsesOnlyItems = map[string]bool{
	"video_metadata_call": true, "video_metadata_call_output": true,
	"video_read_call": true, "video_read_call_output": true,
	"clock_call": true, "clock_call_output": true,
	"reasoning_deadline": true, "current_time_reminder": true,
}

// responsesOnlyTools are Responses hosted tools that only an OpenAI Responses upstream runs.
var responsesOnlyTools = map[string]bool{"clock": true, "video_read": true}

// ResponsesOnlyFeatures finds the OpenAI Responses-only features of a decoded request: persistent reasoning
// (reasoning.experimental, or the effort Codex sends for it), the clock and video_read hosted tools, video references
// and the video / clock / deadline input items. No other format can express them. Video references and those items are
// also lost when the gateway re-encodes the request through its older canonical form (reasoning settings ride along as
// raw provider options and hosted tools as provider tools), so they count for Recompose too.
// Nil when the request has none.
func ResponsesOnlyFeatures(req *composite.Request) *canonical.ResponsesOnlyFeatures {
	if req == nil || req.Kind != composite.KindLanguage || req.Language == nil {
		return nil
	}
	out := &canonical.ResponsesOnlyFeatures{}
	note := func(field, reason string, recompose bool) {
		f := &canonical.ResponsesOnlyFeature{Field: field, Reason: reason}
		if out.AnyFormat == nil {
			out.AnyFormat = f
		}
		if recompose && out.Recompose == nil {
			out.Recompose = f
		}
	}
	lang := req.Language
	opts := gjson.ParseBytes(lang.ProviderOptions["openai"])
	if canonical.IsPersistentReasoning("", opts.Get("reasoningExperimental")) {
		note("reasoning.experimental", "persistent reasoning is available on OpenAI Responses only", false)
	}
	effort := opts.Get("reasoningEffort").String()
	if x := lang.Ext; effort == "" && x != nil && x.ReasoningConfig != nil && x.ReasoningConfig.Effort != nil {
		effort = string(*x.ReasoningConfig.Effort)
	}
	if canonical.IsPersistentReasoning(effort, gjson.Result{}) {
		note("reasoning.effort", "reasoning effort "+effort+" selects OpenAI persistent reasoning, which is available on OpenAI Responses only", false)
	}
	for _, t := range lang.Tools {
		if t.ID == nil {
			continue
		}
		if typ, ok := strings.CutPrefix(*t.ID, "openai."); ok && responsesOnlyTools[typ] {
			note("tools[](type="+typ+")", "the "+typ+" tool is available on OpenAI Responses only", false)
		}
	}
	for _, m := range lang.Prompt {
		for _, p := range m.User {
			if gjson.GetBytes(p.ProviderOptions["openai"], "videoReference").IsObject() {
				note("input[].content[](type=input_video_reference)", "video references are read by the OpenAI Responses video_read tool only", true)
			}
		}
		for _, p := range m.Assistant {
			if p.Kind == nil {
				continue
			}
			if typ, ok := strings.CutPrefix(*p.Kind, "openai."); ok && responsesOnlyItems[typ] {
				note("input[](type="+typ+")", "the "+typ+" item exists on OpenAI Responses only", true)
			}
		}
	}
	if out.AnyFormat == nil {
		return nil
	}
	return out
}

// admitOpenAIResponsesOnly refuses to convert the OpenAI Responses-only features of an OpenAI Responses client
// request to another format or to a Responses-format endpoint of another vendor: dropping or mapping them would
// silently change what the model does, so the conversion fails with conversion_unsupported. Requests of other clients
// carry no such features (an effort "disabled" from a Chat client is an ordinary unknown effort).
func admitOpenAIResponsesOnly(call structure.Call, target string, req *composite.Request) error {
	if call.ClientCodec != OpenAIResponsesCodec {
		return nil
	}
	return RefuseResponsesOnlyEncode(ResponsesOnlyFeatures(req), target, endpointNamespace(call.Endpoint), false)
}

// endpointNamespace is the catalog providerOptions namespace of an endpoint key ("" when unknown).
func endpointNamespace(endpoint string) string {
	if idx, ok := catalog.EndpointIndex[endpoint]; ok {
		return catalog.Endpoints[idx].ProviderNamespace
	}
	return ""
}

// RefuseResponsesOnlyEncode reports the conversion_unsupported error for encoding a request with OpenAI Responses-only
// features (canonical.Request.ResponsesOnly) for the target codec and endpoint namespace: any feature unless the
// target is an OpenAI Responses endpoint (canonical.OpenAIResponsesEndpoint), and, when recompose is set (the gateway
// re-encodes through its older canonical form), also those that re-encode loses. Nil when the encode keeps them all.
func RefuseResponsesOnlyEncode(f *canonical.ResponsesOnlyFeatures, target, namespace string, recompose bool) error {
	if f == nil {
		return nil
	}
	openAIResponses := canonical.OpenAIResponsesEndpoint(target, namespace)
	switch {
	case !openAIResponses && f.AnyFormat != nil:
		return &UnsupportedError{Field: f.AnyFormat.Field, Reason: f.AnyFormat.Reason}
	case recompose && f.Recompose != nil:
		return &UnsupportedError{Field: f.Recompose.Field, Reason: f.Recompose.Reason + "; the request must reach OpenAI Responses unchanged"}
	}
	return nil
}
