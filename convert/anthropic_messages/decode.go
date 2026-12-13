// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"encoding/json"
	"strconv"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func meta(fields structure.Object) map[string]json.RawMessage {
	raw, err := structure.JSONStringify(fields)
	if err != nil {
		panic("anthropicmessages: " + err.Error())
	}
	return map[string]json.RawMessage{namespace: json.RawMessage(raw)}
}

func stringify(v any) string {
	s, err := structure.JSONStringify(v)
	if err != nil {
		panic("anthropicmessages: " + err.Error())
	}
	return s
}

func present(v gjson.Result) any {
	if !v.Exists() {
		return structure.Omit
	}
	return v
}

func nonNull(v gjson.Result) any {
	if !v.Exists() || v.Type == gjson.Null {
		return structure.Omit
	}
	return v
}

func pick(o gjson.Result, keys ...string) structure.Object {
	out := make(structure.Object, 0, len(keys))
	for _, k := range keys {
		out = append(out, structure.Field{Key: k, Value: present(o.Get(k))})
	}
	return out
}

func citation(c gjson.Result) structure.Object {
	keys := map[string][]string{
		"web_search_result_location": {"type", "cited_text", "url", "title", "encrypted_index"},
		"page_location":              {"type", "cited_text", "document_index", "document_title", "start_page_number", "end_page_number", "file_id"},
		"char_location":              {"type", "cited_text", "document_index", "document_title", "start_char_index", "end_char_index", "file_id"},
		"content_block_location":     {"type", "cited_text", "document_index", "document_title", "start_block_index", "end_block_index", "file_id"},
		"search_result_location":     {"type", "cited_text", "search_result_index", "source", "title", "start_block_index", "end_block_index"},
	}[c.Get("type").String()]
	return pick(c, keys...)
}

func callerInfo(c gjson.Result) (structure.Object, bool) {
	if !c.Exists() || c.Type == gjson.Null {
		return nil, false
	}
	return structure.Object{{Key: "type", Value: c.Get("type")}, {Key: "toolId", Value: present(c.Get("tool_id"))}}, true
}

func callerMeta(c gjson.Result) map[string]json.RawMessage {
	if ci, ok := callerInfo(c); ok {
		return meta(structure.Object{{Key: "caller", Value: ci}})
	}
	return nil
}

type citationDocument struct{ title, filename, mediaType string }

func citationSource(c gjson.Result, docs []citationDocument) *v4.LanguageModelContent {
	switch c.Get("type").String() {
	case "web_search_result_location":
		return &v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL), ID: structure.Ptr(structure.GenerateID()),
			URL: structure.Ptr(c.Get("url").String()), Title: optString(c.Get("title")),
			ProviderMetadata: meta(structure.Object{{Key: "citedText", Value: c.Get("cited_text")}, {Key: "encryptedIndex", Value: c.Get("encrypted_index")}}),
		}
	case "page_location", "char_location":
		i := int(c.Get("document_index").Int())
		if i < 0 || i >= len(docs) {
			return nil
		}
		doc := docs[i]
		title := doc.title
		if t := c.Get("document_title"); t.Type == gjson.String {
			title = t.Str
		}
		md := structure.Object{{Key: "citedText", Value: c.Get("cited_text")}, {Key: "startCharIndex", Value: c.Get("start_char_index")}, {Key: "endCharIndex", Value: c.Get("end_char_index")}}
		if c.Get("type").String() == "page_location" {
			md = structure.Object{{Key: "citedText", Value: c.Get("cited_text")}, {Key: "startPageNumber", Value: c.Get("start_page_number")}, {Key: "endPageNumber", Value: c.Get("end_page_number")}}
		}
		src := &v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeDocument), ID: structure.Ptr(structure.GenerateID()),
			MediaType: structure.Ptr(doc.mediaType), Title: structure.Ptr(title), ProviderMetadata: meta(md),
		}
		if doc.filename != "" {
			src.Filename = structure.Ptr(doc.filename)
		}
		return src
	}
	return nil
}

func toolsetMemberInput(member string, input gjson.Result) structure.Object {
	out := structure.Object{{Key: "action", Value: member}}
	if input.IsObject() {
		input.ForEach(func(k, v gjson.Result) bool {
			out = append(out, structure.Field{Key: k.String(), Value: v})
			return true
		})
	}
	return out
}

func withType(t string, input gjson.Result) structure.Object {
	out := structure.Object{{Key: "type", Value: t}}
	input.ForEach(func(k, v gjson.Result) bool {
		if k.String() == "type" {
			out[0].Value = v
			return true
		}
		out = append(out, structure.Field{Key: k.String(), Value: v})
		return true
	})
	return out
}

func webFetchResult(c gjson.Result) structure.Object {
	doc := c.Get("content")
	src := doc.Get("source")
	return structure.Object{
		{Key: "type", Value: "web_fetch_result"}, {Key: "url", Value: c.Get("url")}, {Key: "retrievedAt", Value: present(c.Get("retrieved_at"))},
		{Key: "content", Value: structure.Object{
			{Key: "type", Value: doc.Get("type")}, {Key: "title", Value: present(doc.Get("title"))}, {Key: "citations", Value: citationsConfig(doc.Get("citations"))},
			{Key: "source", Value: structure.Object{{Key: "type", Value: src.Get("type")}, {Key: "mediaType", Value: src.Get("media_type")}, {Key: "data", Value: src.Get("data")}}},
		}},
	}
}

func citationsConfig(c gjson.Result) any {
	if !c.Exists() {
		return structure.Omit
	}
	return pick(c, "enabled")
}

func webSearchResults(content gjson.Result) []structure.Object {
	out := []structure.Object{}
	for _, r := range content.Array() {
		pageAge := r.Get("page_age")
		var pa any = nil
		if pageAge.Type == gjson.String {
			pa = pageAge
		}
		out = append(out, structure.Object{
			{Key: "url", Value: r.Get("url")}, {Key: "title", Value: nonNull(r.Get("title"))}, {Key: "pageAge", Value: pa},
			{Key: "encryptedContent", Value: r.Get("encrypted_content")}, {Key: "type", Value: r.Get("type")},
		})
	}
	return out
}

func webSearchSource(r gjson.Result) *v4.LanguageModelContent {
	var pa any = nil
	if r.Get("page_age").Type == gjson.String {
		pa = r.Get("page_age")
	}
	return &v4.LanguageModelContent{
		Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL), ID: structure.Ptr(structure.GenerateID()),
		URL: structure.Ptr(r.Get("url").String()), Title: optString(r.Get("title")), ProviderMetadata: meta(structure.Object{{Key: "pageAge", Value: pa}}),
	}
}

func codeExecutionOutputs(c gjson.Result) []structure.Object {
	out := []structure.Object{}
	for _, x := range c.Array() {
		out = append(out, pick(x, "type", "file_id"))
	}
	return out
}

func codeExecutionResult(c gjson.Result) (structure.Object, bool) {
	switch c.Get("type").String() {
	case "code_execution_result":
		return structure.Object{{Key: "type", Value: c.Get("type")}, {Key: "stdout", Value: c.Get("stdout")}, {Key: "stderr", Value: c.Get("stderr")}, {Key: "return_code", Value: c.Get("return_code")}, {Key: "content", Value: codeExecutionOutputs(c.Get("content"))}}, false
	case "encrypted_code_execution_result":
		return structure.Object{{Key: "type", Value: c.Get("type")}, {Key: "encrypted_stdout", Value: c.Get("encrypted_stdout")}, {Key: "stderr", Value: c.Get("stderr")}, {Key: "return_code", Value: c.Get("return_code")}, {Key: "content", Value: codeExecutionOutputs(c.Get("content"))}}, false
	case "code_execution_tool_result_error":
		return structure.Object{{Key: "type", Value: "code_execution_tool_result_error"}, {Key: "errorCode", Value: c.Get("error_code")}}, true
	}
	return nil, false
}

func codeExecution20250825Result(c gjson.Result) structure.Object {
	keys := map[string][]string{
		"bash_code_execution_result":                    {"type", "content", "stdout", "stderr", "return_code"},
		"bash_code_execution_tool_result_error":         {"type", "error_code"},
		"text_editor_code_execution_tool_result_error":  {"type", "error_code"},
		"text_editor_code_execution_view_result":        {"type", "content", "file_type", "num_lines", "start_line", "total_lines"},
		"text_editor_code_execution_create_result":      {"type", "is_file_update"},
		"text_editor_code_execution_str_replace_result": {"type", "lines", "new_lines", "new_start", "old_lines", "old_start"},
	}[c.Get("type").String()]
	o := pick(c, keys...)
	if c.Get("type").String() == "bash_code_execution_result" {
		outs := []structure.Object{}
		for _, x := range c.Get("content").Array() {
			outs = append(outs, pick(x, "type", "file_id"))
		}
		o[1].Value = outs
	}
	return o
}

func toolSearchResult(c gjson.Result) (any, bool) {
	if c.Get("type").String() == "tool_search_tool_search_result" {
		refs := []structure.Object{}
		for _, r := range c.Get("tool_references").Array() {
			refs = append(refs, structure.Object{{Key: "type", Value: r.Get("type")}, {Key: "toolName", Value: r.Get("tool_name")}})
		}
		return refs, false
	}
	return structure.Object{{Key: "type", Value: "tool_search_tool_result_error"}, {Key: "errorCode", Value: c.Get("error_code")}}, true
}

func advisorResult(c gjson.Result) (structure.Object, bool) {
	switch c.Get("type").String() {
	case "advisor_result":
		return structure.Object{{Key: "type", Value: "advisor_result"}, {Key: "text", Value: c.Get("text")}, {Key: "stopReason", Value: nonNull(c.Get("stop_reason"))}}, false
	case "advisor_redacted_result":
		return structure.Object{{Key: "type", Value: "advisor_redacted_result"}, {Key: "encryptedContent", Value: c.Get("encrypted_content")}, {Key: "stopReason", Value: nonNull(c.Get("stop_reason"))}}, false
	}
	return structure.Object{{Key: "type", Value: "advisor_tool_result_error"}, {Key: "errorCode", Value: c.Get("error_code")}}, true
}

func mcpContent(c gjson.Result) any {
	if !c.IsArray() {
		return c
	}
	out := []any{}
	for _, x := range c.Array() {
		if x.IsObject() {
			out = append(out, pick(x, "type", "text", "citations"))
		} else {
			out = append(out, x)
		}
	}
	return out
}

func rawJSON(v any) json.RawMessage { return json.RawMessage(stringify(v)) }

func nativeCall(block gjson.Result, name string) *composite.PartExt {
	call := &ext.ServerToolCall{ID: block.Get("id").String(), Name: structure.Ptr(name), Kind: serverToolKind(name), ExecutedBy: ext.ServerToolCallExecutedByUpstream, Native: json.RawMessage(block.Raw)}
	switch call.Kind {
	case ext.ServerToolCallKindWebSearch:
		call.Action = structure.Ptr("search")
	case ext.ServerToolCallKindWebFetch:
		call.Action = structure.Ptr("open_page")
	}
	if in := block.Get("input"); in.IsObject() {
		call.Input = json.RawMessage(in.Raw)
	}
	return &composite.PartExt{ServerToolCall: call}
}

func nativeResult(block gjson.Result) *composite.PartExt {
	result := &ext.ServerToolResult{CallID: block.Get("tool_use_id").String(), Kind: ext.ServerToolResultKind(serverToolKind(block.Get("type").String())), ExecutedBy: ext.ServerToolResultExecutedByUpstream, Native: json.RawMessage(block.Raw)}
	content := block.Get("content")
	if code := content.Get("error_code"); code.Type == gjson.String {
		result.ErrorCode = structure.Ptr(code.Str)
		return &composite.PartExt{ServerToolResult: result}
	}
	switch result.Kind {
	case ext.ServerToolResultKindWebSearch:
		for _, r := range content.Array() {
			item := ext.ServerToolResultResults{URL: r.Get("url").String(), Title: stringField(r.Get("title")), PageAge: stringField(r.Get("page_age")), Encrypted: stringField(r.Get("encrypted_content"))}
			result.Results = append(result.Results, item)
		}
	case ext.ServerToolResultKindWebFetch:
		if content.Get("type").String() == "web_fetch_result" {
			doc := content.Get("content")
			result.Document = &ext.ServerToolResultDocument{
				URL: content.Get("url").String(), Title: stringField(doc.Get("title")), MediaType: stringField(doc.Get("source.media_type")),
				Text: stringField(doc.Get("source.data")), RetrievedAt: stringField(content.Get("retrieved_at")),
			}
		}
	}
	return &composite.PartExt{ServerToolResult: result}
}

func stringField(v gjson.Result) *string {
	if v.Type != gjson.String {
		return nil
	}
	return structure.Ptr(v.Str)
}

func serverToolKind(name string) ext.ServerToolCallKind {
	switch name {
	case "web_search", "web_search_tool_result":
		return ext.ServerToolCallKindWebSearch
	case "web_fetch", "web_fetch_tool_result":
		return ext.ServerToolCallKindWebFetch
	case "code_execution", "code_execution_tool_result", "bash_code_execution_tool_result", "text_editor_code_execution_tool_result":
		return ext.ServerToolCallKindCodeExecution
	case "tool_search_tool_regex", "tool_search_tool_bm25", "tool_search_tool_result":
		return ext.ServerToolCallKindToolSearch
	case "mcp_tool_result":
		return ext.ServerToolCallKindMcp
	}
	return ext.ServerToolCallKindOther
}

func serverToolCall(name string, input gjson.Result) (toolName, inputJSON string, ok bool) {
	switch name {
	case "text_editor_code_execution", "bash_code_execution":
		return "code_execution", stringify(withType(name, input)), true
	case "web_search", "web_fetch":
		return name, stringify(jsInput(input)), true
	case "code_execution":
		if input.IsObject() && input.Get("code").Exists() && !input.Get("type").Exists() {
			return name, stringify(withType("programmatic-tool-call", input)), true
		}
		return name, stringify(jsInput(input)), true
	case "tool_search_tool_regex", "tool_search_tool_bm25", "advisor":
		return name, stringify(jsInput(input)), true
	}
	return "", "", false
}

func jsInput(input gjson.Result) any {
	if !input.Exists() {
		return nil
	}
	return input
}

func decodeContent(blocks gjson.Result) []composite.Content {
	var out []composite.Content
	add := func(c v4.LanguageModelContent, x *composite.PartExt) {
		out = append(out, composite.Content{LanguageModelContent: c, Ext: x})
	}
	mcpCalls := map[string]v4.LanguageModelContent{}
	serverToolCalls := map[string]string{}
	var docs []citationDocument
	for _, b := range blocks.Array() {
		switch b.Get("type").String() {
		case "text":
			c := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr(b.Get("text").String())}
			var web []structure.Object
			var extCits []ext.Citation
			for _, ct := range b.Get("citations").Array() {
				if ct.Get("type").String() == "web_search_result_location" {
					web = append(web, citation(ct))
				}
				extCits = append(extCits, anthropicExtCitation(ct))
			}
			if len(web) > 0 {
				c.ProviderMetadata = meta(structure.Object{{Key: "citations", Value: web}})
			}
			var pe *composite.PartExt
			if len(extCits) > 0 {
				pe = &composite.PartExt{Citation: extCits}
			}
			add(c, pe)
			for _, ct := range b.Get("citations").Array() {
				if src := citationSource(ct, docs); src != nil {
					add(*src, nil)
				}
			}
		case "thinking":
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(b.Get("thinking").String()), ProviderMetadata: meta(structure.Object{{Key: "signature", Value: b.Get("signature")}})}, nil)
		case "redacted_thinking":
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(""), ProviderMetadata: meta(structure.Object{{Key: "redactedData", Value: b.Get("data")}})}, nil)
		case "container_upload":
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeCustom, Kind: structure.Ptr("anthropic.container_upload"), ProviderMetadata: meta(structure.Object{{Key: "fileId", Value: b.Get("file_id")}})}, nil)
		case "compaction":
			if b.Get("content").String() == "" {
				continue
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr(b.Get("content").String()), ProviderMetadata: meta(structure.Object{{Key: "type", Value: "compaction"}, {Key: "signature", Value: nonNull(b.Get("signature"))}})}, nil)
		case "tool_use":
			id, name := b.Get("id").String(), b.Get("name").String()
			if ts := b.Get("toolset_name"); ts.Type == gjson.String {
				fields := structure.Object{{Key: "toolsetName", Value: ts}}
				if ci, ok := callerInfo(b.Get("caller")); ok {
					fields = append(fields, structure.Field{Key: "caller", Value: ci})
				}
				add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(ts.Str), Input: structure.Ptr(stringify(toolsetMemberInput(name, b.Get("input")))), ProviderMetadata: meta(fields)}, nil)
				continue
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Input: structure.Ptr(stringify(jsInput(b.Get("input")))), ProviderMetadata: callerMeta(b.Get("caller"))}, nil)
		case "server_tool_use":
			id, name := b.Get("id").String(), b.Get("name").String()
			toolName, input, ok := serverToolCall(name, b.Get("input"))
			if !ok {
				continue
			}
			if name == "tool_search_tool_regex" || name == "tool_search_tool_bm25" {
				serverToolCalls[id] = name
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(toolName), Input: structure.Ptr(input), ProviderExecuted: structure.Ptr(true), ProviderMetadata: callerMeta(b.Get("caller"))}, nativeCall(b, toolName))
		case "mcp_tool_use":
			id := b.Get("id").String()
			c := v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(b.Get("name").String()), Input: structure.Ptr(stringify(jsInput(b.Get("input")))),
				ProviderExecuted: structure.Ptr(true), Dynamic: structure.Ptr(true), ProviderMetadata: meta(structure.Object{{Key: "type", Value: "mcp-tool-use"}, {Key: "serverName", Value: b.Get("server_name")}}),
			}
			mcpCalls[id] = c
			x := nativeCall(b, b.Get("name").String())
			x.ServerToolCall.Kind = ext.ServerToolCallKindMcp
			add(c, x)
		case "mcp_tool_result":
			content := v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(b.Get("tool_use_id").String()), ToolName: structure.Ptr(""),
				IsError: structure.Ptr(b.Get("is_error").Bool()), Result: rawJSON(mcpContent(b.Get("content"))), Dynamic: structure.Ptr(true),
			}
			if call, ok := mcpCalls[b.Get("tool_use_id").String()]; ok {
				content.ToolName, content.ProviderMetadata = call.ToolName, call.ProviderMetadata
			}
			add(content, nativeResult(b))
		case "web_fetch_tool_result":
			c := b.Get("content")
			r := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(b.Get("tool_use_id").String()), ToolName: structure.Ptr("web_fetch"), ProviderMetadata: callerMeta(b.Get("caller"))}
			switch c.Get("type").String() {
			case "web_fetch_result":
				title := c.Get("content.title").String()
				if c.Get("content.title").Type != gjson.String {
					title = c.Get("url").String()
				}
				docs = append(docs, citationDocument{title: title, mediaType: c.Get("content.source.media_type").String()})
				r.Result = rawJSON(webFetchResult(c))
			case "web_fetch_tool_result_error":
				r.IsError = structure.Ptr(true)
				r.Result = rawJSON(structure.Object{{Key: "type", Value: "web_fetch_tool_result_error"}, {Key: "errorCode", Value: c.Get("error_code")}})
			default:
				continue
			}
			add(r, nativeResult(b))
		case "web_search_tool_result":
			c := b.Get("content")
			r := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(b.Get("tool_use_id").String()), ToolName: structure.Ptr("web_search"), ProviderMetadata: callerMeta(b.Get("caller"))}
			if c.IsArray() {
				r.Result = rawJSON(webSearchResults(c))
				add(r, nativeResult(b))
				for _, res := range c.Array() {
					add(*webSearchSource(res), nil)
				}
				continue
			}
			r.IsError = structure.Ptr(true)
			r.Result = rawJSON(structure.Object{{Key: "type", Value: "web_search_tool_result_error"}, {Key: "errorCode", Value: c.Get("error_code")}})
			add(r, nativeResult(b))
		case "code_execution_tool_result":
			res, isErr := codeExecutionResult(b.Get("content"))
			if res == nil {
				continue
			}
			r := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(b.Get("tool_use_id").String()), ToolName: structure.Ptr("code_execution"), Result: rawJSON(res)}
			if isErr {
				r.IsError = structure.Ptr(true)
			}
			add(r, nativeResult(b))
		case "bash_code_execution_tool_result", "text_editor_code_execution_tool_result":
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(b.Get("tool_use_id").String()), ToolName: structure.Ptr("code_execution"), Result: rawJSON(codeExecution20250825Result(b.Get("content")))}, nativeResult(b))
		case "tool_search_tool_result":
			name := serverToolCalls[b.Get("tool_use_id").String()]
			if name == "" {
				name = "tool_search_tool_regex"
			}
			res, isErr := toolSearchResult(b.Get("content"))
			r := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(b.Get("tool_use_id").String()), ToolName: structure.Ptr(name), Result: rawJSON(res)}
			if isErr {
				r.IsError = structure.Ptr(true)
			}
			add(r, nativeResult(b))
		case "advisor_tool_result":
			res, isErr := advisorResult(b.Get("content"))
			r := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(b.Get("tool_use_id").String()), ToolName: structure.Ptr("advisor"), Result: rawJSON(res)}
			if isErr {
				r.IsError = structure.Ptr(true)
			}
			add(r, nativeResult(b))
		case "fallback":
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeCustom, Kind: structure.Ptr("anthropic.fallback"), ProviderMetadata: meta(fallbackMeta(b))}, nil)
		}
	}
	return out
}

func anthropicExtCitation(c gjson.Result) ext.Citation {
	ec := ext.Citation{Native: json.RawMessage(c.Raw)}
	typ := ext.CitationLocationType(c.Get("type").String())
	if typ == ext.CitationLocationTypeWebSearchResultLocation {
		if u := c.Get("url"); u.Type == gjson.String && u.Str != "" {
			ec.URL = structure.Ptr(u.Str)
		}
	}
	if t := c.Get("title"); t.Type == gjson.String {
		ec.Title = structure.Ptr(t.Str)
	} else if dt := c.Get("document_title"); dt.Type == gjson.String {
		ec.Title = structure.Ptr(dt.Str)
	}
	if ct := c.Get("cited_text"); ct.Type == gjson.String && ct.Str != "" {
		ec.CitedText = structure.Ptr(ct.Str)
	}
	if typ.Valid() {
		ec.Location = &ext.CitationLocation{Type: typ}
	}
	return ec
}
func fallbackMeta(b gjson.Result) structure.Object {
	return structure.Object{{Key: "type", Value: "fallback"}, {Key: "from", Value: pick(b.Get("from"), "model")}, {Key: "to", Value: pick(b.Get("to"), "model")}}
}

func stopDetails(s gjson.Result) (structure.Object, bool) {
	if !s.Exists() || s.Type == gjson.Null {
		return nil, false
	}
	return structure.Object{
		{Key: "type", Value: s.Get("type")}, {Key: "category", Value: nonNull(s.Get("category"))},
		{Key: "explanation", Value: nonNull(s.Get("explanation"))}, {Key: "recommendedModel", Value: nonNull(s.Get("recommended_model"))},
	}, true
}

func contextManagement(c gjson.Result) any {
	if !c.IsObject() {
		return nil
	}
	edits := []structure.Object{}
	for _, e := range c.Get("applied_edits").Array() {
		switch e.Get("type").String() {
		case "clear_tool_uses_20250919":
			edits = append(edits, structure.Object{{Key: "type", Value: e.Get("type")}, {Key: "clearedToolUses", Value: e.Get("cleared_tool_uses")}, {Key: "clearedInputTokens", Value: e.Get("cleared_input_tokens")}})
		case "clear_thinking_20251015":
			edits = append(edits, structure.Object{{Key: "type", Value: e.Get("type")}, {Key: "clearedThinkingTurns", Value: e.Get("cleared_thinking_turns")}, {Key: "clearedInputTokens", Value: e.Get("cleared_input_tokens")}})
		case "compact_20260112":
			edits = append(edits, structure.Object{{Key: "type", Value: e.Get("type")}})
		}
	}
	return structure.Object{{Key: "appliedEdits", Value: edits}}
}

func iterations(its gjson.Result) any {
	if !its.IsArray() {
		return nil
	}
	out := []structure.Object{}
	for _, it := range its.Array() {
		o := structure.Object{{Key: "type", Value: it.Get("type")}, {Key: "model", Value: nonNull(it.Get("model"))}, {Key: "inputTokens", Value: it.Get("input_tokens")}, {Key: "outputTokens", Value: it.Get("output_tokens")}}
		if v := it.Get("cache_creation_input_tokens"); v.Int() != 0 {
			o = append(o, structure.Field{Key: "cacheCreationInputTokens", Value: v})
		}
		if v := it.Get("cache_read_input_tokens"); v.Int() != 0 {
			o = append(o, structure.Field{Key: "cacheReadInputTokens", Value: v})
		}
		out = append(out, o)
	}
	return out
}

func containerMeta(c gjson.Result, withSkills bool) any {
	if !c.IsObject() {
		return nil
	}
	var skills any = nil
	if withSkills && c.Get("skills").IsArray() {
		list := []structure.Object{}
		for _, s := range c.Get("skills").Array() {
			list = append(list, structure.Object{{Key: "type", Value: s.Get("type")}, {Key: "skillId", Value: s.Get("skill_id")}, {Key: "version", Value: s.Get("version")}})
		}
		skills = list
	}
	return structure.Object{{Key: "expiresAt", Value: c.Get("expires_at")}, {Key: "id", Value: c.Get("id")}, {Key: "skills", Value: skills}}
}

func usagePicked(u gjson.Result) structure.Object {
	out := structure.Object{}
	u.ForEach(func(k, v gjson.Result) bool {
		if k.String() == "iterations" && v.IsArray() {
			list := []structure.Object{}
			for _, it := range v.Array() {
				list = append(list, pick(it, "type", "model", "input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"))
			}
			out = append(out, structure.Field{Key: k.String(), Value: list})
			return true
		}
		if k.String() == "output_tokens_details" && v.IsObject() {
			out = append(out, structure.Field{Key: k.String(), Value: pick(v, "thinking_tokens")})
			return true
		}
		out = append(out, structure.Field{Key: k.String(), Value: v})
		return true
	})
	return out
}

func safeguardResults(s gjson.Result) []structure.Object {
	out := []structure.Object{}
	for _, r := range s.Array() {
		status := r.Get("status")
		st := structure.Object{{Key: "type", Value: status.Get("type")}}
		if tu := status.Get("tool_uses"); tu.Exists() {
			if tu.IsObject() {
				m := structure.Object{}
				tu.ForEach(func(k, v gjson.Result) bool {
					m = append(m, structure.Field{Key: k.String(), Value: pick(v, "type", "outcome", "explanation")})
					return true
				})
				st = append(st, structure.Field{Key: "tool_uses", Value: m})
			} else {
				st = append(st, structure.Field{Key: "tool_uses", Value: tu})
			}
		}
		out = append(out, structure.Object{{Key: "type", Value: r.Get("type")}, {Key: "status", Value: st}})
	}
	return out
}

func inputTransformations(s gjson.Result) []structure.Object {
	out := []structure.Object{}
	for _, t := range s.Array() {
		out = append(out, pick(t, "type", "path", "reason"))
	}
	return out
}

func providerMetadataOf(w gjson.Result) structure.Object {
	md := structure.Object{{Key: "usage", Value: usagePicked(w.Get("usage"))}, {Key: "stopSequence", Value: nullable(w.Get("stop_sequence"))}}
	if sd, ok := stopDetails(w.Get("stop_details")); ok {
		md = append(md, structure.Field{Key: "stopDetails", Value: sd})
	}
	if it := w.Get("input_transformations"); it.IsArray() {
		md = append(md, structure.Field{Key: "inputTransformations", Value: inputTransformations(it)})
	}
	if sr := w.Get("safeguard_results"); sr.IsArray() {
		md = append(md, structure.Field{Key: "safeguardResults", Value: safeguardResults(sr)})
	}
	return append(md,
		structure.Field{Key: "iterations", Value: iterations(w.Get("usage.iterations"))},
		structure.Field{Key: "container", Value: containerMeta(w.Get("container"), true)},
		structure.Field{Key: "contextManagement", Value: contextManagement(w.Get("context_management"))},
	)
}

func nullable(v gjson.Result) any {
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	return v
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }
