package openaicompat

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
	oaiResponseSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "object", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "created", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "model", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "choices", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "usage", Kind: jsonfacts.KindObject},

		jsonfacts.F{Name: "error", Kind: jsonfacts.KindAny},
	)
	oaiChoiceSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "index", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "message", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "finish_reason", Kind: jsonfacts.KindString},
	)
	oaiResponseMessageSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "role", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "content", Kind: jsonfacts.KindAny},
		jsonfacts.F{Name: "reasoning_content", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "tool_calls", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "tool_call_id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "annotations", Kind: jsonfacts.KindArray},
	)
	oaiResponseToolCallSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "function", Kind: jsonfacts.KindObject},
	)
	oaiResponseFunctionSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "arguments", Kind: jsonfacts.KindString},
	)
	oaiAnnotationSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "type", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "url_citation", Kind: jsonfacts.KindObject})

	oaiURLCitationSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "url", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "title", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "start_index", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "end_index", Kind: jsonfacts.KindInt},
	)
	oaiUsageSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "prompt_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "completion_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "total_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "prompt_tokens_details", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "completion_tokens_details", Kind: jsonfacts.KindObject},
	)
	oaiPromptDetailsSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "cached_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "audio_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "image_tokens", Kind: jsonfacts.KindInt},
	)
	oaiCompletionDetailsSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "reasoning_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "audio_tokens", Kind: jsonfacts.KindInt},
	)
	oaiErrorSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "message", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "code", Kind: jsonfacts.KindString},
	)

	oaiImagesProbe = jsonfacts.ExactNames("data", "choices")
)

// ReadResponseFacts handles read response facts.
func (a *Adapter) ReadResponseFacts(body []byte, _ http.Header) (*canonical.Response, bool, error) {
	resp, handled, err := readOpenAIChatResponseFacts(body)
	return jsonfacts.DeclineDuplicates(resp, handled, err)
}

func readOpenAIChatResponseFacts(body []byte) (*canonical.Response, bool, error) {
	if !jsonfacts.Readable(body) {
		return nil, false, nil
	}
	root := gjson.Parse(jsonfacts.BodyView(body))
	probe := jsonfacts.Collect(root, oaiImagesProbe)
	if probe.Get("data").Exists() && !probe.Get("choices").Exists() {
		return nil, false, nil
	}
	f, err := jsonfacts.Validate(root, oaiResponseSpec)
	if err != nil {
		return nil, true, fmt.Errorf("openai decode response: %w", err)
	}
	usage, err := readOAIUsage(f.Get("usage"))
	if err != nil {
		return nil, true, fmt.Errorf("openai decode response: %w", err)
	}
	facts := canonical.ResponseFacts{}
	var webSearchCalls int64
	var finishReason string
	facts.ChoiceCount, err = jsonfacts.EachElement(f.Get("choices"), func(choice gjson.Result) error {
		if err := jsonfacts.ObjectElement(choice); err != nil {
			return err
		}
		cf, err := jsonfacts.Validate(choice, oaiChoiceSpec)
		if err != nil {
			return err
		}
		finishReason = jsonfacts.String(cf.Get("finish_reason"))
		toolCalls, citation, err := readOAIResponseMessage(cf.Get("message"))
		facts.ToolCallCount += toolCalls
		if citation {
			webSearchCalls++
		}
		return err
	})
	if err != nil {
		return nil, true, fmt.Errorf("openai decode response: %w", err)
	}
	if err := oaiResponseErrorEnvelope(f.Get("error")); err != nil {
		return nil, true, err
	}
	id := strings.Clone(jsonfacts.String(f.Get("id")))
	model := strings.Clone(jsonfacts.String(f.Get("model")))
	resp := &canonical.Response{
		Shallow:            true,
		Facts:              facts,
		ID:                 id,
		Model:              model,
		FinalModel:         model,
		ProviderResponseID: id,
		Usage:              canonicalUsageFromOAI(usage),
	}
	resp.Usage.WebSearchCalls += webSearchCalls
	if facts.ChoiceCount > 0 {
		resp.StopReason = mapFinishReason(finishReason)
	}
	return resp, true, nil
}

func readOAIResponseMessage(message gjson.Result) (toolCalls int, citation bool, err error) {
	mf, err := jsonfacts.Validate(message, oaiResponseMessageSpec)
	if err != nil {
		return 0, false, err
	}
	toolCalls, err = jsonfacts.EachElement(mf.Get("tool_calls"), func(call gjson.Result) error {
		if err := jsonfacts.ObjectElement(call); err != nil {
			return err
		}
		tf, err := jsonfacts.Validate(call, oaiResponseToolCallSpec)
		if err != nil {
			return err
		}
		_, err = jsonfacts.Validate(tf.Get("function"), oaiResponseFunctionSpec)
		return err
	})
	if err != nil {
		return 0, false, err
	}
	_, err = jsonfacts.EachElement(mf.Get("annotations"), func(annotation gjson.Result) error {
		annotationType, err := readOAIAnnotation(annotation)
		if annotationType == "url_citation" {
			citation = true
		}
		return err
	})
	return toolCalls, citation, err
}

func readOAIAnnotation(annotation gjson.Result) (string, error) {
	if err := jsonfacts.ObjectElement(annotation); err != nil {
		return "", err
	}
	af, err := jsonfacts.Validate(annotation, oaiAnnotationSpec)
	if err != nil {
		return "", err
	}
	if _, err := jsonfacts.Validate(af.Get("url_citation"), oaiURLCitationSpec); err != nil {
		return "", err
	}
	return jsonfacts.String(af.Get("type")), nil
}

func readOAIUsage(v gjson.Result) (*oaiUsage, error) {
	uf, err := jsonfacts.Validate(v, oaiUsageSpec)
	if err != nil || !v.IsObject() {
		return nil, err
	}
	usage := &oaiUsage{
		PromptTokens:     jsonfacts.Int(uf.Get("prompt_tokens")),
		CompletionTokens: jsonfacts.Int(uf.Get("completion_tokens")),
		TotalTokens:      jsonfacts.Int(uf.Get("total_tokens")),
	}
	prompt := uf.Get("prompt_tokens_details")
	pf, err := jsonfacts.Validate(prompt, oaiPromptDetailsSpec)
	if err != nil {
		return nil, err
	}
	if prompt.IsObject() {
		usage.PromptTokensDetails = &oaiPromptTokensDetails{
			CachedTokens: jsonfacts.Int(pf.Get("cached_tokens")),
			AudioTokens:  jsonfacts.Int(pf.Get("audio_tokens")),
			ImageTokens:  jsonfacts.Int(pf.Get("image_tokens")),
		}
	}
	completion := uf.Get("completion_tokens_details")
	cf, err := jsonfacts.Validate(completion, oaiCompletionDetailsSpec)
	if err != nil {
		return nil, err
	}
	if completion.IsObject() {
		usage.CompletionTokensDetails = &oaiCompletionTokensDetails{
			ReasoningTokens: jsonfacts.Int(cf.Get("reasoning_tokens")),
			AudioTokens:     jsonfacts.Int(cf.Get("audio_tokens")),
		}
	}
	return usage, nil
}

func oaiResponseErrorEnvelope(envelope gjson.Result) error {
	if !envelope.IsObject() {
		return nil
	}
	ef, err := jsonfacts.Validate(envelope, oaiErrorSpec)
	if errors.Is(err, jsonfacts.ErrDuplicateField) {

		return err
	}
	if err != nil {
		return nil
	}
	return fmt.Errorf("openai error: %s: %s", jsonfacts.String(ef.Get("type")), jsonfacts.String(ef.Get("message")))
}
