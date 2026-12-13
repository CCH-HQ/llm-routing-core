// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googleinteractions provides googleinteractions primitives.
package googleinteractions

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath          = "pkg/convert/google_interactions."
	namespace        = "google"
	createV1Endpoint = "google.conversation.interactions.create~v1"
)

const (
	stepUserInput        = "user_input"
	stepModelOutput      = "model_output"
	stepThought          = "thought"
	stepFunctionCall     = "function_call"
	stepProcessingCall   = "processing_call"
	stepProcessingResult = "processing_result"
	blockFunctionResult  = "function_result"
)

var (
	builtinCallSteps = map[string]bool{
		"google_search_call": true, "code_execution_call": true, "url_context_call": true,
		"file_search_call": true, "google_maps_call": true, "mcp_server_tool_call": true,
	}
	builtinResultSteps = map[string]bool{
		"google_search_result": true, "code_execution_result": true, "url_context_result": true,
		"file_search_result": true, "google_maps_result": true, "mcp_server_tool_result": true,
	}

	contentBlockTypes = map[string]bool{
		"text": true, "image": true, "audio": true, "document": true, "video": true, blockFunctionResult: true,
	}
)

func IsContentBlockType(typ string) bool { return contentBlockTypes[typ] }

func isStepOnlyType(typ string) bool {
	switch typ {
	case stepUserInput, stepModelOutput, stepThought, stepFunctionCall:
		return true
	}
	return IsProviderStep(typ)
}

func IsContentBlockTypes(n int, typeAt func(int) string) bool {
	if n == 0 || !contentBlockTypes[typeAt(0)] {
		return false
	}
	for i := range n {
		if isStepOnlyType(typeAt(i)) {
			return false
		}
	}
	return true
}

func IsContentBlockArray(items []gjson.Result) bool {
	return IsContentBlockTypes(len(items), func(i int) string { return items[i].Get("type").String() })
}

func IsProviderStep(typ string) bool {
	return typ == stepProcessingCall || typ == stepProcessingResult || builtinCallSteps[typ] || builtinResultSteps[typ]
}

func builtinToolName(stepType string, step gjson.Result) string {
	if stepType == blockFunctionResult {
		return step.Get("name").String()
	}
	if strings.HasPrefix(stepType, "mcp_server_tool_") {
		if name := step.Get("name").String(); name != "" {
			return name
		}
		return "mcp_server_tool"
	}
	name, _ := strings.CutSuffix(stepType, "_call")
	name, _ = strings.CutSuffix(name, "_result")
	return name
}

type step struct {
	Type      string          `json:"type"`
	Content   []any           `json:"content,omitempty"`
	ID        string          `json:"id,omitempty"`
	CallID    string          `json:"call_id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Signature string          `json:"signature,omitempty"`
	Summary   []any           `json:"summary,omitempty"`
}

type mediaBlock struct {
	Type        string          `json:"type"`
	Data        string          `json:"data,omitempty"`
	URI         string          `json:"uri,omitempty"`
	MimeType    string          `json:"mime_type,omitempty"`
	Resolution  string          `json:"resolution,omitempty"`
	Processing  json.RawMessage `json:"processing,omitempty"`
	Annotations []any           `json:"annotations,omitempty"`
}

type textBlock struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Annotations []any  `json:"annotations,omitempty"`
}

func newText(s string) textBlock { return textBlock{Type: "text", Text: s} }

type functionResult struct {
	Type      string `json:"type"`
	CallID    string `json:"call_id"`
	Name      string `json:"name,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
	Result    any    `json:"result"`
	Signature string `json:"signature,omitempty"`
}

func canonicalPrompt(x *structure.Exchange) ([]composite.Message, error) {
	prompt, _, err := x.Canonical.Prompt()
	return prompt, err
}

func partOption(po map[string]json.RawMessage, key string) gjson.Result {
	return structure.ProviderOption(po, key, namespace)
}

func partSignature(po map[string]json.RawMessage) string {
	for _, key := range []string{"signature", "thoughtSignature"} {
		if s := partOption(po, key).String(); s != "" && s != googlegeneratecontent.SkipThoughtSignature {
			return s
		}
	}
	return ""
}

// ConvertInput handles convert input.
// See https://ai.google.dev/static/api/interactions.openapi.json;v1
func ConvertInput(x *structure.Exchange) error {
	prompt, err := canonicalPrompt(x)
	if err != nil {
		return err
	}
	previous := sessionOption(x, "previousInteractionId").String()
	store := sessionOption(x, "store")
	if previous != "" && store.Exists() && !store.Bool() {
		x.Warn(structure.Warning{Type: "other", Message: "google.interactions: providerOptions.google.previousInteractionId was set together with store: false. These are incoherent (the prior interaction cannot be referenced when nothing was stored on the server); the full history will be sent and previous_interaction_id will still be emitted."})
	} else if previous != "" {
		prompt = compactForPreviousInteraction(prompt, previous)
	}
	resolution := x.Canonical.Get("providerOptions." + namespace + ".mediaResolution").String()
	gemini3 := googlegeneratecontent.UsesGemini3Features(x.Call.Model)
	var systemTexts []string
	var missingSignature []string
	steps := []step{}
	for _, m := range prompt {
		switch m.Role {
		case v4.LanguageModelMessageRoleSystem:
			systemTexts = append(systemTexts, m.System)
		case v4.LanguageModelMessageRoleUser:
			var content []any
			for _, p := range m.User {
				switch p.Type {
				case v4.LanguageModelMessageUserContentTypeText:
					content = append(content, newText(structure.Deref(p.Text)))
				case v4.LanguageModelMessageUserContentTypeFile:
					block, ok := fileBlock(x, p.Data, structure.Deref(p.MediaType), resolution, p.ProviderOptions)
					if ok {
						content = append(content, block)
					}
				}
			}
			if merged := mergeAdjacentText(content); len(merged) > 0 {
				steps = append(steps, step{Type: stepUserInput, Content: merged})
			}
		case v4.LanguageModelMessageRoleAssistant:
			out, missing, err := assistantSteps(x, m.Assistant, resolution, gemini3)
			if err != nil {
				return err
			}
			steps = append(steps, out...)
			missingSignature = append(missingSignature, missing...)
		case v4.LanguageModelMessageRoleTool:
			for _, p := range m.Tool {
				if p.Type != v4.LanguageModelMessageToolContentTypeToolResult {
					x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("google.interactions: unsupported tool message part type %q; part dropped.", p.Type)})
					continue
				}
				fr, err := toolResultBlock(x, structure.Deref(p.ToolCallID), structure.Deref(p.ToolName), p.Output, partOption(p.ProviderOptions, "signature").String())
				if err != nil {
					return err
				}
				if partOption(p.ProviderOptions, "isError").Bool() {
					fr.IsError = true
				}
				rawFR, err := structure.MarshalRaw(fr)
				if err != nil {
					return err
				}
				steps = append(steps, step{Type: "raw", Arguments: rawFR})
			}
		default:
			return fmt.Errorf("unsupported role %q", m.Role)
		}
	}
	if len(missingSignature) > 0 {
		tools := quotedTools(missingSignature)
		x.Warn(structure.Warning{Type: "other", Feature: structure.FeatureThoughtSignaturePlaceholder, Details: strings.Join(tools, ","),
			Message: fmt.Sprintf("google.interactions: replayed %d `function_call` step(s) for a Gemini 3 model without a preceding signed `thought` step (tools: %s). "+
				"Wrote a `thought` step carrying the documented `%s` sentinel before them, as generateContent does on the `functionCall` part. "+
				"See https://ai.google.dev/gemini-api/docs/thinking#signatures.",
				len(missingSignature), strings.Join(tools, ", "), googlegeneratecontent.SkipThoughtSignature)})
	}
	raw, err := structure.MarshalPrompt(steps, x.Canonical.PromptBytes())
	if err != nil {
		return err
	}
	if err := x.Wire.SetRaw("input", raw); err != nil {
		return err
	}
	system := strings.Join(systemTexts, "\n\n")
	option := x.Canonical.Get("providerOptions." + namespace + ".systemInstruction").String()
	switch {
	case system != "" && option != "":
		x.Warn(structure.Warning{Type: "other", Message: "google.interactions: both AI SDK system message and providerOptions.google.systemInstruction were set; using the AI SDK system message."})
	case system == "":
		system = option
	}
	if system == "" {
		return nil
	}
	return x.Wire.Set("system_instruction", system)
}

func assistantSteps(x *structure.Exchange, parts []composite.AssistantPart, resolution string, gemini3 bool) ([]step, []string, error) {
	var out []step
	var pending []any
	var missing []string
	pendingSig := ""
	signed := false

	sign := func(sig string) {
		if n := len(out); n > 0 && out[n-1].Type == stepThought && (out[n-1].Signature == "" || out[n-1].Signature == sig) {
			out[n-1].Signature = sig
		} else {
			out = append(out, step{Type: stepThought, Signature: sig})
		}
		signed = true
	}
	flush := func() {
		if len(pending) > 0 {
			if pendingSig != "" {
				sign(pendingSig)
				pendingSig = ""
			}
			out = append(out, step{Type: stepModelOutput, Content: pending})
			pending = nil
		}
	}
	for _, p := range parts {
		sig := partSignature(p.ProviderOptions)
		switch p.Type {
		case v4.LanguageModelMessageAssistantContentTypeText:
			pending = append(pending, newText(structure.Deref(p.Text)))
			if pendingSig == "" {
				pendingSig = sig
			}
		case v4.LanguageModelMessageAssistantContentTypeReasoning:
			flush()
			s := step{Type: stepThought, Signature: sig}
			if text := structure.Deref(p.Text); text != "" {
				s.Summary = []any{newText(text)}
			}
			out = append(out, s)
			signed = signed || sig != ""
		case v4.LanguageModelMessageAssistantContentTypeFile, v4.LanguageModelMessageAssistantContentTypeReasoningFile:
			d, err := p.FileData()
			if err != nil {
				return nil, nil, err
			}
			if block, ok := fileBlock(x, &d, structure.Deref(p.MediaType), resolution, p.ProviderOptions); ok {
				pending = append(pending, block)
				if pendingSig == "" {
					pendingSig = sig
				}
			}
		case v4.LanguageModelMessageAssistantContentTypeCustom:
			flush()
			kind := structure.Deref(p.Kind)
			id, callID := partOption(p.ProviderOptions, "processingId").String(), partOption(p.ProviderOptions, "processingCallId").String()
			switch {
			case kind == "google.processing_call" && id != "":
				out = append(out, step{Type: stepProcessingCall, ID: id, Signature: sig})
			case kind == "google.processing_result" && callID != "":
				out = append(out, step{Type: stepProcessingResult, CallID: callID, Signature: sig})
			default:
				x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("google.interactions: unsupported or invalid custom assistant content part %q; part dropped.", kind)})
			}
		case v4.LanguageModelMessageAssistantContentTypeToolCall:
			flush()
			if native := partOption(p.ProviderOptions, "builtinStep"); native.IsObject() && structure.Deref(p.ProviderExecuted) {

				out = append(out, step{Type: "raw", Arguments: json.RawMessage(native.Raw)})
				continue
			}
			if structure.Deref(p.ProviderExecuted) {

				continue
			}
			switch {
			case sig != "":
				sign(sig)
			case gemini3 && !signed && !x.Call.KeepMissingThoughtSignatures:
				sign(googlegeneratecontent.SkipThoughtSignature)
				missing = append(missing, structure.Deref(p.ToolName))
			}
			out = append(out, step{Type: stepFunctionCall, ID: structure.Deref(p.ToolCallID), Name: structure.Deref(p.ToolName), Arguments: toolArgs(p.Input)})
		case v4.LanguageModelMessageAssistantContentTypeToolResult:
			flush()
			if native := partOption(p.ProviderOptions, "builtinStep"); native.IsObject() {
				out = append(out, step{Type: "raw", Arguments: json.RawMessage(native.Raw)})
				continue
			}
			x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("google.interactions: unsupported assistant content part type %q; part dropped.", p.Type)})
		default:
			x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("google.interactions: unsupported assistant content part type %q; part dropped.", p.Type)})
		}
	}
	flush()
	return out, missing, nil
}

func quotedTools(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, "`"+s+"`")
		}
	}
	return out
}

// MarshalJSON handles marshal JSON.
func (s step) MarshalJSON() ([]byte, error) {
	if s.Type == "raw" {
		return s.Arguments, nil
	}
	type plain step
	return structure.MarshalRaw(plain(s))
}

func toolArgs(input json.RawMessage) json.RawMessage {
	v := gjson.ParseBytes(input)
	if v.Type == gjson.String {

		if inner := gjson.Parse(v.Str); gjson.Valid(v.Str) && inner.IsObject() {
			return json.RawMessage(inner.Raw)
		}
	}
	switch {
	case !v.Exists() || v.Type == gjson.Null:
		return json.RawMessage("{}")
	case v.IsObject():
		return input
	}
	raw, err := structure.MarshalRaw(map[string]json.RawMessage{"value": input})
	if err != nil {
		return json.RawMessage("{}")
	}
	return raw
}

func fileBlock(x *structure.Exchange, d *v4.SharedFileData, mediaType, resolution string, po map[string]json.RawMessage) (any, bool) {
	if d == nil {
		return nil, false
	}
	if d.Type == v4.SharedFileDataTypeText {
		return newText(structure.Deref(d.Text)), true
	}
	var kind string
	switch structure.TopLevelMediaType(mediaType) {
	case "image":
		kind = "image"
	case "audio":
		kind = "audio"
	case "video":
		kind = "video"
	case "application", "text":
		kind = "document"
	default:
		x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("google.interactions: unsupported file media type %q; part dropped.", mediaType)})
		return nil, false
	}
	b := mediaBlock{Type: kind}
	if kind == "image" || kind == "video" || kind == "document" {
		b.Resolution = firstNonEmpty(interactionsResolution(partOption(po, "mediaResolution")), resolution)
	}
	if kind == "video" || kind == "audio" || kind == "document" {
		b.Processing = mediaProcessing(x, kind, po)
	}
	if kind == "image" {
		b.Annotations = imageAnnotations(po)
	}
	full := strings.Contains(mediaType, "/") && !strings.HasSuffix(mediaType, "/*")
	switch d.Type {
	case v4.SharedFileDataTypeData:
		b.Data = d.Data
		b.MimeType = mediaType
		if !full {
			b.MimeType = kind + "/*"
		}
	case v4.SharedFileDataTypeURL:
		b.URI = structure.Deref(d.URL)
		if full {
			b.MimeType = mediaType
		}
	case v4.SharedFileDataTypeReference:
		b.URI = d.Reference[namespace]
		if full {
			b.MimeType = mediaType
		}
	default:
		return nil, false
	}
	return b, true
}

func mediaProcessing(x *structure.Exchange, kind string, po map[string]json.RawMessage) json.RawMessage {
	p := partOption(po, "processing")
	if !p.Exists() {
		return processingFromGenerateContent(kind, gjson.ParseBytes(po[namespace]))
	}
	if p.Type == gjson.String && (p.Str == "static" || (kind == "video" && p.Str == "agentic")) {
		return json.RawMessage(p.Raw)
	}
	if p.IsObject() && p.Get("type").String() == "static" {
		cfg := map[string]any{"type": "static"}
		// Decoded Interactions options already use wire field names and duration strings.
		for _, key := range []string{"start_offset", "end_offset", "page_options", "spreadsheet_options", "content_layers"} {
			if v := p.Get(key); v.Exists() {
				cfg[key] = json.RawMessage(v.Raw)
			}
		}
		if v := p.Get("startOffset"); v.Type == gjson.Number {
			cfg["start_offset"] = v.Raw + "s"
		}
		if v := p.Get("endOffset"); v.Type == gjson.Number {
			cfg["end_offset"] = v.Raw + "s"
		}
		if v := p.Get("fps"); v.Type == gjson.Number {
			cfg["fps"] = json.RawMessage(v.Raw)
		}
		raw, err := structure.MarshalRaw(cfg)
		if err == nil {
			return raw
		}
	}
	x.Warn(structure.Warning{Type: "other", Message: "google.interactions: invalid providerOptions.google.processing on " + kind + " file part; option dropped."})
	return nil
}

func imageAnnotations(po map[string]json.RawMessage) []any {
	var out []any
	hasMetadata := false
	if im := partOption(po, "imageMetadata"); im.IsObject() {
		refType := strings.TrimSpace(im.Get("referenceType").String())
		if refType == "" {
			refType = strings.TrimSpace(im.Get("reference_type").String())
		}
		if refType != "" {
			out = append(out, map[string]any{
				"type":           "image_metadata",
				"reference_type": strings.ToLower(refType),
			})
			hasMetadata = true
		}
	}
	if anns := partOption(po, "annotations"); anns.IsArray() {
		for _, a := range anns.Array() {
			if hasMetadata && a.Get("type").String() == "image_metadata" {
				continue
			}
			out = append(out, json.RawMessage(a.Raw))
		}
	}
	return out
}

func toolResultBlock(x *structure.Exchange, callID, name string, o *v4.LanguageModelToolResultOutput, signature string) (functionResult, error) {
	fr := functionResult{Type: blockFunctionResult, CallID: callID, Name: name, Signature: signature}
	if o == nil {
		fr.Result = ""
		return fr, nil
	}
	text := func() string {
		v := gjson.ParseBytes(o.Value)
		if v.Type == gjson.String {
			return v.Str
		}
		return string(o.Value)
	}
	switch o.Type {
	case v4.LanguageModelToolResultOutputTypeText:
		fr.Result = text()
	case v4.LanguageModelToolResultOutputTypeJSON:
		fr.Result = string(structure.JSValue(gjson.ParseBytes(o.Value)))
	case v4.LanguageModelToolResultOutputTypeErrorText:
		fr.IsError, fr.Result = true, text()
	case v4.LanguageModelToolResultOutputTypeErrorJSON:
		fr.IsError, fr.Result = true, string(structure.JSValue(gjson.ParseBytes(o.Value)))
	case v4.LanguageModelToolResultOutputTypeExecutionDenied:
		fr.IsError, fr.Result = true, "Tool execution denied by user."
		if o.Reason != nil {
			fr.Result = *o.Reason
		}
	case v4.LanguageModelToolResultOutputTypeContent:
		items, err := composite.ToolResultContent(o)
		if err != nil {
			return fr, err
		}
		blocks := []any{}
		for _, it := range items {
			switch it.Type {
			case v4.LanguageModelToolResultOutputContentValueTypeText:
				blocks = append(blocks, newText(structure.Deref(it.Text)))
			case v4.LanguageModelToolResultOutputContentValueTypeFile:
				mt := structure.Deref(it.MediaType)
				if x.Call.Endpoint != createV1Endpoint && structure.TopLevelMediaType(mt) != "image" {
					x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("google.interactions: tool-result file with mediaType %q is not supported (Interactions `function_result.result` accepts only text and image content); part dropped.", mt)})
					continue
				}
				if it.Data == nil || it.Data.Type == v4.SharedFileDataTypeText {
					x.Warn(structure.Warning{Type: "other", Message: `google.interactions: tool-result image part with ` + "`data.type === \"text\"`" + ` is not representable as an image; part dropped.`})
					continue
				}
				block, ok := fileBlock(x, it.Data, mt, "", it.ProviderOptions)
				if ok {
					blocks = append(blocks, block)
				}
			default:
				x.Warn(structure.Warning{Type: "other", Message: fmt.Sprintf("google.interactions: tool-result content part type %q is not supported; part dropped.", it.Type)})
			}
		}
		fr.Result = blocks
	default:
		return fr, fmt.Errorf("unsupported tool result output %q", o.Type)
	}
	return fr, nil
}

func mergeAdjacentText(content []any) []any {
	if len(content) < 2 {
		return content
	}
	out := make([]any, 0, len(content))
	for _, b := range content {
		if t, ok := b.(textBlock); ok && len(out) > 0 {
			if last, ok := out[len(out)-1].(textBlock); ok && last.Annotations == nil && t.Annotations == nil {
				out[len(out)-1] = newText(last.Text + "\n\n" + t.Text)
				continue
			}
		}
		out = append(out, b)
	}
	return out
}

func compactForPreviousInteraction(prompt []composite.Message, previous string) []composite.Message {
	out := make([]composite.Message, 0, len(prompt))
	dropped := map[string]bool{}
	for _, m := range prompt {
		switch m.Role {
		case v4.LanguageModelMessageRoleAssistant:
			linked := false
			for _, p := range m.Assistant {
				if partOption(p.ProviderOptions, "interactionId").String() == previous {
					linked = true
					break
				}
			}
			if linked {
				for _, p := range m.Assistant {
					if p.Type == v4.LanguageModelMessageAssistantContentTypeToolCall {
						dropped[structure.Deref(p.ToolCallID)] = true
					}
				}
				continue
			}
		case v4.LanguageModelMessageRoleTool:
			var kept []composite.ToolPart
			for _, p := range m.Tool {
				if p.Type == v4.LanguageModelMessageToolContentTypeToolResult && dropped[structure.Deref(p.ToolCallID)] {
					continue
				}
				kept = append(kept, p)
			}
			if len(kept) == 0 {
				continue
			}
			m.Tool = kept
		}
		out = append(out, m)
	}
	return out
}

// DecodeInput decodes input from wire format.
func DecodeInput(x *structure.Exchange) error {
	var prompt []composite.Message
	if s := x.Wire.Get("system_instruction"); s.Type == gjson.String && s.Str != "" {
		prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: s.Str})
	}
	input := x.Wire.Get("input")
	d := &inputDecoder{x: x, names: map[string]string{}}
	switch {
	case input.Type == gjson.String:
		d.user = append(d.user, textUserPart(input.Str))
	case input.IsObject():
		if err := d.contentBlocks("input", []gjson.Result{input}); err != nil {
			return err
		}
	case input.IsArray():
		items := input.Array()
		if IsContentBlockArray(items) {
			if err := d.contentBlocks("input", items); err != nil {
				return err
			}
			break
		}
		for i, s := range items {
			if err := d.step(fmt.Sprintf("input[%d]", i), s); err != nil {
				return err
			}
		}
	case input.Exists() && input.Type != gjson.Null:
		x.Tolerate("input", structure.TolerateDropped)
	}
	d.flush()
	return x.Canonical.SetPrompt(append(prompt, d.messages...))
}

type inputDecoder struct {
	x         *structure.Exchange
	messages  []composite.Message
	user      []composite.UserPart
	assistant []composite.AssistantPart
	tool      []composite.ToolPart

	names map[string]string
}

func textUserPart(s string) composite.UserPart {
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(s)}}
}

func (d *inputDecoder) flushUser() {
	if len(d.user) > 0 {
		d.messages = append(d.messages, composite.Message{Role: v4.LanguageModelMessageRoleUser, User: d.user})
		d.user = nil
	}
}

func (d *inputDecoder) flushAssistant() {
	if len(d.assistant) > 0 {
		d.messages = append(d.messages, composite.Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: d.assistant})
		d.assistant = nil
	}
}

func (d *inputDecoder) flushTool() {
	if len(d.tool) > 0 {
		d.messages = append(d.messages, composite.Message{Role: v4.LanguageModelMessageRoleTool, Tool: d.tool})
		d.tool = nil
	}
}

func (d *inputDecoder) flush() {
	d.flushAssistant()
	d.flushTool()
	d.flushUser()
}

func googleOptions(kv map[string]any) (map[string]json.RawMessage, error) {
	if len(kv) == 0 {
		return nil, nil
	}
	raw, err := structure.MarshalRaw(kv)
	if err != nil {
		return nil, err
	}
	return map[string]json.RawMessage{namespace: raw}, nil
}

func (d *inputDecoder) contentBlocks(path string, blocks []gjson.Result) error {
	d.flush()
	var tools []composite.ToolPart
	for i, b := range blocks {
		at := fmt.Sprintf("%s[%d]", path, i)
		if !b.IsObject() {
			d.x.Tolerate(at, structure.TolerateDropped)
			continue
		}
		switch t := b.Get("type").String(); t {
		case "text":
			d.user = append(d.user, textUserPart(b.Get("text").String()))
		case blockFunctionResult:
			part, err := d.functionResult(b)
			if err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			tools = append(tools, part)
		case "image", "audio", "document", "video":
			data, mt, ok, err := decodeMedia(b)
			if err != nil {
				return err
			}
			if !ok {
				d.x.Tolerate(at, structure.TolerateDropped)
				continue
			}
			p := composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr(mt), Data: &data}}
			po, err := googleOptions(mediaOptions(b))
			if err != nil {
				return err
			}
			p.ProviderOptions = po
			d.user = append(d.user, p)
		default:
			d.x.Tolerate(at, structure.TolerateDropped)
		}
	}
	if len(tools) > 0 {
		d.messages = append(d.messages, composite.Message{Role: v4.LanguageModelMessageRoleTool, Tool: tools})
	}
	return nil
}

func decodeMedia(b gjson.Result) (v4.SharedFileData, string, bool, error) {
	mt := b.Get("mime_type").String()
	if mt == "" {
		mt = b.Get("type").String()
		if mt == "document" {
			mt = "application/pdf"
		}
	}
	if data := b.Get("data").String(); data != "" {
		return v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, mt, true, nil
	}
	if uri := b.Get("uri").String(); uri != "" {
		declared := b.Get("mime_type").String()
		kind := b.Get("type").String()
		if kind == "document" {
			kind = ""
		}
		if actual, data, inline, err := structure.ParseInlineURI(uri, declared, kind, "uri"); inline {
			return v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, actual, true, err
		}
		return v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(uri)}, mt, true, nil
	}
	return v4.SharedFileData{}, "", false, nil
}

func interactionsResolution(v gjson.Result) string {
	if v.IsObject() {
		level := strings.TrimPrefix(v.Get("level").String(), "MEDIA_RESOLUTION_")
		switch level {
		case "LOW", "MEDIUM", "HIGH", "ULTRA_HIGH":
			return strings.ToLower(level)
		}
		return ""
	}
	return v.Str
}

// The two Google APIs represent the same per-file settings with different keys and enums.
var processingSettings = []struct{ kind, group, metadata string }{
	{"audio", "", "audioMetadata"}, {"video", "", "videoMetadata"},
	{"document", "page_options", "documentMetadata"}, {"document", "spreadsheet_options", "spreadsheetMetadata"},
}

func translateSettings(settings gjson.Result, toInteractions bool) map[string]any {
	result := map[string]any{}
	for _, pair := range [][2]string{{"start_offset", "startOffset"}, {"end_offset", "endOffset"}, {"fps", "fps"}, {"content_layers", "contentLayers"}, {"start_page", "startPage"}, {"end_page", "endPage"}, {"sheet_index", "sheetIndex"}, {"visible_cells", "visibleCells"}} {
		src, dst := pair[0], pair[1]
		if toInteractions {
			src, dst = dst, src
		}
		if v := settings.Get(src); v.Exists() {
			if pair[0] == "content_layers" {
				layers := []string{}
				for _, layer := range v.Array() {
					if toInteractions {
						if layer.Str != "CONTENT_LAYER_UNSPECIFIED" {
							layers = append(layers, strings.ToLower(layer.Str))
						}
					} else {
						layers = append(layers, strings.ToUpper(layer.Str))
					}
				}
				result[dst] = layers
			} else {
				result[dst] = json.RawMessage(v.Raw)
			}
		}
	}
	return result
}

func processingFromGenerateContent(kind string, opts gjson.Result) json.RawMessage {
	mode := opts.Get("mediaProcessing").String()
	if mode == "AGENTIC" && kind == "video" {
		return json.RawMessage(`"agentic"`)
	}
	cfg := map[string]any{"type": "static"}
	for _, s := range processingSettings {
		if s.kind != kind || !opts.Get(s.metadata).IsObject() {
			continue
		}
		fields := translateSettings(opts.Get(s.metadata), true)
		if s.group != "" {
			cfg[s.group] = fields
		} else {
			for key, value := range fields {
				cfg[key] = value
			}
		}
	}
	if len(cfg) > 1 {
		raw, _ := json.Marshal(cfg)
		return raw
	}
	if mode == "STATIC" {
		return json.RawMessage(`"static"`)
	}
	return nil
}

func mediaOptions(b gjson.Result) map[string]any {
	opts := map[string]any{}
	if proc := b.Get("processing"); proc.Exists() {
		opts["processing"] = json.RawMessage(proc.Raw)
		mode := proc.Str
		if proc.IsObject() {
			mode = proc.Get("type").String()
			for _, s := range processingSettings {
				if s.kind != b.Get("type").String() {
					continue
				}
				settings := proc
				if s.group != "" {
					settings = proc.Get(s.group)
				}
				if fields := translateSettings(settings, false); len(fields) != 0 {
					opts[s.metadata] = fields
				}
			}
		}
		opts["mediaProcessing"] = strings.ToUpper(mode)
	}
	if resolution := b.Get("resolution"); resolution.Exists() {
		opts["mediaResolution"] = map[string]string{"level": "MEDIA_RESOLUTION_" + strings.ToUpper(resolution.String())}
	}
	if b.Get("type").String() == "image" {
		if anns := b.Get("annotations"); anns.IsArray() {
			var rest []json.RawMessage
			for _, a := range anns.Array() {
				if a.Get("type").String() == "image_metadata" {
					if rt := strings.TrimSpace(a.Get("reference_type").String()); rt != "" {
						opts["imageMetadata"] = map[string]any{"referenceType": strings.ToUpper(rt)}
						continue
					}
				}
				rest = append(rest, json.RawMessage(a.Raw))
			}
			if len(rest) > 0 {
				opts["annotations"] = rest
			}
		}
	}
	return opts
}

func (d *inputDecoder) functionResult(b gjson.Result) (composite.ToolPart, error) {
	callID := b.Get("call_id").String()
	name := b.Get("name").String()
	if name == "" {
		name = d.names[callID]
	}
	isError := b.Get("is_error").Bool()
	r := b.Get("result")
	var out v4.LanguageModelToolResultOutput
	switch {
	case r.Type == gjson.String:
		raw, err := structure.MarshalRaw(r.Str)
		if err != nil {
			return composite.ToolPart{}, err
		}
		out = v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeText, Value: raw}
		if isError {
			out.Type = v4.LanguageModelToolResultOutputTypeErrorText
		}
	case r.IsArray() && contentArray(r):
		var items []v4.LanguageModelToolResultOutputContentValue
		for _, it := range r.Array() {
			switch it.Get("type").String() {
			case "text":
				items = append(items, v4.LanguageModelToolResultOutputContentValue{Type: v4.LanguageModelToolResultOutputContentValueTypeText, Text: structure.Ptr(it.Get("text").String())})
			default:
				data, mt, ok, err := decodeMedia(it)
				if err != nil {
					return composite.ToolPart{}, err
				}
				if !ok {
					continue
				}
				po, err := googleOptions(mediaOptions(it))
				if err != nil {
					return composite.ToolPart{}, err
				}
				items = append(items, v4.LanguageModelToolResultOutputContentValue{Type: v4.LanguageModelToolResultOutputContentValueTypeFile, MediaType: structure.Ptr(mt), Data: &data, ProviderOptions: po})
			}
		}
		raw, err := structure.MarshalRaw(items)
		if err != nil {
			return composite.ToolPart{}, err
		}
		out = v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeContent, Value: raw}
	default:
		value := json.RawMessage(r.Raw)
		if !r.Exists() {
			value = json.RawMessage("null")
		}
		out = v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeJSON, Value: value}
		if isError {
			out.Type = v4.LanguageModelToolResultOutputTypeErrorJSON
		}
	}
	opts := map[string]any{}
	if isError && out.Type == v4.LanguageModelToolResultOutputTypeContent {
		opts["isError"] = true
	}
	if sig := b.Get("signature").String(); sig != "" {
		opts["signature"] = sig
	}
	po, err := googleOptions(opts)
	if err != nil {
		return composite.ToolPart{}, err
	}
	return composite.ToolPart{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
		Type: v4.LanguageModelMessageToolContentTypeToolResult, ToolCallID: structure.Ptr(callID), ToolName: structure.Ptr(name), Output: &out, ProviderOptions: po,
	}}, nil
}

func contentArray(r gjson.Result) bool {
	items := r.Array()
	if len(items) == 0 {
		return false
	}
	for _, it := range items {
		switch it.Get("type").String() {
		case "text", "image", "audio", "video", "document":
		default:
			return false
		}
	}
	return true
}

func (d *inputDecoder) step(path string, s gjson.Result) error {
	if !s.IsObject() {
		d.x.Tolerate(path, structure.TolerateDropped)
		return nil
	}
	t := s.Get("type").String()
	sig := s.Get("signature").String()
	switch {
	case t == stepUserInput:
		return d.contentBlocks(path+".content", s.Get("content").Array())
	case t == blockFunctionResult:
		d.flushAssistant()
		d.flushUser()
		part, err := d.functionResult(s)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		d.tool = append(d.tool, part)
	case t == stepModelOutput:
		d.flushUser()
		d.flushTool()
		for i, b := range s.Get("content").Array() {
			at := fmt.Sprintf("%s.content[%d]", path, i)
			switch b.Get("type").String() {
			case "text":
				d.assistant = append(d.assistant, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type: v4.LanguageModelMessageAssistantContentTypeText, Text: structure.Ptr(b.Get("text").String()),
				}})
			case "image", "audio", "document", "video":
				data, mt, ok, err := decodeMedia(b)
				if err != nil {
					return err
				}
				if !ok {
					d.x.Tolerate(at, structure.TolerateDropped)
					continue
				}
				po, err := googleOptions(mediaOptions(b))
				if err != nil {
					return err
				}
				p := composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeFile, MediaType: structure.Ptr(mt), ProviderOptions: po}}
				if err := p.SetFileData(data); err != nil {
					return err
				}
				d.assistant = append(d.assistant, p)
			default:
				d.x.Tolerate(at, structure.TolerateDropped)
			}
		}
	case t == stepThought:
		d.flushUser()
		d.flushTool()
		var texts []string
		for _, item := range s.Get("summary").Array() {
			if item.Get("type").String() == "text" {
				texts = append(texts, item.Get("text").String())
			}
		}
		opts := map[string]any{}
		if sig != "" {
			opts["signature"] = sig
		}
		po, err := googleOptions(opts)
		if err != nil {
			return err
		}
		d.assistant = append(d.assistant, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type: v4.LanguageModelMessageAssistantContentTypeReasoning, Text: structure.Ptr(strings.Join(texts, "\n")), ProviderOptions: po,
		}})
	case t == stepFunctionCall:
		d.flushUser()
		d.flushTool()
		id, name := s.Get("id").String(), s.Get("name").String()
		d.names[id] = name
		args := s.Get("arguments").Raw
		if args == "" || s.Get("arguments").Type == gjson.Null {
			args = "{}"
		}
		opts := map[string]any{}
		if sig != "" {
			opts["signature"] = sig
		}
		po, err := googleOptions(opts)
		if err != nil {
			return err
		}
		d.assistant = append(d.assistant, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Input: json.RawMessage(args), ProviderOptions: po,
		}})
	case t == stepProcessingCall || t == stepProcessingResult:
		d.flushUser()
		d.flushTool()
		opts := map[string]any{}
		kind := "google." + t
		if t == stepProcessingCall {
			opts["processingId"] = s.Get("id").String()
		} else {
			opts["processingCallId"] = s.Get("call_id").String()
		}
		if sig != "" {
			opts["signature"] = sig
		}
		po, err := googleOptions(opts)
		if err != nil {
			return err
		}
		d.assistant = append(d.assistant, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
			Type: v4.LanguageModelMessageAssistantContentTypeCustom, Kind: structure.Ptr(kind), ProviderOptions: po,
		}})
	case builtinCallSteps[t] || builtinResultSteps[t]:
		d.flushUser()
		d.flushTool()
		po, err := googleOptions(map[string]any{"builtinStep": json.RawMessage(s.Raw)})
		if err != nil {
			return err
		}
		ap := v4.LanguageModelMessageAssistantContent{ToolName: structure.Ptr(builtinToolName(t, s)), ProviderExecuted: structure.Ptr(true), ProviderOptions: po}
		if builtinCallSteps[t] {
			args := s.Get("arguments").Raw
			if args == "" {
				args = "{}"
			}
			ap.Type, ap.ToolCallID, ap.Input = v4.LanguageModelMessageAssistantContentTypeToolCall, structure.Ptr(s.Get("id").String()), json.RawMessage(args)
		} else {
			result := s.Get("result").Raw
			if result == "" {
				result = "null"
			}
			ap.Type, ap.ToolCallID = v4.LanguageModelMessageAssistantContentTypeToolResult, structure.Ptr(s.Get("call_id").String())
			ap.Output = &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeJSON, Value: json.RawMessage(result)}
		}
		d.assistant = append(d.assistant, composite.AssistantPart{LanguageModelMessageAssistantContent: ap})
	default:
		d.x.Tolerate(path, structure.TolerateDropped)
	}
	return nil
}
