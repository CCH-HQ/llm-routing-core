// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package cohere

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

var knownRequestMembers = map[string]bool{
	"model": true, "messages": true, "tools": true, "strict_tools": true,
	"documents": true, "citation_options": true, "response_format": true,
	"safety_mode": true, "max_tokens": true, "stop_sequences": true,
	"temperature": true, "seed": true, "frequency_penalty": true,
	"presence_penalty": true, "k": true, "p": true, "logprobs": true,
	"tool_choice": true, "thinking": true, "priority": true, "stream": true,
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

func (a *Adapter) ReadsDocOnDemand(jsondoc.Value) bool {
	return a.endpoint == "cohere.conversation.cohere_chat.create"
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
		role := m.Get("role").String()
		switch role {
		case "system", "developer":
			txt := extractPlain(m.Get("content"))
			if txt != "" {
				view.Messages = append(view.Messages, rawview.Message{
					Role:   canonical.RoleSystem,
					Blocks: []rawview.Block{{Type: canonical.ContentTypeText, Text: jsondoc.Plain(txt)}},
				})
			}
		case "user":
			view.Messages = append(view.Messages, rawview.Message{
				Role:   canonical.RoleUser,
				Blocks: readUserBlocks(m.Get("content")),
			})
		case "assistant":
			view.Messages = append(view.Messages, rawview.Message{
				Role:   canonical.RoleAssistant,
				Blocks: readAssistantBlocks(m),
			})
		case "tool":
			txt := jsondoc.Plain(extractPlain(m.Get("content")))
			view.Messages = append(view.Messages, rawview.Message{
				Role: canonical.RoleTool,
				Blocks: []rawview.Block{{
					Type:       canonical.ContentTypeToolResult,
					ToolResult: &rawview.ToolResult{Content: txt},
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

func extractPlain(c gjson.Result) string {
	if c.Type == gjson.String {
		return strings.Clone(c.Str)
	}
	if !c.IsArray() {
		return ""
	}
	var b strings.Builder
	c.ForEach(func(_, item gjson.Result) bool {
		b.WriteString(item.Get("text").String())
		return true
	})
	return b.String()
}

func readUserBlocks(c gjson.Result) []rawview.Block {
	if c.Type == gjson.String {
		return []rawview.Block{{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(c.Str))}}
	}
	var out []rawview.Block
	c.ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").String() == "image_url" {
			out = append(out, rawview.Block{
				Type:  canonical.ContentTypeImage,
				Image: rawview.MediaFromText("image/png", strings.Clone(item.Get("image_url.url").String()), jsondoc.Plain("")),
			})
		} else {
			out = append(out, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(item.Get("text").String()))})
		}
		return true
	})
	return out
}

func readAssistantBlocks(m gjson.Result) []rawview.Block {
	var out []rawview.Block
	c := m.Get("content")
	if c.Type == gjson.String && c.Str != "" {
		out = append(out, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(c.Str))})
	} else if c.IsArray() {
		c.ForEach(func(_, item gjson.Result) bool {
			if item.Get("type").String() == "thinking" {
				t := jsondoc.Plain(strings.Clone(item.Get("thinking").String()))
				out = append(out, rawview.Block{Type: canonical.ContentTypeReasoning, Text: t, Reasoning: &rawview.Reasoning{Text: t}})
			} else if s := item.Get("text").String(); s != "" {
				out = append(out, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(s))})
			}
			return true
		})
	}
	m.Get("tool_calls").ForEach(func(_, tc gjson.Result) bool {
		out = append(out, rawview.Block{
			Type: canonical.ContentTypeToolCall,
			ToolCall: &rawview.ToolCall{
				Name:      strings.Clone(tc.Get("function.name").String()),
				Arguments: jsondoc.Plain(strings.Clone(tc.Get("function.arguments").String())),
			},
		})
		return true
	})
	return out
}
