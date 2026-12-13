// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

var _ protocol.OnDemandRequestReader = (*Adapter)(nil)

// UnknownRequestMembers handles unknown request members.
func (a *Adapter) UnknownRequestMembers(body []byte) []string {
	return a.UnknownRequestDocMembers(protocol.DocRoot(body))
}

// UnknownRequestDocMembers handles unknown request doc members.
func (a *Adapter) UnknownRequestDocMembers(root jsondoc.Value) []string {
	return jsonfacts.UnknownMemberNamesDoc(root, knownRequestMember)
}

func (a *Adapter) ReadsDocOnDemand(jsondoc.Value) bool { return true }

// ReadRequestView handles read request view.
func (a *Adapter) ReadRequestView(body []byte, headers http.Header) *rawview.Request {
	return a.ReadRequestDocView(protocol.DocRoot(body), headers)
}

// ReadRequestDocView handles read request doc view.
func (a *Adapter) ReadRequestDocView(root jsondoc.Value, _ http.Header) *rawview.Request {
	view := &rawview.Request{}
	if !root.Exists() {
		return view
	}
	if sysVal := root.Get("system"); sysVal.IsArray() {
		sys := gjson.Parse(jsonfacts.RawOf(sysVal))
		var blocks []rawview.Block
		var texts []string
		sys.ForEach(func(_, b gjson.Result) bool {
			if t := b.Get("text"); t.Type == gjson.String && t.Str != "" {
				s := strings.Clone(t.Str)
				texts = append(texts, s)
				blocks = append(blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(s)})
			}
			return true
		})
		if len(blocks) > 0 {
			view.SystemPrompt = jsondoc.Plain(strings.Join(texts, "\n"))
			view.SystemInstruction = rawview.System{NativeCarrier: systemCarrier, Blocks: blocks}
		}
	}

	gjson.Parse(jsonfacts.RawOf(root.Get("messages"))).ForEach(func(_, m gjson.Result) bool {
		role := m.Get("role").String()
		switch role {
		case "assistant":
			var blocks []rawview.Block
			m.Get("content").ForEach(func(_, b gjson.Result) bool {
				switch {
				case b.Get("text").Type == gjson.String:
					blocks = append(blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(b.Get("text").Str))})
				case b.Get("reasoningContent.reasoningText.text").Type == gjson.String:
					txt := jsondoc.Plain(strings.Clone(b.Get("reasoningContent.reasoningText.text").Str))
					blocks = append(blocks, rawview.Block{Type: canonical.ContentTypeReasoning, Text: txt, Reasoning: &rawview.Reasoning{Text: txt}})
				case b.Get("toolUse").IsObject():
					tu := b.Get("toolUse")
					argsRaw := tu.Get("input").Raw
					if argsRaw == "" {
						argsRaw = "{}"
					}
					blocks = append(blocks, rawview.Block{
						Type: canonical.ContentTypeToolCall,
						ToolCall: &rawview.ToolCall{
							Name:      strings.Clone(tu.Get("name").String()),
							Arguments: jsondoc.Plain(strings.Clone(argsRaw)),
						},
					})
				}
				return true
			})
			if len(blocks) > 0 {
				view.Messages = append(view.Messages, rawview.Message{Role: canonical.RoleAssistant, Blocks: blocks})
			}
		case "system":
			var blocks []rawview.Block
			m.Get("content").ForEach(func(_, b gjson.Result) bool {
				if t := b.Get("text"); t.Type == gjson.String && t.Str != "" {
					blocks = append(blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(t.Str))})
				}
				return true
			})
			if len(blocks) > 0 {
				view.Messages = append(view.Messages, rawview.Message{Role: canonical.RoleSystem, Blocks: blocks})
			}
		default:
			var toolBlocks, userBlocks []rawview.Block
			m.Get("content").ForEach(func(_, b gjson.Result) bool {
				switch {
				case b.Get("toolResult").IsObject():
					tr := b.Get("toolResult")
					var texts []string
					tr.Get("content").ForEach(func(_, it gjson.Result) bool {
						if it.Get("text").Type == gjson.String {
							texts = append(texts, it.Get("text").Str)
						} else if it.Get("json").Exists() {
							texts = append(texts, it.Get("json").Raw)
						}
						return true
					})
					toolBlocks = append(toolBlocks, rawview.Block{
						Type: canonical.ContentTypeToolResult,
						ToolResult: &rawview.ToolResult{
							Content: jsondoc.Plain(strings.Join(texts, "\n")),
						},
					})
				case b.Get("text").Type == gjson.String:
					userBlocks = append(userBlocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(b.Get("text").Str))})
				case b.Get("guardContent.text.text").Type == gjson.String:
					userBlocks = append(userBlocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(b.Get("guardContent.text.text").Str))})
				case b.Get("image").IsObject():
					img := b.Get("image")
					media := rawview.MediaFromText("image/"+strings.Clone(img.Get("format").String()), strings.Clone(img.Get("source.s3Location.uri").String()), jsondoc.Plain(img.Get("source.bytes").String()))
					userBlocks = append(userBlocks, rawview.Block{Type: canonical.ContentTypeImage, Image: media})
				case b.Get("document").IsObject(), b.Get("video").IsObject(), b.Get("audio").IsObject():
					userBlocks = append(userBlocks, rawview.Block{Type: canonical.ContentTypeDocument})
				}
				return true
			})
			if len(toolBlocks) > 0 {
				view.Messages = append(view.Messages, rawview.Message{Role: canonical.RoleTool, Blocks: toolBlocks})
			}
			if len(userBlocks) > 0 {
				view.Messages = append(view.Messages, rawview.Message{Role: canonical.RoleUser, Blocks: userBlocks})
			}
		}
		return true
	})

	gjson.Parse(jsonfacts.RawOf(root.Get("toolConfig").Get("tools"))).ForEach(func(_, item gjson.Result) bool {
		if ts := item.Get("toolSpec"); ts.IsObject() {
			var params map[string]any
			if s := ts.Get("inputSchema.json"); s.IsObject() {
				_ = json.Unmarshal([]byte(s.Raw), &params)
			}
			view.Tools = append(view.Tools, rawview.Tool{
				Type:            "function",
				Name:            strings.Clone(ts.Get("name").String()),
				Description:     strings.Clone(ts.Get("description").String()),
				Parameters:      rawview.FieldsFromMap(params),
				ParametersChars: rawview.MapChars(params),
			})
		} else if st := item.Get("systemTool"); st.IsObject() {
			view.Tools = append(view.Tools, rawview.Tool{
				Type:            "system_tool",
				Name:            strings.Clone(st.Get("name").String()),
				ParametersChars: rawview.MapChars(nil),
			})
		}
		return true
	})
	view.ProjectSystemInstruction()
	return view
}
