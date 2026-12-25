// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

// FitsEndpointDoc reports whether the already-indexed JSON document fits endpoint
// without copying or rescanning large payload strings (such as base64 image data).
func FitsEndpointDoc(endpoint string, doc *jsondoc.Doc) bool {
	if doc == nil {
		return FitsEndpoint(endpoint, nil)
	}
	root := doc.Root()
	if !root.IsObject() {
		return fitsEndpointGJSON(endpoint, gjson.Parse(jsonview.Of(root.Raw())))
	}
	return fitsEndpointDocRoot(endpoint, root)
}

func fitsEndpointBytesFast(endpoint string, body []byte) bool {
	var fields topChatFields
	var dropList []string
	switch endpoint {
	case infiniaiChatEndpoint:
	case qianfanChatEndpoint:
		dropList = qianfanDropTopLevel
	default:
		if l := narrowerChatEndpoints[endpoint]; l != nil {
			dropList = l.dropTopLevel
		}
	}
	ok, dropHit := scanTopChatFields(body, dropList, &fields)
	if !ok {
		return fitsEndpointGJSON(endpoint, gjson.Parse(jsonview.Of(body)))
	}
	if !fitsCommonChatToolRulesRaw(fields.tools, fields.parallelToolCalls, fields.toolChoice) {
		return false
	}
	if endpoint == infiniaiChatEndpoint {
		return fitsInfiniAIChatFields(&fields)
	}
	if endpoint == qianfanChatEndpoint {
		if dropHit {
			return false
		}
		return fitsQianfanChatFields(&fields)
	}
	rejectsImageURL := endpointRejectsImageURL(endpoint)
	l := narrowerChatEndpoints[endpoint]
	if l == nil {
		if rejectsImageURL {
			return fitsEndpointImageURLRaw(fields.messages)
		}
		return true
	}
	if endpoint == "azure_inference.conversation.chat_completions.create" && len(fields.parallelToolCalls) > 0 {
		return false
	}
	if l.stopAsArray {
		if len(fields.stop) > 0 && !isJSONNull(fields.stop) {
			st := gjsonOf(fields.stop)
			if !st.IsArray() || len(st.Array()) == 0 {
				return false
			}
		}
	}
	if l.maxTokensOnly && len(fields.maxCompletionTokens) > 0 {
		return false
	}
	if l.maxCompletionTokensOnly && len(fields.maxTokens) > 0 {
		return false
	}
	if l.maxN > 0 && len(fields.n) > 0 {
		if n := gjsonOf(fields.n); n.Type == gjson.Number && n.Int() > l.maxN {
			return false
		}
	}
	if dropHit {
		return false
	}
	if l.noClientTools && len(gjsonOf(fields.tools).Array()) > 0 {
		return false
	}
	if l.rejectHostedWebSearch && (len(fields.webSearchOptions) > 0 || len(fields.searchParameters) > 0) {
		return false
	}
	if l.noToolChoiceWithoutTools && len(fields.toolChoice) > 0 && len(gjsonOf(fields.tools).Array()) == 0 {
		return false
	}
	if len(fields.serviceTier) > 0 {
		if st := gjsonOf(fields.serviceTier); st.Type == gjson.String {
			if l.dropAutoServiceTier && st.Str == "auto" {
				return false
			}
			if l.defaultToOnDemand && st.Str == "default" {
				return false
			}
			if l.allowedServiceTiers != nil && !slices.Contains(l.allowedServiceTiers, st.Str) {
				return false
			}
		}
	}
	if l.integerLogprobs {
		if lp := gjsonOf(fields.logprobs); lp.Type == gjson.True || lp.Type == gjson.False || len(fields.topLogprobs) > 0 {
			return false
		}
	}
	if l.requireLogprobsForTop && len(fields.topLogprobs) > 0 && gjsonOf(fields.logprobs).Type != gjson.True {
		return false
	}
	if l.maxTopLogprobs > 0 && len(fields.topLogprobs) > 0 && gjsonOf(fields.topLogprobs).Int() > l.maxTopLogprobs {
		return false
	}
	if l.streamOptionsOnlyWhenStream && len(fields.streamOptions) > 0 && gjsonOf(fields.stream).Type != gjson.True {
		return false
	}
	if l.stripEmptyStop && len(fields.stop) > 0 {
		for _, s := range gjsonOf(fields.stop).Array() {
			if s.Type == gjson.String && s.Str == "" {
				return false
			}
		}
	}
	if l.jsonObjectToSchema && len(fields.responseFormat) > 0 && gjsonOf(fields.responseFormat).Get("type").String() == "json_object" {
		return false
	}
	if l.jsonObjectNoStream && len(fields.stream) > 0 && len(fields.responseFormat) > 0 &&
		gjsonOf(fields.stream).Type == gjson.True && gjsonOf(fields.responseFormat).Get("type").String() == "json_object" {
		return false
	}
	if len(fields.reasoningEffort) > 0 {
		if eff := gjsonOf(fields.reasoningEffort); eff.Type == gjson.String {
			if l.togetherReasoningNone && eff.Str == "none" {
				return false
			}
			if _, mapped := l.effortMap[eff.Str]; mapped {
				return false
			}
			if l.openrouterReasoning && gjsonOf(fields.reasoning).IsObject() {
				return false
			}
		}
	}
	if l.openrouterReasoning && len(fields.reasoning) > 0 {
		r := gjsonOf(fields.reasoning)
		if r.Get("effort").Exists() && r.Get("max_tokens").Exists() {
			return false
		}
	}
	model := gjsonOf(fields.model).String()
	return fitsNarrowerMessagesRaw(fields.messages, l, model, rejectsImageURL)
}

func fitsEndpointDocRoot(endpoint string, root jsondoc.Value) bool {
	if !fitsCommonChatToolRulesRaw(root.Get("tools").Raw(), root.Get("parallel_tool_calls").Raw(), root.Get("tool_choice").Raw()) {
		return false
	}
	if endpoint == infiniaiChatEndpoint {
		fields := topChatFields{
			maxTokens:           root.Get("max_tokens").Raw(),
			maxCompletionTokens: root.Get("max_completion_tokens").Raw(),
			n:                   root.Get("n").Raw(),
			stop:                root.Get("stop").Raw(),
			model:               root.Get("model").Raw(),
			thinking:            root.Get("thinking").Raw(),
			reasoningEffort:     root.Get("reasoning_effort").Raw(),
			thinkingBudget:      root.Get("thinking_budget").Raw(),
		}
		return fitsInfiniAIChatFields(&fields)
	}
	if endpoint == qianfanChatEndpoint {
		for _, k := range qianfanDropTopLevel {
			if v := root.Get(k); v.Exists() && v.Kind() != jsondoc.Null {
				return false
			}
		}
		if root.Get("web_search_options").Exists() || (root.Get("max_tokens").Exists() && root.Get("max_completion_tokens").Exists()) {
			return false
		}
		if sd := gjsonOf(root.Get("seed").Raw()); sd.Type == gjson.Number && (sd.Int() <= 0 || sd.Int() >= math.MaxInt32) {
			return false
		}
		if stVal := root.Get("stop"); stVal.Exists() && stVal.Kind() != jsondoc.Null {
			st := gjsonOf(stVal.Raw())
			if !st.IsArray() || len(st.Array()) == 0 || len(st.Array()) > 4 {
				return false
			}
			for _, item := range st.Array() {
				if item.Type != gjson.String || item.Str == "" || utf8.RuneCountInString(item.Str) > 20 {
					return false
				}
			}
		}
		reasoningKnobs := 0
		for _, rk := range []string{"thinking", "enable_thinking", "thinking_budget", "reasoning_effort"} {
			if v := root.Get(rk); v.Exists() && v.Kind() != jsondoc.Null {
				reasoningKnobs++
			}
		}
		if reasoningKnobs > 1 {
			return false
		}
		return fitsQianfanMessagesDoc(root.Get("messages"), gjsonOf(root.Get("model").Raw()).String())
	}
	rejectsImageURL := endpointRejectsImageURL(endpoint)
	l := narrowerChatEndpoints[endpoint]
	if l == nil {
		if rejectsImageURL {
			return fitsEndpointImageURLDoc(root.Get("messages"))
		}
		return true
	}
	if endpoint == "azure_inference.conversation.chat_completions.create" && root.Get("parallel_tool_calls").Exists() {
		return false
	}
	if l.stopAsArray {
		if stVal := root.Get("stop"); stVal.Exists() && stVal.Kind() != jsondoc.Null {
			st := gjsonOf(stVal.Raw())
			if !st.IsArray() || len(st.Array()) == 0 {
				return false
			}
		}
	}
	if l.maxTokensOnly && root.Get("max_completion_tokens").Exists() {
		return false
	}
	if l.maxCompletionTokensOnly && root.Get("max_tokens").Exists() {
		return false
	}
	if l.maxN > 0 {
		if n := gjsonOf(root.Get("n").Raw()); n.Type == gjson.Number && n.Int() > l.maxN {
			return false
		}
	}
	for _, k := range l.dropTopLevel {
		if v := root.Get(k); v.Exists() && v.Kind() != jsondoc.Null {
			return false
		}
	}
	if l.noClientTools && len(gjsonOf(root.Get("tools").Raw()).Array()) > 0 {
		return false
	}
	if l.rejectHostedWebSearch && (root.Get("web_search_options").Exists() || root.Get("search_parameters").Exists()) {
		return false
	}
	if l.noToolChoiceWithoutTools && root.Get("tool_choice").Exists() && len(gjsonOf(root.Get("tools").Raw()).Array()) == 0 {
		return false
	}
	if stVal := root.Get("service_tier"); stVal.Exists() {
		if st := gjsonOf(stVal.Raw()); st.Type == gjson.String {
			if l.dropAutoServiceTier && st.Str == "auto" {
				return false
			}
			if l.defaultToOnDemand && st.Str == "default" {
				return false
			}
			if l.allowedServiceTiers != nil && !slices.Contains(l.allowedServiceTiers, st.Str) {
				return false
			}
		}
	}
	if l.integerLogprobs {
		if lp := gjsonOf(root.Get("logprobs").Raw()); lp.Type == gjson.True || lp.Type == gjson.False || root.Get("top_logprobs").Exists() {
			return false
		}
	}
	if l.requireLogprobsForTop && root.Get("top_logprobs").Exists() && gjsonOf(root.Get("logprobs").Raw()).Type != gjson.True {
		return false
	}
	if l.maxTopLogprobs > 0 && gjsonOf(root.Get("top_logprobs").Raw()).Int() > l.maxTopLogprobs {
		return false
	}
	if l.streamOptionsOnlyWhenStream && root.Get("stream_options").Exists() && gjsonOf(root.Get("stream").Raw()).Type != gjson.True {
		return false
	}
	if l.stripEmptyStop {
		if stVal := root.Get("stop"); stVal.Exists() {
			for _, s := range gjsonOf(stVal.Raw()).Array() {
				if s.Type == gjson.String && s.Str == "" {
					return false
				}
			}
		}
	}
	if l.jsonObjectToSchema && gjsonOf(root.Get("response_format").Raw()).Get("type").String() == "json_object" {
		return false
	}
	if l.jsonObjectNoStream && gjsonOf(root.Get("stream").Raw()).Type == gjson.True &&
		gjsonOf(root.Get("response_format").Raw()).Get("type").String() == "json_object" {
		return false
	}
	if effVal := root.Get("reasoning_effort"); effVal.Exists() {
		if eff := gjsonOf(effVal.Raw()); eff.Type == gjson.String {
			if l.togetherReasoningNone && eff.Str == "none" {
				return false
			}
			if _, mapped := l.effortMap[eff.Str]; mapped {
				return false
			}
			if l.openrouterReasoning && root.Get("reasoning").IsObject() {
				return false
			}
		}
	}
	if l.openrouterReasoning {
		if r := root.Get("reasoning"); r.IsObject() && r.Get("effort").Exists() && r.Get("max_tokens").Exists() {
			return false
		}
	}
	model := gjsonOf(root.Get("model").Raw()).String()
	return fitsNarrowerMessagesDoc(root.Get("messages"), l, model, rejectsImageURL)
}

type topChatFields struct {
	model               []byte
	tools               []byte
	parallelToolCalls   []byte
	toolChoice          []byte
	stop                []byte
	maxTokens           []byte
	maxCompletionTokens []byte
	n                   []byte
	webSearchOptions    []byte
	searchParameters    []byte
	serviceTier         []byte
	logprobs            []byte
	topLogprobs         []byte
	streamOptions       []byte
	stream              []byte
	responseFormat      []byte
	reasoningEffort     []byte
	reasoning           []byte
	thinking            []byte
	enableThinking      []byte
	thinkingBudget      []byte
	seed                []byte
	messages            []byte
}

func scanTopChatFields(raw []byte, dropList []string, out *topChatFields) (ok bool, dropHit bool) {
	var dropSeen uint64
	ok = forEachJSONObjectMember(raw, func(keyQuoted []byte, escaped bool, val []byte) bool {
		var key string
		if !escaped {
			key = jsonview.Of(keyQuoted[1 : len(keyQuoted)-1])
		} else {
			key = gjson.Parse(jsonview.Of(keyQuoted)).Str
		}
		if len(dropList) > 0 {
			for i, dk := range dropList {
				if key == dk {
					bit := uint64(1) << uint(i)
					if dropSeen&bit == 0 {
						dropSeen |= bit
						if !isJSONNull(val) {
							dropHit = true
						}
					}
					break
				}
			}
		}
		switch key {
		case "model":
			if out.model == nil {
				out.model = val
			}
		case "tools":
			if out.tools == nil {
				out.tools = val
			}
		case "parallel_tool_calls":
			if out.parallelToolCalls == nil {
				out.parallelToolCalls = val
			}
		case "tool_choice":
			if out.toolChoice == nil {
				out.toolChoice = val
			}
		case "stop":
			if out.stop == nil {
				out.stop = val
			}
		case "max_tokens":
			if out.maxTokens == nil {
				out.maxTokens = val
			}
		case "max_completion_tokens":
			if out.maxCompletionTokens == nil {
				out.maxCompletionTokens = val
			}
		case "n":
			if out.n == nil {
				out.n = val
			}
		case "web_search_options":
			if out.webSearchOptions == nil {
				out.webSearchOptions = val
			}
		case "search_parameters":
			if out.searchParameters == nil {
				out.searchParameters = val
			}
		case "service_tier":
			if out.serviceTier == nil {
				out.serviceTier = val
			}
		case "logprobs":
			if out.logprobs == nil {
				out.logprobs = val
			}
		case "top_logprobs":
			if out.topLogprobs == nil {
				out.topLogprobs = val
			}
		case "stream_options":
			if out.streamOptions == nil {
				out.streamOptions = val
			}
		case "stream":
			if out.stream == nil {
				out.stream = val
			}
		case "response_format":
			if out.responseFormat == nil {
				out.responseFormat = val
			}
		case "reasoning_effort":
			if out.reasoningEffort == nil {
				out.reasoningEffort = val
			}
		case "reasoning":
			if out.reasoning == nil {
				out.reasoning = val
			}
		case "thinking":
			if out.thinking == nil {
				out.thinking = val
			}
		case "enable_thinking":
			if out.enableThinking == nil {
				out.enableThinking = val
			}
		case "thinking_budget":
			if out.thinkingBudget == nil {
				out.thinkingBudget = val
			}
		case "seed":
			if out.seed == nil {
				out.seed = val
			}
		case "messages":
			if out.messages == nil {
				out.messages = val
			}
		}
		return true
	})
	return ok, dropHit
}

func fitsCommonChatToolRulesRaw(toolsRaw, ptcRaw, tcRaw []byte) bool {
	hasTools := false
	if len(toolsRaw) > 0 && toolsRaw[0] == '[' {
		hasTools = jsonArrayNonEmpty(toolsRaw)
		if !hasTools {
			return false
		}
	}
	if len(ptcRaw) > 0 && !isJSONNull(ptcRaw) && !hasTools {
		return false
	}
	if len(tcRaw) > 0 && !isJSONNull(tcRaw) && !hasTools {
		return false
	}
	return true
}

func fitsInfiniAIChatFields(f *topChatFields) bool {
	if len(f.maxTokens) > 0 && len(f.maxCompletionTokens) > 0 {
		return false
	}
	if len(f.n) > 0 {
		if n := gjsonOf(f.n); n.Type == gjson.Number && n.Int() != 1 {
			return false
		}
	}
	if len(f.stop) > 0 && f.stop[0] == '"' {
		return false
	}
	bare := strings.ToLower(strings.TrimSpace(gjsonOf(f.model).String()))
	if idx := strings.LastIndexByte(bare, '/'); idx >= 0 {
		bare = bare[idx+1:]
	}
	if isInfiniAIRejectsThinkingDisabledModel(bare) && len(f.thinking) > 0 &&
		strings.EqualFold(gjsonOf(f.thinking).Get("type").String(), "disabled") {
		return false
	}
	if strings.HasPrefix(bare, "qwen3.8-max") && len(f.reasoningEffort) > 0 && len(f.thinkingBudget) > 0 {
		return false
	}
	if isInfiniAIThinkingTypeOnlyModel(bare) && len(f.reasoningEffort) > 0 {
		return false
	}
	return true
}

func fitsQianfanChatFields(f *topChatFields) bool {
	if len(f.webSearchOptions) > 0 || (len(f.maxTokens) > 0 && len(f.maxCompletionTokens) > 0) {
		return false
	}
	if len(f.seed) > 0 {
		if sd := gjsonOf(f.seed); sd.Type == gjson.Number && (sd.Int() <= 0 || sd.Int() >= math.MaxInt32) {
			return false
		}
	}
	if len(f.stop) > 0 && !isJSONNull(f.stop) {
		st := gjsonOf(f.stop)
		if !st.IsArray() || len(st.Array()) == 0 || len(st.Array()) > 4 {
			return false
		}
		for _, item := range st.Array() {
			if item.Type != gjson.String || item.Str == "" || utf8.RuneCountInString(item.Str) > 20 {
				return false
			}
		}
	}
	reasoningKnobs := 0
	for _, raw := range [][]byte{f.thinking, f.enableThinking, f.thinkingBudget, f.reasoningEffort} {
		if len(raw) > 0 && !isJSONNull(raw) {
			reasoningKnobs++
		}
	}
	if reasoningKnobs > 1 {
		return false
	}
	return fitsQianfanMessagesRaw(f.messages, gjsonOf(f.model).String())
}

func fitsQianfanMessagesRaw(messagesRaw []byte, model string) bool {
	if len(messagesRaw) == 0 {
		return true
	}
	acceptsDeveloper := AcceptsDeveloperRole(qianfanChatEndpoint, model)
	fits := true
	var lastMsg []byte
	ok := forEachGJSONArrayRaw(messagesRaw, func(m []byte) bool {
		lastMsg = m
		var roleRaw, contentRaw []byte
		if len(m) > 0 && m[0] == '{' {
			_ = forEachJSONObjectMember(m, func(kq []byte, esc bool, val []byte) bool {
				switch matchKey(kq, esc) {
				case "role":
					if roleRaw == nil {
						roleRaw = val
					}
				case "content":
					if contentRaw == nil {
						contentRaw = val
					}
				}
				return true
			})
		}
		if !acceptsDeveloper && gjsonOf(roleRaw).String() == "developer" {
			fits = false
			return false
		}
		if len(contentRaw) > 0 {
			_ = forEachGJSONArrayRaw(contentRaw, func(p []byte) bool {
				if len(p) == 0 || p[0] != '{' {
					return true
				}
				var pType, imgURL []byte
				_ = forEachJSONObjectMember(p, func(kq []byte, esc bool, val []byte) bool {
					switch matchKey(kq, esc) {
					case "type":
						if pType == nil {
							pType = val
						}
					case "image_url":
						if imgURL == nil {
							imgURL = val
						}
					}
					return true
				})
				switch gjsonOf(pType).String() {
				case "input_audio", "file":
					fits = false
					return false
				case "image_url":
					if len(imgURL) > 0 && imgURL[0] == '{' {
						var uRaw []byte
						_ = forEachJSONObjectMember(imgURL, func(kq []byte, esc bool, val []byte) bool {
							if matchKey(kq, esc) == "url" && uRaw == nil {
								uRaw = val
								return false
							}
							return true
						})
						if len(uRaw) > 0 && rawJSONStringExceedsQianfanURLLimit(uRaw) {
							fits = false
							return false
						}
					}
				}
				return true
			})
		}
		return fits
	})
	if !ok {
		return fitsQianfanMessagesGJSON(gjsonOf(messagesRaw), model)
	}
	if !fits || len(lastMsg) == 0 {
		return fits
	}
	var lastRole, lastContent []byte
	if lastMsg[0] == '{' {
		_ = forEachJSONObjectMember(lastMsg, func(kq []byte, esc bool, val []byte) bool {
			switch matchKey(kq, esc) {
			case "role":
				if lastRole == nil {
					lastRole = val
				}
			case "content":
				if lastContent == nil {
					lastContent = val
				}
			}
			return true
		})
	}
	if gjsonOf(lastRole).String() == "user" {
		if !qianfanContentHasTextOrNonTextRaw(lastContent) {
			return false
		}
	}
	return true
}

func fitsQianfanMessagesDoc(msgsVal jsondoc.Value, model string) bool {
	if !msgsVal.Exists() {
		return true
	}
	acceptsDeveloper := AcceptsDeveloperRole(qianfanChatEndpoint, model)
	var lastMsg jsondoc.Value
	hasLast := false
	fits := true
	visitMsg := func(m jsondoc.Value) bool {
		lastMsg = m
		hasLast = true
		if m.IsObject() {
			if !acceptsDeveloper && gjsonOf(m.Get("role").Raw()).String() == "developer" {
				fits = false
				return false
			}
			if content := m.Get("content"); content.Exists() {
				visitPart := func(p jsondoc.Value) bool {
					if !p.IsObject() {
						return true
					}
					switch gjsonOf(p.Get("type").Raw()).String() {
					case "input_audio", "file":
						fits = false
						return false
					case "image_url":
						if iu := p.Get("image_url"); iu.IsObject() {
							if u := iu.Get("url"); u.Exists() && rawJSONStringExceedsQianfanURLLimit(u.Raw()) {
								fits = false
								return false
							}
						}
					}
					return true
				}
				if content.IsArray() {
					for p := range content.Elements() {
						if !visitPart(p) {
							return false
						}
					}
				} else {
					if !visitPart(content) {
						return false
					}
				}
			}
		}
		return true
	}
	if msgsVal.IsArray() {
		for m := range msgsVal.Elements() {
			if !visitMsg(m) {
				break
			}
		}
	} else {
		visitMsg(msgsVal)
	}
	if !fits || !hasLast || !lastMsg.IsObject() {
		return fits
	}
	if gjsonOf(lastMsg.Get("role").Raw()).String() == "user" {
		if !qianfanContentHasTextOrNonTextDoc(lastMsg.Get("content")) {
			return false
		}
	}
	return true
}

func qianfanContentHasTextOrNonTextRaw(contentRaw []byte) bool {
	if len(contentRaw) == 0 {
		return false
	}
	if contentRaw[0] == '"' {
		return strings.TrimSpace(gjsonOf(contentRaw).Str) != ""
	}
	hasAny := false
	_ = forEachGJSONArrayRaw(contentRaw, func(p []byte) bool {
		if len(p) == 0 || p[0] != '{' {
			return true
		}
		var pType, pText []byte
		_ = forEachJSONObjectMember(p, func(kq []byte, esc bool, val []byte) bool {
			switch matchKey(kq, esc) {
			case "type":
				if pType == nil {
					pType = val
				}
			case "text":
				if pText == nil {
					pText = val
				}
			}
			return true
		})
		t := gjsonOf(pType).String()
		if t == "text" {
			if strings.TrimSpace(gjsonOf(pText).String()) != "" {
				hasAny = true
				return false
			}
		} else if t != "" {
			hasAny = true
			return false
		}
		return true
	})
	return hasAny
}

func qianfanContentHasTextOrNonTextDoc(content jsondoc.Value) bool {
	if !content.Exists() {
		return false
	}
	if content.Kind() == jsondoc.String {
		return strings.TrimSpace(gjsonOf(content.Raw()).Str) != ""
	}
	hasAny := false
	visitPart := func(p jsondoc.Value) bool {
		if !p.IsObject() {
			return true
		}
		t := gjsonOf(p.Get("type").Raw()).String()
		if t == "text" {
			if strings.TrimSpace(gjsonOf(p.Get("text").Raw()).String()) != "" {
				hasAny = true
				return false
			}
		} else if t != "" {
			hasAny = true
			return false
		}
		return true
	}
	if content.IsArray() {
		for p := range content.Elements() {
			if !visitPart(p) {
				break
			}
		}
	} else {
		visitPart(content)
	}
	return hasAny
}

func fitsEndpointImageURLRaw(messagesRaw []byte) bool {
	if len(messagesRaw) == 0 {
		return true
	}
	fits := true
	ok := forEachGJSONArrayRaw(messagesRaw, func(m []byte) bool {
		if len(m) == 0 || m[0] != '{' {
			return true
		}
		var contentRaw []byte
		_ = forEachJSONObjectMember(m, func(kq []byte, esc bool, val []byte) bool {
			if matchKey(kq, esc) == "content" && contentRaw == nil {
				contentRaw = val
				return false
			}
			return true
		})
		if len(contentRaw) == 0 || contentRaw[0] != '[' {
			return true
		}
		_ = forEachJSONArrayElement(contentRaw, func(p []byte) bool {
			if len(p) == 0 || p[0] != '{' {
				return true
			}
			var pType, imgURL []byte
			_ = forEachJSONObjectMember(p, func(kq []byte, esc bool, val []byte) bool {
				switch matchKey(kq, esc) {
				case "type":
					if pType == nil {
						pType = val
					}
				case "image_url":
					if imgURL == nil {
						imgURL = val
					}
				}
				return true
			})
			if gjsonOf(pType).String() == "image_url" && len(imgURL) > 0 && imgURL[0] == '{' {
				var uRaw []byte
				_ = forEachJSONObjectMember(imgURL, func(kq []byte, esc bool, val []byte) bool {
					if matchKey(kq, esc) == "url" && uRaw == nil {
						uRaw = val
						return false
					}
					return true
				})
				if len(uRaw) > 0 && rawJSONStringHasHTTPURLScheme(uRaw) {
					fits = false
					return false
				}
			}
			return true
		})
		return fits
	})
	if !ok {
		return fitsEndpointImageURLGJSON(gjsonOf(messagesRaw))
	}
	return fits
}

func fitsEndpointImageURLDoc(msgsVal jsondoc.Value) bool {
	if !msgsVal.Exists() {
		return true
	}
	fits := true
	visitMsg := func(m jsondoc.Value) bool {
		if !m.IsObject() {
			return true
		}
		content := m.Get("content")
		if !content.IsArray() {
			return true
		}
		for p := range content.Elements() {
			if !p.IsObject() {
				continue
			}
			if gjsonOf(p.Get("type").Raw()).String() == "image_url" {
				if iu := p.Get("image_url"); iu.IsObject() {
					if u := iu.Get("url"); u.Exists() && rawJSONStringHasHTTPURLScheme(u.Raw()) {
						fits = false
						return false
					}
				}
			}
		}
		return true
	}
	if msgsVal.IsArray() {
		for m := range msgsVal.Elements() {
			if !visitMsg(m) {
				break
			}
		}
	} else {
		visitMsg(msgsVal)
	}
	return fits
}

func fitsNarrowerMessagesRaw(messagesRaw []byte, l *chatEndpointLimits, model string, rejectsImageURL bool) bool {
	prevRole := ""
	seenNonSystem := false
	fits := true
	ok := forEachGJSONArrayRaw(messagesRaw, func(m []byte) bool {
		var roleRaw, nameRaw, reasoningContentRaw, contentRaw []byte
		if len(m) > 0 && m[0] == '{' {
			_ = forEachJSONObjectMember(m, func(kq []byte, esc bool, val []byte) bool {
				switch matchKey(kq, esc) {
				case "role":
					if roleRaw == nil {
						roleRaw = val
					}
				case "name":
					if nameRaw == nil {
						nameRaw = val
					}
				case "reasoning_content":
					if reasoningContentRaw == nil {
						reasoningContentRaw = val
					}
				case "content":
					if contentRaw == nil {
						contentRaw = val
					}
				}
				return true
			})
		}
		role := gjsonOf(roleRaw).String()
		if role == "developer" && !l.allowsDeveloperRole(model) {
			fits = false
			return false
		}
		if l.noMessageName && len(nameRaw) > 0 {
			fits = false
			return false
		}
		if l.assistantReasoningField == "reasoning" && len(reasoningContentRaw) > 0 {
			fits = false
			return false
		}
		if l.strictAlternatingRoles {
			if role != "system" && role != "user" && role != "assistant" {
				fits = false
				return false
			}
			if role == "system" && seenNonSystem {
				fits = false
				return false
			}
			if role == "user" || role == "assistant" {
				if !seenNonSystem && role != "user" {
					fits = false
					return false
				}
				if seenNonSystem && role == prevRole {
					fits = false
					return false
				}
				seenNonSystem = true
				prevRole = role
			}
		}
		if len(contentRaw) > 0 && contentRaw[0] == '[' {
			_ = forEachJSONArrayElement(contentRaw, func(p []byte) bool {
				if len(p) == 0 || p[0] != '{' {
					return true
				}
				var pType, inputAudio, fileRaw, imgURL []byte
				_ = forEachJSONObjectMember(p, func(kq []byte, esc bool, val []byte) bool {
					switch matchKey(kq, esc) {
					case "type":
						if pType == nil {
							pType = val
						}
					case "input_audio":
						if inputAudio == nil {
							inputAudio = val
						}
					case "file":
						if fileRaw == nil {
							fileRaw = val
						}
					case "image_url":
						if imgURL == nil {
							imgURL = val
						}
					}
					return true
				})
				switch gjsonOf(pType).String() {
				case "input_audio":
					if l.noInputAudio {
						fits = false
						return false
					}
					if l.wavInputAudioOnly {
						var fmtRaw []byte
						if len(inputAudio) > 0 && inputAudio[0] == '{' {
							_ = forEachJSONObjectMember(inputAudio, func(kq []byte, esc bool, val []byte) bool {
								if matchKey(kq, esc) == "format" && fmtRaw == nil {
									fmtRaw = val
									return false
								}
								return true
							})
						}
						if !strings.EqualFold(gjsonOf(fmtRaw).String(), "wav") {
							fits = false
							return false
						}
					}
				case "file":
					if l.noFilePart || l.perplexityFileURL {
						fits = false
						return false
					}
					if l.xaiFileRefOnly && len(fileRaw) > 0 && fileRaw[0] == '{' {
						hasFileData := false
						_ = forEachJSONObjectMember(fileRaw, func(kq []byte, esc bool, val []byte) bool {
							if matchKey(kq, esc) == "file_data" {
								hasFileData = true
								return false
							}
							return true
						})
						if hasFileData {
							fits = false
							return false
						}
					}
				case "image_url":
					if rejectsImageURL && len(imgURL) > 0 && imgURL[0] == '{' {
						var uRaw []byte
						_ = forEachJSONObjectMember(imgURL, func(kq []byte, esc bool, val []byte) bool {
							if matchKey(kq, esc) == "url" && uRaw == nil {
								uRaw = val
								return false
							}
							return true
						})
						if len(uRaw) > 0 && rawJSONStringHasHTTPURLScheme(uRaw) {
							fits = false
							return false
						}
					}
				}
				return true
			})
		}
		return fits
	})
	if !ok {
		return fitsNarrowerMessagesGJSON(gjsonOf(messagesRaw), l, model, rejectsImageURL)
	}
	if !fits {
		return false
	}
	if l.strictAlternatingRoles && prevRole != "user" {
		return false
	}
	return true
}

func fitsNarrowerMessagesDoc(msgsVal jsondoc.Value, l *chatEndpointLimits, model string, rejectsImageURL bool) bool {
	prevRole := ""
	seenNonSystem := false
	fits := true
	visitMsg := func(m jsondoc.Value) bool {
		role := ""
		if m.IsObject() {
			role = gjsonOf(m.Get("role").Raw()).String()
		}
		if role == "developer" && !l.allowsDeveloperRole(model) {
			fits = false
			return false
		}
		if m.IsObject() && l.noMessageName && m.Get("name").Exists() {
			fits = false
			return false
		}
		if m.IsObject() && l.assistantReasoningField == "reasoning" && m.Get("reasoning_content").Exists() {
			fits = false
			return false
		}
		if l.strictAlternatingRoles {
			if role != "system" && role != "user" && role != "assistant" {
				fits = false
				return false
			}
			if role == "system" && seenNonSystem {
				fits = false
				return false
			}
			if role == "user" || role == "assistant" {
				if !seenNonSystem && role != "user" {
					fits = false
					return false
				}
				if seenNonSystem && role == prevRole {
					fits = false
					return false
				}
				seenNonSystem = true
				prevRole = role
			}
		}
		if m.IsObject() {
			if content := m.Get("content"); content.IsArray() {
				for p := range content.Elements() {
					if !p.IsObject() {
						continue
					}
					switch gjsonOf(p.Get("type").Raw()).String() {
					case "input_audio":
						if l.noInputAudio {
							fits = false
							return false
						}
						if l.wavInputAudioOnly {
							fmtStr := ""
							if ia := p.Get("input_audio"); ia.IsObject() {
								fmtStr = gjsonOf(ia.Get("format").Raw()).String()
							}
							if !strings.EqualFold(fmtStr, "wav") {
								fits = false
								return false
							}
						}
					case "file":
						if l.noFilePart || l.perplexityFileURL {
							fits = false
							return false
						}
						if l.xaiFileRefOnly {
							if f := p.Get("file"); f.IsObject() && f.Get("file_data").Exists() {
								fits = false
								return false
							}
						}
					case "image_url":
						if rejectsImageURL {
							if iu := p.Get("image_url"); iu.IsObject() {
								if u := iu.Get("url"); u.Exists() && rawJSONStringHasHTTPURLScheme(u.Raw()) {
									fits = false
									return false
								}
							}
						}
					}
				}
			}
		}
		return true
	}
	if msgsVal.Exists() {
		if msgsVal.IsArray() {
			for m := range msgsVal.Elements() {
				if !visitMsg(m) {
					break
				}
			}
		} else {
			visitMsg(msgsVal)
		}
	}
	if !fits {
		return false
	}
	if l.strictAlternatingRoles && prevRole != "user" {
		return false
	}
	return true
}

func gjsonOf(raw []byte) gjson.Result {
	if len(raw) == 0 {
		return gjson.Result{}
	}
	return gjson.Parse(jsonview.Of(raw))
}

func isJSONNull(raw []byte) bool {
	return len(raw) == 4 && raw[0] == 'n' && raw[1] == 'u' && raw[2] == 'l' && raw[3] == 'l'
}

func jsonArrayNonEmpty(raw []byte) bool {
	i := 1
	for i < len(raw) && isJSONSpace(raw[i]) {
		i++
	}
	return i < len(raw) && raw[i] != ']'
}

func isJSONSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func skipJSONSpace(raw []byte, i int) int {
	for i < len(raw) && isJSONSpace(raw[i]) {
		i++
	}
	return i
}

func fastSkipString(raw []byte, i int) (int, bool) {
	if i >= len(raw) || raw[i] != '"' {
		return 0, false
	}
	cur := i + 1
	for cur < len(raw) {
		q := bytes.IndexByte(raw[cur:], '"')
		if q < 0 {
			return 0, false
		}
		pos := cur + q
		bs := 0
		for p := pos - 1; p > i && raw[p] == '\\'; p-- {
			bs++
		}
		if bs&1 == 0 {
			return pos + 1, true
		}
		cur = pos + 1
	}
	return 0, false
}

func fastSkipValue(raw []byte, i int) (int, bool) {
	i = skipJSONSpace(raw, i)
	if i >= len(raw) {
		return 0, false
	}
	switch raw[i] {
	case '"':
		return fastSkipString(raw, i)
	case '{', '[':
		depth := 0
		for p := i; p < len(raw); {
			switch raw[p] {
			case '"':
				end, ok := fastSkipString(raw, p)
				if !ok {
					return 0, false
				}
				p = end
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return p + 1, true
				}
			}
			p++
		}
		return 0, false
	default:
		start := i
		for i < len(raw) {
			c := raw[i]
			if c == ',' || c == '}' || c == ']' || isJSONSpace(c) {
				break
			}
			i++
		}
		if i == start {
			return 0, false
		}
		return i, true
	}
}

func matchKey(keyQuoted []byte, escaped bool) string {
	if !escaped {
		return jsonview.Of(keyQuoted[1 : len(keyQuoted)-1])
	}
	return gjson.Parse(jsonview.Of(keyQuoted)).Str
}

func forEachJSONObjectMember(raw []byte, fn func(keyQuoted []byte, escaped bool, val []byte) bool) bool {
	i := skipJSONSpace(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return false
	}
	i = skipJSONSpace(raw, i+1)
	if i >= len(raw) {
		return false
	}
	if raw[i] == '}' {
		i = skipJSONSpace(raw, i+1)
		return i == len(raw)
	}
	for {
		if i >= len(raw) || raw[i] != '"' {
			return false
		}
		kStart := i
		kEnd, ok := fastSkipString(raw, i)
		if !ok {
			return false
		}
		keyQuoted := raw[kStart:kEnd]
		escaped := bytes.IndexByte(raw[kStart+1:kEnd-1], '\\') >= 0
		i = skipJSONSpace(raw, kEnd)
		if i >= len(raw) || raw[i] != ':' {
			return false
		}
		vStart := skipJSONSpace(raw, i+1)
		vEnd, ok := fastSkipValue(raw, vStart)
		if !ok {
			return false
		}
		if !fn(keyQuoted, escaped, raw[vStart:vEnd]) {
			return true
		}
		i = skipJSONSpace(raw, vEnd)
		if i >= len(raw) {
			return false
		}
		if raw[i] == '}' {
			i = skipJSONSpace(raw, i+1)
			return i == len(raw)
		}
		if raw[i] != ',' {
			return false
		}
		i = skipJSONSpace(raw, i+1)
	}
}

func forEachJSONArrayElement(raw []byte, fn func(elem []byte) bool) bool {
	i := skipJSONSpace(raw, 0)
	if i >= len(raw) || raw[i] != '[' {
		return false
	}
	i = skipJSONSpace(raw, i+1)
	if i >= len(raw) {
		return false
	}
	if raw[i] == ']' {
		i = skipJSONSpace(raw, i+1)
		return i == len(raw)
	}
	for {
		vStart := i
		vEnd, ok := fastSkipValue(raw, vStart)
		if !ok {
			return false
		}
		if !fn(raw[vStart:vEnd]) {
			return true
		}
		i = skipJSONSpace(raw, vEnd)
		if i >= len(raw) {
			return false
		}
		if raw[i] == ']' {
			i = skipJSONSpace(raw, i+1)
			return i == len(raw)
		}
		if raw[i] != ',' {
			return false
		}
		i = skipJSONSpace(raw, i+1)
	}
}

func forEachGJSONArrayRaw(raw []byte, fn func(elem []byte) bool) bool {
	if len(raw) == 0 {
		return true
	}
	if raw[0] == '[' {
		return forEachJSONArrayElement(raw, fn)
	}
	fn(raw)
	return true
}

// decodeJSONStringPrefix decodes up to len(dst) bytes from the inner slice of a JSON string.
func decodeJSONStringPrefix(inner []byte, dst []byte) int {
	n := 0
	for i := 0; i < len(inner) && n < len(dst); {
		c := inner[i]
		if c != '\\' {
			dst[n] = c
			n++
			i++
			continue
		}
		if i+1 >= len(inner) {
			break
		}
		switch inner[i+1] {
		case '"', '\\', '/':
			dst[n] = inner[i+1]
			n++
			i += 2
		case 'b':
			dst[n] = '\b'
			n++
			i += 2
		case 'f':
			dst[n] = '\f'
			n++
			i += 2
		case 'n':
			dst[n] = '\n'
			n++
			i += 2
		case 'r':
			dst[n] = '\r'
			n++
			i += 2
		case 't':
			dst[n] = '\t'
			n++
			i += 2
		case 'u':
			if i+6 > len(inner) {
				return n
			}
			v, err := strconv.ParseUint(jsonview.Of(inner[i+2:i+6]), 16, 16)
			if err != nil {
				return n
			}
			r := rune(v)
			var tmp [utf8.UTFMax]byte
			w := utf8.EncodeRune(tmp[:], r)
			if n+w > len(dst) {
				return n
			}
			copy(dst[n:], tmp[:w])
			n += w
			i += 6
		default:
			return n
		}
	}
	return n
}

func rawJSONStringHasHTTPURLScheme(raw []byte) bool {
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return hasHTTPImageURLScheme(gjsonOf(raw).String())
	}
	inner := raw[1 : len(raw)-1]
	probeLen := min(len(inner), 48)
	if bytes.IndexByte(inner[:probeLen], '\\') < 0 {
		return hasHTTPImageURLScheme(jsonview.Of(inner[:min(len(inner), 8)]))
	}
	var buf [16]byte
	n := decodeJSONStringPrefix(inner, buf[:])
	return hasHTTPImageURLScheme(jsonview.Of(buf[:n]))
}

func rawJSONStringExceedsQianfanURLLimit(raw []byte) bool {
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		u := gjsonOf(raw).String()
		return (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) && len(u) > 1024
	}
	inner := raw[1 : len(raw)-1]
	probeLen := min(len(inner), 48)
	if bytes.IndexByte(inner[:probeLen], '\\') < 0 {
		head := jsonview.Of(inner[:min(len(inner), 8)])
		if !strings.HasPrefix(head, "http://") && !strings.HasPrefix(head, "https://") {
			return false
		}
		if bytes.IndexByte(inner, '\\') < 0 {
			return len(inner) > 1024
		}
		return len(gjsonOf(raw).String()) > 1024
	}
	var buf [16]byte
	n := decodeJSONStringPrefix(inner, buf[:])
	head := jsonview.Of(buf[:n])
	if !strings.HasPrefix(head, "http://") && !strings.HasPrefix(head, "https://") {
		return false
	}
	return len(gjsonOf(raw).String()) > 1024
}

func fitsEndpointImageURLGJSON(msgs gjson.Result) bool {
	for _, m := range msgs.Array() {
		content := m.Get("content")
		if !content.IsArray() {
			continue
		}
		for _, p := range content.Array() {
			if p.Get("type").String() == "image_url" {
				if hasHTTPImageURLScheme(p.Get("image_url.url").String()) {
					return false
				}
			}
		}
	}
	return true
}

func fitsQianfanMessagesGJSON(msgsRes gjson.Result, model string) bool {
	msgs := msgsRes.Array()
	acceptsDeveloper := AcceptsDeveloperRole(qianfanChatEndpoint, model)
	if len(msgs) > 0 {
		for _, m := range msgs {
			if !acceptsDeveloper && m.Get("role").String() == "developer" {
				return false
			}
			for _, p := range m.Get("content").Array() {
				switch p.Get("type").String() {
				case "input_audio", "file":
					return false
				case "image_url":
					u := p.Get("image_url.url").String()
					if (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) && len(u) > 1024 {
						return false
					}
				}
			}
		}
		last := msgs[len(msgs)-1]
		if last.Get("role").String() == "user" {
			if txt := qianfanMessageText(last.Get("content")); strings.TrimSpace(txt) == "" && !qianfanHasNonTextPart(last.Get("content")) {
				return false
			}
		}
	}
	return true
}

func fitsNarrowerMessagesGJSON(msgsRes gjson.Result, l *chatEndpointLimits, model string, rejectsImageURL bool) bool {
	prevRole := ""
	seenNonSystem := false
	for _, m := range msgsRes.Array() {
		role := m.Get("role").String()
		if role == "developer" && !l.allowsDeveloperRole(model) {
			return false
		}
		if l.noMessageName && m.Get("name").Exists() {
			return false
		}
		if l.assistantReasoningField == "reasoning" && m.Get("reasoning_content").Exists() {
			return false
		}
		if l.strictAlternatingRoles {
			if role != "system" && role != "user" && role != "assistant" {
				return false
			}
			if role == "system" && seenNonSystem {
				return false
			}
			if role == "user" || role == "assistant" {
				if !seenNonSystem && role != "user" {
					return false
				}
				if seenNonSystem && role == prevRole {
					return false
				}
				seenNonSystem = true
				prevRole = role
			}
		}
		if content := m.Get("content"); content.IsArray() {
			for _, p := range content.Array() {
				switch p.Get("type").String() {
				case "input_audio":
					if l.noInputAudio || (l.wavInputAudioOnly && !strings.EqualFold(p.Get("input_audio.format").String(), "wav")) {
						return false
					}
				case "file":
					if l.noFilePart || l.perplexityFileURL || (l.xaiFileRefOnly && p.Get("file.file_data").Exists()) {
						return false
					}
				case "image_url":
					if rejectsImageURL && hasHTTPImageURLScheme(p.Get("image_url.url").String()) {
						return false
					}
				}
			}
		}
	}
	if l.strictAlternatingRoles && prevRole != "user" {
		return false
	}
	return true
}
