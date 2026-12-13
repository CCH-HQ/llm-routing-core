// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

type FrameVerdict uint8

const (
	FrameNeutral FrameVerdict = iota
	FrameProvisional
	FrameContent
	FrameError
	FrameMalformed
	FrameTerminal
	FrameBlankContent
	FrameProgress
)

type BodyVerdict uint8

const (
	BodyContent BodyVerdict = iota
	BodyAcceptedEmpty
	BodyError
	BodyMissingContent
)

// ClassifyFrame handles classify frame.
func ClassifyFrame(s *catgen.ContentSignal, eventType string, data []byte) FrameVerdict {
	st := s.Stream
	if st == nil {
		return FrameNeutral
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return FrameNeutral
	}
	if st.DoneSentinel != "" && string(trimmed) == st.DoneSentinel {
		return FrameTerminal
	}
	if (trimmed[0] != '{' && trimmed[0] != '[') || !gjson.ValidBytes(trimmed) {
		return FrameMalformed
	}
	parsed := gjson.ParseBytes(trimmed)
	effective := strings.TrimSpace(eventType)
	if effective == "" && parsed.IsObject() {
		effective = parsed.Get("type").String()
	}
	for i := range st.ErrorRules {
		if frameRuleMatches(&st.ErrorRules[i], effective, parsed) {
			return FrameError
		}
	}
	blank := false
	for i := range st.ContentRules {
		rule := &st.ContentRules[i]
		if !frameRuleMatches(rule, effective, parsed) {
			continue
		}
		if frameRuleContentBlank(rule, parsed) {
			blank = true
			continue
		}
		return FrameContent
	}
	for i := range st.TerminalRules {
		if frameRuleMatches(&st.TerminalRules[i], effective, parsed) {
			return FrameTerminal
		}
	}
	if effective != "" && containsValue(st.TerminalEvents, effective) {
		return FrameTerminal
	}
	if blank {
		return FrameBlankContent
	}
	for i := range st.ProgressRules {
		if frameRuleMatches(&st.ProgressRules[i], effective, parsed) {
			return FrameProgress
		}
	}
	if effective != "" && containsValue(st.ProgressEvents, effective) {
		return FrameProgress
	}
	for i := range st.ProvisionalRules {
		if frameRuleMatches(&st.ProvisionalRules[i], effective, parsed) {
			return FrameProvisional
		}
	}
	if effective != "" && containsValue(st.ProvisionalEvents, effective) {
		return FrameProvisional
	}
	return FrameNeutral
}

func ContentFrameTerminates(s *catgen.ContentSignal, eventType string, data []byte) bool {
	if s == nil || s.Stream == nil || len(s.Stream.TerminalEvents) == 0 {
		return false
	}
	effective := strings.TrimSpace(eventType)
	if effective == "" {
		effective = gjson.GetBytes(data, "type").String()
	}
	return effective != "" && containsValue(s.Stream.TerminalEvents, effective)
}

func AcceptsTextContentType(s *catgen.ContentSignal, contentType string) bool {
	if len(s.Body.TextContentTypes) == 0 {
		return false
	}
	mediaType, _, _ := strings.Cut(contentType, ";")
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	return mediaType != "" && containsValue(s.Body.TextContentTypes, mediaType)
}

// StatusHeaderFailed handles status header failed.
func StatusHeaderFailed(s *catgen.ContentSignal, header http.Header) (status string, failed bool) {
	h := s.Body.StatusHeader
	if h == nil {
		return "", false
	}
	status = strings.TrimSpace(header.Get(h.Name))
	return status, !containsValue(h.OK, status)
}

// ClassifyBody handles classify body.
func ClassifyBody(s *catgen.ContentSignal, body []byte) BodyVerdict {
	b := &s.Body
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		if b.AcceptEmptyBody {
			return BodyAcceptedEmpty
		}
		return BodyMissingContent
	}
	if (trimmed[0] != '{' && trimmed[0] != '[') || !gjson.ValidBytes(trimmed) {
		return BodyMissingContent
	}
	parsed := gjson.ParseBytes(trimmed)
	if b.AcceptEmptyBody && parsed.IsObject() && !NonEmpty(parsed) {
		return BodyAcceptedEmpty
	}
	for _, p := range b.ErrorPaths {
		if AnyNonEmpty(parsed, p) {
			return BodyError
		}
	}
	for i := range b.ErrorValueMatches {
		if valueMatchHits(&b.ErrorValueMatches[i], parsed) {
			return BodyError
		}
	}
	for _, p := range b.ContentPaths {
		if AnyNonEmpty(parsed, p) {
			return BodyContent
		}
	}
	for i := range b.AcceptValueMatches {
		if valueMatchHits(&b.AcceptValueMatches[i], parsed) {
			return BodyAcceptedEmpty
		}
	}
	for _, p := range b.RequiredPaths {
		if AnyExists(parsed, p) {
			return BodyAcceptedEmpty
		}
	}
	return BodyMissingContent
}

// ClassifyJSONLLine handles classify jsonl line.
func ClassifyJSONLLine(s *catgen.ContentSignal, line []byte) BodyVerdict {
	if s.Transport != catgen.ContentSignalTransportJsonl {
		return BodyMissingContent
	}
	return ClassifyBody(s, line)
}

func MatchesAcceptedEmpty(s *catgen.ContentSignal, data []byte) bool {
	if s == nil || len(s.Body.AcceptValueMatches) == 0 {
		return false
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') || !gjson.ValidBytes(trimmed) {
		return false
	}
	parsed := gjson.ParseBytes(trimmed)
	if anyAcceptValueMatch(&s.Body, parsed) {
		return true
	}
	for _, wrapper := range [...]string{"delta", "response", "interaction"} {
		if sub := parsed.Get(wrapper); sub.IsObject() && anyAcceptValueMatch(&s.Body, sub) {
			return true
		}
	}
	return false
}

func anyAcceptValueMatch(b *catgen.ContentSignalBody, parsed gjson.Result) bool {
	for i := range b.AcceptValueMatches {
		if valueMatchHits(&b.AcceptValueMatches[i], parsed) {
			return true
		}
	}
	return false
}

func frameRuleMatches(rule *catgen.FrameRule, eventType string, parsed gjson.Result) bool {
	if len(rule.EventTypes) > 0 && !containsValue(rule.EventTypes, eventType) {
		return false
	}
	if len(rule.AnyPaths) > 0 {
		hit := false
		for _, p := range rule.AnyPaths {
			if AnyNonEmpty(parsed, p) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	for i := range rule.ValueMatches {
		if !valueMatchHits(&rule.ValueMatches[i], parsed) {
			return false
		}
	}
	return len(rule.EventTypes) > 0 || len(rule.AnyPaths) > 0 || len(rule.ValueMatches) > 0
}

func frameRuleContentBlank(rule *catgen.FrameRule, parsed gjson.Result) bool {
	if len(rule.AnyPaths) == 0 || len(rule.ValueMatches) > 0 {
		return false
	}
	for _, p := range rule.AnyPaths {
		for _, m := range Matches(parsed, p) {
			if nonBlank(m, false) {
				return false
			}
		}
	}
	return true
}

func nonBlank(r gjson.Result, nested bool) bool {
	switch r.Type {
	case gjson.String:
		return strings.TrimSpace(r.Str) != ""
	case gjson.Number, gjson.True:
		return !nested
	case gjson.False, gjson.Null:
		return false
	}
	if !r.Exists() {
		return false
	}
	found := false
	r.ForEach(func(_, v gjson.Result) bool {
		if nonBlank(v, true) {
			found = true
			return false
		}
		return true
	})
	return found
}

func valueMatchHits(m *catgen.ValueMatch, parsed gjson.Result) bool {
	if len(m.Values) == 0 {
		return false
	}
	for _, got := range Matches(parsed, m.Path) {
		if got.IsArray() {
			for _, item := range got.Array() {
				if containsValue(m.Values, item.String()) {
					return true
				}
			}
			continue
		}
		if containsValue(m.Values, got.String()) {
			return true
		}
	}
	return false
}
