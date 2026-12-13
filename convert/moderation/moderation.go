// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package moderation provides moderation primitives.
package moderation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"
	"strings"
	"unicode/utf8"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	FormatOpenAI             = "openai"
	FormatMistral            = "mistral"
	FormatMistralChat        = "mistral_chat"
	FormatAzureContentSafety = "azure_content_safety"
)

const azureContentSafetyMaxRunes = 10000

const OperationModerationCreate = "moderation.create"

type Request struct {
	Inputs      []string
	Single      bool
	ImageInputs int

	Multimodal json.RawMessage

	Conversations json.RawMessage

	Contextual string

	Metadata json.RawMessage
	Queries  map[string]string
}

type Verdict struct {
	Flagged                   *bool
	Categories                map[string]bool
	CategoryScores            map[string]float64
	CategoryAppliedInputTypes map[string][]string
}

type Usage struct {
	InputTokens       int64
	OutputTokens      int64
	TotalTokens       int64
	CacheReadTokens   int64
	ReasoningTokens   int64
	InputAudioTokens  int64
	OutputAudioTokens int64
	ImageInputTokens  int64
	ImageOutputTokens int64
}

type Response struct {
	ID      string
	Model   string
	Results []Verdict
	Usage   Usage
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(format string, body []byte) (*Request, error) {
	if err := structure.CheckUTF8("request body", body); err != nil {
		return nil, fmt.Errorf("moderation decode request: %w", err)
	}
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("moderation decode request: body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if format == FormatModelArmor {
		return decodeModelArmorRequest(root)
	}
	if format == FormatAzureContentSafety {
		text := root.Get("text")
		if text.Type != gjson.String {
			return nil, fmt.Errorf("moderation decode request: text must be a string")
		}
		return &Request{Inputs: []string{text.Str}, Single: true}, nil
	}
	input := root.Get("input")
	if format == FormatMistralChat {
		return decodeConversations(input)
	}
	req := &Request{}
	if format == FormatMistral {

		if !input.Exists() {
			input = root.Get("inputs")
		}
		if metadata := root.Get("metadata"); metadata.IsObject() {
			req.Metadata = compactJSON(metadata.Raw)
		}
		if queries := root.Get("queries"); queries.Exists() && queries.Type != gjson.Null {
			if !queries.IsObject() || len(queries.Map()) == 0 {
				return nil, fmt.Errorf("queries must be a non-empty object of named moderation queries")
			}
			req.Queries = make(map[string]string)
			for name, query := range queries.Map() {
				if query.Type != gjson.String {
					return nil, fmt.Errorf("queries values must be strings")
				}
				req.Queries[name] = query.Str
			}
		}
	}
	switch {
	case input.Type == gjson.String:
		req.Inputs, req.Single = []string{input.Str}, true
	case input.IsArray():
		items := input.Array()
		if format == FormatOpenAI && len(items) > 0 && items[0].IsObject() {

			var texts []string
			for _, item := range items {
				if item.Get("type").Str == "text" {
					texts = append(texts, item.Get("text").Str)
					continue
				}
				req.ImageInputs++
			}
			req.Inputs, req.Single = []string{strings.Join(texts, "\n")}, true
			req.Multimodal = compactJSON(input.Raw)
			break
		}
		for i, item := range items {
			if item.Type != gjson.String {
				return nil, fmt.Errorf("moderation decode request: input[%d] is not a string", i)
			}
			req.Inputs = append(req.Inputs, item.Str)
		}
	default:
		return nil, fmt.Errorf("moderation decode request: input must be a string or an array")
	}
	return req, nil
}

func compactJSON(raw string) json.RawMessage {
	var out bytes.Buffer
	if err := json.Compact(&out, []byte(raw)); err != nil {
		return json.RawMessage(raw)
	}
	return out.Bytes()
}

func decodeConversations(input gjson.Result) (*Request, error) {
	if !input.IsArray() {
		return nil, fmt.Errorf("moderation decode request: input must be an array of messages or an array of conversations")
	}
	req := &Request{Conversations: compactJSON(input.Raw)}
	items := input.Array()
	conversations := items
	if len(items) > 0 && items[0].IsObject() {
		req.Single = true
		conversations = []gjson.Result{input}
	}
	for i, conversation := range conversations {
		if !conversation.IsArray() {
			return nil, fmt.Errorf("moderation decode request: input[%d] is not a conversation (an array of messages)", i)
		}
		messages := conversation.Array()
		for j, message := range messages {
			if !message.IsObject() {
				return nil, fmt.Errorf("moderation decode request: message %d of conversation %d is not an object", j, i)
			}
		}
		if req.Contextual != "" {
			continue
		}
		text, reason := conversationText(messages)
		if reason != "" {
			req.Contextual, req.Inputs = fmt.Sprintf("conversation %d %s", i, reason), nil
			continue
		}
		req.Inputs = append(req.Inputs, text)
	}
	return req, nil
}

func conversationText(messages []gjson.Result) (text, reason string) {
	if len(messages) != 1 {
		return "", fmt.Sprintf("has %d messages, and a text moderation input is one text without conversation context", len(messages))
	}
	message := messages[0]
	if role := message.Get("role"); role.Exists() && role.Str != "user" {
		return "", fmt.Sprintf("is a %q message, and a text moderation input has no role", role.Str)
	}
	content := message.Get("content")
	if content.Type == gjson.String {
		return content.Str, ""
	}
	if chunks := content.Array(); content.IsArray() && len(chunks) == 1 && chunks[0].Get("type").Str == "text" && chunks[0].Get("text").Type == gjson.String {
		return chunks[0].Get("text").Str, ""
	}
	return "", "has content that is not a single text"
}

type requestWire struct {
	Model    string            `json:"model,omitempty"`
	Metadata json.RawMessage   `json:"metadata,omitempty"`
	Queries  map[string]string `json:"queries,omitempty"`
	Input    any               `json:"input"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// EncodeRequest encodes request into wire format.
// See https://docs.mistral.ai/models/mistral-moderation-26-03
func EncodeRequest(format, model string, req *Request) ([]byte, error) {
	if len(req.Queries) != 0 && format != FormatMistral {
		return nil, &structure.UnsupportedError{Field: "queries", Reason: "the destination cannot evaluate named moderation queries"}
	}
	if format == FormatModelArmor {
		return encodeModelArmorRequest(req)
	}
	if format != FormatOpenAI && format != FormatMistral && format != FormatMistralChat && format != FormatAzureContentSafety {
		return nil, fmt.Errorf("moderation encode request: unknown format %q", format)
	}
	if req.ImageInputs > 0 && format != FormatOpenAI {
		return nil, &structure.UnsupportedError{
			Field:  "input[].image_url",
			Reason: "the selected moderation model accepts text only: remove the image_url parts or use a model that serves OpenAI moderation",
		}
	}
	if req.Contextual != "" && format != FormatMistralChat {
		return nil, &structure.UnsupportedError{
			Field:  "input",
			Reason: req.Contextual + ": use a model that serves Mistral chat moderation",
		}
	}
	if format == FormatAzureContentSafety {
		if len(req.Inputs) != 1 {
			return nil, &structure.UnsupportedError{
				Field:  "input",
				Reason: "Azure AI Content Safety text:analyze accepts a single text input per request",
			}
		}
		if utf8.RuneCountInString(req.Inputs[0]) > azureContentSafetyMaxRunes {
			return nil, &structure.UnsupportedError{
				Field:  "text",
				Reason: "Azure AI Content Safety text:analyze accepts at most 10000 Unicode characters",
			}
		}
		return json.Marshal(azureAnalyzeTextRequest{
			Text:       req.Inputs[0],
			Categories: []string{"Hate", "SelfHarm", "Sexual", "Violence"},
		})
	}
	out := requestWire{Model: model}
	if format == FormatMistral {
		out.Metadata = req.Metadata
		out.Queries = req.Queries
	}
	switch {
	case format == FormatOpenAI && req.Multimodal != nil:
		out.Input = req.Multimodal
	case format == FormatMistralChat && req.Conversations != nil:
		out.Input = req.Conversations
	case format == FormatMistralChat && req.Single && len(req.Inputs) == 1:
		out.Input = []chatMessage{{Role: "user", Content: req.Inputs[0]}}
	case format == FormatMistralChat:
		conversations := make([][]chatMessage, len(req.Inputs))
		for i, text := range req.Inputs {
			conversations[i] = []chatMessage{{Role: "user", Content: text}}
		}
		out.Input = conversations
	case req.Single && len(req.Inputs) == 1:
		out.Input = req.Inputs[0]
	case req.Inputs == nil:
		out.Input = []string{}
	default:
		out.Input = req.Inputs
	}
	return json.Marshal(out)
}

type usageWire struct {
	PromptTokens            int                      `json:"prompt_tokens"`
	CompletionTokens        int                      `json:"completion_tokens"`
	TotalTokens             int                      `json:"total_tokens"`
	PromptTokensDetails     *promptTokensDetails     `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *completionTokensDetails `json:"completion_tokens_details,omitempty"`
}

type promptTokensDetails struct {
	CachedTokens int `json:"cached_tokens"`
	AudioTokens  int `json:"audio_tokens"`
	ImageTokens  int `json:"image_tokens,omitempty"`
}

type completionTokensDetails struct {
	ReasoningTokens int `json:"reasoning_tokens"`
	AudioTokens     int `json:"audio_tokens"`
	ImageTokens     int `json:"image_tokens,omitempty"`
}

func usageOf(u *usageWire) Usage {
	if u == nil {
		return Usage{}
	}
	out := Usage{InputTokens: int64(u.PromptTokens), OutputTokens: int64(u.CompletionTokens), TotalTokens: int64(u.TotalTokens)}
	if d := u.PromptTokensDetails; d != nil {
		out.CacheReadTokens = int64(d.CachedTokens)
		out.InputAudioTokens = int64(d.AudioTokens)
		out.ImageInputTokens = int64(d.ImageTokens)
	}
	if d := u.CompletionTokensDetails; d != nil {
		out.ReasoningTokens = int64(d.ReasoningTokens)
		out.OutputAudioTokens = int64(d.AudioTokens)
		out.ImageOutputTokens = int64(d.ImageTokens)
	}
	return out
}

type openAIResponse struct {
	ID      string         `json:"id"`
	Model   string         `json:"model"`
	Results []openAIResult `json:"results"`
	Usage   *usageWire     `json:"usage,omitempty"`
}

type openAIResult struct {
	Flagged                   *bool               `json:"flagged,omitempty"`
	Categories                map[string]bool     `json:"categories,omitempty"`
	CategoryScores            map[string]float64  `json:"category_scores,omitempty"`
	CategoryAppliedInputTypes map[string][]string `json:"category_applied_input_types,omitempty"`
}

type decodedResponse struct {
	ID      string          `json:"id"`
	Model   string          `json:"model"`
	Results []DecodedResult `json:"results"`
	Usage   *usageWire      `json:"usage,omitempty"`
}

type DecodedResult struct {
	Flagged                   *bool               `json:"flagged,omitempty"`
	Categories                map[string]*bool    `json:"categories,omitempty"`
	CategoryScores            map[string]*float64 `json:"category_scores,omitempty"`
	CategoryAppliedInputTypes map[string][]string `json:"category_applied_input_types,omitempty"`
}

// Verdict handles verdict.
func (r DecodedResult) Verdict() Verdict {
	return Verdict{
		Flagged:                   r.Flagged,
		Categories:                evaluatedOnly(r.Categories),
		CategoryScores:            evaluatedOnly(r.CategoryScores),
		CategoryAppliedInputTypes: r.CategoryAppliedInputTypes,
	}
}

func evaluatedOnly[V any](in map[string]*V) map[string]V {
	if in == nil {
		return nil
	}
	out := make(map[string]V, len(in))
	for name, value := range in {
		if value != nil {
			out[name] = *value
		}
	}
	return out
}

type factsResponse struct {
	ID      string            `json:"id"`
	Model   string            `json:"model"`
	Results []json.RawMessage `json:"results"`
	Usage   *usageWire        `json:"usage,omitempty"`
}

type azureAnalyzeTextRequest struct {
	Text       string   `json:"text"`
	Categories []string `json:"categories,omitempty"`
}

type azureBlocklistMatch struct {
	BlocklistName     string `json:"blocklistName"`
	BlocklistItemID   string `json:"blocklistItemId"`
	BlocklistItemText string `json:"blocklistItemText"`
}

type azureAnalyzeTextCategoryWire struct {
	Category string `json:"category"`
	Severity *int   `json:"severity"`
}

type azureAnalyzeTextResult struct {
	BlocklistsMatch    []azureBlocklistMatch          `json:"blocklistsMatch"`
	CategoriesAnalysis []azureAnalyzeTextCategoryWire `json:"categoriesAnalysis"`
}

type azureAnalyzeTextResultOut struct {
	BlocklistsMatch    []azureBlocklistMatch   `json:"blocklistsMatch"`
	CategoriesAnalysis []AzureCategoryAnalysis `json:"categoriesAnalysis"`
}

// DecodeResponseForFormat decodes a response of the given wire format. An
// OpenAI or Mistral body is decoded as {id, model, results, usage} even when it
// also has a blocklistsMatch or sanitizationResult member.
func DecodeResponseForFormat(format string, body []byte) (*Response, error) {
	switch format {
	case FormatAzureContentSafety:
		return decodeAzureContentSafetyResponse(body)
	case FormatOpenAI, FormatMistral, FormatMistralChat:
		return decodeResultsResponse(body)
	}
	return DecodeResponse(body)
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(body []byte) (*Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("openai moderation decode response: %w", err)
	}
	if gjson.GetBytes(body, "sanitizationResult").IsObject() {
		return decodeModelArmorResponse(body)
	}
	if isAzureContentSafetyResponse(body) {
		return decodeAzureContentSafetyResponse(body)
	}
	return decodeResultsResponse(body)
}

func decodeResultsResponse(body []byte) (*Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("openai moderation decode response: %w", err)
	}
	var raw decodedResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("openai moderation decode response: %w", err)
	}
	resp := &Response{ID: raw.ID, Model: raw.Model, Results: make([]Verdict, 0, len(raw.Results)), Usage: usageOf(raw.Usage)}
	for _, item := range raw.Results {
		resp.Results = append(resp.Results, item.Verdict())
	}
	return resp, nil
}

func isAzureContentSafetyResponse(body []byte) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	root := gjson.ParseBytes(body)
	return root.IsObject() && !root.Get("results").Exists() &&
		(root.Get("categoriesAnalysis").Exists() || root.Get("blocklistsMatch").Exists())
}

func decodeAzureContentSafetyResponse(body []byte) (*Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("azure_content_safety decode response: %w", err)
	}
	var raw azureAnalyzeTextResult
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("azure_content_safety decode response: %w", err)
	}
	root := gjson.ParseBytes(body)
	if !root.Get("categoriesAnalysis").Exists() && !root.Get("blocklistsMatch").Exists() {
		return &Response{Results: []Verdict{}}, nil
	}
	flagged := len(raw.BlocklistsMatch) > 0
	var categories map[string]bool
	var scores map[string]float64
	for _, item := range raw.CategoriesAnalysis {
		if item.Category == "" || item.Severity == nil {
			continue
		}
		if categories == nil {
			categories = make(map[string]bool, len(raw.CategoriesAnalysis))
		}
		if scores == nil {
			scores = make(map[string]float64, len(raw.CategoriesAnalysis))
		}
		sev := *item.Severity
		hit := sev >= 2
		if hit {
			flagged = true
		}
		categories[item.Category] = hit
		score := float64(sev) / 6.0
		if score < 0 {
			score = 0
		} else if score > 1 {
			score = 1
		}
		scores[item.Category] = score
	}
	return &Response{
		Results: []Verdict{{
			Flagged:        &flagged,
			Categories:     categories,
			CategoryScores: scores,
		}},
	}, nil
}

// ReadFactsForFormat reads the id, model and usage a response of the given wire
// format carries. Azure AI Content Safety and Model Armor responses carry none
// of them, so their facts are empty whatever other members the body has.
func ReadFactsForFormat(format string, body []byte) (*Response, error) {
	switch format {
	case FormatAzureContentSafety, FormatModelArmor:
		if _, err := ReadFacts(body); err != nil {
			return nil, err
		}
		return &Response{}, nil
	case FormatOpenAI, FormatMistral, FormatMistralChat:
		return readResultsFacts(body)
	}
	return ReadFacts(body)
}

// ReadFacts handles read facts.
func ReadFacts(body []byte) (*Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("openai moderation decode response: %w", err)
	}
	if gjson.GetBytes(body, "sanitizationResult").IsObject() {
		return &Response{}, nil
	}
	return readResultsFacts(body)
}

func readResultsFacts(body []byte) (*Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("openai moderation decode response: %w", err)
	}
	var raw factsResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("openai moderation decode response: %w", err)
	}
	return &Response{ID: raw.ID, Model: raw.Model, Usage: usageOf(raw.Usage)}, nil
}

var sortedSonic = sonic.Config{SortMapKeys: true}.Froze()

// EncodeResponse encodes response into wire format.
func EncodeResponse(format string, resp *Response) ([]byte, error) {
	switch format {
	case FormatOpenAI:
		return encodeOpenAIResponse(resp)
	case FormatMistral, FormatMistralChat:
		return encodeMistralResponse(resp)
	case FormatModelArmor:
		return encodeModelArmorResponse(resp)
	case FormatAzureContentSafety:
		return encodeAzureContentSafetyResponse(resp)
	}
	return nil, fmt.Errorf("moderation encode response: unknown format %q", format)
}

func encodeAzureContentSafetyResponse(resp *Response) ([]byte, error) {
	if len(resp.Results) > 1 {
		return nil, &structure.UnsupportedError{
			Field:  "results",
			Reason: "Azure AI Content Safety AnalyzeTextResult carries a single document analysis",
		}
	}
	var verdict Verdict
	if len(resp.Results) == 1 {
		verdict = resp.Results[0]
	}
	return json.Marshal(azureAnalyzeTextResultOut{
		BlocklistsMatch:    []azureBlocklistMatch{},
		CategoriesAnalysis: AzureContentSafetyVerdict(verdict),
	})
}
func encodeOpenAIResponse(resp *Response) ([]byte, error) {
	out := openAIResponse{ID: resp.ID, Model: resp.Model, Results: make([]openAIResult, 0, len(resp.Results))}
	for _, verdict := range resp.Results {

		flagged := Flagged(verdict)
		categories, scores, applied := OpenAIVerdict(verdict)
		out.Results = append(out.Results, openAIResult{
			Flagged:                   &flagged,
			Categories:                categories,
			CategoryScores:            scores,
			CategoryAppliedInputTypes: applied,
		})
	}
	u := resp.Usage
	if u.InputTokens > 0 || u.OutputTokens > 0 || u.TotalTokens > 0 {
		total := u.TotalTokens
		if total <= 0 {
			total = u.InputTokens + u.OutputTokens
		}
		out.Usage = &usageWire{PromptTokens: int(u.InputTokens), CompletionTokens: int(u.OutputTokens), TotalTokens: int(total)}
	}
	return sortedSonic.Marshal(out)
}

type mistralResponse struct {
	ID      string          `json:"id"`
	Model   string          `json:"model"`
	Results []mistralResult `json:"results"`
	Usage   *mistralUsage   `json:"usage,omitempty"`
}

type mistralResult struct {
	Categories     map[string]bool    `json:"categories"`
	CategoryScores map[string]float64 `json:"category_scores"`
}

type mistralUsage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
}

func encodeMistralResponse(resp *Response) ([]byte, error) {
	out := mistralResponse{ID: resp.ID, Model: resp.Model, Results: make([]mistralResult, 0, len(resp.Results))}
	for _, verdict := range resp.Results {
		categories, scores := MistralVerdict(verdict)
		out.Results = append(out.Results, mistralResult{Categories: categories, CategoryScores: scores})
	}
	if resp.Usage.InputTokens > 0 {
		out.Usage = &mistralUsage{PromptTokens: resp.Usage.InputTokens, TotalTokens: resp.Usage.InputTokens}
	}
	return json.Marshal(out)
}

func Flagged(verdict Verdict) bool {
	if verdict.Flagged != nil {
		return *verdict.Flagged
	}
	for _, hit := range verdict.Categories {
		if hit {
			return true
		}
	}
	return false
}

// RequestModel handles request model.
func RequestModel(body []byte) string {
	return gjson.GetBytes(body, "model").Str
}
