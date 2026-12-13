// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package ollama

import (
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

var knownChatMembers = map[string]bool{
	"model": true, "messages": true, "tools": true, "format": true,
	"options": true, "stream": true, "think": true, "keep_alive": true,
	"truncate": true, "shift": true, "logprobs": true, "top_logprobs": true,
	"runner": true,
}

func knownChatMember(name string) bool { return knownChatMembers[name] }

// UnknownRequestMembers handles unknown request members.
func (a *Adapter) UnknownRequestMembers(body []byte) []string {
	return a.UnknownRequestDocMembers(protocol.DocRoot(body))
}

// UnknownRequestDocMembers handles unknown request doc members.
func (a *Adapter) UnknownRequestDocMembers(root jsondoc.Value) []string {
	return jsonfacts.UnknownMemberNamesDoc(root, knownChatMember)
}

func (a *Adapter) ReadsDocOnDemand(jsondoc.Value) bool {
	return a.endpoint == "ollama.conversation.ollama_chat.create"
}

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
	gjson.Parse(jsonfacts.RawOf(root.Get("messages"))).ForEach(func(_, m gjson.Result) bool {
		switch strings.ToLower(m.Get("role").String()) {
		case "system", "developer":
			if txt := m.Get("content").String(); txt != "" {
				view.Messages = append(view.Messages, rawview.Message{
					Role:   canonical.RoleSystem,
					Blocks: []rawview.Block{{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(txt))}},
				})
			}
		case "user":
			var blocks []rawview.Block
			if txt := m.Get("content").String(); txt != "" || len(m.Get("images").Array()) == 0 {
				blocks = append(blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(txt))})
			}
			m.Get("images").ForEach(func(_, img gjson.Result) bool {
				blocks = append(blocks, rawview.Block{
					Type:  canonical.ContentTypeImage,
					Image: rawview.MediaFromText("image/png", "", jsondoc.Plain(strings.Clone(img.String()))),
				})
				return true
			})
			view.Messages = append(view.Messages, rawview.Message{Role: canonical.RoleUser, Blocks: blocks})
		case "assistant":
			var blocks []rawview.Block
			if th := m.Get("thinking").String(); th != "" {
				t := jsondoc.Plain(strings.Clone(th))
				blocks = append(blocks, rawview.Block{Type: canonical.ContentTypeReasoning, Text: t, Reasoning: &rawview.Reasoning{Text: t}})
			}
			if txt := m.Get("content").String(); txt != "" {
				blocks = append(blocks, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(txt))})
			}
			m.Get("tool_calls").ForEach(func(_, tc gjson.Result) bool {
				blocks = append(blocks, rawview.Block{
					Type: canonical.ContentTypeToolCall,
					ToolCall: &rawview.ToolCall{
						Name:      strings.Clone(tc.Get("function.name").String()),
						Arguments: jsondoc.Plain(strings.Clone(tc.Get("function.arguments").Raw)),
					},
				})
				return true
			})
			view.Messages = append(view.Messages, rawview.Message{Role: canonical.RoleAssistant, Blocks: blocks})
		case "tool":
			view.Messages = append(view.Messages, rawview.Message{
				Role: canonical.RoleTool,
				Blocks: []rawview.Block{{
					Type:       canonical.ContentTypeToolResult,
					ToolResult: &rawview.ToolResult{Content: jsondoc.Plain(strings.Clone(m.Get("content").String()))},
				}},
			})
		}
		return true
	})
	gjson.Parse(jsonfacts.RawOf(root.Get("tools"))).ForEach(func(_, t gjson.Result) bool {
		fn := t.Get("function")
		if fn.IsObject() {
			view.Tools = append(view.Tools, rawview.Tool{
				Type:        "function",
				Name:        strings.Clone(fn.Get("name").String()),
				Description: strings.Clone(fn.Get("description").String()),
			})
		}
		return true
	})
	view.ProjectSystemInstruction()
	return view
}
