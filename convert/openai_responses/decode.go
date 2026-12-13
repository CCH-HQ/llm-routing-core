// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var hostedKinds = map[string]ext.ServerToolCallKind{
	"web_search_call":       ext.ServerToolCallKindWebSearch,
	"code_interpreter_call": ext.ServerToolCallKindCodeExecution,
	"mcp_call":              ext.ServerToolCallKindMcp,
	"mcp_approval_request":  ext.ServerToolCallKindMcp,
	"tool_search_call":      ext.ServerToolCallKindToolSearch,
}

func identity(item gjson.Result) *ext.ItemIdentity {
	t := item.Get("type").String()
	return &ext.ItemIdentity{ItemID: item.Get("id").String(), ItemType: &t}
}

func hostedCall(item gjson.Result, name string) *composite.PartExt {
	kind, ok := hostedKinds[item.Get("type").String()]
	if !ok {
		kind = ext.ServerToolCallKindOther
	}
	return &composite.PartExt{
		ItemIdentity:   identity(item),
		ServerToolCall: &ext.ServerToolCall{ID: item.Get("id").String(), Name: structure.Ptr(name), Kind: kind, ExecutedBy: ext.ServerToolCallExecutedByUpstream, Native: json.RawMessage(item.Raw)},
	}
}

func (d Dialect) meta(fields structure.Object) (map[string]json.RawMessage, error) {
	raw, err := structure.JSONStringify(fields)
	if err != nil {
		return nil, err
	}
	return map[string]json.RawMessage{d.Namespace: json.RawMessage(raw)}, nil
}

func stringify(v any) (*string, error) {
	s, err := structure.JSONStringify(v)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func present(v gjson.Result) any {
	if !v.Exists() {
		return structure.Omit
	}
	return v
}

func mapWebSearchOutput(action gjson.Result) structure.Object {
	if !action.Exists() || action.Type == gjson.Null {
		return structure.Object{}
	}
	switch action.Get("type").String() {
	case "search":
		a := structure.Object{{Key: "type", Value: "search"}, {Key: "query", Value: structure.Omit}}
		if q := action.Get("query"); q.Exists() && q.Type != gjson.Null {
			a[1].Value = q
		}
		if qs := action.Get("queries"); qs.Exists() && qs.Type != gjson.Null {
			a = append(a, structure.Field{Key: "queries", Value: qs})
		}
		out := structure.Object{{Key: "action", Value: a}}
		if s := action.Get("sources"); s.Exists() && s.Type != gjson.Null {
			out = append(out, structure.Field{Key: "sources", Value: webSearchSources(s)})
		}
		return out
	case "open_page":
		return structure.Object{{Key: "action", Value: structure.Object{{Key: "type", Value: "openPage"}, {Key: "url", Value: present(action.Get("url"))}}}}
	case "find_in_page":
		return structure.Object{{Key: "action", Value: structure.Object{{Key: "type", Value: "findInPage"}, {Key: "url", Value: present(action.Get("url"))}, {Key: "pattern", Value: present(action.Get("pattern"))}}}}
	}
	return structure.Object{}
}

func webSearchSources(s gjson.Result) []structure.Object {
	out := []structure.Object{}
	for _, src := range s.Array() {
		switch src.Get("type").String() {
		case "url":
			out = append(out, structure.Object{{Key: "type", Value: "url"}, {Key: "url", Value: src.Get("url")}})
		case "api":
			out = append(out, structure.Object{{Key: "type", Value: "api"}, {Key: "name", Value: src.Get("name")}})
		}
	}
	return out
}

func annotation(a gjson.Result) (structure.Object, bool) {
	keys := map[string][]string{
		"url_citation":            {"type", "start_index", "end_index", "url", "title"},
		"file_citation":           {"type", "file_id", "filename", "index"},
		"container_file_citation": {"type", "container_id", "file_id", "filename", "start_index", "end_index"},
		"file_path":               {"type", "file_id", "index"},
	}[a.Get("type").String()]
	if keys == nil {
		return nil, false
	}
	o := make(structure.Object, 0, len(keys))
	for _, k := range keys {
		o = append(o, structure.Field{Key: k, Value: present(a.Get(k))})
	}
	return o, true
}

func (d Dialect) annotationSource(a gjson.Result) (*v4.LanguageModelContent, error) {
	src := &v4.LanguageModelContent{Type: v4.LanguageModelContentTypeSource, ID: structure.Ptr(structure.GenerateID())}
	doc := func(mediaType string, title gjson.Result, md structure.Object) error {
		src.SourceType = structure.Ptr(v4.LanguageModelContentSourceTypeDocument)
		src.MediaType = structure.Ptr(mediaType)
		src.Title, src.Filename = structure.Ptr(title.String()), structure.Ptr(title.String())
		var err error
		src.ProviderMetadata, err = d.meta(md)
		return err
	}
	switch a.Get("type").String() {
	case "url_citation":
		src.SourceType = structure.Ptr(v4.LanguageModelContentSourceTypeURL)
		src.URL, src.Title = structure.Ptr(a.Get("url").String()), optString(a.Get("title"))
		return src, nil
	case "file_citation":
		return src, doc("text/plain", a.Get("filename"), structure.Object{{Key: "type", Value: "file_citation"}, {Key: "fileId", Value: a.Get("file_id")}, {Key: "index", Value: a.Get("index")}})
	case "container_file_citation":
		return src, doc("text/plain", a.Get("filename"), structure.Object{{Key: "type", Value: "container_file_citation"}, {Key: "fileId", Value: a.Get("file_id")}, {Key: "containerId", Value: a.Get("container_id")}})
	case "file_path":
		return src, doc("application/octet-stream", a.Get("file_id"), structure.Object{{Key: "type", Value: "file_path"}, {Key: "fileId", Value: a.Get("file_id")}, {Key: "index", Value: a.Get("index")}})
	}
	return nil, nil
}

func caller(c gjson.Result) any {
	if c.Get("type").String() == "program" {
		return structure.Object{{Key: "type", Value: "program"}, {Key: "callerId", Value: c.Get("caller_id")}}
	}
	return c
}

func shellOutput(item gjson.Result) structure.Object {
	out := []structure.Object{}
	for _, o := range item.Get("output").Array() {
		outcome := structure.Object{{Key: "type", Value: "timeout"}}
		if o.Get("outcome.type").String() == "exit" {
			outcome = structure.Object{{Key: "type", Value: "exit"}, {Key: "exitCode", Value: o.Get("outcome.exit_code")}}
		}
		out = append(out, structure.Object{{Key: "stdout", Value: o.Get("stdout")}, {Key: "stderr", Value: o.Get("stderr")}, {Key: "outcome", Value: outcome}})
	}
	return structure.Object{{Key: "output", Value: out}}
}

func fileSearchResult(item gjson.Result) structure.Object {
	var results any = nil
	if r := item.Get("results"); r.IsArray() {
		list := []structure.Object{}
		for _, x := range r.Array() {
			list = append(list, structure.Object{
				{Key: "attributes", Value: x.Get("attributes")}, {Key: "fileId", Value: x.Get("file_id")}, {Key: "filename", Value: x.Get("filename")},
				{Key: "score", Value: x.Get("score")}, {Key: "text", Value: x.Get("text")},
			})
		}
		results = list
	}
	return structure.Object{{Key: "queries", Value: item.Get("queries")}, {Key: "results", Value: results}}
}

func codeInterpreterOutputs(o gjson.Result) any {
	if !o.IsArray() {
		return nil
	}
	out := []structure.Object{}
	for _, x := range o.Array() {
		switch x.Get("type").String() {
		case "logs":
			out = append(out, structure.Object{{Key: "type", Value: "logs"}, {Key: "logs", Value: x.Get("logs")}})
		case "image":
			out = append(out, structure.Object{{Key: "type", Value: "image"}, {Key: "url", Value: x.Get("url")}})
		}
	}
	return out
}

func applyPatchOperation(op gjson.Result) structure.Object {
	if op.Get("type").String() == "delete_file" {
		return structure.Object{{Key: "type", Value: "delete_file"}, {Key: "path", Value: op.Get("path")}}
	}
	return structure.Object{{Key: "type", Value: op.Get("type")}, {Key: "path", Value: op.Get("path")}, {Key: "diff", Value: op.Get("diff")}}
}

func mcpResult(item gjson.Result) structure.Object {
	r := structure.Object{{Key: "type", Value: "call"}, {Key: "serverLabel", Value: item.Get("server_label")}, {Key: "name", Value: item.Get("name")}, {Key: "arguments", Value: item.Get("arguments")}}
	if o := item.Get("output"); o.Exists() && o.Type != gjson.Null {
		r = append(r, structure.Field{Key: "output", Value: o})
	}
	if e := item.Get("error"); e.Exists() && e.Type != gjson.Null {
		r = append(r, structure.Field{Key: "error", Value: e})
	}
	return r
}

func localShellAction(a gjson.Result, stream bool) structure.Object {
	if !stream {
		o := structure.Object{{Key: "type", Value: a.Get("type")}, {Key: "command", Value: a.Get("command")}}
		for _, k := range []string{"timeout_ms", "user", "working_directory", "env"} {
			o = append(o, structure.Field{Key: k, Value: present(a.Get(k))})
		}
		return o
	}
	return structure.Object{
		{Key: "type", Value: "exec"}, {Key: "command", Value: a.Get("command")}, {Key: "timeoutMs", Value: present(a.Get("timeout_ms"))},
		{Key: "user", Value: present(a.Get("user"))}, {Key: "workingDirectory", Value: present(a.Get("working_directory"))}, {Key: "env", Value: present(a.Get("env"))},
	}
}

func computerAction(a gjson.Result) structure.Object {
	keys := func(o structure.Object) structure.Object {
		if k := a.Get("keys"); k.Exists() && k.Type != gjson.Null {
			o = append(o, structure.Field{Key: "keys", Value: k})
		}
		return o
	}
	switch t := a.Get("type").String(); t {
	case "click":
		return keys(structure.Object{{Key: "type", Value: "click"}, {Key: "button", Value: a.Get("button")}, {Key: "x", Value: a.Get("x")}, {Key: "y", Value: a.Get("y")}})
	case "double_click":
		return keys(structure.Object{{Key: "type", Value: "double_click"}, {Key: "x", Value: a.Get("x")}, {Key: "y", Value: a.Get("y")}})
	case "drag":
		path := []structure.Object{}
		for _, p := range a.Get("path").Array() {
			path = append(path, structure.Object{{Key: "x", Value: p.Get("x")}, {Key: "y", Value: p.Get("y")}})
		}
		return keys(structure.Object{{Key: "type", Value: "drag"}, {Key: "path", Value: path}})
	case "keypress":
		return structure.Object{{Key: "type", Value: "keypress"}, {Key: "keys", Value: a.Get("keys")}}
	case "move":
		return keys(structure.Object{{Key: "type", Value: "move"}, {Key: "x", Value: a.Get("x")}, {Key: "y", Value: a.Get("y")}})
	case "scroll":
		return keys(structure.Object{{Key: "type", Value: "scroll"}, {Key: "x", Value: a.Get("x")}, {Key: "y", Value: a.Get("y")}, {Key: "scrollX", Value: a.Get("scroll_x")}, {Key: "scrollY", Value: a.Get("scroll_y")}})
	case "type":
		return structure.Object{{Key: "type", Value: "type"}, {Key: "text", Value: a.Get("text")}}
	default:
		return structure.Object{{Key: "type", Value: t}}
	}
}

func computerCallInput(item gjson.Result) structure.Object {
	actions := []structure.Object{}
	if as := item.Get("actions"); as.IsArray() {
		for _, a := range as.Array() {
			actions = append(actions, computerAction(a))
		}
	} else if a := item.Get("action"); a.IsObject() {
		actions = append(actions, computerAction(a))
	}
	checks := []structure.Object{}
	for _, c := range item.Get("pending_safety_checks").Array() {
		o := structure.Object{{Key: "id", Value: c.Get("id")}}
		if v := c.Get("code"); v.Exists() && v.Type != gjson.Null {
			o = append(o, structure.Field{Key: "code", Value: v})
		}
		if v := c.Get("message"); v.Exists() && v.Type != gjson.Null {
			o = append(o, structure.Field{Key: "message", Value: v})
		}
		checks = append(checks, o)
	}
	return structure.Object{{Key: "actions", Value: actions}, {Key: "pendingSafetyChecks", Value: checks}, {Key: "status", Value: item.Get("status")}}
}

func result(v any) (json.RawMessage, error) {
	s, err := structure.JSONStringify(v)
	return json.RawMessage(s), err
}

func (d Dialect) decodeOutput(output gjson.Result) ([]composite.Content, error) {
	var out []composite.Content
	add := func(c v4.LanguageModelContent, x *composite.PartExt) {
		out = append(out, composite.Content{LanguageModelContent: c, Ext: x})
	}
	var hostedToolSearch []string
	for _, item := range output.Array() {
		id := item.Get("id")
		idStr := id.String()
		ident := &composite.PartExt{ItemIdentity: identity(item)}
		switch typ := item.Get("type").String(); typ {
		case "reasoning":
			md, err := d.meta(structure.Object{{Key: "itemId", Value: id}, {Key: "reasoningEncryptedContent", Value: nullable(item.Get("encrypted_content"))}})
			if err != nil {
				return nil, err
			}
			for _, t := range reasoningTexts(item) {
				add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(t), ProviderMetadata: md}, ident)
			}
		case "image_generation_call":
			res, err := result(structure.Object{{Key: "result", Value: item.Get("result")}})
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr("image_generation"), Input: structure.Ptr("{}"), ProviderExecuted: structure.Ptr(true)}, hostedCall(item, "image_generation"))
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr("image_generation"), Result: res}, ident)
		case "tool_search_call":
			callID := item.Get("call_id").String()
			if callID == "" {
				callID = idStr
			}
			hosted := item.Get("execution").String() == "server"
			if hosted {
				hostedToolSearch = append(hostedToolSearch, callID)
			}
			input, err := stringify(structure.Object{{Key: "arguments", Value: present(item.Get("arguments"))}, {Key: "call_id", Value: item.Get("call_id")}})
			if err != nil {
				return nil, err
			}
			md, err := d.meta(structure.Object{{Key: "itemId", Value: id}})
			if err != nil {
				return nil, err
			}
			c := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(callID), ToolName: structure.Ptr("tool_search"), Input: input, ProviderMetadata: md}
			x := ident
			if hosted {
				c.ProviderExecuted = structure.Ptr(true)
				x = hostedCall(item, "tool_search")
			}
			add(c, x)
		case "tool_search_output":
			callID := item.Get("call_id").String()
			if callID == "" && len(hostedToolSearch) > 0 {
				callID, hostedToolSearch = hostedToolSearch[0], hostedToolSearch[1:]
			}
			if callID == "" {
				callID = idStr
			}
			res, err := result(structure.Object{{Key: "tools", Value: item.Get("tools")}})
			if err != nil {
				return nil, err
			}
			md, err := d.meta(structure.Object{{Key: "itemId", Value: id}})
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(callID), ToolName: structure.Ptr("tool_search"), Result: res, ProviderMetadata: md}, ident)
		case "local_shell_call":
			input, err := stringify(structure.Object{{Key: "action", Value: localShellAction(item.Get("action"), false)}})
			if err != nil {
				return nil, err
			}
			md, err := d.meta(structure.Object{{Key: "itemId", Value: id}})
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(item.Get("call_id").String()), ToolName: structure.Ptr("local_shell"), Input: input, ProviderMetadata: md}, ident)
		case "shell_call":
			input, err := stringify(structure.Object{{Key: "action", Value: structure.Object{{Key: "commands", Value: item.Get("action.commands")}}}})
			if err != nil {
				return nil, err
			}
			md, err := d.meta(structure.Object{{Key: "itemId", Value: id}})
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(item.Get("call_id").String()), ToolName: structure.Ptr("shell"), Input: input, ProviderMetadata: md}, ident)
		case "shell_call_output":
			res, err := result(shellOutput(item))
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(item.Get("call_id").String()), ToolName: structure.Ptr("shell"), Result: res}, ident)
		case "message":
			for _, c := range item.Get("content").Array() {
				if t := c.Get("type").String(); t != "output_text" && t != "refusal" {
					continue
				}
				fields := structure.Object{{Key: "itemId", Value: id}}
				if ph := item.Get("phase"); ph.Exists() && ph.Type != gjson.Null {
					fields = append(fields, structure.Field{Key: "phase", Value: ph})
				}
				var anns []structure.Object
				for _, a := range c.Get("annotations").Array() {
					if o, ok := annotation(a); ok {
						anns = append(anns, o)
					}
				}
				if len(anns) > 0 {
					fields = append(fields, structure.Field{Key: "annotations", Value: anns})
				}
				md, err := d.meta(fields)
				if err != nil {
					return nil, err
				}
				var pe *composite.PartExt
				if cits := structure.MetadataCitations(md); len(cits) > 0 {
					pe = &composite.PartExt{Citation: cits, ItemIdentity: ident.ItemIdentity}
				} else {
					pe = ident
				}
				add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr(c.Get("text").String() + c.Get("refusal").String()), ProviderMetadata: md}, pe)
				for _, a := range c.Get("annotations").Array() {
					src, err := d.annotationSource(a)
					if err != nil {
						return nil, err
					}
					if src != nil {
						add(*src, nil)
					}
				}
			}
		case "function_call":
			fields := structure.Object{{Key: "itemId", Value: id}}
			for _, k := range []string{"async", "namespace"} {
				if v := item.Get(k); v.Exists() && v.Type != gjson.Null {
					fields = append(fields, structure.Field{Key: k, Value: v})
				}
			}
			if c := item.Get("caller"); c.Exists() && c.Type != gjson.Null {
				fields = append(fields, structure.Field{Key: "caller", Value: caller(c)})
			}
			md, err := d.meta(fields)
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(item.Get("call_id").String()), ToolName: structure.Ptr(item.Get("name").String()), Input: structure.Ptr(item.Get("arguments").String()), ProviderMetadata: md}, ident)
		case "program":
			input, err := stringify(structure.Object{{Key: "code", Value: item.Get("code")}, {Key: "fingerprint", Value: item.Get("fingerprint")}})
			if err != nil {
				return nil, err
			}
			md, err := d.meta(structure.Object{{Key: "itemId", Value: id}})
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(item.Get("call_id").String()), ToolName: structure.Ptr("programmatic_tool_calling"), Input: input, ProviderExecuted: structure.Ptr(true), ProviderMetadata: md}, hostedCall(item, "programmatic_tool_calling"))
		case "program_output":
			res, err := result(structure.Object{{Key: "result", Value: item.Get("result")}, {Key: "status", Value: item.Get("status")}})
			if err != nil {
				return nil, err
			}
			md, err := d.meta(structure.Object{{Key: "itemId", Value: id}})
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(item.Get("call_id").String()), ToolName: structure.Ptr("programmatic_tool_calling"), Result: res, ProviderMetadata: md}, ident)
		case "custom_tool_call":
			fields := structure.Object{{Key: "itemId", Value: id}}
			for _, k := range []string{"async", "namespace"} {
				if v := item.Get(k); v.Exists() && v.Type != gjson.Null {
					fields = append(fields, structure.Field{Key: k, Value: v})
				}
			}
			md, err := d.meta(fields)
			if err != nil {
				return nil, err
			}
			input, err := stringify(item.Get("input"))
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(item.Get("call_id").String()), ToolName: structure.Ptr(item.Get("name").String()), Input: input, ProviderMetadata: md}, ident)
		case "web_search_call":
			res, err := result(mapWebSearchOutput(item.Get("action")))
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr("web_search"), Input: structure.Ptr("{}"), ProviderExecuted: structure.Ptr(true)}, hostedCall(item, "web_search"))
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr("web_search"), Result: res}, ident)
		case "mcp_call":
			name := "mcp." + item.Get("name").String()
			res, err := result(mcpResult(item))
			if err != nil {
				return nil, err
			}
			md, err := d.meta(structure.Object{{Key: "itemId", Value: id}})
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr(name), Input: structure.Ptr(item.Get("arguments").String()), ProviderExecuted: structure.Ptr(true), Dynamic: structure.Ptr(true)}, hostedCall(item, name))
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr(name), Result: res, ProviderMetadata: md}, ident)
		case "mcp_list_tools":
		case "mcp_approval_request":
			approvalID := item.Get("approval_request_id").String()
			if approvalID == "" {
				approvalID = idStr
			}
			callID := structure.GenerateID()
			name := "mcp." + item.Get("name").String()
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(callID), ToolName: structure.Ptr(name), Input: structure.Ptr(item.Get("arguments").String()), ProviderExecuted: structure.Ptr(true), Dynamic: structure.Ptr(true)}, hostedCall(item, name))
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolApprovalRequest, ApprovalID: structure.Ptr(approvalID), ToolCallID: structure.Ptr(callID)}, ident)
		case "computer_call":
			if cid := item.Get("call_id"); !cid.Exists() || cid.Type == gjson.Null {
				res, err := result(structure.Object{{Key: "type", Value: "computer_use_tool_result"}, {Key: "status", Value: item.Get("status")}})
				if err != nil {
					return nil, err
				}
				add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr("computer_use"), Input: structure.Ptr(""), ProviderExecuted: structure.Ptr(true)}, hostedCall(item, "computer_use"))
				add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr("computer_use"), Result: res}, ident)
				continue
			}
			input, err := stringify(computerCallInput(item))
			if err != nil {
				return nil, err
			}
			md, err := d.meta(structure.Object{{Key: "itemId", Value: id}})
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(item.Get("call_id").String()), ToolName: structure.Ptr("computer"), Input: input, ProviderMetadata: md}, ident)
		case "file_search_call":
			res, err := result(fileSearchResult(item))
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr("file_search"), Input: structure.Ptr("{}"), ProviderExecuted: structure.Ptr(true)}, hostedCall(item, "file_search"))
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr("file_search"), Result: res}, ident)
		case "code_interpreter_call":
			input, err := stringify(structure.Object{{Key: "code", Value: item.Get("code")}, {Key: "containerId", Value: item.Get("container_id")}})
			if err != nil {
				return nil, err
			}
			res, err := result(structure.Object{{Key: "outputs", Value: codeInterpreterOutputs(item.Get("outputs"))}})
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr("code_interpreter"), Input: input, ProviderExecuted: structure.Ptr(true)}, hostedCall(item, "code_interpreter"))
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(idStr), ToolName: structure.Ptr("code_interpreter"), Result: res}, ident)
		case "apply_patch_call":
			input, err := stringify(structure.Object{{Key: "callId", Value: item.Get("call_id")}, {Key: "operation", Value: applyPatchOperation(item.Get("operation"))}})
			if err != nil {
				return nil, err
			}
			md, err := d.meta(structure.Object{{Key: "itemId", Value: id}})
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(item.Get("call_id").String()), ToolName: structure.Ptr("apply_patch"), Input: input, ProviderMetadata: md}, ident)
		case "compaction", "compaction_summary", "context_compaction":
			md, err := d.meta(compactionFields(item))
			if err != nil {
				return nil, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeCustom, Kind: structure.Ptr(d.Namespace + ".compaction"), ProviderMetadata: md}, ident)
		}
	}
	return out, nil
}

func nullable(v gjson.Result) any {
	if !v.Exists() {
		return nil
	}
	return v
}
