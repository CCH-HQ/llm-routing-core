// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const oaiSpecFile = "spec/.cache/vendor/openai/5ee00b466cb48a392c91773f62f1ca93392ec1bb26b52e0381af7fad0e4817a4/openapi.yaml"

const xaiSpecFile = "spec/.cache/vendor/xai/592b360ae23c430da1461f6cadcab06ccc85a577134893ff1f73c4c7879d116b/openapi.json"

const oaiFunctionCallingGuide = "https://developers.openai.com/api/docs/guides/function-calling"

const oaiStructuredOutputsGuide = "https://developers.openai.com/api/docs/guides/structured-outputs"

const oaiCookbookFunctionCalling = "https://developers.openai.com/cookbook/examples/how_to_call_functions_with_chat_models"

const xaiFunctionCallingGuide = "https://docs.x.ai/developers/tools/function-calling"

const xaiReasoningGuide = "https://docs.x.ai/developers/model-capabilities/text/reasoning"

const oaiNoLimit = 1 << 30

var oaiChatEndpoints = []string{OpenAIChat}

var oaiResponsesEndpoints = []string{OpenAIResponses}

var oaiBothEndpoints = []string{OpenAIChat, OpenAIResponses}

var xaiChatEndpoints = []string{XAIChat}

var xaiResponsesEndpoints = []string{XAIResponses}

var xaiBothEndpoints = []string{XAIChat, XAIResponses}

func oaiPtr(pointer string) string {
	return oaiSpecFile + "#" + pointer
}

func xaiPtr(pointer string) string {
	return xaiSpecFile + "#" + pointer
}

func oaiRule(id, source, quote string, endpoints []string, check func(Request) error, valid, invalid []Example) Rule {
	return Rule{ID: id, Source: source, Quote: quote, Endpoints: endpoints, Check: check, Valid: valid, Invalid: invalid}
}

func oaiBodies(bodies ...string) []Example {
	out := make([]Example, 0, len(bodies))
	for _, b := range bodies {
		out = append(out, Example{Body: b})
	}
	return out
}

func oaiRepeat(prefix, item, suffix string, n int) string {
	var b strings.Builder
	b.WriteString(prefix)
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(item)
	}
	b.WriteString(suffix)
	return b.String()
}

func oaiTable(rows ...string) map[string][]string {
	out := make(map[string][]string, len(rows))
	for _, row := range rows {
		key, values, _ := strings.Cut(row, ":")
		out[key] = strings.Fields(values)
	}
	return out
}

var oaiNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

var oaiTokenIDPattern = regexp.MustCompile(`^[0-9]+$`)

var oaiOSeriesModel = regexp.MustCompile(`^o[0-9]`)

var oaiTunnelID = regexp.MustCompile(`^tunnel_[a-z0-9]{32}$`)

var oaiToolChoiceModes = []string{"none", "auto", "required"}

var oaiAllowedToolsModes = []string{"auto", "required"}

var oaiFunctionCallModes = []string{"none", "auto"}

var oaiImageDetails = []string{"auto", "low", "high", "original"}

var oaiInputAudioFormats = []string{"wav", "mp3"}

var oaiAudioOutputFormats = []string{"wav", "aac", "mp3", "flac", "opus", "pcm16"}

var oaiContextSizes = []string{"low", "medium", "high"}

var oaiModerationModes = []string{"score", "block"}

var oaiItemStatuses = []string{"in_progress", "completed", "incomplete"}

var oaiMessagePhases = []string{"commentary", "final_answer"}

var oaiEnumItemTypes = []string{"message", "function_call", "function_call_output", "reasoning"}

func oaiAbsent(v gjson.Result) bool {
	return !v.Exists() || v.Type == gjson.Null
}

func oaiIsBool(v gjson.Result) bool {
	return v.Type == gjson.True || v.Type == gjson.False
}

func oaiIsInteger(v gjson.Result) bool {
	return v.Type == gjson.Number && v.Num == math.Trunc(v.Num)
}

func oaiEmptyArray(v gjson.Result) bool {
	return v.IsArray() && len(v.Array()) == 0
}

func oaiAll(checks ...func(Request) error) func(Request) error {
	return func(r Request) error {
		for _, check := range checks {
			if err := check(r); err != nil {
				return err
			}
		}
		return nil
	}
}

func oaiEach(v gjson.Result, path string, fn func(at string, item gjson.Result) error) error {
	arr := v.Get(path)
	if !arr.IsArray() {
		return nil
	}
	for i, item := range arr.Array() {
		if err := fn(fmt.Sprintf("%s[%d]", path, i), item); err != nil {
			return err
		}
	}
	return nil
}

func oaiRequire(at string, obj gjson.Result, fields ...string) error {
	if !obj.IsObject() {
		return fmt.Errorf("%s is not an object", at)
	}
	for _, f := range fields {
		if !obj.Get(f).Exists() {
			return fmt.Errorf("%s has no %s", at, f)
		}
	}
	return nil
}

func oaiEnumValue(at string, v gjson.Result, allowed []string) error {
	if oaiAbsent(v) {
		return nil
	}
	if v.Type != gjson.String || !slices.Contains(allowed, v.Str) {
		return fmt.Errorf("%s = %s is not one of %v", at, v.Raw, allowed)
	}
	return nil
}

func oaiNameErr(at string, v gjson.Result, limit int) error {
	if v.Type != gjson.String {
		return fmt.Errorf("%s is %s, want a string", at, v.Type)
	}
	if !oaiNamePattern.MatchString(v.Str) || len(v.Str) > limit {
		return fmt.Errorf("%s = %q must match %s with at most %d characters", at, v.Str, oaiNamePattern, limit)
	}
	return nil
}

func oaiTopLevelRequired(fields ...string) func(Request) error {
	return func(r Request) error {
		for _, f := range fields {
			if oaiAbsent(r.Body.Get(f)) {
				return fmt.Errorf("request has no %s", f)
			}
		}
		return nil
	}
}

func oaiAbsentFields(paths ...string) func(Request) error {
	return func(r Request) error {
		for _, p := range paths {
			if !oaiAbsent(r.Body.Get(p)) {
				return fmt.Errorf("%s is set, the endpoint rejects requests that set it", p)
			}
		}
		return nil
	}
}

func oaiNumberBetween(path string, lo, hi float64) func(Request) error {
	return func(r Request) error {
		v := r.Body.Get(path)
		if oaiAbsent(v) {
			return nil
		}
		if v.Type != gjson.Number {
			return fmt.Errorf("%s is %s, want a number", path, v.Type)
		}
		if v.Num < lo || v.Num > hi {
			return fmt.Errorf("%s = %s is outside [%g, %g]", path, v.Raw, lo, hi)
		}
		return nil
	}
}

func oaiNumberAbove(path string, lo, hi float64) func(Request) error {
	return func(r Request) error {
		v := r.Body.Get(path)
		if oaiAbsent(v) {
			return nil
		}
		if v.Type != gjson.Number {
			return fmt.Errorf("%s is %s, want a number", path, v.Type)
		}
		if v.Num <= lo || v.Num > hi {
			return fmt.Errorf("%s = %s is outside (%g, %g]", path, v.Raw, lo, hi)
		}
		return nil
	}
}

func oaiIntegerBetween(path string, lo, hi float64) func(Request) error {
	return func(r Request) error {
		v := r.Body.Get(path)
		if oaiAbsent(v) {
			return nil
		}
		if !oaiIsInteger(v) {
			return fmt.Errorf("%s = %s is not an integer", path, v.Raw)
		}
		if v.Num < lo || v.Num > hi {
			return fmt.Errorf("%s = %s is outside [%g, %g]", path, v.Raw, lo, hi)
		}
		return nil
	}
}

func oaiIntegerAtLeast(path string, lo float64) func(Request) error {
	return func(r Request) error {
		v := r.Body.Get(path)
		if oaiAbsent(v) {
			return nil
		}
		if !oaiIsInteger(v) || v.Num < lo {
			return fmt.Errorf("%s = %s is not an integer of at least %g", path, v.Raw, lo)
		}
		return nil
	}
}

func oaiIntegers(paths ...string) func(Request) error {
	return func(r Request) error {
		for _, p := range paths {
			if v := r.Body.Get(p); !oaiAbsent(v) && !oaiIsInteger(v) {
				return fmt.Errorf("%s = %s is not an integer", p, v.Raw)
			}
		}
		return nil
	}
}

func oaiInt32s(paths ...string) func(Request) error {
	return func(r Request) error {
		for _, p := range paths {
			v := r.Body.Get(p)
			if oaiAbsent(v) {
				continue
			}
			if !oaiIsInteger(v) || v.Num < math.MinInt32 || v.Num > math.MaxInt32 {
				return fmt.Errorf("%s = %s is not a 32-bit integer", p, v.Raw)
			}
		}
		return nil
	}
}

func oaiBooleans(paths ...string) func(Request) error {
	return func(r Request) error {
		for _, p := range paths {
			if v := r.Body.Get(p); !oaiAbsent(v) && !oaiIsBool(v) {
				return fmt.Errorf("%s = %s is not a boolean", p, v.Raw)
			}
		}
		return nil
	}
}

func oaiEnum(path string, allowed ...string) func(Request) error {
	return func(r Request) error {
		return oaiEnumValue(path, r.Body.Get(path), allowed)
	}
}

func oaiStringsIn(path string, allowed ...string) func(Request) error {
	return func(r Request) error {
		v := r.Body.Get(path)
		if oaiAbsent(v) {
			return nil
		}
		if !v.IsArray() {
			return fmt.Errorf("%s is not an array", path)
		}
		return oaiEach(r.Body, path, func(at string, item gjson.Result) error {
			if item.Type != gjson.String || !slices.Contains(allowed, item.Str) {
				return fmt.Errorf("%s = %s is not one of %v", at, item.Raw, allowed)
			}
			return nil
		})
	}
}

func oaiMaxRunes(path string, n int) func(Request) error {
	return func(r Request) error {
		v := r.Body.Get(path)
		if oaiAbsent(v) {
			return nil
		}
		if v.Type != gjson.String {
			return fmt.Errorf("%s is %s, want a string", path, v.Type)
		}
		if got := utf8.RuneCountInString(v.Str); got > n {
			return fmt.Errorf("%s has %d characters, more than %d", path, got, n)
		}
		return nil
	}
}

func oaiArrayLen(path string, lo, hi int) func(Request) error {
	return func(r Request) error {
		v := r.Body.Get(path)
		if oaiAbsent(v) {
			return nil
		}
		if !v.IsArray() {
			return fmt.Errorf("%s is not an array", path)
		}
		if n := len(v.Array()); n < lo || n > hi {
			return fmt.Errorf("%s has %d items, want %d to %d", path, n, lo, hi)
		}
		return nil
	}
}

func oaiStreamOptionsNeedStream(r Request) error {
	if oaiAbsent(r.Body.Get("stream_options")) || r.Body.Get("stream").Type == gjson.True {
		return nil
	}
	return errors.New("stream_options is set without stream: true")
}

func oaiParallelToolCallsNeedTools(r Request) error {
	if oaiAbsent(r.Body.Get("parallel_tool_calls")) {
		return nil
	}
	tools := r.Body.Get("tools")
	if tools.IsArray() && len(tools.Array()) > 0 {
		return nil
	}
	return errors.New("parallel_tool_calls is set without a non-empty tools array")
}

func oaiTopLogprobsNeedLogprobs(r Request) error {
	if oaiAbsent(r.Body.Get("top_logprobs")) || r.Body.Get("logprobs").Type == gjson.True {
		return nil
	}
	return errors.New("top_logprobs is set without logprobs: true")
}

func oaiStopSequences(allowString bool, minItems int) func(Request) error {
	return func(r Request) error {
		v := r.Body.Get("stop")
		if oaiAbsent(v) || (allowString && v.Type == gjson.String) {
			return nil
		}
		if !v.IsArray() {
			return fmt.Errorf("stop = %s is not an array of strings", v.Raw)
		}
		seqs := v.Array()
		if len(seqs) < minItems || len(seqs) > 4 {
			return fmt.Errorf("stop has %d sequences, want %d to 4", len(seqs), minItems)
		}
		for i, s := range seqs {
			if s.Type != gjson.String {
				return fmt.Errorf("stop[%d] is %s, want a string", i, s.Type)
			}
		}
		return nil
	}
}

func oaiMetadataLimits(r Request) error {
	md := r.Body.Get("metadata")
	if oaiAbsent(md) {
		return nil
	}
	if !md.IsObject() {
		return errors.New("metadata is not an object")
	}
	var err error
	pairs := 0
	md.ForEach(func(k, v gjson.Result) bool {
		pairs++
		switch {
		case utf8.RuneCountInString(k.Str) > 64:
			err = fmt.Errorf("metadata key %q is longer than 64 characters", k.Str)
		case v.Type != gjson.String:
			err = fmt.Errorf("metadata.%s is %s, want a string", k.Str, v.Type)
		case utf8.RuneCountInString(v.Str) > 512:
			err = fmt.Errorf("metadata.%s is longer than 512 characters", k.Str)
		}
		return err == nil
	})
	if err == nil && pairs > 16 {
		err = fmt.Errorf("metadata has %d pairs, more than 16", pairs)
	}
	return err
}

func oaiLogitBias(integerBias bool) func(Request) error {
	return func(r Request) error {
		lb := r.Body.Get("logit_bias")
		if oaiAbsent(lb) {
			return nil
		}
		if !lb.IsObject() {
			return errors.New("logit_bias is not an object")
		}
		var err error
		lb.ForEach(func(k, v gjson.Result) bool {
			switch {
			case !oaiTokenIDPattern.MatchString(k.Str):
				err = fmt.Errorf("logit_bias key %q is not a token ID", k.Str)
			case v.Type != gjson.Number:
				err = fmt.Errorf("logit_bias.%s is %s, want a number", k.Str, v.Type)
			case integerBias && (!oaiIsInteger(v) || v.Num < -100 || v.Num > 100):
				err = fmt.Errorf("logit_bias.%s = %s is not an integer from -100 to 100", k.Str, v.Raw)
			}
			return err == nil
		})
		return err
	}
}

func oaiModeration(r Request) error {
	m := r.Body.Get("moderation")
	if oaiAbsent(m) {
		return nil
	}
	if err := oaiRequire("moderation", m, "model"); err != nil {
		return err
	}
	for _, side := range []string{"input", "output"} {
		at := "moderation.policy." + side
		cfg := m.Get("policy." + side)
		if oaiAbsent(cfg) {
			continue
		}
		if err := oaiRequire(at, cfg, "mode"); err != nil {
			return err
		}
		if err := oaiEnumValue(at+".mode", cfg.Get("mode"), oaiModerationModes); err != nil {
			return err
		}
	}
	return nil
}

func oaiSchemaIsObject(s gjson.Result) bool {
	t := s.Get("type")
	if !t.IsArray() {
		return t.Str == "object"
	}
	for _, v := range t.Array() {
		if v.Str == "object" {
			return true
		}
	}
	return false
}

func oaiStrictSchemaErr(at string, schema gjson.Result, rootObject bool) error {
	if !schema.IsObject() {
		return fmt.Errorf("%s is not a JSON Schema object", at)
	}
	if rootObject && (schema.Get("anyOf").Exists() || !oaiSchemaIsObject(schema)) {
		return fmt.Errorf("%s: the root of a strict schema must be an object and must not use anyOf", at)
	}
	return oaiStrictNode(at, schema, 0)
}

func oaiStrictNode(at string, s gjson.Result, depth int) error {
	if !s.IsObject() || depth > 32 {
		return nil
	}
	if oaiSchemaIsObject(s) {
		if s.Get("additionalProperties").Type != gjson.False {
			return fmt.Errorf("%s: additionalProperties must be false in strict mode", at)
		}
		required := map[string]bool{}
		for _, name := range s.Get("required").Array() {
			required[name.Str] = true
		}
		missing := ""
		s.Get("properties").ForEach(func(k, _ gjson.Result) bool {
			if !required[k.Str] {
				missing = k.Str
			}
			return missing == ""
		})
		if missing != "" {
			return fmt.Errorf("%s: property %q is not listed in required, strict mode requires every field", at, missing)
		}
	}
	var err error
	s.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "properties", "$defs", "definitions":
			v.ForEach(func(name, sub gjson.Result) bool {
				err = oaiStrictNode(at+"."+name.Str, sub, depth+1)
				return err == nil
			})
		case "items":
			err = oaiStrictNode(at+".items", v, depth+1)
		case "anyOf":
			v.ForEach(func(_, sub gjson.Result) bool {
				err = oaiStrictNode(at+".anyOf", sub, depth+1)
				return err == nil
			})
		}
		return err == nil
	})
	return err
}

// ---- Chat Completions ----

func oaiChatRoles(allowed ...string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
			if !m.IsObject() {
				return fmt.Errorf("%s is not an object", at)
			}
			role := m.Get("role")
			if role.Type != gjson.String || !slices.Contains(allowed, role.Str) {
				return fmt.Errorf("%s.role = %s is not one of %v", at, role.Raw, allowed)
			}
			return nil
		})
	}
}

func oaiChatContentRequired(roles ...string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
			role := m.Get("role").Str
			if !slices.Contains(roles, role) {
				return nil
			}
			if c := m.Get("content"); c.Type != gjson.String && !c.IsArray() {
				return fmt.Errorf("%s (%s) has no string or array content", at, role)
			}
			return nil
		})
	}
}

func oaiChatMessageFields(role string, fields ...string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
			if m.Get("role").Str != role {
				return nil
			}
			return oaiRequire(at, m, fields...)
		})
	}
}

func oaiChatAssistantContent(r Request) error {
	return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
		if m.Get("role").Str != "assistant" {
			return nil
		}
		c := m.Get("content")
		if c.Type == gjson.String || c.IsArray() {
			return nil
		}
		if !oaiAbsent(c) {
			return fmt.Errorf("%s.content is %s, want a string, an array or null", at, c.Type)
		}
		if calls := m.Get("tool_calls"); !oaiAbsent(calls) && !oaiEmptyArray(calls) {
			return nil
		}
		if !oaiAbsent(m.Get("function_call")) {
			return nil
		}
		return fmt.Errorf("%s is an assistant message without content, tool_calls or function_call", at)
	})
}

func oaiChatContentMinItems(r Request) error {
	return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
		if oaiEmptyArray(m.Get("content")) {
			return fmt.Errorf("%s.content is an empty array", at)
		}
		return nil
	})
}

func oaiChatPartsByRole(types map[string][]string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
			allowed, ok := types[m.Get("role").Str]
			if !ok {
				return nil
			}
			return oaiEach(m, "content", func(part string, p gjson.Result) error {
				if t := p.Get("type"); t.Type != gjson.String || !slices.Contains(allowed, t.Str) {
					return fmt.Errorf("%s.%s.type = %s is not one of %v", at, part, t.Raw, allowed)
				}
				return nil
			})
		})
	}
}

func oaiChatPartFields(required map[string][]string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
			return oaiEach(m, "content", func(part string, p gjson.Result) error {
				typ := p.Get("type").Str
				for _, f := range required[typ] {
					if oaiAbsent(p.Get(f)) {
						return fmt.Errorf("%s.%s (%s) has no %s", at, part, typ, f)
					}
				}
				return nil
			})
		})
	}
}

func oaiChatPartEnums(r Request) error {
	return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
		return oaiEach(m, "content", func(part string, p gjson.Result) error {
			where := at + "." + part
			if err := oaiEnumValue(where+".image_url.detail", p.Get("image_url.detail"), oaiImageDetails); err != nil {
				return err
			}
			return oaiEnumValue(where+".input_audio.format", p.Get("input_audio.format"), oaiInputAudioFormats)
		})
	})
}

func oaiChatAssistantRefusalAlone(r Request) error {
	return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
		parts := m.Get("content")
		if m.Get("role").Str != "assistant" || !parts.IsArray() {
			return nil
		}
		refusals := 0
		for _, p := range parts.Array() {
			if p.Get("type").Str == "refusal" {
				refusals++
			}
		}
		if refusals > 0 && len(parts.Array()) != 1 {
			return fmt.Errorf("%s.content has a refusal part next to %d other parts", at, len(parts.Array())-1)
		}
		return nil
	})
}

func oaiChatToolCallFields(r Request) error {
	return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
		return oaiEach(m, "tool_calls", func(call string, tc gjson.Result) error {
			where := at + "." + call
			switch tc.Get("type").Str {
			case "function":
				if err := oaiRequire(where, tc, "id", "function"); err != nil {
					return err
				}
				return oaiRequire(where+".function", tc.Get("function"), "name", "arguments")
			case "custom":
				if err := oaiRequire(where, tc, "id", "custom"); err != nil {
					return err
				}
				return oaiRequire(where+".custom", tc.Get("custom"), "name", "input")
			}
			return fmt.Errorf("%s.type = %s is not function or custom", where, tc.Get("type").Raw)
		})
	})
}

func xaiChatToolCallFields(r Request) error {
	return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
		return oaiEach(m, "tool_calls", func(call string, tc gjson.Result) error {
			where := at + "." + call
			if err := oaiRequire(where, tc, "id", "function"); err != nil {
				return err
			}
			return oaiRequire(where+".function", tc.Get("function"), "name", "arguments")
		})
	})
}

func oaiChatArgumentsString(r Request) error {
	return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
		return oaiEach(m, "tool_calls", func(call string, tc gjson.Result) error {
			if a := tc.Get("function.arguments"); a.Exists() && a.Type != gjson.String {
				return fmt.Errorf("%s.%s.function.arguments is %s, want a string", at, call, a.Type)
			}
			return nil
		})
	})
}

func oaiChatToolMessagesAnswerCalls(r Request) error {
	called := map[string]bool{}
	return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
		switch m.Get("role").Str {
		case "assistant":
			for _, tc := range m.Get("tool_calls").Array() {
				called[tc.Get("id").Str] = true
			}
		case "tool":
			if id := m.Get("tool_call_id"); id.Type == gjson.String && !called[id.Str] {
				return fmt.Errorf("%s answers tool_call_id %q, which no earlier assistant message called", at, id.Str)
			}
		}
		return nil
	})
}

func oaiChatToolCallsAnswered(r Request) error {
	msgs := r.Body.Get("messages").Array()
	for i, m := range msgs {
		if m.Get("role").Str != "assistant" {
			continue
		}
		for _, tc := range m.Get("tool_calls").Array() {
			id := tc.Get("id").Str
			answered := false
			for _, later := range msgs[i+1:] {
				if later.Get("role").Str == "tool" && later.Get("tool_call_id").Str == id {
					answered = true
					break
				}
			}
			if !answered {
				return fmt.Errorf("messages[%d] calls %q, which no later tool message answers", i, id)
			}
		}
	}
	return nil
}

func oaiChatToolFields(r Request) error {
	return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		switch t.Get("type").Str {
		case "function":
			return oaiRequire(at+".function", t.Get("function"), "name")
		case "custom":
			return oaiRequire(at+".custom", t.Get("custom"), "name")
		}
		return fmt.Errorf("%s.type = %s is not function or custom", at, t.Get("type").Raw)
	})
}

func xaiChatToolFields(r Request) error {
	return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		if typ := t.Get("type"); typ.Str != "function" {
			return fmt.Errorf("%s.type = %s, xAI Chat Completions accepts function tools only", at, typ.Raw)
		}
		return oaiRequire(at+".function", t.Get("function"), "name", "parameters")
	})
}

func oaiChatFunctionNames(r Request) error {
	err := oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		if name := t.Get("function.name"); name.Exists() {
			return oaiNameErr(at+".function.name", name, 64)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return oaiEach(r.Body, "functions", func(at string, f gjson.Result) error {
		if name := f.Get("name"); name.Exists() {
			return oaiNameErr(at+".name", name, 64)
		}
		return nil
	})
}

func oaiChatLegacyFunctions(r Request) error {
	if err := oaiArrayLen("functions", 1, 128)(r); err != nil {
		return err
	}
	return oaiEach(r.Body, "functions", func(at string, f gjson.Result) error {
		return oaiRequire(at, f, "name")
	})
}

func oaiChatLegacyFunctionCall(r Request) error {
	fc := r.Body.Get("function_call")
	if oaiAbsent(fc) {
		return nil
	}
	if fc.Type == gjson.String {
		return oaiEnumValue("function_call", fc, oaiFunctionCallModes)
	}
	return oaiRequire("function_call", fc, "name")
}

func oaiChatToolChoice(r Request) error {
	tc := r.Body.Get("tool_choice")
	if oaiAbsent(tc) {
		return nil
	}
	if tc.Type == gjson.String {
		return oaiEnumValue("tool_choice", tc, oaiToolChoiceModes)
	}
	switch tc.Get("type").Str {
	case "function":
		return oaiRequire("tool_choice.function", tc.Get("function"), "name")
	case "custom":
		return oaiRequire("tool_choice.custom", tc.Get("custom"), "name")
	case "allowed_tools":
		if err := oaiRequire("tool_choice.allowed_tools", tc.Get("allowed_tools"), "mode", "tools"); err != nil {
			return err
		}
		return oaiEnumValue("tool_choice.allowed_tools.mode", tc.Get("allowed_tools.mode"), oaiAllowedToolsModes)
	}
	return fmt.Errorf("tool_choice = %s is not a documented tool choice", tc.Raw)
}

func xaiChatToolChoice(r Request) error {
	tc := r.Body.Get("tool_choice")
	if oaiAbsent(tc) {
		return nil
	}
	if tc.Type == gjson.String {
		return oaiEnumValue("tool_choice", tc, oaiToolChoiceModes)
	}
	if tc.Get("type").Str != "function" {
		return fmt.Errorf("tool_choice = %s is not an object with type function", tc.Raw)
	}
	if fn := tc.Get("function"); !oaiAbsent(fn) {
		return oaiRequire("tool_choice.function", fn, "name")
	}
	return nil
}

func oaiChatResponseFormat(needName bool) func(Request) error {
	return func(r Request) error {
		rf := r.Body.Get("response_format")
		if oaiAbsent(rf) {
			return nil
		}
		switch rf.Get("type").Str {
		case "text", "json_object":
			return nil
		case "json_schema":
			if !needName {
				return oaiRequire("response_format", rf, "json_schema")
			}
			return oaiRequire("response_format.json_schema", rf.Get("json_schema"), "name")
		}
		return fmt.Errorf("response_format.type = %s is not text, json_schema or json_object", rf.Get("type").Raw)
	}
}

func oaiChatResponseFormatName(r Request) error {
	name := r.Body.Get("response_format.json_schema.name")
	if !name.Exists() {
		return nil
	}
	return oaiNameErr("response_format.json_schema.name", name, 64)
}

func oaiChatStrictResponseSchema(r Request) error {
	js := r.Body.Get("response_format.json_schema")
	if js.Get("strict").Type != gjson.True || !js.Get("schema").Exists() {
		return nil
	}
	return oaiStrictSchemaErr("response_format.json_schema.schema", js.Get("schema"), true)
}

func oaiChatStrictToolParameters(r Request) error {
	return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		fn := t.Get("function")
		if fn.Get("strict").Type != gjson.True || oaiAbsent(fn.Get("parameters")) {
			return nil
		}
		return oaiStrictSchemaErr(at+".function.parameters", fn.Get("parameters"), false)
	})
}

func oaiChatAudioOutput(r Request) error {
	wantsAudio := false
	for _, m := range r.Body.Get("modalities").Array() {
		if m.Str == "audio" {
			wantsAudio = true
		}
	}
	audio := r.Body.Get("audio")
	if oaiAbsent(audio) {
		if wantsAudio {
			return errors.New("modalities requests audio output but audio is not set")
		}
		return nil
	}
	if err := oaiRequire("audio", audio, "voice", "format"); err != nil {
		return err
	}
	return oaiEnumValue("audio.format", audio.Get("format"), oaiAudioOutputFormats)
}

func oaiChatMaxTokensOSeries(r Request) error {
	model := r.Body.Get("model").Str
	if oaiAbsent(r.Body.Get("max_tokens")) || !oaiOSeriesModel.MatchString(model) {
		return nil
	}
	return fmt.Errorf("max_tokens is set for the o-series model %s, which takes max_completion_tokens", model)
}

func oaiChatWebSearchOptions(r Request) error {
	loc := r.Body.Get("web_search_options.user_location")
	if !oaiAbsent(loc) {
		if err := oaiRequire("web_search_options.user_location", loc, "type", "approximate"); err != nil {
			return err
		}
		if loc.Get("type").Str != "approximate" {
			return fmt.Errorf("web_search_options.user_location.type = %s, want approximate", loc.Get("type").Raw)
		}
	}
	return oaiEnumValue("web_search_options.search_context_size", r.Body.Get("web_search_options.search_context_size"), oaiContextSizes)
}

func oaiChatPrediction(r Request) error {
	p := r.Body.Get("prediction")
	if oaiAbsent(p) {
		return nil
	}
	if err := oaiRequire("prediction", p, "type", "content"); err != nil {
		return err
	}
	if p.Get("type").Str != "content" {
		return fmt.Errorf("prediction.type = %s, want content", p.Get("type").Raw)
	}
	if c := p.Get("content"); c.Type != gjson.String && (!c.IsArray() || oaiEmptyArray(c)) {
		return errors.New("prediction.content is not a string or a non-empty array of text parts")
	}
	return nil
}

func xaiChatImageURLSource(r Request) error {
	return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
		return oaiEach(m, "content", func(part string, p gjson.Result) error {
			img := p.Get("image_url")
			if !img.IsObject() {
				return nil
			}
			hasURL := !oaiAbsent(img.Get("url")) || !oaiAbsent(img.Get("image_url"))
			if hasURL == !oaiAbsent(img.Get("file_id")) {
				return fmt.Errorf("%s.%s.image_url needs exactly one of url and file_id", at, part)
			}
			return nil
		})
	})
}

func xaiStreamOptionsUsage(r Request) error {
	so := r.Body.Get("stream_options")
	if oaiAbsent(so) || oaiIsBool(so.Get("include_usage")) {
		return nil
	}
	return errors.New("stream_options has no boolean include_usage")
}

var xaiGuidelineCategories = []string{"nsfw", "violence", "profanity", "cyber"}

func xaiGuidelines(r Request) error {
	seen := map[string]bool{}
	err := oaiEach(r.Body, "guidelines", func(at string, g gjson.Result) error {
		if err := oaiRequire(at, g, "type", "category", "behavior"); err != nil {
			return err
		}
		category, behavior := g.Get("category").Str, g.Get("behavior").Str
		switch {
		case g.Get("type").Str != "policy":
			return fmt.Errorf("%s.type = %s, want policy", at, g.Get("type").Raw)
		case !slices.Contains(xaiGuidelineCategories, category):
			return fmt.Errorf("%s.category = %q is not one of %v", at, category, xaiGuidelineCategories)
		case seen[category]:
			return fmt.Errorf("%s repeats the category %q", at, category)
		case category == "cyber" && behavior != "allow":
			return fmt.Errorf("%s.behavior = %q must be allow for the category cyber", at, behavior)
		case category != "cyber" && behavior != "decline":
			return fmt.Errorf("%s.behavior = %q is not supported for the category %q", at, behavior, category)
		}
		seen[category] = true
		return nil
	})
	if err != nil {
		return err
	}
	if !oaiAbsent(r.Body.Get("guidelines")) && !oaiAbsent(r.Body.Get("stop")) {
		return errors.New("guidelines cannot be applied together with stop")
	}
	return nil
}

var xaiReasoningModels = []string{"grok-4.7", "grok-4.6", "grok-4.5"}

func xaiReasoningModelSampling(r Request) error {
	model := r.Body.Get("model").Str
	if !slices.Contains(xaiReasoningModels, model) {
		return nil
	}
	for _, f := range []string{"presence_penalty", "frequency_penalty", "stop"} {
		if !oaiAbsent(r.Body.Get(f)) {
			return fmt.Errorf("%s is set for the reasoning model %s", f, model)
		}
	}
	return nil
}

func xaiSchemaRootIsObject(s gjson.Result) bool {
	if oaiSchemaIsObject(s) {
		return true
	}
	for _, key := range []string{"anyOf", "oneOf"} {
		branches := s.Get(key).Array()
		objects := 0
		for _, b := range branches {
			if oaiSchemaIsObject(b) {
				objects++
			}
		}
		if len(branches) > 0 && objects == len(branches) {
			return true
		}
	}
	return false
}

func xaiParametersRoot(parametersPath string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
			p := t.Get(parametersPath)
			if t.Get("type").Str != "function" || oaiAbsent(p) {
				return nil
			}
			if !xaiSchemaRootIsObject(p) {
				return fmt.Errorf("%s.%s: the root of a parameters schema must be an object", at, parametersPath)
			}
			return nil
		})
	}
}

// ---- Responses ----

func oaiItemType(it gjson.Result) string {
	if t := it.Get("type"); t.Type == gjson.String {
		return t.Str
	}
	if it.Get("role").Exists() {
		return "message"
	}
	if it.Get("id").Exists() {
		return "item_reference"
	}
	return ""
}

func oaiResponsesHasServerState(r Request) bool {
	if !oaiAbsent(r.Body.Get("previous_response_id")) || !oaiAbsent(r.Body.Get("conversation")) {
		return true
	}
	for _, it := range r.Body.Get("input").Array() {
		if oaiItemType(it) == "item_reference" {
			return true
		}
	}
	return false
}

func oaiResponsesItemTypes(allowed []string) func(Request) error {
	return func(r Request) error {
		in := r.Body.Get("input")
		if oaiAbsent(in) || in.Type == gjson.String {
			return nil
		}
		if !in.IsArray() {
			return errors.New("input is not a string or an array of items")
		}
		return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
			if !it.IsObject() {
				return fmt.Errorf("%s is not an object", at)
			}
			if typ := oaiItemType(it); !slices.Contains(allowed, typ) {
				return fmt.Errorf("%s has type %q, which is not an input item type", at, typ)
			}
			return nil
		})
	}
}

func oaiResponsesItemFields(required map[string][]string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
			typ := oaiItemType(it)
			for _, f := range required[typ] {
				if !it.Get(f).Exists() {
					return fmt.Errorf("%s (%s) has no %s", at, typ, f)
				}
			}
			return nil
		})
	}
}

func oaiResponsesMessageRoles(allowed ...string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
			if oaiItemType(it) != "message" {
				return nil
			}
			return oaiEnumValue(at+".role", it.Get("role"), allowed)
		})
	}
}

func oaiResponsesMessageContent(inputParts, assistantParts []string, required map[string][]string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
			c := it.Get("content")
			if oaiItemType(it) != "message" || !c.Exists() || c.Type == gjson.String {
				return nil
			}
			if !c.IsArray() {
				return fmt.Errorf("%s.content is not a string or an array of content parts", at)
			}
			allowed := inputParts
			if it.Get("role").Str == "assistant" {
				allowed = assistantParts
			}
			return oaiEach(it, "content", func(part string, p gjson.Result) error {
				typ := p.Get("type").Str
				if !slices.Contains(allowed, typ) {
					return fmt.Errorf("%s.%s.type = %q is not one of %v", at, part, typ, allowed)
				}
				for _, f := range required[typ] {
					if !p.Get(f).Exists() {
						return fmt.Errorf("%s.%s (%s) has no %s", at, part, typ, f)
					}
				}
				return nil
			})
		})
	}
}

func oaiResponsesItemEnums(r Request) error {
	return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
		if !slices.Contains(oaiEnumItemTypes, oaiItemType(it)) {
			return nil
		}
		if err := oaiEnumValue(at+".status", it.Get("status"), oaiItemStatuses); err != nil {
			return err
		}
		if err := oaiEnumValue(at+".phase", it.Get("phase"), oaiMessagePhases); err != nil {
			return err
		}
		return oaiEach(it, "content", func(part string, p gjson.Result) error {
			if p.Get("type").Str != "input_image" {
				return nil
			}
			return oaiEnumValue(at+"."+part+".detail", p.Get("detail"), oaiImageDetails)
		})
	})
}

func oaiResponsesArgumentsString(r Request) error {
	return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
		if a := it.Get("arguments"); oaiItemType(it) == "function_call" && a.Exists() && a.Type != gjson.String {
			return fmt.Errorf("%s.arguments is %s, want a string", at, a.Type)
		}
		return nil
	})
}

func oaiResponsesCallIDLength(types ...string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
			id := it.Get("call_id")
			if id.Type != gjson.String || !slices.Contains(types, oaiItemType(it)) {
				return nil
			}
			if n := utf8.RuneCountInString(id.Str); n < 1 || n > 64 {
				return fmt.Errorf("%s.call_id has %d characters, want 1 to 64", at, n)
			}
			return nil
		})
	}
}

func oaiResponsesOutputsMatchCalls(r Request) error {
	if oaiResponsesHasServerState(r) {
		return nil
	}
	calls := map[string]bool{}
	return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
		id := it.Get("call_id")
		switch typ := oaiItemType(it); typ {
		case "function_call", "custom_tool_call":
			calls[typ+"_output:"+id.Str] = true
		case "function_call_output", "custom_tool_call_output":
			if id.Type == gjson.String && !calls[typ+":"+id.Str] {
				return fmt.Errorf("%s (%s) has call_id %q, which no earlier call item carries", at, typ, id.Str)
			}
		}
		return nil
	})
}

func oaiResponsesCallsAnswered(r Request) error {
	if oaiResponsesHasServerState(r) {
		return nil
	}
	items := r.Body.Get("input").Array()
	for i, it := range items {
		if oaiItemType(it) != "function_call" {
			continue
		}
		id := it.Get("call_id").Str
		answered := false
		for _, later := range items[i+1:] {
			if oaiItemType(later) == "function_call_output" && later.Get("call_id").Str == id {
				answered = true
				break
			}
		}
		if !answered {
			return fmt.Errorf("input[%d] calls %q, which no later function_call_output answers", i, id)
		}
	}
	return nil
}

func oaiResponsesFunctionOutput(maxLen int, parts ...string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
			out := it.Get("output")
			if oaiItemType(it) != "function_call_output" || !out.Exists() {
				return nil
			}
			if out.Type == gjson.String {
				if maxLen > 0 && len(out.Str) > maxLen {
					return fmt.Errorf("%s.output has %d bytes, more than %d", at, len(out.Str), maxLen)
				}
				return nil
			}
			if !out.IsArray() {
				return fmt.Errorf("%s.output is not a string or an array of content parts", at)
			}
			return oaiEach(it, "output", func(part string, p gjson.Result) error {
				if typ := p.Get("type").Str; !slices.Contains(parts, typ) {
					return fmt.Errorf("%s.%s.type = %q is not one of %v", at, part, typ, parts)
				}
				return nil
			})
		})
	}
}

func oaiResponsesFunctionOutputNames(r Request) error {
	return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
		if oaiItemType(it) != "function_call_output" {
			return nil
		}
		if name := it.Get("name"); name.Type == gjson.String {
			if n := utf8.RuneCountInString(name.Str); n < 1 || n > 128 {
				return fmt.Errorf("%s.name has %d characters, want 1 to 128", at, n)
			}
		}
		if ns := it.Get("namespace"); ns.Type == gjson.String {
			return oaiNameErr(at+".namespace", ns, 64)
		}
		return nil
	})
}

func oaiTypedParts(at string, item gjson.Result, field, want string) error {
	if v := item.Get(field); v.Exists() && !v.IsArray() {
		return fmt.Errorf("%s.%s is not an array", at, field)
	}
	return oaiEach(item, field, func(part string, p gjson.Result) error {
		if p.Get("type").Str != want || p.Get("text").Type != gjson.String {
			return fmt.Errorf("%s.%s is not a %s part with text", at, part, want)
		}
		return nil
	})
}

func oaiResponsesReasoningParts(r Request) error {
	return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
		if oaiItemType(it) != "reasoning" {
			return nil
		}
		if err := oaiTypedParts(at, it, "summary", "summary_text"); err != nil {
			return err
		}
		return oaiTypedParts(at, it, "content", "reasoning_text")
	})
}

func oaiResponsesCompactionTriggerLast(r Request) error {
	items := r.Body.Get("input").Array()
	for i, it := range items {
		if oaiItemType(it) == "compaction_trigger" && i != len(items)-1 {
			return fmt.Errorf("input[%d] is a compaction_trigger but not the final input item", i)
		}
	}
	return nil
}

func oaiResponsesToolTypes(allowed []string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
			if typ := t.Get("type"); !t.IsObject() || typ.Type != gjson.String || !slices.Contains(allowed, typ.Str) {
				return fmt.Errorf("%s.type = %s is not a documented tool type", at, typ.Raw)
			}
			return nil
		})
	}
}

func oaiResponsesToolFields(required map[string][]string) func(Request) error {
	return func(r Request) error {
		return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
			typ := t.Get("type").Str
			for _, f := range required[typ] {
				if !t.Get(f).Exists() {
					return fmt.Errorf("%s (%s) has no %s", at, typ, f)
				}
			}
			return nil
		})
	}
}

func oaiResponsesMCPServer(r Request) error {
	return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		if t.Get("type").Str != "mcp" {
			return nil
		}
		if id := t.Get("tunnel_id"); id.Exists() && !oaiTunnelID.MatchString(id.Str) {
			return fmt.Errorf("%s.tunnel_id = %q does not match %s", at, id.Str, oaiTunnelID)
		}
		if oaiAbsent(t.Get("server_url")) && oaiAbsent(t.Get("connector_id")) && oaiAbsent(t.Get("tunnel_id")) {
			return fmt.Errorf("%s has none of server_url, connector_id and tunnel_id", at)
		}
		return nil
	})
}

func oaiResponsesNamespaceTools(r Request) error {
	return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		if t.Get("type").Str != "namespace" {
			return nil
		}
		if t.Get("name").Str == "" {
			return fmt.Errorf("%s.name is empty", at)
		}
		if oaiEmptyArray(t.Get("tools")) {
			return fmt.Errorf("%s.tools is empty", at)
		}
		return oaiEach(t, "tools", func(inner string, f gjson.Result) error {
			if f.Get("type").Str != "function" {
				return nil
			}
			return oaiNameErr(at+"."+inner+".name", f.Get("name"), 128)
		})
	})
}

var oaiResponsesHostedChoices = []string{
	"file_search", "web_search_preview", "computer", "computer_use_preview", "computer_use", "web_search_preview_2025_03_11",
	"image_generation", "code_interpreter", "programmatic_tool_calling", "apply_patch", "shell",
}

func oaiResponsesToolChoice(r Request) error {
	tc := r.Body.Get("tool_choice")
	if oaiAbsent(tc) {
		return nil
	}
	if tc.Type == gjson.String {
		return oaiEnumValue("tool_choice", tc, oaiToolChoiceModes)
	}
	switch typ := tc.Get("type").Str; typ {
	case "function", "custom":
		return oaiRequire("tool_choice", tc, "name")
	case "mcp":
		return oaiRequire("tool_choice", tc, "server_label")
	case "allowed_tools":
		if err := oaiRequire("tool_choice", tc, "mode", "tools"); err != nil {
			return err
		}
		return oaiEnumValue("tool_choice.mode", tc.Get("mode"), oaiAllowedToolsModes)
	default:
		if slices.Contains(oaiResponsesHostedChoices, typ) {
			return nil
		}
	}
	return fmt.Errorf("tool_choice = %s is not a documented tool choice", tc.Raw)
}

func xaiResponsesToolChoice(r Request) error {
	tc := r.Body.Get("tool_choice")
	if oaiAbsent(tc) {
		return nil
	}
	if tc.Type == gjson.String {
		return oaiEnumValue("tool_choice", tc, oaiToolChoiceModes)
	}
	if tc.Get("type").Str != "function" {
		return fmt.Errorf("tool_choice = %s is not an object with type function", tc.Raw)
	}
	return oaiRequire("tool_choice", tc, "name")
}

func oaiResponsesTextFormat(fields ...string) func(Request) error {
	return func(r Request) error {
		f := r.Body.Get("text.format")
		if oaiAbsent(f) {
			return nil
		}
		switch f.Get("type").Str {
		case "text", "json_object":
			return nil
		case "json_schema":
			return oaiRequire("text.format", f, fields...)
		}
		return fmt.Errorf("text.format.type = %s is not text, json_schema or json_object", f.Get("type").Raw)
	}
}

func oaiResponsesTextFormatName(r Request) error {
	name := r.Body.Get("text.format.name")
	if !name.Exists() {
		return nil
	}
	return oaiNameErr("text.format.name", name, 64)
}

func oaiResponsesStrictTextSchema(r Request) error {
	f := r.Body.Get("text.format")
	if f.Get("strict").Type != gjson.True || !f.Get("schema").Exists() {
		return nil
	}
	return oaiStrictSchemaErr("text.format.schema", f.Get("schema"), true)
}

func oaiResponsesStrictToolParameters(r Request) error {
	return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		if t.Get("type").Str != "function" || t.Get("strict").Type != gjson.True || oaiAbsent(t.Get("parameters")) {
			return nil
		}
		return oaiStrictSchemaErr(at+".parameters", t.Get("parameters"), false)
	})
}

func oaiResponsesStateExclusive(r Request) error {
	if oaiAbsent(r.Body.Get("previous_response_id")) || oaiAbsent(r.Body.Get("conversation")) {
		return nil
	}
	return errors.New("previous_response_id and conversation are both set")
}

func oaiResponsesConversation(r Request) error {
	c := r.Body.Get("conversation")
	if oaiAbsent(c) || c.Type == gjson.String {
		return nil
	}
	return oaiRequire("conversation", c, "id")
}

func oaiResponsesContextManagement(r Request) error {
	cm := r.Body.Get("context_management")
	if oaiAbsent(cm) {
		return nil
	}
	if !cm.IsArray() || oaiEmptyArray(cm) {
		return errors.New("context_management is not a non-empty array")
	}
	return oaiEach(r.Body, "context_management", func(at string, entry gjson.Result) error {
		if !entry.Get("type").Exists() {
			return fmt.Errorf("%s has no type", at)
		}
		if th := entry.Get("compact_threshold"); !oaiAbsent(th) && (!oaiIsInteger(th) || th.Num < 1000) {
			return fmt.Errorf("%s.compact_threshold = %s is not an integer of at least 1000", at, th.Raw)
		}
		return nil
	})
}

func oaiResponsesPrompt(r Request) error {
	p := r.Body.Get("prompt")
	if oaiAbsent(p) {
		return nil
	}
	return oaiRequire("prompt", p, "id")
}

func xaiResponsesInputFileSource(r Request) error {
	return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
		return oaiEach(it, "content", func(part string, p gjson.Result) error {
			if p.Get("type").Str != "input_file" {
				return nil
			}
			sources := 0
			for _, f := range []string{"file_id", "file_data", "file_url"} {
				if !oaiAbsent(p.Get(f)) {
					sources++
				}
			}
			if sources != 1 {
				return fmt.Errorf("%s.%s sets %d of file_id, file_data and file_url, want exactly one", at, part, sources)
			}
			if !oaiAbsent(p.Get("file_data")) && oaiAbsent(p.Get("filename")) {
				return fmt.Errorf("%s.%s has file_data without filename", at, part)
			}
			return nil
		})
	})
}

var xaiCompatOnlyToolFields = oaiTable(
	"web_search: external_web_access search_context_size user_location",
	"file_search: filters ranking_options",
	"code_interpreter: container",
)

func xaiResponsesCompatOnlyToolFields(r Request) error {
	return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		for _, f := range xaiCompatOnlyToolFields[t.Get("type").Str] {
			if !oaiAbsent(t.Get(f)) {
				return fmt.Errorf("%s.%s is set, xAI rejects requests that set it", at, f)
			}
		}
		return nil
	})
}

func xaiExclusiveLists(at string, obj gjson.Result, allow, exclude string, limit int) error {
	a, e := obj.Get(allow), obj.Get(exclude)
	if n := len(a.Array()); n > limit {
		return fmt.Errorf("%s.%s has %d items, more than %d", at, allow, n, limit)
	}
	if n := len(e.Array()); n > limit {
		return fmt.Errorf("%s.%s has %d items, more than %d", at, exclude, n, limit)
	}
	if !oaiAbsent(a) && !oaiAbsent(e) {
		return fmt.Errorf("%s sets both %s and %s", at, allow, exclude)
	}
	return nil
}

func xaiResponsesSearchToolLimits(r Request) error {
	return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		switch t.Get("type").Str {
		case "web_search":
			if err := xaiExclusiveLists(at, t, "allowed_domains", "excluded_domains", 5); err != nil {
				return err
			}
			return xaiExclusiveLists(at+".filters", t.Get("filters"), "allowed_domains", "excluded_domains", 5)
		case "x_search":
			return xaiExclusiveLists(at, t, "allowed_x_handles", "excluded_x_handles", 20)
		case "file_search":
			if n := len(t.Get("vector_store_ids").Array()); n > 10 {
				return fmt.Errorf("%s.vector_store_ids has %d items, more than 10", at, n)
			}
			if m := t.Get("max_num_results"); !oaiAbsent(m) && (!oaiIsInteger(m) || m.Num < 1) {
				return fmt.Errorf("%s.max_num_results = %s is not an integer of at least 1", at, m.Raw)
			}
		case "tool_search":
			if e := t.Get("execution"); !oaiAbsent(e) && e.Str != "server" {
				return fmt.Errorf("%s.execution = %s, only server is supported", at, e.Raw)
			}
		}
		return nil
	})
}

func xaiResponsesInstructionsState(r Request) error {
	if oaiAbsent(r.Body.Get("instructions")) || oaiAbsent(r.Body.Get("previous_response_id")) {
		return nil
	}
	return errors.New("instructions and previous_response_id are both set")
}

func oaiChatBody(model, extra string) string {
	body := `{"model":"` + model + `","messages":[{"role":"user","content":"Describe a porcelain teapot."}]`
	if extra != "" {
		body += "," + extra
	}
	return body + "}"
}

func oaiChatMessages(model, messages string) string {
	return `{"model":"` + model + `","messages":[` + messages + `]}`
}

func oaiResponsesBody(model, extra string) string {
	body := `{"model":"` + model + `","input":"Describe a porcelain teapot."`
	if extra != "" {
		body += "," + extra
	}
	return body + "}"
}

func oaiResponsesInput(model, items string) string {
	return `{"model":"` + model + `","input":[` + items + `]}`
}

var oaiGrammarSyntaxes = []string{"lark", "regex"}

var oaiStopUnsupportedModel = regexp.MustCompile(`^(o3|o4-mini)(-[0-9]{4}-[0-9]{2}-[0-9]{2})?$`)

func oaiChatStopUnsupported(r Request) error {
	model := r.Body.Get("model").Str
	if oaiAbsent(r.Body.Get("stop")) || !oaiStopUnsupportedModel.MatchString(model) {
		return nil
	}
	return fmt.Errorf("stop is set for the reasoning model %s", model)
}

func oaiChatAssistantLegacyFields(r Request) error {
	return oaiEach(r.Body, "messages", func(at string, m gjson.Result) error {
		if m.Get("role").Str != "assistant" {
			return nil
		}
		if audio := m.Get("audio"); !oaiAbsent(audio) {
			if err := oaiRequire(at+".audio", audio, "id"); err != nil {
				return err
			}
		}
		if fc := m.Get("function_call"); !oaiAbsent(fc) {
			return oaiRequire(at+".function_call", fc, "name", "arguments")
		}
		return nil
	})
}

func oaiChatCustomToolFormat(r Request) error {
	return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		f := t.Get("custom.format")
		if oaiAbsent(f) {
			return nil
		}
		where := at + ".custom.format"
		switch f.Get("type").Str {
		case "text":
			return nil
		case "grammar":
			if err := oaiRequire(where+".grammar", f.Get("grammar"), "definition", "syntax"); err != nil {
				return err
			}
			return oaiEnumValue(where+".grammar.syntax", f.Get("grammar.syntax"), oaiGrammarSyntaxes)
		}
		return fmt.Errorf("%s.type = %s is not text or grammar", where, f.Get("type").Raw)
	})
}

func oaiResponsesCustomToolFormat(r Request) error {
	return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
		f := t.Get("format")
		if t.Get("type").Str != "custom" || oaiAbsent(f) {
			return nil
		}
		where := at + ".format"
		switch f.Get("type").Str {
		case "text":
			return nil
		case "grammar":
			if err := oaiRequire(where, f, "syntax", "definition"); err != nil {
				return err
			}
			return oaiEnumValue(where+".syntax", f.Get("syntax"), oaiGrammarSyntaxes)
		}
		return fmt.Errorf("%s.type = %s is not text or grammar", where, f.Get("type").Raw)
	})
}

func oaiResponsesOutputMessageFields(r Request) error {
	return oaiEach(r.Body, "input", func(at string, it gjson.Result) error {
		if oaiItemType(it) != "message" || !it.Get("content").IsArray() {
			return nil
		}
		output := false
		for _, p := range it.Get("content").Array() {
			if typ := p.Get("type").Str; typ == "output_text" || typ == "refusal" {
				output = true
			}
		}
		if !output {
			return nil
		}
		if role := it.Get("role").Str; role != "assistant" {
			return fmt.Errorf("%s carries output content with role %q, want assistant", at, role)
		}
		return oaiRequire(at, it, "id", "status")
	})
}

var xaiReasoningEfforts = []string{"low", "medium", "high", "xhigh"}

func xaiReasoningEffortValues(paths ...string) func(Request) error {
	return func(r Request) error {
		if !slices.Contains(xaiReasoningModels, r.Body.Get("model").Str) {
			return nil
		}
		for _, p := range paths {
			if err := oaiEnumValue(p, r.Body.Get(p), xaiReasoningEfforts); err != nil {
				return err
			}
		}
		return nil
	}
}

func xaiFunctionNamesUnique(namePath string) func(Request) error {
	return func(r Request) error {
		seen := map[string]bool{}
		return oaiEach(r.Body, "tools", func(at string, t gjson.Result) error {
			name := t.Get(namePath)
			if t.Get("type").Str != "function" || name.Type != gjson.String {
				return nil
			}
			if seen[name.Str] {
				return fmt.Errorf("%s.%s repeats the function name %q", at, namePath, name.Str)
			}
			seen[name.Str] = true
			return nil
		})
	}
}
