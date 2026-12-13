// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package docrules provides docrules primitives.
package docrules

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/tidwall/gjson"
)

const (
	AnthropicMessages           = "anthropic.conversation.anthropic_messages.create"
	AnthropicCountTokens        = "anthropic.token_count.create"
	OpenAIChat                  = "openai.conversation.chat_completions.create"
	OpenAIResponses             = "openai.conversation.responses.create"
	XAIMessages                 = "xai.conversation.anthropic_messages.create"
	XAIChat                     = "xai.conversation.chat_completions.create"
	XAIResponses                = "xai.conversation.responses.create"
	GeminiGenerateContent       = "google.conversation.gemini_generate_content.create"
	GeminiGenerateContentV1     = "google.conversation.gemini_generate_content.create~v1"
	GeminiGenerateContentVertex = "google.conversation.gemini_generate_content.create~vertex"
	GeminiInteractions          = "google.conversation.interactions.create"
	GeminiInteractionsV1        = "google.conversation.interactions.create~v1"
	GeminiCountTokens           = "google.token_count.create"
	GeminiCountTokensV1         = "google.token_count.create~v1"
	GeminiCountTokensVertex     = "google.token_count.create~vertex"
	DeepSeekChat                = "deepseek.conversation.chat_completions.create"
	DeepSeekChatBeta            = "deepseek.conversation.chat_completions.create~beta"
	DeepSeekMessages            = "deepseek.conversation.anthropic_messages.create"
	MoonshotChat                = "moonshot.conversation.chat_completions.create"
	MoonshotMessages            = "moonshot.conversation.anthropic_messages.create"
	ZhipuChat                   = "zhipu.conversation.chat_completions.create"
	ZhipuMessages               = "zhipu.conversation.anthropic_messages.create"
	ZhipuResponses              = "zhipu.conversation.responses.create"
	MiniMaxChat                 = "minimax.conversation.chat_completions.create"
	MiniMaxChatV2               = "minimax.conversation.chat_completions.create~chatcompletion_v2"
	MiniMaxMessages             = "minimax.conversation.anthropic_messages.create"
	QianfanChat                 = "qianfan.conversation.chat_completions.create"
	DashScopeChat               = "dashscope.conversation.chat_completions.create"
	DashScopeResponses          = "dashscope.conversation.responses.create"
	DashScopeMessages           = "dashscope.conversation.anthropic_messages.create"
	DashScopeNativeChat         = "dashscope.conversation.chat_completions.create~native"
	DashScopeNativeMultimodal   = "dashscope.conversation.chat_completions.create~native_multimodal"
	ArkChat                     = "ark.conversation.chat_completions.create"
	ArkResponses                = "ark.conversation.responses.create"
	ArkMessages                 = "ark.conversation.anthropic_messages.create"
	HunyuanChat                 = "hunyuan.conversation.chat_completions.create"
	HunyuanMessages             = "hunyuan.conversation.anthropic_messages.create"
	HunyuanTC3Chat              = "hunyuan.conversation.chat_completions.create~tc3"
	TokenHubChat                = "tokenhub.conversation.chat_completions.create"
	TokenHubResponses           = "tokenhub.conversation.responses.create"
	TokenHubMessages            = "tokenhub.conversation.anthropic_messages.create"
	SiliconFlowChat             = "siliconflow.conversation.chat_completions.create"
	SiliconFlowMessages         = "siliconflow.conversation.anthropic_messages.create"
	InfiniAIChat                = "infiniai.conversation.chat_completions.create"
	InfiniAIMessages            = "infiniai.conversation.anthropic_messages.create"
	ModelScopeChat              = "modelscope.conversation.chat_completions.create"
	ModelScopeMessages          = "modelscope.conversation.anthropic_messages.create"
	PPIOChat                    = "ppio.conversation.chat_completions.create"
	PPIOResponses               = "ppio.conversation.responses.create"
	PPIOMessages                = "ppio.conversation.anthropic_messages.create"
)

type Request struct {
	Endpoint string

	Path string

	Header http.Header

	Body gjson.Result
}

type Example struct {
	Endpoint string
	Path     string
	Header   map[string]string
	Body     string
}

// Request handles request.
func (e Example) Request(r Rule) Request {
	endpoint := e.Endpoint
	if endpoint == "" && len(r.Endpoints) > 0 {
		endpoint = r.Endpoints[0]
	}
	header := http.Header{}
	for k, v := range e.Header {
		header.Set(k, v)
	}
	return Request{Endpoint: endpoint, Path: e.Path, Header: header, Body: gjson.Parse(e.Body)}
}

type Rule struct {
	ID string

	Source string

	Quote string

	Endpoints []string

	Check func(Request) error

	Valid   []Example
	Invalid []Example
}

var ruleIDPattern = regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9_]+){2,}$`)

func (r Rule) validate() error {
	switch {
	case !ruleIDPattern.MatchString(r.ID):
		return fmt.Errorf("docrules: rule id %q does not match %s", r.ID, ruleIDPattern)
	case strings.TrimSpace(r.Source) == "":
		return fmt.Errorf("docrules: rule %s has no source", r.ID)
	case strings.TrimSpace(r.Quote) == "":
		return fmt.Errorf("docrules: rule %s has no quote", r.ID)
	case len(r.Endpoints) == 0:
		return fmt.Errorf("docrules: rule %s applies to no endpoint", r.ID)
	case r.Check == nil:
		return fmt.Errorf("docrules: rule %s has no check", r.ID)
	case len(r.Valid) == 0 || len(r.Invalid) == 0:
		return fmt.Errorf("docrules: rule %s needs valid and invalid examples", r.ID)
	}
	return nil
}

func (r Rule) AppliesTo(endpoint string) bool {
	return slices.Contains(r.Endpoints, endpoint)
}

var (
	registryMu sync.RWMutex
	registry   = map[string]Rule{}
)

// Register handles register.
func Register(rules ...Rule) {
	registryMu.Lock()
	defer registryMu.Unlock()
	for _, r := range rules {
		if err := r.validate(); err != nil {
			panic(err)
		}
		if _, dup := registry[r.ID]; dup {
			panic(fmt.Sprintf("docrules: duplicate rule id %q", r.ID))
		}
		registry[r.ID] = r
	}
}

// All handles all.
func All() []Rule {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]Rule, 0, len(registry))
	for _, r := range registry {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// For handles for.
func For(endpoint string) []Rule {
	var out []Rule
	for _, r := range All() {
		if r.AppliesTo(endpoint) {
			out = append(out, r)
		}
	}
	return out
}

type Violation struct {
	RuleID string
	Source string
	Err    error
}

func (v Violation) Error() string {
	return v.RuleID + ": " + v.Err.Error() + " (" + v.Source + ")"
}

// Check handles check.
func Check(req Request) []Violation {
	return checkWith(For(req.Endpoint), req)
}

func checkWith(rules []Rule, req Request) []Violation {
	var out []Violation
	for _, r := range rules {
		if err := r.Check(req); err != nil {
			out = append(out, Violation{RuleID: r.ID, Source: r.Source, Err: err})
		}
	}
	return out
}

// CheckBody handles check body.
func CheckBody(endpoint, path string, header http.Header, body []byte) []Violation {
	if !gjson.ValidBytes(body) {
		return []Violation{{RuleID: "docrules.body.json", Source: "RFC 8259", Err: errors.New("request body is not valid JSON")}}
	}
	return Check(Request{Endpoint: endpoint, Path: path, Header: header, Body: gjson.ParseBytes(body)})
}

// Join handles join.
func Join(violations []Violation) string {
	lines := make([]string, 0, len(violations))
	for _, v := range violations {
		lines = append(lines, v.Error())
	}
	return strings.Join(lines, "\n")
}
