// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package openairesponses provides openairesponses primitives.
package openairesponses

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const pkgPath = "pkg/convert/openai_responses."

type Dialect struct {
	Namespace string

	ReasoningTrait string

	StrictDefault bool

	AllowedToolChoice bool

	InputImageDetail string
}

var OpenAI = Dialect{Namespace: "openai", ReasoningTrait: "openai.reasoning", StrictDefault: true, AllowedToolChoice: true, InputImageDetail: "auto"}

func (d Dialect) option(x *structure.Exchange, key string) gjson.Result {
	return x.Canonical.Get("providerOptions." + d.Namespace + "." + key)
}

func (d Dialect) isReasoningModel(x *structure.Exchange) (bool, error) {
	if v := d.option(x, "forceReasoning"); v.Exists() && v.Type != gjson.Null {
		return v.Bool(), nil
	}
	if d.ReasoningTrait == "" {
		return true, nil
	}
	return structure.ModelHasTrait(d.ReasoningTrait, x.Call.Model)
}

func (d Dialect) store(x *structure.Exchange) bool {
	if v := x.Canonical.Get("ext.SessionFacts.store"); v.Exists() && v.Type != gjson.Null {
		return v.Bool()
	}
	if v := d.option(x, "store"); v.Exists() && v.Type != gjson.Null {
		return v.Bool()
	}
	return true
}

func canonicalPrompt(x *structure.Exchange) ([]composite.Message, error) {
	prompt, _, err := x.Canonical.Prompt()
	return prompt, err
}

func (d Dialect) partOption(po map[string]json.RawMessage, key string) gjson.Result {
	return structure.ProviderOption(po, key, d.Namespace)
}

func mustJSON(v any) json.RawMessage {
	b, err := structure.MarshalRaw(v)
	if err != nil {
		panic("openairesponses: " + err.Error())
	}
	return b
}

// ConvertInput handles convert input.
func (d Dialect) ConvertInput(x *structure.Exchange) error {
	prompt, err := canonicalPrompt(x)
	if err != nil {
		return err
	}
	explicitMode := d.option(x, "systemMessageMode").String()
	mode := explicitMode
	if mode == "" {
		reasoning, err := d.isReasoningModel(x)
		if err != nil {
			return err
		}
		mode = "system"
		if reasoning {
			mode = "developer"
		}
	}
	store := d.store(x)
	stateless := statelessHistory(x.Call.Endpoint)
	inlineItems := !store || stateless || x.Call.InlineAssistantItems
	var input []json.RawMessage
	var instructions []string
	for _, m := range prompt {
		switch m.Role {
		case v4.LanguageModelMessageRoleSystem:
			if e := d.partOption(m.ProviderOptions, "reasoningEffortUpdate"); e.Exists() {
				if m.System != "" {
					return &structure.UnsupportedError{Field: "reasoningEffortUpdate", Reason: "Message-level reasoningEffortUpdate requires empty system message content."}
				}
				input = append(input, mustJSON(map[string]any{"type": "configuration_update", "reasoning": map[string]any{"effort": e.String()}}))
				continue
			}
			switch mode {
			case "remove":
				x.Warn(structure.Warning{Type: "other", Message: "system messages are removed for this model"})
			case "system", "developer":
				role := mode
				if explicitMode == "" && m.Ext != nil && m.Ext.MessageSource != nil && m.Ext.MessageSource.Placement == nil {
					switch m.Ext.MessageSource.SourceRole {
					case ext.MessageSourceSourceRoleDeveloper:
						role = "developer"
					case ext.MessageSourceSourceRoleSystem:
						role = "system"
					}
				}
				msg := map[string]any{"role": role, "content": m.System}
				itemOptions := d.applyMessageItemOptions(msg, m.ProviderOptions)
				if explicitMode == "" && !itemOptions && sentAsInstructions(m) {
					// The client sent this text in the request's top-level instructions field. It goes back there, so
					// a request the gateway re-encodes (expanded history, a recomposed turn) has the shape of the
					// client's own request instead of opening its input with one more developer message.
					instructions = append(instructions, m.System)
					continue
				}
				if itemOptions {
					msg["type"] = "message"
					msg["content"] = []map[string]any{{"type": "input_text", "text": m.System}}
				}
				input = append(input, mustJSON(msg))
			default:
				return fmt.Errorf("unsupported system message mode %q", mode)
			}
		case v4.LanguageModelMessageRoleUser:
			content, err := d.encodeUserContent(m.User, endpointCarriesAudio(x.Call.Endpoint))
			if err != nil {
				return err
			}
			msg := map[string]any{"role": "user", "content": content}
			if d.applyMessageItemOptions(msg, m.ProviderOptions) {
				msg["type"] = "message"
			}
			input = append(input, mustJSON(msg))
		case v4.LanguageModelMessageRoleAssistant:
			items, err := d.encodeAssistant(m.Assistant, !inlineItems)
			if err != nil {
				return err
			}
			input = append(input, items...)
		case v4.LanguageModelMessageRoleTool:
			items, err := d.encodeToolResults(x, m.Tool)
			if err != nil {
				return err
			}
			input = append(input, items...)
		default:
			return fmt.Errorf("unsupported role %q", m.Role)
		}
	}
	if inlineItems {
		kept := input[:0]
		dropped := false
		for _, it := range input {
			v := gjson.ParseBytes(it)
			if stateless && v.Get("type").String() == "item_reference" {
				return &structure.UnsupportedError{Field: "input", Reason: "this Responses endpoint requires inline history and cannot resolve item references"}
			}
			if v.Get("type").String() == "reasoning" && v.Get("encrypted_content").String() == "" && !reasoningItemHasPlaintext(v) {
				dropped = true
				continue
			}
			kept = append(kept, it)
		}
		input = kept
		if dropped {
			x.Warn(structure.Warning{Type: "other", Message: "Reasoning parts without encrypted content are not supported when store is false. Skipping reasoning parts."})
		}
	}

	if len(instructions) > 0 {
		if err := x.Wire.Set("instructions", strings.Join(instructions, "\n\n")); err != nil {
			return err
		}
	}
	return x.Wire.SetRaw("input", structure.RawArray(input))
}

// sentAsInstructions reports a system message that carries the top-level instructions field of a Responses
// request (the gateway records where each system text came from; a message built from another format's system
// prompt, or one that sat in the input list, is not one).
func sentAsInstructions(m composite.Message) bool {
	return m.System != "" && m.Ext != nil &&
		m.Ext.SystemBlock != nil && m.Ext.SystemBlock.Carrier == ext.SystemBlockCarrierOpenaiInstructions &&
		m.Ext.MessageSource != nil && m.Ext.MessageSource.Placement != nil
}

func reasoningItemHasPlaintext(item gjson.Result) bool {
	for _, s := range item.Get("summary").Array() {
		if strings.TrimSpace(s.Get("text").String()) != "" {
			return true
		}
	}
	for _, c := range item.Get("content").Array() {
		if c.Get("type").String() != "encrypted_content" && strings.TrimSpace(c.Get("text").String()) != "" {
			return true
		}
	}
	return false
}

func (d Dialect) encodeUserContent(parts []composite.UserPart, audio bool) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(parts))
	for i, p := range parts {
		switch p.Type {
		case v4.LanguageModelMessageUserContentTypeText:
			out = append(out, map[string]any{"type": "input_text", "text": structure.Deref(p.Text)})
		case v4.LanguageModelMessageUserContentTypeFile:
			item, err := d.encodeFile(p.Data, structure.Deref(p.MediaType), p.Filename, p.ProviderOptions, i, audio)
			if err != nil {
				return nil, err
			}
			out = append(out, item)
		default:
			return nil, fmt.Errorf("unsupported user part %q", p.Type)
		}
	}
	return out, nil
}

func (d Dialect) encodeFile(data *v4.SharedFileData, mediaType string, filename *string, po map[string]json.RawMessage, index int, audio bool) (map[string]any, error) {
	if data == nil {
		return nil, fmt.Errorf("file part without data")
	}
	if ref := d.partOption(po, videoReferenceOption); ref.IsObject() {
		var raw map[string]any
		if err := json.Unmarshal([]byte(ref.Raw), &raw); err != nil {
			return nil, err
		}
		return raw, nil
	}
	if structure.TopLevelMediaType(mediaType) == "audio" && audio && d.Namespace == "openai" {
		return d.encodeAudio(data, mediaType, po)
	}
	image := structure.TopLevelMediaType(mediaType) == "image"
	withDetail := func(m map[string]any) map[string]any {
		if dt := d.partOption(po, "imageDetail"); dt.Exists() {
			m["detail"] = dt.String()
		} else if d.InputImageDetail != "" {
			m["detail"] = d.InputImageDetail
		}
		return m
	}
	switch data.Type {
	case v4.SharedFileDataTypeReference:
		id := data.Reference[d.Namespace]
		if image {
			return withDetail(map[string]any{"type": "input_image", "file_id": id}), nil
		}
		return map[string]any{"type": "input_file", "file_id": id}, nil
	case v4.SharedFileDataTypeText:
		return nil, &structure.UnsupportedError{Field: "file", Reason: "text file parts are not supported"}
	case v4.SharedFileDataTypeURL:
		if image {
			return withDetail(map[string]any{"type": "input_image", "image_url": structure.Deref(data.URL)}), nil
		}
		return map[string]any{"type": "input_file", "file_url": structure.Deref(data.URL)}, nil
	}
	if image {
		return withDetail(map[string]any{"type": "input_image", "image_url": structure.DataURL(mediaType, data.Data)}), nil
	}
	if !AcceptsFileMediaType(mediaType) {
		return nil, &structure.UnsupportedError{Field: "file", Reason: "file part media type " + mediaType}
	}
	name := structure.Deref(filename)
	if name == "" {
		name = structure.PartFilename(index, mediaType)
	}
	return map[string]any{"type": "input_file", "filename": name, "file_data": structure.DataURL(mediaType, data.Data)}, nil
}

func (d Dialect) encodeAssistant(parts []composite.AssistantPart, store bool) ([]json.RawMessage, error) {
	var out []json.RawMessage

	reasoning := map[string]int{}
	for _, p := range parts {
		itemID := d.partOption(p.ProviderOptions, "itemId").String()
		switch p.Type {
		case v4.LanguageModelMessageAssistantContentTypeText:
			if store && itemID != "" {
				out = append(out, mustJSON(map[string]any{"type": "item_reference", "id": itemID}))
				continue
			}
			msg := map[string]any{"role": "assistant", "content": structure.Deref(p.Text)}
			if ph := d.partOption(p.ProviderOptions, "phase"); ph.Exists() {
				msg["phase"] = ph.String()
			}
			if md := d.partOption(p.ProviderOptions, "internalChatMessageMetadataPassthrough"); md.Exists() && md.Type != gjson.Null {
				msg["internal_chat_message_metadata_passthrough"] = json.RawMessage(md.Raw)
			}
			if md := d.partOption(p.ProviderOptions, "itemMetadata"); md.Exists() && md.Type != gjson.Null {
				msg["metadata"] = json.RawMessage(md.Raw)
			}
			if ec := d.partOption(p.ProviderOptions, "itemEncryptedContent"); ec.Type == gjson.String && ec.Str != "" {
				msg["encrypted_content"] = ec.Str
			}
			out = append(out, mustJSON(msg))
		case v4.LanguageModelMessageAssistantContentTypeToolCall:
			if structure.Deref(p.ProviderExecuted) {
				if store && itemID != "" {
					out = append(out, mustJSON(map[string]any{"type": "item_reference", "id": itemID}))
				}
				continue
			}
			if d.partOption(p.ProviderOptions, "custom").Bool() {
				item := map[string]any{"type": "custom_tool_call", "call_id": structure.Deref(p.ToolCallID), "name": structure.Deref(p.ToolName), "input": customInput(p.Input)}
				if itemID != "" {
					item["id"] = itemID
				}
				if ns := d.partOption(p.ProviderOptions, "namespace"); ns.Exists() && ns.String() != "" {
					item["namespace"] = ns.String()
				}
				d.applyToolCallItemOptions(item, p.ProviderOptions)
				out = append(out, mustJSON(item))
				continue
			}
			item := map[string]any{"type": "function_call", "call_id": structure.Deref(p.ToolCallID), "name": structure.Deref(p.ToolName), "arguments": serializeArguments(p.Input)}
			if itemID != "" {
				item["id"] = itemID
			}
			if ns := d.partOption(p.ProviderOptions, "namespace"); ns.Exists() {
				item["namespace"] = ns.String()
			}
			d.applyToolCallItemOptions(item, p.ProviderOptions)
			out = append(out, mustJSON(item))
		case v4.LanguageModelMessageAssistantContentTypeReasoning:
			if itemID == "" {

				continue
			}
			summary := []map[string]any{}
			if t := structure.Deref(p.Text); t != "" {
				summary = append(summary, map[string]any{"type": "summary_text", "text": t})
			}
			if idx, ok := reasoning[itemID]; ok && idx < len(out) {
				prev := gjson.ParseBytes(out[idx])
				if prev.Get("type").String() == "item_reference" {

					continue
				}
				var merged []any
				if err := json.Unmarshal([]byte(prev.Get("summary").Raw), &merged); err != nil {
					return nil, err
				}
				for _, s := range summary {
					merged = append(merged, s)
				}
				w := &structure.Wire{Body: out[idx]}
				if err := w.Set("summary", merged); err != nil {
					return nil, err
				}
				out[idx] = w.Body
				continue
			}
			if store {
				out = append(out, mustJSON(map[string]any{"type": "item_reference", "id": itemID}))
				reasoning[itemID] = len(out) - 1
				continue
			}
			item := map[string]any{"type": "reasoning", "id": itemID, "summary": summary}
			if ec := d.partOption(p.ProviderOptions, "reasoningEncryptedContent"); ec.Type == gjson.String {
				item["encrypted_content"] = ec.Str
			}
			out = append(out, mustJSON(item))
			reasoning[itemID] = len(out) - 1
		case v4.LanguageModelMessageAssistantContentTypeCustom:

			if !strings.HasPrefix(structure.Deref(p.Kind), d.Namespace+".") {
				continue
			}

			if text := d.partOption(p.ProviderOptions, "itemJSON"); text.Type == gjson.String {
				item := gjson.Parse(text.Str)
				if !gjson.Valid(text.Str) || !item.IsObject() {
					return nil, fmt.Errorf("custom part %q: itemJSON is not a JSON object", structure.Deref(p.Kind))
				}
				if store && item.Get("id").String() != "" {
					out = append(out, mustJSON(map[string]any{"type": "item_reference", "id": item.Get("id").String()}))
					continue
				}
				out = append(out, json.RawMessage(text.Str))
				continue
			}
			if raw := d.partOption(p.ProviderOptions, "item"); raw.IsObject() {
				if store && raw.Get("id").String() != "" {
					out = append(out, mustJSON(map[string]any{"type": "item_reference", "id": raw.Get("id").String()}))
					continue
				}
				out = append(out, json.RawMessage(raw.Raw))
			}
		}
	}
	return out, nil
}

func customInput(input json.RawMessage) string {
	v := gjson.ParseBytes(input)
	if v.Type == gjson.String {
		return v.Str
	}
	return v.Raw
}

func serializeArguments(input json.RawMessage) string {
	if len(input) == 0 {
		return "{}"
	}
	if v := gjson.ParseBytes(input); v.Type == gjson.String {
		return v.Str
	}
	return string(input)
}

func (d Dialect) toolResultContentItem(x *structure.Exchange, it v4.LanguageModelToolResultOutputContentValue, custom bool) map[string]any {
	unsupported := "unsupported tool content part type: "
	if custom {
		unsupported = "unsupported custom tool content part type: "
	}
	switch it.Type {
	case v4.LanguageModelToolResultOutputContentValueTypeText:
		return map[string]any{"type": "input_text", "text": structure.Deref(it.Text)}
	case v4.LanguageModelToolResultOutputContentValueTypeFile:
		mt := structure.Deref(it.MediaType)
		image := structure.TopLevelMediaType(mt) == "image"
		withDetail := func(m map[string]any) map[string]any {
			if detail := d.partOption(it.ProviderOptions, "imageDetail"); detail.Exists() {
				m["detail"] = json.RawMessage(detail.Raw)
			}
			return m
		}
		switch it.Data.Type {
		case v4.SharedFileDataTypeReference:
			if custom {
				break
			}
			fileID := it.Data.Reference[d.Namespace]
			if image {
				return withDetail(map[string]any{"type": "input_image", "file_id": fileID})
			}
			return map[string]any{"type": "input_file", "file_id": fileID}
		case v4.SharedFileDataTypeData:
			if image {
				return withDetail(map[string]any{"type": "input_image", "image_url": structure.DataURL(mt, it.Data.Data)})
			}
			name := structure.Deref(it.Filename)
			if name == "" {
				name = "data"
			}
			return map[string]any{"type": "input_file", "filename": name, "file_data": structure.DataURL(mt, it.Data.Data)}
		case v4.SharedFileDataTypeURL:
			if image {
				return withDetail(map[string]any{"type": "input_image", "image_url": structure.Deref(it.Data.URL)})
			}
			return map[string]any{"type": "input_file", "file_url": structure.Deref(it.Data.URL)}
		}
		x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("%s%s with data type: %s", unsupported, it.Type, it.Data.Type)})
		return nil
	}
	x.Warn(structure.Warning{Type: "other", Message: unsupported + string(it.Type)})
	return nil
}

func (d Dialect) toolResultOutput(x *structure.Exchange, o *v4.LanguageModelToolResultOutput, custom bool) (any, error) {
	switch o.Type {
	case v4.LanguageModelToolResultOutputTypeText:
		var s string
		if err := json.Unmarshal(o.Value, &s); err != nil {
			return nil, fmt.Errorf("tool result %s value: %w", o.Type, err)
		}
		return s, nil
	case v4.LanguageModelToolResultOutputTypeErrorText, v4.LanguageModelToolResultOutputTypeErrorJSON:
		return structure.ToolErrorText(o.Value)
	case v4.LanguageModelToolResultOutputTypeExecutionDenied:
		if o.Reason != nil {
			return *o.Reason, nil
		}
		return "Tool call execution denied.", nil
	case v4.LanguageModelToolResultOutputTypeJSON:
		return string(o.Value), nil
	case v4.LanguageModelToolResultOutputTypeContent:
		items, err := composite.ToolResultContent(o)
		if err != nil {
			return nil, err
		}
		out := []map[string]any{}
		for _, it := range items {
			if v := d.toolResultContentItem(x, it, custom); v != nil {
				out = append(out, v)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported tool result output %q", o.Type)
}

func (d Dialect) encodeToolResults(x *structure.Exchange, parts []composite.ToolPart) ([]json.RawMessage, error) {
	var out []json.RawMessage
	for _, p := range parts {
		if p.Type != v4.LanguageModelMessageToolContentTypeToolResult || p.Output == nil {
			continue
		}
		custom := d.partOption(p.ProviderOptions, "custom").Bool()
		output, err := d.toolResultOutput(x, p.Output, custom)
		if err != nil {
			return nil, err
		}
		typ := "function_call_output"
		if custom {
			typ = "custom_tool_call_output"
		}
		item := map[string]any{"type": typ, "output": output}
		if callID := structure.Deref(p.ToolCallID); strings.TrimSpace(callID) != "" {
			item["call_id"] = callID
		}
		if id := d.partOption(p.ProviderOptions, "itemId").String(); id != "" {
			item["id"] = id
		}
		if name := d.partOption(p.ProviderOptions, "name").String(); name != "" {
			item["name"] = name
		}
		if ns := d.partOption(p.ProviderOptions, "namespace").String(); ns != "" {
			item["namespace"] = ns
		}
		if ec := d.partOption(p.ProviderOptions, "itemEncryptedContent"); ec.Type == gjson.String && ec.Str != "" {
			item["encrypted_content"] = ec.Str
		}
		out = append(out, mustJSON(item))
	}
	return out, nil
}

// DecodeInput decodes input from wire format.
func (d Dialect) DecodeInput(x *structure.Exchange) error {
	var prompt []composite.Message
	if ins := x.Wire.Get("instructions"); ins.Type == gjson.String && ins.Str != "" {
		prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: ins.Str})
	}
	in := x.Wire.Get("input")
	inputPath := "input"
	if !in.Exists() {

		in, inputPath = x.Wire.Get("messages"), "messages"
	}
	if in.Type == gjson.String {
		prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleUser, User: []composite.UserPart{userText(in.Str)}})
		return setPrompt(x, prompt)
	}
	if !in.IsArray() {
		if in.Exists() && in.Type != gjson.Null {
			x.Tolerate(inputPath, structure.TolerateDropped)
		}
		return setPrompt(x, prompt)
	}
	toolNames := map[string]string{}
	customCalls := map[string]bool{}
	appendAssistant := func(p composite.AssistantPart) {
		if n := len(prompt); n > 0 && prompt[n-1].Role == v4.LanguageModelMessageRoleAssistant {
			prompt[n-1].Assistant = append(prompt[n-1].Assistant, p)
			return
		}
		prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: []composite.AssistantPart{p}})
	}
	appendTool := func(p composite.ToolPart) {
		if n := len(prompt); n > 0 && prompt[n-1].Role == v4.LanguageModelMessageRoleTool {
			prompt[n-1].Tool = append(prompt[n-1].Tool, p)
			return
		}
		prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleTool, Tool: []composite.ToolPart{p}})
	}
	for i, it := range in.Array() {
		path := fmt.Sprintf("%s[%d]", inputPath, i)
		if !it.IsObject() {
			x.Tolerate(path, structure.TolerateDropped)
			continue
		}
		typ := it.Get("type").String()
		if typ == "" || typ == "message" {
			msgs, parts, err := d.decodeMessage(x, path, it)
			if err != nil {
				return err
			}
			prompt = append(prompt, msgs...)
			for _, p := range parts {
				appendAssistant(p)
			}
			continue
		}
		po := map[string]any{}
		if id := it.Get("id").String(); id != "" {
			po["itemId"] = id
		}
		switch typ {
		case "function_call", "custom_tool_call":
			callID, name := it.Get("call_id").String(), it.Get("name").String()
			toolNames[callID] = name
			var input json.RawMessage
			if typ == "custom_tool_call" {
				customCalls[callID] = true
				po["custom"] = true
				input = mustJSON(it.Get("input").String())
			} else {
				parsed, verbatim := structure.ToolArgumentsInput(it.Get("arguments").String())
				if verbatim {
					x.Warn(structure.Warning{Type: "compatibility", Feature: structure.FeatureToolArgumentsVerbatim, Details: path + ".arguments"})
				}
				input = parsed
			}
			if ns := it.Get("namespace"); ns.Exists() && ns.Type != gjson.Null {
				po["namespace"] = ns.String()
			}
			if ec := it.Get("encrypted_content"); ec.Type == gjson.String && ec.Str != "" {
				po["itemEncryptedContent"] = ec.Str
			}
			if efa := it.Get("encrypted_function_args"); efa.Exists() && efa.Type != gjson.Null {
				po["encryptedFunctionArgs"] = json.RawMessage(efa.Raw)
			}
			if md := it.Get("internal_chat_message_metadata_passthrough"); md.Exists() && md.Type != gjson.Null {
				po["internalChatMessageMetadataPassthrough"] = json.RawMessage(md.Raw)
			}
			if md := it.Get("metadata"); md.Exists() && md.Type != gjson.Null {
				po["itemMetadata"] = json.RawMessage(md.Raw)
			}
			opts, err := d.options(po)
			if err != nil {
				return err
			}
			appendAssistant(composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
				Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: structure.Ptr(callID), ToolName: structure.Ptr(name), Input: input, ProviderOptions: opts,
			}})
		case "function_call_output", "custom_tool_call_output":
			callID := it.Get("call_id").String()
			if strings.TrimSpace(callID) == "" {
				callID = ""
			}
			output, err := d.decodeToolOutput(x, path+".output", it.Get("output"))
			if err != nil {
				return err
			}
			if typ == "custom_tool_call_output" {
				po["custom"] = true
			}
			if callID != "" {
				delete(po, "itemId")
			}
			if name := it.Get("name").String(); name != "" {
				po["name"] = name
			}
			if ns := it.Get("namespace").String(); ns != "" {
				po["namespace"] = ns
			}
			if ec := it.Get("encrypted_content"); ec.Type == gjson.String && ec.Str != "" {
				po["itemEncryptedContent"] = ec.Str
			}
			opts, err := d.options(po)
			if err != nil {
				return err
			}
			toolName := toolNames[callID]
			if toolName == "" {
				toolName = it.Get("name").String()
			}
			appendTool(composite.ToolPart{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
				Type: v4.LanguageModelMessageToolContentTypeToolResult, ToolCallID: structure.Ptr(callID), ToolName: structure.Ptr(toolName), Output: output, ProviderOptions: opts,
			}})
		case "reasoning":
			if ec := it.Get("encrypted_content"); ec.Type == gjson.String {
				po["reasoningEncryptedContent"] = ec.Str
			}
			texts := reasoningTexts(it)
			opts, err := d.options(po)
			if err != nil {
				return err
			}
			for _, t := range texts {
				appendAssistant(composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type: v4.LanguageModelMessageAssistantContentTypeReasoning, Text: structure.Ptr(t), ProviderOptions: opts,
				}})
			}
		default:
			po["item"] = json.RawMessage(it.Raw)
			opts, err := d.options(po)
			if err != nil {
				return err
			}
			appendAssistant(composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
				Type: v4.LanguageModelMessageAssistantContentTypeCustom, Kind: structure.Ptr(d.Namespace + "." + typ), ProviderOptions: opts,
			}})
		}
	}
	return setPrompt(x, prompt)
}

func setPrompt(x *structure.Exchange, prompt []composite.Message) error {
	if prompt == nil {
		prompt = []composite.Message{}
	}
	return x.Canonical.SetPrompt(prompt)
}

func (d Dialect) options(kv map[string]any) (map[string]json.RawMessage, error) {
	if len(kv) == 0 {
		return nil, nil
	}
	raw, err := structure.MarshalRaw(kv)
	if err != nil {
		return nil, err
	}
	return map[string]json.RawMessage{d.Namespace: raw}, nil
}

func userText(s string) composite.UserPart {
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(s)}}
}

func partText(p gjson.Result) string {
	if t := p.Get("text"); t.Type == gjson.String {
		return t.Str
	}
	if r := p.Get("refusal"); r.Type == gjson.String {
		return r.Str
	}
	return p.Raw
}

func contentText(x *structure.Exchange, path string, c gjson.Result) string {
	if c.Type == gjson.String {
		return c.Str
	}
	if c.Exists() && c.Type != gjson.Null && !c.IsArray() {
		x.Tolerate(path, structure.TolerateAsText)
		return partText(c)
	}
	var sb strings.Builder
	for j, p := range c.Array() {
		switch p.Get("type").String() {
		case "input_text", "output_text", "text", "refusal":
			sb.WriteString(p.Get("text").String() + p.Get("refusal").String())
		default:
			x.Tolerate(fmt.Sprintf("%s[%d]", path, j), structure.TolerateAsText)
			sb.WriteString(partText(p))
		}
	}
	return sb.String()
}

func decodeMessageItemOptions(it gjson.Result) map[string]any {
	po := map[string]any{}
	if id := it.Get("id").String(); id != "" {
		po["itemId"] = id
	}
	if md := it.Get("internal_chat_message_metadata_passthrough"); md.Exists() && md.Type != gjson.Null {
		po["internalChatMessageMetadataPassthrough"] = json.RawMessage(md.Raw)
	}
	if md := it.Get("metadata"); md.Exists() && md.Type != gjson.Null {
		po["itemMetadata"] = json.RawMessage(md.Raw)
	}
	if ec := it.Get("encrypted_content"); ec.Type == gjson.String && ec.Str != "" {
		po["itemEncryptedContent"] = ec.Str
	}
	return po
}

func (d Dialect) applyMessageItemOptions(msg map[string]any, po map[string]json.RawMessage) bool {
	has := false
	if id := d.partOption(po, "itemId").String(); id != "" {
		msg["id"] = id
		has = true
	}
	if md := d.partOption(po, "internalChatMessageMetadataPassthrough"); md.Exists() && md.Type != gjson.Null {
		msg["internal_chat_message_metadata_passthrough"] = json.RawMessage(md.Raw)
		has = true
	}
	if md := d.partOption(po, "itemMetadata"); md.Exists() && md.Type != gjson.Null {
		msg["metadata"] = json.RawMessage(md.Raw)
		has = true
	}
	if ec := d.partOption(po, "itemEncryptedContent"); ec.Type == gjson.String && ec.Str != "" {
		msg["encrypted_content"] = ec.Str
		has = true
	}
	return has
}

func (d Dialect) applyToolCallItemOptions(item map[string]any, po map[string]json.RawMessage) {
	if md := d.partOption(po, "internalChatMessageMetadataPassthrough"); md.Exists() && md.Type != gjson.Null {
		item["internal_chat_message_metadata_passthrough"] = json.RawMessage(md.Raw)
	}
	if md := d.partOption(po, "itemMetadata"); md.Exists() && md.Type != gjson.Null {
		item["metadata"] = json.RawMessage(md.Raw)
	}
	if ec := d.partOption(po, "itemEncryptedContent"); ec.Type == gjson.String && ec.Str != "" {
		item["encrypted_content"] = ec.Str
	}
	if efa := d.partOption(po, "encryptedFunctionArgs"); efa.Exists() && efa.Type != gjson.Null {
		item["encrypted_function_args"] = json.RawMessage(efa.Raw)
	}
}

func (d Dialect) decodeMessage(x *structure.Exchange, path string, it gjson.Result) ([]composite.Message, []composite.AssistantPart, error) {
	c := it.Get("content")
	role := it.Get("role").String()
	switch role {
	case "system", "developer", "user", "assistant":
	default:
		x.Tolerate(path+".role", structure.TolerateRoleAsUser)
		role = "user"
	}
	switch role {
	case "system", "developer":
		text := contentText(x, path+".content", c)
		carrier := ext.SystemBlockCarrierMessageSystem
		if role == "developer" {
			carrier = ext.SystemBlockCarrierMessageDeveloper
		}
		opts, err := d.options(decodeMessageItemOptions(it))
		if err != nil {
			return nil, nil, err
		}
		return []composite.Message{{
			Role:            v4.LanguageModelMessageRoleSystem,
			System:          text,
			ProviderOptions: opts,
			Ext: &composite.MessageExt{
				MessageSource: &ext.MessageSource{SourceRole: ext.MessageSourceSourceRole(role)},
				SystemBlock:   &ext.SystemBlock{Carrier: carrier, Text: text},
			},
		}}, nil, nil
	case "user":
		opts, err := d.options(decodeMessageItemOptions(it))
		if err != nil {
			return nil, nil, err
		}
		if c.Type == gjson.String {
			return []composite.Message{{Role: v4.LanguageModelMessageRoleUser, User: []composite.UserPart{userText(c.Str)}, ProviderOptions: opts}}, nil, nil
		}
		if c.Exists() && c.Type != gjson.Null && !c.IsArray() {
			x.Tolerate(path+".content", structure.TolerateAsText)
			return []composite.Message{{Role: v4.LanguageModelMessageRoleUser, User: []composite.UserPart{userText(partText(c))}, ProviderOptions: opts}}, nil, nil
		}
		var parts []composite.UserPart
		for j, p := range c.Array() {
			part, ok, err := d.decodeUserPart(x, fmt.Sprintf("%s.content[%d]", path, j), p)
			if err != nil {
				return nil, nil, err
			}
			if ok {
				parts = append(parts, part)
			}
		}
		return []composite.Message{{Role: v4.LanguageModelMessageRoleUser, User: parts, ProviderOptions: opts}}, nil, nil
	default:
		text := contentText(x, path+".content", c)
		po := decodeMessageItemOptions(it)
		if ph := it.Get("phase"); ph.Exists() {
			po["phase"] = ph.String()
		}
		opts, err := d.options(po)
		if err != nil {
			return nil, nil, err
		}
		return nil, []composite.AssistantPart{{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type: v4.LanguageModelMessageAssistantContentTypeText, Text: structure.Ptr(text), ProviderOptions: opts,
		}}}, nil
	}
}

func (d Dialect) decodeUserPart(x *structure.Exchange, path string, p gjson.Result) (composite.UserPart, bool, error) {
	file := func(mt string, data v4.SharedFileData, filename string) composite.UserPart {
		up := composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
			Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr(mt), Data: &data,
		}}
		if filename != "" {
			up.Filename = structure.Ptr(filename)
		}
		return up
	}
	switch p.Get("type").String() {
	case "input_text", "text":
		return userText(p.Get("text").String()), true, nil
	case "input_image":

		var part composite.UserPart
		switch {
		case p.Get("file_id").Type == gjson.String:
			part = file("image/*", v4.SharedFileData{Type: v4.SharedFileDataTypeReference, Reference: map[string]string{d.Namespace: p.Get("file_id").String()}}, "")
		default:
			imageURL := p.Get("image_url")
			if imageURL.IsObject() {
				imageURL = imageURL.Get("url")
			}
			url := imageURL.String()
			if mt, data, ok := structure.SplitNativeDataURI(url); ok {
				part = file(mt, v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, "")
			} else {
				part = file("image/*", v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(url)}, "")
			}
		}
		if dt := partDetail(p); dt.Type == gjson.String {
			opts, err := d.options(map[string]any{"imageDetail": dt.String()})
			if err != nil {
				return composite.UserPart{}, false, err
			}
			part.ProviderOptions = opts
		}
		return part, true, nil
	case "input_file":
		name := p.Get("filename").String()
		uri := p.Get("file_url")
		fileID := p.Get("file_id")
		fileData := p.Get("file_data").String()
		isInline := uri.Type == gjson.String && structure.IsDataURI(uri.Str)
		if isInline && (fileID.Str != "" || fileData != "") {
			return composite.UserPart{}, false, &structure.InvalidInlineURIError{UnsupportedError: structure.UnsupportedError{
				Field: path + ".file_url", Reason: "inline file URL conflicts with another file carrier",
			}}
		}
		switch {
		case fileID.Type == gjson.String && !isInline:
			return file("application/pdf", v4.SharedFileData{Type: v4.SharedFileDataTypeReference, Reference: map[string]string{d.Namespace: fileID.Str}}, name), true, nil
		case uri.Type == gjson.String:
			mt, data, inline, err := structure.ParseInlineURI(uri.Str, p.Get("mime_type").String(), "", path+".file_url")
			if err != nil {
				return composite.UserPart{}, false, err
			}
			if inline {
				part := file(mt, v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, name)
				if dt := partDetail(p); dt.Type == gjson.String {
					part.ProviderOptions, err = d.options(map[string]any{"imageDetail": dt.String()})
				}
				return part, true, err
			}
			return file("application/pdf", v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(uri.Str)}, name), true, nil
		}
		mt, data, ok := structure.ParseDataURL(fileData)
		if !ok && d.Namespace == "xai" {
			mt = p.Get("mime_type").String()
			if mt != "" {
				data, ok = structure.CanonicalBase64(fileData)
			}
		}
		if !ok {

			x.Tolerate(path+".file_data", structure.TolerateDropped)
			return composite.UserPart{}, false, nil
		}
		return file(mt, v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, name), true, nil
	case "input_audio":
		return d.decodeInputAudio(path, p, file)
	case "input_video_reference":
		return d.decodeVideoReference(p, file)
	default:
		x.Tolerate(path, structure.TolerateAsText)
		return userText(partText(p)), true, nil
	}
}

func partDetail(part gjson.Result) gjson.Result {
	if detail := part.Get("detail"); detail.Exists() {
		return detail
	}
	return part.Get("image_url.detail")
}

func (d Dialect) decodeToolOutput(x *structure.Exchange, path string, o gjson.Result) (*v4.LanguageModelToolResultOutput, error) {
	if o.Type == gjson.String {
		return &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeText, Value: mustJSON(o.Str)}, nil
	}
	if !o.Exists() {
		x.Tolerate(path, structure.TolerateAsText)
		return &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeText, Value: mustJSON("")}, nil
	}
	if !o.IsArray() {
		return &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeJSON, Value: json.RawMessage(o.Raw)}, nil
	}
	values := []v4.LanguageModelToolResultOutputContentValue{}
	text := func(s string) v4.LanguageModelToolResultOutputContentValue {
		return v4.LanguageModelToolResultOutputContentValue{Type: v4.LanguageModelToolResultOutputContentValueTypeText, Text: structure.Ptr(s)}
	}
	encrypted := false
	for j, p := range o.Array() {
		itemPath := fmt.Sprintf("%s[%d]", path, j)
		switch p.Get("type").String() {
		case "encrypted_content":
			encrypted = true
		case "input_text", "output_text", "text":
			values = append(values, text(p.Get("text").String()))
		case "input_image", "input_file":
			up, ok, err := d.decodeUserPart(x, itemPath, p)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			values = append(values, v4.LanguageModelToolResultOutputContentValue{
				Type: v4.LanguageModelToolResultOutputContentValueTypeFile, Data: up.Data, MediaType: up.MediaType, Filename: up.Filename, ProviderOptions: up.ProviderOptions,
			})
		default:
			x.Tolerate(itemPath, structure.TolerateAsText)
			values = append(values, text(partText(p)))
		}
	}
	if encrypted && len(values) == 0 {
		values = append(values, text(composite.UnavailableToolOutputText))
	}
	return &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeContent, Value: mustJSON(values)}, nil
}
