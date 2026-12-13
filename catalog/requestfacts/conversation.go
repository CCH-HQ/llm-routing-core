// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestfacts

import (
	"strings"

	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func (r *Result) flag(f catgen.RequestFeatureFeature) bool {
	return r != nil && r.Facts.Bool(f)
}

func (r *Result) text(f catgen.RequestFeatureFeature) string {
	if r == nil {
		return ""
	}
	v, ok := r.Facts[f]
	if !ok || v.Type != gjson.String {
		return ""
	}
	return strings.TrimSpace(v.Str)
}

func (r *Result) count(f catgen.RequestFeatureFeature) int {
	if r == nil {
		return 0
	}
	n, _ := r.Facts.Int(f)
	return int(n)
}

// Model handles model.
func (r *Result) Model() string { return r.text(catgen.RequestFeatureFeatureModel) }

func (r *Result) HasTools() bool { return r.flag(catgen.RequestFeatureFeatureTools) }

func (r *Result) HasToolChoice() bool { return r.flag(catgen.RequestFeatureFeatureToolChoice) }

func (r *Result) HasResponseFormat() bool { return r.flag(catgen.RequestFeatureFeatureResponseFormat) }

func (r *Result) HasImageInput() bool { return r.flag(catgen.RequestFeatureFeatureImageInput) }

func (r *Result) HasDocumentInput() bool { return r.flag(catgen.RequestFeatureFeatureFileInput) }

func (r *Result) HasAudioInput() bool { return r.flag(catgen.RequestFeatureFeatureAudioInput) }

func (r *Result) HasVideoInput() bool { return r.flag(catgen.RequestFeatureFeatureVideoInput) }

func (r *Result) HasEncryptedHistory() bool {
	return r.flag(catgen.RequestFeatureFeatureEncryptedHistory)
}

func (r *Result) WantsImageOutput() bool { return r.flag(catgen.RequestFeatureFeatureImageOutput) }

func (r *Result) WantsAudioOutput() bool { return r.flag(catgen.RequestFeatureFeatureAudioOutput) }

// MessageCount handles message count.
func (r *Result) MessageCount() int { return r.count(catgen.RequestFeatureFeatureMessageCount) }

// ToolCount handles tool count.
func (r *Result) ToolCount() int { return r.count(catgen.RequestFeatureFeatureToolCount) }

// MaxOutputTokens handles max output tokens.
func (r *Result) MaxOutputTokens() (int64, bool) {
	if r == nil {
		return 0, false
	}
	return r.Facts.Int(catgen.RequestFeatureFeatureMaxOutputTokens)
}

// ServiceTier handles service tier.
func (r *Result) ServiceTier() string { return r.text(catgen.RequestFeatureFeatureServiceTier) }

// PromptCacheKey handles prompt cache key.
func (r *Result) PromptCacheKey() string { return r.text(catgen.RequestFeatureFeaturePromptCacheKey) }

// PromptCacheRetention handles prompt cache retention.
func (r *Result) PromptCacheRetention() string {
	return r.text(catgen.RequestFeatureFeaturePromptCacheRetention)
}

// CachedContent handles cached content.
func (r *Result) CachedContent() string { return r.text(catgen.RequestFeatureFeatureCachedContent) }

// UserID handles user ID.
func (r *Result) UserID() string { return r.text(catgen.RequestFeatureFeatureUserID) }

// Metadata handles metadata.
func (r *Result) Metadata() map[string]string {
	if r == nil {
		return nil
	}
	v, ok := r.Facts[catgen.RequestFeatureFeatureMetadata]
	if !ok || !v.IsObject() {
		return nil
	}
	out := map[string]string{}
	v.ForEach(func(key, member gjson.Result) bool {
		out[key.String()] = member.Str
		return true
	})
	return out
}

// Store handles store.
func (r *Result) Store() *bool {
	if r == nil {
		return nil
	}
	v, ok := r.Facts[catgen.RequestFeatureFeatureStore]
	if !ok || (v.Type != gjson.True && v.Type != gjson.False) {
		return nil
	}
	b := v.Type == gjson.True
	return &b
}

// ConversationID handles conversation ID.
func (r *Result) ConversationID() string {
	if r == nil {
		return ""
	}
	v, ok := r.Facts[catgen.RequestFeatureFeatureConversation]
	if !ok {
		return ""
	}
	if v.IsObject() {
		v = v.Get("id")
	}
	if v.Type != gjson.String {
		return ""
	}
	return strings.TrimSpace(v.Str)
}

// PreviousResponseID handles previous response ID.
func (r *Result) PreviousResponseID() string {
	return r.text(catgen.RequestFeatureFeaturePreviousResponseID)
}

// ReasoningMode handles reasoning mode.
func (r *Result) ReasoningMode() string { return r.text(catgen.RequestFeatureFeatureReasoningMode) }

// ReasoningBudget handles reasoning budget.
func (r *Result) ReasoningBudget() (int64, bool) {
	if r == nil {
		return 0, false
	}
	return r.Facts.Int(catgen.RequestFeatureFeatureReasoningBudget)
}

// ReasoningEffort handles reasoning effort.
func (r *Result) ReasoningEffort() string {
	return strings.ToLower(r.text(catgen.RequestFeatureFeatureReasoningEffort))
}

// ReasoningDisplay handles reasoning display.
func (r *Result) ReasoningDisplay() string {
	return r.text(catgen.RequestFeatureFeatureReasoningDisplay)
}
