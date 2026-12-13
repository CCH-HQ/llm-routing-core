package anthropic

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

var _ protocol.ResponseFactsReader = (*Adapter)(nil)

var (
	anthropicResponseSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "role", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "content", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "model", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "stop_reason", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "stop_sequence", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "usage", Kind: jsonfacts.KindObject},

		jsonfacts.F{Name: "error", Kind: jsonfacts.KindAny},
	)
	anthropicUsageSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "input_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "output_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "total_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "cache_creation_input_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "cache_read_input_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "cache_creation", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "server_tool_use", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "output_tokens_details", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "iterations", Kind: jsonfacts.KindArray},
	)
	anthropicUsageIterationSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "model", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "input_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "output_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "cache_creation_input_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "cache_read_input_tokens", Kind: jsonfacts.KindInt},
	)
	anthropicOutputTokensDetailsSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "thinking_tokens", Kind: jsonfacts.KindInt},
	)
	anthropicCacheCreationSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "ephemeral_5m_input_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "ephemeral_1h_input_tokens", Kind: jsonfacts.KindInt},
	)
	anthropicServerToolUseSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "web_search_requests", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "web_fetch_requests", Kind: jsonfacts.KindInt},
	)
	anthropicErrorSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "message", Kind: jsonfacts.KindString},
	)

	anthropicTextCitationsSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "citations", Kind: jsonfacts.KindAny})

	anthropicCitationSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "url", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "title", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "document_title", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "cited_text", Kind: jsonfacts.KindString},
	)
)

func readAnthropicTextCitations(block gjson.Result) (int, error) {
	f, err := jsonfacts.Validate(block, anthropicTextCitationsSpec)
	if err != nil {
		return 0, err
	}
	citations := f.Get("citations")
	if jsonfacts.IsNullOrMissing(citations) {
		return 0, nil
	}
	if !citations.IsArray() {
		return 0, jsonfacts.NewTypeError("citations", "array", citations)
	}
	return jsonfacts.EachElement(citations, validateAnthropicCitation)
}

func validateAnthropicCitation(citation gjson.Result) error {
	if err := jsonfacts.ObjectElement(citation); err != nil {
		return err
	}
	_, err := jsonfacts.Validate(citation, anthropicCitationSpec)
	return err
}

// ReadResponseFacts handles read response facts.
func (a *Adapter) ReadResponseFacts(body []byte, _ http.Header) (*canonical.Response, bool, error) {
	resp, handled, err := readAnthropicResponseFacts(body)
	return jsonfacts.DeclineDuplicates(resp, handled, err)
}

func readAnthropicResponseFacts(body []byte) (*canonical.Response, bool, error) {
	if !jsonfacts.Readable(body) {
		return nil, false, nil
	}
	root := gjson.Parse(jsonfacts.BodyView(body))
	f, err := jsonfacts.Validate(root, anthropicResponseSpec)
	if err != nil {
		return nil, true, fmt.Errorf("anthropic decode response: %w", err)
	}
	toolCalls := 0
	blocks, err := jsonfacts.EachElement(f.Get("content"), func(block gjson.Result) error {
		blockType, err := validateAnthropicBlock(block)
		if err != nil {
			return err
		}
		switch blockType {
		case "tool_use":
			toolCalls++
		case "text":
			_, err = readAnthropicTextCitations(block)
		}
		return err
	})
	if err != nil {
		return nil, true, fmt.Errorf("anthropic decode response: %w", err)
	}
	usage, err := readAnthropicUsage(f.Get("usage"))
	if err != nil {
		return nil, true, fmt.Errorf("anthropic decode response: %w", err)
	}
	if err := anthropicResponseErrorEnvelope(f.Get("type"), f.Get("error")); err != nil {
		return nil, true, err
	}
	id := jsonfacts.String(f.Get("id"))
	if id == "" && blocks == 0 {

		return nil, false, nil
	}
	model := strings.Clone(jsonfacts.String(f.Get("model")))
	id = strings.Clone(id)
	resp := &canonical.Response{
		Shallow:            true,
		Facts:              canonical.ResponseFacts{ToolCallCount: toolCalls, ChoiceCount: 1},
		ID:                 id,
		Model:              model,
		FinalModel:         model,
		ProviderResponseID: id,
		StopReason:         mapStopReason(jsonfacts.String(f.Get("stop_reason"))),
		Usage:              canonicalUsageOf(usage),
	}
	resp.ProviderScopedFields = responseProviderScopedFields(root.Get("diagnostics"))
	return resp, true, nil
}

func readAnthropicUsage(v gjson.Result) (anthropicUsage, error) {
	uf, err := jsonfacts.Validate(v, anthropicUsageSpec)
	if err != nil {
		return anthropicUsage{}, err
	}
	usage := anthropicUsage{
		InputTokens:              jsonfacts.Int(uf.Get("input_tokens")),
		OutputTokens:             jsonfacts.Int(uf.Get("output_tokens")),
		TotalTokens:              jsonfacts.OptionalInt(uf.Get("total_tokens")),
		CacheCreationInputTokens: jsonfacts.Int(uf.Get("cache_creation_input_tokens")),
		CacheReadInputTokens:     jsonfacts.Int(uf.Get("cache_read_input_tokens")),
	}
	cache := uf.Get("cache_creation")
	cf, err := jsonfacts.Validate(cache, anthropicCacheCreationSpec)
	if err != nil {
		return anthropicUsage{}, err
	}
	if cache.IsObject() {
		usage.CacheCreation = &anthropicCacheCreation{
			Ephemeral5mInputTokens: jsonfacts.Int(cf.Get("ephemeral_5m_input_tokens")),
			Ephemeral1hInputTokens: jsonfacts.Int(cf.Get("ephemeral_1h_input_tokens")),
		}
	}
	serverTools := uf.Get("server_tool_use")
	sf, err := jsonfacts.Validate(serverTools, anthropicServerToolUseSpec)
	if err != nil {
		return anthropicUsage{}, err
	}
	if serverTools.IsObject() {
		usage.ServerToolUse = &anthropicServerToolUse{
			WebSearchRequests: jsonfacts.Int(sf.Get("web_search_requests")),
			WebFetchRequests:  jsonfacts.Int(sf.Get("web_fetch_requests")),
		}
	}
	details := uf.Get("output_tokens_details")
	df, err := jsonfacts.Validate(details, anthropicOutputTokensDetailsSpec)
	if err != nil {
		return anthropicUsage{}, err
	}
	if details.IsObject() {
		usage.OutputTokensDetails = &anthropicOutputTokensDetails{
			ThinkingTokens: jsonfacts.Int(df.Get("thinking_tokens")),
		}
	}
	if _, err := jsonfacts.EachElement(uf.Get("iterations"), func(elem gjson.Result) error {
		if err := jsonfacts.ObjectElement(elem); err != nil {
			return err
		}
		it, err := jsonfacts.Validate(elem, anthropicUsageIterationSpec)
		if err != nil {
			return err
		}
		usage.Iterations = append(usage.Iterations, anthropicUsageIteration{
			Type:                     strings.Clone(jsonfacts.String(it.Get("type"))),
			Model:                    strings.Clone(jsonfacts.String(it.Get("model"))),
			InputTokens:              jsonfacts.Int(it.Get("input_tokens")),
			OutputTokens:             jsonfacts.Int(it.Get("output_tokens")),
			CacheCreationInputTokens: jsonfacts.Int(it.Get("cache_creation_input_tokens")),
			CacheReadInputTokens:     jsonfacts.Int(it.Get("cache_read_input_tokens")),
		})
		return nil
	}); err != nil {
		return anthropicUsage{}, err
	}
	return usage, nil
}

func anthropicResponseErrorEnvelope(typ, envelope gjson.Result) error {
	if jsonfacts.String(typ) != "error" || !envelope.IsObject() {
		return nil
	}
	ef, err := jsonfacts.Validate(envelope, anthropicErrorSpec)
	if errors.Is(err, jsonfacts.ErrDuplicateField) {

		return err
	}
	if err != nil {
		return nil
	}
	return fmt.Errorf("anthropic error: %s: %s", jsonfacts.String(ef.Get("type")), jsonfacts.String(ef.Get("message")))
}
