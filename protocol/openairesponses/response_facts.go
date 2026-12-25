package openairesponses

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
	responsesObjectSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "object", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "model", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "status", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "previous_response_id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "output", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "usage", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "incomplete_details", Kind: jsonfacts.KindObject},

		jsonfacts.F{Name: "tools", Kind: jsonfacts.KindArray},
	)
	responsesIncompleteSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "reason", Kind: jsonfacts.KindString})

	responsesOutputItemSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "role", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "status", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "content", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "tool_calls", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "result", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "call_id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "arguments", Kind: jsonfacts.KindStringOrContainer},
		jsonfacts.F{Name: "summary", Kind: jsonfacts.KindAny},
		jsonfacts.F{Name: "encrypted_content", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "size", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "quality", Kind: jsonfacts.KindString},

		jsonfacts.F{Name: "input", Kind: jsonfacts.KindStringOrContainer},
		jsonfacts.F{Name: "namespace", Kind: jsonfacts.KindString},
	)
	responsesOutputContentSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "text", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "annotations", Kind: jsonfacts.KindArray},
	)

	responsesAnnotationSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "url", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "title", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "start_index", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "end_index", Kind: jsonfacts.KindInt},
	)
	responsesOutputToolCallSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "function", Kind: jsonfacts.KindObject},
	)
	responsesOutputFunctionSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "arguments", Kind: jsonfacts.KindString},
	)
	responsesUsageSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "input_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "output_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "total_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "input_tokens_details", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "output_tokens_details", Kind: jsonfacts.KindObject},
	)
	responsesInputDetailsSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "cached_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "image_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "audio_tokens", Kind: jsonfacts.KindInt},
	)
	responsesOutputDetailsSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "reasoning_tokens", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "audio_tokens", Kind: jsonfacts.KindInt},
	)

	responsesBillingToolSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "size", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "quality", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "model", Kind: jsonfacts.KindString},
	)
)

func responsesBillingItemOf(f *jsonfacts.Fields) responsesBillingItem {
	return responsesBillingItem{
		Type:    jsonfacts.String(f.Get("type")),
		Size:    jsonfacts.String(f.Get("size")),
		Quality: jsonfacts.String(f.Get("quality")),
		Result:  jsonfacts.String(f.Get("result")),
	}
}

func readResponsesBillingTool(tool gjson.Result) (responsesBillingTool, error) {
	if err := jsonfacts.ObjectElement(tool); err != nil {
		return responsesBillingTool{}, err
	}
	tf, err := jsonfacts.Validate(tool, responsesBillingToolSpec)
	if err != nil {
		return responsesBillingTool{}, err
	}
	out := responsesBillingTool{
		Type:    jsonfacts.String(tf.Get("type")),
		Size:    jsonfacts.String(tf.Get("size")),
		Quality: jsonfacts.String(tf.Get("quality")),
		Model:   jsonfacts.String(tf.Get("model")),
	}
	return out, nil
}

var errResponsesSummaryUndecodable = errors.New("reasoning summary is not a summary part array")

// ReadResponseFacts handles read response facts.
func (a *Adapter) ReadResponseFacts(body []byte, _ http.Header) (*canonical.Response, bool, error) {
	resp, handled, err := readResponsesResponseFacts(body)
	return jsonfacts.DeclineDuplicates(resp, handled, err)
}

func readResponsesResponseFacts(body []byte) (*canonical.Response, bool, error) {
	if !jsonfacts.Readable(body) {
		return nil, false, nil
	}
	root := gjson.Parse(jsonfacts.BodyView(body))
	f, err := jsonfacts.Validate(root, responsesObjectSpec)
	if err != nil {
		return nil, true, fmt.Errorf("decode openai responses response: %w", err)
	}
	usage, err := readResponsesUsage(f.Get("usage"))
	if err != nil {
		return nil, true, fmt.Errorf("decode openai responses response: %w", err)
	}
	incomplete, err := jsonfacts.Validate(f.Get("incomplete_details"), responsesIncompleteSpec)
	if err != nil {
		return nil, true, fmt.Errorf("decode openai responses response: %w", err)
	}
	view := responsesBillingView{Usage: usage}
	var facts canonical.ResponseFacts
	hasBlock := false
	var outputTypes []string
	_, err = jsonfacts.EachElement(f.Get("output"), func(item gjson.Result) error {
		if err := jsonfacts.ObjectElement(item); err != nil {
			return err
		}
		itf, err := jsonfacts.Validate(item, responsesOutputItemSpec)
		if err != nil {
			return err
		}
		billingItem := responsesBillingItemOf(&itf)
		outputTypes = append(outputTypes, billingItem.Type)
		view.Output = append(view.Output, billingItem)
		blocks, toolCalls, err := responsesOutputItemFacts(billingItem.Type, &itf)
		hasBlock = hasBlock || blocks
		facts.ToolCallCount += toolCalls
		return err
	})
	if errors.Is(err, errResponsesSummaryUndecodable) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, fmt.Errorf("decode openai responses response: %w", err)
	}
	_, err = jsonfacts.EachElement(f.Get("tools"), func(tool gjson.Result) error {
		billingTool, err := readResponsesBillingTool(tool)
		if err != nil {
			return err
		}
		view.Tools = append(view.Tools, billingTool)
		return nil
	})
	if err != nil {
		return nil, true, fmt.Errorf("decode openai responses usage: %w", err)
	}
	if hasBlock {
		facts.ChoiceCount = 1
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
		Usage:              canonicalUsageFromView(view),
		StopReason:         responsesStopReason(jsonfacts.String(f.Get("status")), jsonfacts.String(incomplete.Get("reason")), outputTypes),
	}
	if prev := strings.TrimSpace(jsonfacts.String(f.Get("previous_response_id"))); prev != "" {
		resp.Session.PreviousResponseID = strings.Clone(prev)
	}
	return resp, true, nil
}

func responsesOutputItemFacts(itemType string, itf *jsonfacts.Fields) (block bool, toolCalls int, err error) {
	var outputText, reasoningText bool
	if _, err := jsonfacts.EachElement(itf.Get("content"), func(part gjson.Result) error {
		if err := jsonfacts.ObjectElement(part); err != nil {
			return err
		}
		pf, err := jsonfacts.Validate(part, responsesOutputContentSpec)
		if err != nil {
			return err
		}
		partType, text := jsonfacts.String(pf.Get("type")), jsonfacts.String(pf.Get("text"))
		outputText = outputText || partType == "output_text"
		reasoningText = reasoningText || (text != "" && (partType == "reasoning_text" || partType == "text"))
		if (itemType == "message" || itemType == "") && partType == "output_text" {

			_, err = jsonfacts.EachElement(pf.Get("annotations"), func(annotation gjson.Result) error {
				if err := jsonfacts.ObjectElement(annotation); err != nil {
					return err
				}
				_, err := jsonfacts.Validate(annotation, responsesAnnotationSpec)
				return err
			})
		}
		return err
	}); err != nil {
		return false, 0, err
	}
	calls, err := jsonfacts.EachElement(itf.Get("tool_calls"), func(call gjson.Result) error {
		if err := jsonfacts.ObjectElement(call); err != nil {
			return err
		}
		cf, err := jsonfacts.Validate(call, responsesOutputToolCallSpec)
		if err != nil {
			return err
		}
		_, err = jsonfacts.Validate(cf.Get("function"), responsesOutputFunctionSpec)
		return err
	})
	if err != nil {
		return false, 0, err
	}
	switch itemType {
	case "message", "":
		return outputText, 0, nil
	case "reasoning":
		summaryParts, err := responsesSummaryPartCount(itf.Get("summary"))
		if err != nil {
			return false, 0, err
		}
		return reasoningText || summaryParts > 0 || jsonfacts.String(itf.Get("encrypted_content")) != "", 0, nil
	case "image_generation_call":
		return strings.TrimSpace(jsonfacts.String(itf.Get("result"))) != "", 0, nil
	case "function_call", "custom_tool_call":
		return true, 1, nil
	case itemTypeCompaction:
		return true, 0, nil
	case "tool_calls":
		return calls > 0, calls, nil
	}
	return false, 0, nil
}

func responsesSummaryPartCount(summary gjson.Result) (int, error) {
	if jsonfacts.IsNullOrMissing(summary) {
		return 0, nil
	}
	if !summary.IsArray() {
		return 0, errResponsesSummaryUndecodable
	}
	n, err := jsonfacts.EachElement(summary, func(part gjson.Result) error {
		if err := jsonfacts.ObjectElement(part); err != nil {
			return err
		}
		_, err := jsonfacts.Validate(part, responsesOutputContentSpec)
		return err
	})
	if err != nil {
		return 0, errResponsesSummaryUndecodable
	}
	return n, nil
}

func readResponsesUsage(v gjson.Result) (responseUsage, error) {
	uf, err := jsonfacts.Validate(v, responsesUsageSpec)
	if err != nil {
		return responseUsage{}, err
	}
	usage := responseUsage{
		InputTokens:  jsonfacts.Int(uf.Get("input_tokens")),
		OutputTokens: jsonfacts.Int(uf.Get("output_tokens")),
		TotalTokens:  jsonfacts.Int(uf.Get("total_tokens")),
	}
	input := uf.Get("input_tokens_details")
	inf, err := jsonfacts.Validate(input, responsesInputDetailsSpec)
	if err != nil {
		return responseUsage{}, err
	}
	if input.IsObject() {
		usage.InputTokensDetails = &responseInputTokensDetails{
			CachedTokens: jsonfacts.Int(inf.Get("cached_tokens")),
			ImageTokens:  jsonfacts.Int(inf.Get("image_tokens")),
			AudioTokens:  jsonfacts.Int(inf.Get("audio_tokens")),
		}
	}
	output := uf.Get("output_tokens_details")
	of, err := jsonfacts.Validate(output, responsesOutputDetailsSpec)
	if err != nil {
		return responseUsage{}, err
	}
	if output.IsObject() {
		usage.OutputTokensDetails = &responseOutputTokensDetails{
			ReasoningTokens: jsonfacts.Int(of.Get("reasoning_tokens")),
			AudioTokens:     jsonfacts.Int(of.Get("audio_tokens")),
		}
	}
	return usage, nil
}
