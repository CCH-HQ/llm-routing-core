// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistral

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

var knownChatRequestMembers = map[string]bool{
	"model": true, "messages": true, "temperature": true, "top_p": true,
	"max_tokens": true, "stream": true, "stop": true, "random_seed": true,
	"metadata": true, "response_format": true, "tools": true, "tool_choice": true,
	"presence_penalty": true, "frequency_penalty": true, "n": true, "prediction": true,
	"parallel_tool_calls": true, "prompt_mode": true, "safe_prompt": true,
	"reasoning_effort": true, "guardrails": true, "document_image_limit": true,
	"document_page_limit": true,
}

func knownChatMember(name string) bool { return knownChatRequestMembers[name] }

// UnknownRequestMembers handles unknown request members.
func (a *Adapter) UnknownRequestMembers(body []byte) []string {
	if a.endpoint != chatEndpointKey {
		return nil
	}
	return a.UnknownRequestDocMembers(protocol.DocRoot(body))
}

// UnknownRequestDocMembers handles unknown request doc members.
func (a *Adapter) UnknownRequestDocMembers(root jsondoc.Value) []string {
	if a.endpoint != chatEndpointKey {
		return nil
	}
	return jsonfacts.UnknownMemberNamesDoc(root, knownChatMember)
}

func (a *Adapter) ReadsDocOnDemand(jsondoc.Value) bool {
	return a.endpoint == chatEndpointKey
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
		switch m.Get("role").String() {
		case "system", "developer":
			txt := extractMistralPlain(m.Get("content"))
			if txt != "" {
				view.Messages = append(view.Messages, rawview.Message{
					Role:   canonical.RoleSystem,
					Blocks: []rawview.Block{{Type: canonical.ContentTypeText, Text: jsondoc.Plain(txt)}},
				})
			}
		case "user":
			view.Messages = append(view.Messages, rawview.Message{
				Role:   canonical.RoleUser,
				Blocks: readMistralUserBlocks(m.Get("content")),
			})
		case "assistant":
			view.Messages = append(view.Messages, rawview.Message{
				Role:   canonical.RoleAssistant,
				Blocks: readMistralAssistantBlocks(m),
			})
		case "tool":
			txt := jsondoc.Plain(extractMistralPlain(m.Get("content")))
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

func extractMistralPlain(c gjson.Result) string {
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

func readMistralUserBlocks(c gjson.Result) []rawview.Block {
	if c.Type == gjson.String {
		return []rawview.Block{{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(c.Str))}}
	}
	var out []rawview.Block
	c.ForEach(func(_, item gjson.Result) bool {
		switch item.Get("type").String() {
		case "image_url":
			iu := item.Get("image_url")
			u := iu.String()
			if iu.IsObject() {
				u = iu.Get("url").String()
			}
			out = append(out, rawview.Block{
				Type:  canonical.ContentTypeImage,
				Image: rawview.MediaFromText("image/png", strings.Clone(u), jsondoc.Plain("")),
			})
		default:
			out = append(out, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(item.Get("text").String()))})
		}
		return true
	})
	return out
}

func readMistralAssistantBlocks(m gjson.Result) []rawview.Block {
	var out []rawview.Block
	c := m.Get("content")
	if c.Type == gjson.String && c.Str != "" {
		out = append(out, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(c.Str))})
	} else if c.IsArray() {
		c.ForEach(func(_, item gjson.Result) bool {
			switch item.Get("type").String() {
			case "thinking":
				var sb strings.Builder
				item.Get("thinking").ForEach(func(_, sub gjson.Result) bool {
					sb.WriteString(sub.Get("text").String())
					return true
				})
				t := jsondoc.Plain(sb.String())
				out = append(out, rawview.Block{Type: canonical.ContentTypeReasoning, Text: t, Reasoning: &rawview.Reasoning{Text: t}})
			default:
				if s := item.Get("text").String(); s != "" {
					out = append(out, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(strings.Clone(s))})
				}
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
