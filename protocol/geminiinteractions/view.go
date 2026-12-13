// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package geminiinteractions

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	googleinteractions "github.com/CCH-HQ/llm-routing-core/convert/google_interactions"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

var _ protocol.OnDemandRequestReader = (*Adapter)(nil)

var knownRequestMembers = map[string]bool{
	"agent": true, "agent_config": true, "background": true, "continuation_token": true, "created": true, "environment": true, "environment_id": true,
	"generation_config": true, "id": true, "input": true, "labels": true, "model": true, "previous_interaction_id": true,
	"response_format": true, "response_mime_type": true, "response_modalities": true, "safety_settings": true,
	"service_tier": true, "status": true, "store": true, "stream": true, "system_instruction": true, "tools": true,
	"updated": true, "webhook_config": true,
}

func knownRequestMember(name string) bool { return knownRequestMembers[name] }

// UnknownRequestMembers handles unknown request members.
func (a *Adapter) UnknownRequestMembers(body []byte) []string {
	return a.UnknownRequestDocMembers(protocol.DocRoot(body))
}

// UnknownRequestDocMembers handles unknown request doc members.
func (a *Adapter) UnknownRequestDocMembers(root jsondoc.Value) []string {
	return jsonfacts.UnknownMemberNamesDoc(root, knownRequestMember)
}

func (a *Adapter) ReadsDocOnDemand(jsondoc.Value) bool { return true }

var hostedToolNames = map[string]string{"google.google_search": "web_search", "google.url_context": "web_fetch"}

// ReadRequestView handles read request view.
func (a *Adapter) ReadRequestView(body []byte, headers http.Header) *rawview.Request {
	return a.ReadRequestDocView(protocol.DocRoot(body), headers)
}

// ReadRequestDocView handles read request doc view.
func (a *Adapter) ReadRequestDocView(root jsondoc.Value, _ http.Header) *rawview.Request {
	view := &rawview.Request{}
	if system := root.Get("system_instruction"); system.Kind() == jsondoc.String && system.Str() != "" {
		text := plain(system)
		view.SystemPrompt = text
		view.SystemInstruction = rawview.System{NativeCarrier: systemCarrier, Blocks: []rawview.Block{{Type: canonical.ContentTypeText, Text: text}}}
	}
	in := &inputView{}
	in.read(root.Get("input"))
	view.Messages = in.messages
	view.Tools = toolViews(root.Get("tools"))
	view.ProjectSystemInstruction()
	return view
}

func text(v jsondoc.Value) string {
	switch v.Kind() {
	case jsondoc.Missing, jsondoc.Null:
		return ""
	case jsondoc.String:
		return v.Str()
	}
	return gjson.Parse(jsonfacts.RawOf(v)).String()
}

func plain(v jsondoc.Value) jsondoc.Text { return jsondoc.Plain(strings.Clone(text(v))) }

func array(v jsondoc.Value) []jsondoc.Value {
	switch v.Kind() {
	case jsondoc.Missing, jsondoc.Null:
		return nil
	case jsondoc.Array:
		var out []jsondoc.Value
		for item := range v.Elements() {
			out = append(out, item)
		}
		return out
	}
	return []jsondoc.Value{v}
}

type inputView struct {
	messages  []rawview.Message
	user      []rawview.Block
	assistant []rawview.Block
	tool      []rawview.Block

	assistantParts int
}

func (v *inputView) read(input jsondoc.Value) {
	switch {
	case input.Kind() == jsondoc.String:
		v.user = append(v.user, rawview.Block{Type: canonical.ContentTypeText, Text: plain(input)})
	case input.IsObject():
		v.contentBlocks([]jsondoc.Value{input})
	case input.IsArray():
		items := array(input)
		if googleinteractions.IsContentBlockTypes(len(items), func(i int) string { return text(items[i].Get("type")) }) {
			v.contentBlocks(items)
			break
		}
		for _, s := range items {
			v.step(s)
		}
	}
	v.flushAssistant()
	v.flushTool()
	v.flushUser()
}

func (v *inputView) flushUser() {
	if len(v.user) > 0 {
		v.messages = append(v.messages, rawview.Message{Role: canonical.RoleUser, Blocks: v.user})
		v.user = nil
	}
}

func (v *inputView) flushTool() {
	if len(v.tool) > 0 {
		v.messages = append(v.messages, rawview.Message{Role: canonical.RoleTool, Blocks: v.tool})
		v.tool = nil
	}
}

func (v *inputView) flushAssistant() {
	if v.assistantParts > 0 {
		v.messages = append(v.messages, rawview.Message{Role: canonical.RoleAssistant, Blocks: v.assistant})
		v.assistant, v.assistantParts = nil, 0
	}
}

func (v *inputView) addAssistant(blocks ...rawview.Block) {
	v.flushUser()
	v.flushTool()
	v.assistant = append(v.assistant, blocks...)
	v.assistantParts++
}

func (v *inputView) contentBlocks(blocks []jsondoc.Value) {
	v.flushAssistant()
	v.flushTool()
	v.flushUser()
	var tools []rawview.Block
	for _, b := range blocks {
		if !b.IsObject() {
			continue
		}
		switch text(b.Get("type")) {
		case "text":
			v.user = append(v.user, rawview.Block{Type: canonical.ContentTypeText, Text: plain(b.Get("text"))})
		case "function_result":
			tools = append(tools, rawview.Block{Type: canonical.ContentTypeToolResult, ToolResult: functionResultView(b.Get("result"))})
		case "image", "audio", "document", "video":
			if block, ok := mediaView(b); ok {
				v.user = append(v.user, block)
			}
		}
	}
	if len(tools) > 0 {
		v.messages = append(v.messages, rawview.Message{Role: canonical.RoleTool, Blocks: tools})
	}
}

func (v *inputView) step(s jsondoc.Value) {
	if !s.IsObject() {
		return
	}
	switch t := text(s.Get("type")); {
	case t == "user_input":
		v.contentBlocks(array(s.Get("content")))
	case t == "function_result":
		v.flushAssistant()
		v.flushUser()
		v.tool = append(v.tool, rawview.Block{Type: canonical.ContentTypeToolResult, ToolResult: functionResultView(s.Get("result"))})
	case t == "model_output":
		v.flushUser()
		v.flushTool()
		for _, b := range array(s.Get("content")) {
			switch text(b.Get("type")) {
			case "text":
				v.addAssistant(rawview.Block{Type: canonical.ContentTypeText, Text: plain(b.Get("text"))})
			case "image", "audio", "document", "video":
				if block, ok := mediaView(b); ok {
					v.addAssistant(block)
				}
			}
		}
	case t == "thought":
		var texts []string
		for _, item := range array(s.Get("summary")) {
			if text(item.Get("type")) == "text" {
				texts = append(texts, text(item.Get("text")))
			}
		}
		reasoning := jsondoc.Plain(strings.Join(texts, "\n"))
		v.addAssistant(rawview.Block{Type: canonical.ContentTypeReasoning, Text: reasoning, Reasoning: &rawview.Reasoning{Text: reasoning}})
	case t == "function_call":
		args := s.Get("arguments")
		arguments := jsonfacts.RawOf(args)
		switch args.Kind() {
		case jsondoc.Missing, jsondoc.Null:
			arguments = "{}"
		case jsondoc.String:
			arguments = args.Str()
		}
		v.addAssistant(rawview.Block{Type: canonical.ContentTypeToolCall, ToolCall: &rawview.ToolCall{
			Name: strings.Clone(text(s.Get("name"))), Arguments: jsondoc.Plain(strings.Clone(arguments)),
		}})
	case googleinteractions.IsProviderStep(t):
		v.addAssistant()
	}
}

func mediaView(b jsondoc.Value) (rawview.Block, bool) {
	mediaType := text(b.Get("mime_type"))
	if mediaType == "" {
		mediaType = text(b.Get("type"))
		if mediaType == "document" {
			mediaType = "application/pdf"
		}
	}
	url, data := "", text(b.Get("data"))
	if data == "" {
		url = text(b.Get("uri"))
		if url == "" {
			return rawview.Block{}, false
		}
	}
	media := rawview.MediaFromText(strings.Clone(mediaType), strings.Clone(url), jsondoc.Plain(data))
	if !strings.HasPrefix(mediaType, "image/") {
		return rawview.Block{Type: canonical.ContentTypeDocument, Document: media}, true
	}
	if mediaType == "image/*" {
		media.MediaType = ""
	}
	return rawview.Block{Type: canonical.ContentTypeImage, Image: media}, true
}

func functionResultView(result jsondoc.Value) *rawview.ToolResult {
	switch {
	case result.Kind() == jsondoc.String:
		return &rawview.ToolResult{Content: plain(result)}
	case result.IsArray() && contentArray(result):
		var parts []rawview.Block
		for _, it := range array(result) {
			if text(it.Get("type")) == "text" {
				parts = append(parts, rawview.Block{Type: canonical.ContentTypeText, Text: plain(it.Get("text"))})
				continue
			}
			if block, ok := mediaView(it); ok {
				parts = append(parts, block)
			}
		}
		return rawview.NewToolResult(parts, "\n")
	case !result.Exists():
		return &rawview.ToolResult{Content: jsondoc.Plain("null")}
	default:
		return &rawview.ToolResult{Content: jsondoc.Plain(strings.Clone(jsonfacts.RawOf(result)))}
	}
}

func contentArray(r jsondoc.Value) bool {
	items := array(r)
	if len(items) == 0 {
		return false
	}
	for _, it := range items {
		switch text(it.Get("type")) {
		case "text", "image":
		default:
			return false
		}
	}
	return true
}

func toolViews(tools jsondoc.Value) []rawview.Tool {
	defs, err := googleinteractions.ToolDefinitions(gjson.Parse(jsonfacts.RawOf(tools)), func(string, string) {})
	if err != nil {
		panic(fmt.Sprintf("%s: read tool definitions of a valid JSON body: %v", AdapterName, err))
	}
	if len(defs) == 0 {
		return nil
	}
	out := make([]rawview.Tool, 0, len(defs))
	for _, d := range defs {
		if d.Type != v4.LanguageModelCallOptionsToolsTypeProvider {
			params := objectOf(d.InputSchema)
			tool := rawview.Tool{Type: "function", Name: d.Name, Parameters: rawview.FieldsFromMap(params), ParametersChars: rawview.MapChars(params)}
			if d.Description != nil {
				tool.Description = *d.Description
			}
			out = append(out, tool)
			continue
		}
		id := *d.ID
		var config map[string]any
		if len(d.Args) > 0 {
			config = objectOf(d.Args)
		}
		tool := rawview.Tool{Type: id[strings.IndexByte(id, '.')+1:], Name: d.Name, ParametersChars: rawview.MapChars(nil)}
		if name, ok := hostedToolNames[id]; ok {
			tool.Name = name
		}
		if tool.Type == "custom" {
			if description, ok := config["description"].(string); ok {
				tool.Description = description
				delete(config, "description")
			}
		}
		tool.Config = rawview.FieldsFromMap(config)
		if format, ok := config["format"].(map[string]any); ok {
			if definition, ok := format["definition"].(string); ok {
				tool.FormatDefinition = &definition
			}
		}
		out = append(out, tool)
	}
	return out
}

func objectOf(v any) map[string]any {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("%s: encode tool definition: %v", AdapterName, err))
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(fmt.Sprintf("%s: decode tool definition: %v", AdapterName, err))
	}
	return out
}
