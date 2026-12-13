// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package decision provides decision primitives.
package decision

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	FormatDecisions      = "openai_decisions"
	FormatSystemOne      = "typesafe_systemone"
	FormatGoogle         = "google_decisions"
	FormatCloudflareClef = "cloudflare_clef"
	FormatProjected      = "projected"
)

const OperationEvaluationCreate = "evaluation.create"

const unnamedQuestionPrefix = "q"

const (
	openAIProviderNamespace   = "openai"
	typeSafeProviderNamespace = "typesafe"
)

// DecodeRequest decodes request from wire format.
func DecodeRequest(format string, body []byte) (*composite.DecisionRequest, string, error) {
	if err := structure.CheckUTF8("request body", body); err != nil {
		return nil, "", fmt.Errorf("evaluation decode request: %w", err)
	}
	if !gjson.ValidBytes(body) {
		return nil, "", fmt.Errorf("evaluation decode request: body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return nil, "", fmt.Errorf("evaluation decode request: body is not a JSON object")
	}
	var (
		req *composite.DecisionRequest
		err error
	)
	switch format {
	case FormatDecisions:
		req, err = decodeDecisionsRequest(root)
	case FormatSystemOne:
		req, err = decodeSystemOneRequest(root)
	case FormatGoogle:
		req, err = decodeGoogleRequest(root)
	case FormatCloudflareClef:
		req, err = decodeCloudflareClefRequest(root)
	default:
		return nil, "", fmt.Errorf("evaluation decode request: unknown format %q", format)
	}
	if err != nil {
		return nil, "", err
	}
	if err := req.Validate(); err != nil {
		return nil, "", fmt.Errorf("evaluation decode request: %w", err)
	}
	return req, root.Get("model").Str, nil
}

// EncodeRequest encodes request into wire format.
func EncodeRequest(format, model string, req *composite.DecisionRequest) ([]byte, error) {
	if req == nil {
		return nil, fmt.Errorf("evaluation encode request: request has no evaluation content")
	}
	switch format {
	case FormatDecisions:
		return encodeDecisionsRequest(model, req)
	case FormatSystemOne:
		return encodeSystemOneRequest(model, req)
	case FormatGoogle:
		return encodeGoogleRequest(model, req)
	case FormatCloudflareClef:
		return encodeCloudflareClefRequest(model, req)
	}
	return nil, fmt.Errorf("evaluation encode request: unknown format %q", format)
}

func textPart(text string) v4.DecisionModelStatePart {
	return v4.DecisionModelStatePart{Type: v4.DecisionModelStatePartTypeText, Text: &text}
}

func imagePart(url string) v4.DecisionModelStatePart {
	part := v4.DecisionModelStatePart{Type: v4.DecisionModelStatePartTypeFile}
	rest, isData := strings.CutPrefix(url, "data:")
	meta, data, found := strings.Cut(rest, ",")
	mediaType, encoding, _ := strings.Cut(meta, ";")
	if isData && found && encoding == "base64" && mediaType != "" {
		part.Data = &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}
		part.MediaType = &mediaType
		return part
	}
	image := "image"
	part.Data = &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: &url}
	part.MediaType = &image
	return part
}

func inlineImage(part v4.DecisionModelStatePart) (data, mediaType string, ok bool) {
	if part.Type != v4.DecisionModelStatePartTypeFile || part.Data == nil || part.Data.Type != v4.SharedFileDataTypeData || part.MediaType == nil {
		return "", "", false
	}
	return part.Data.Data, *part.MediaType, true
}

func choiceValueText(value gjson.Result) string {
	if value.IsBool() {
		return strconv.FormatBool(value.Bool())
	}
	return value.Str
}

func optionalText(s string) json.RawMessage {
	if s == "" {
		return json.RawMessage("null")
	}
	return composite.DecisionText(s)
}

func rawOrNull(v gjson.Result) json.RawMessage {
	if !v.Exists() {
		return json.RawMessage("null")
	}
	return json.RawMessage(v.Raw)
}

func partText(part v4.DecisionModelStatePart) string {
	switch part.Type {
	case v4.DecisionModelStatePartTypeText:
		return *part.Text
	case v4.DecisionModelStatePartTypeJSON:
		if text, err := stringProviderOption(part.ProviderOptions, typeSafeProviderNamespace, optionStateText); err == nil && text != "" {
			return text
		}
		return string(part.Value)
	}
	return ""
}

const optionStateText = "stateText"

// PreserveStateText handles preserve state text.
func PreserveStateText(req *composite.DecisionRequest) {
	for i := range req.State {
		part := &req.State[i]
		if part.Type != v4.DecisionModelStatePartTypeJSON {
			continue
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, part.Value); err != nil || bytes.Equal(compact.Bytes(), part.Value) {
			continue
		}
		part.ProviderOptions = setProviderOption(part.ProviderOptions, typeSafeProviderNamespace, optionStateText, string(part.Value))
	}
}

func providerOption(options map[string]json.RawMessage, namespace, key string) (gjson.Result, error) {
	raw, ok := options[namespace]
	if !ok {
		return gjson.Result{}, nil
	}
	if !gjson.ValidBytes(raw) {
		return gjson.Result{}, fmt.Errorf("evaluation: providerOptions.%s is not valid JSON", namespace)
	}
	return gjson.GetBytes(raw, key), nil
}

func stringProviderOption(options map[string]json.RawMessage, namespace, key string) (string, error) {
	v, err := providerOption(options, namespace, key)
	if err != nil {
		return "", err
	}
	if v.Exists() && v.Type != gjson.String {
		return "", fmt.Errorf("evaluation: providerOptions.%s.%s is not a string", namespace, key)
	}
	return v.Str, nil
}

func openAIOption(options map[string]json.RawMessage, key string) (string, error) {
	return stringProviderOption(options, openAIProviderNamespace, key)
}

func setProviderOption(options map[string]json.RawMessage, namespace, key string, value any) map[string]json.RawMessage {
	members := map[string]json.RawMessage{}
	if raw, ok := options[namespace]; ok {
		if err := json.Unmarshal(raw, &members); err != nil {
			panic(fmt.Sprintf("decision: providerOptions.%s is not an object: %v", namespace, err))
		}
	}
	members[key] = mustJSON(value)
	if options == nil {
		options = map[string]json.RawMessage{}
	}
	options[namespace] = mustJSON(members)
	return options
}

func predicateInstructions(question composite.DecisionQuestion) (string, error) {
	instructions, err := composite.DecisionInputText(question.Instructions)
	if err != nil {
		return "", err
	}
	if question.Type != v4.DecisionModelQuestionTypeBoolean {
		return instructions, nil
	}
	whenTrue, whenFalse, err := question.BooleanCriteria()
	if err != nil {
		return "", err
	}
	trueText, err := composite.DecisionInputText(whenTrue)
	if err != nil {
		return "", err
	}
	falseText, err := composite.DecisionInputText(whenFalse)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(instructions)
	for _, criterion := range []struct{ prefix, text string }{{"True: ", trueText}, {"False: ", falseText}} {
		if criterion.text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(criterion.prefix)
		b.WriteString(criterion.text)
	}
	return b.String(), nil
}

func levelCriterion(level composite.DecisionLevel, labelled bool) (any, error) {
	if !labelled {
		return level.Description, nil
	}
	description, err := composite.DecisionInputText(level.Description)
	if err != nil {
		return nil, err
	}
	switch {
	case description == "":
		return level.Label, nil
	case level.Label == "":
		return description, nil
	}
	return level.Label + ": " + description, nil
}

func questionsMention(questions []composite.DecisionQuestion, needle string) bool {
	quoted := mustJSON(needle)
	inner := quoted[1 : len(quoted)-1]
	for _, question := range questions {
		if bytes.Contains(question.Instructions, inner) || bytes.Contains(question.Criteria, inner) {
			return true
		}
	}
	return false
}
