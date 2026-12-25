// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

var NotCarried = map[string]string{ // #nosec G101 -- validated or intentional usage
	"request.composite:providerOptions": "请求级 providerOptions 是客户端格式私有的设置,旧 Canonical 没有对应字段(旧适配器在转换路径上同样不写回);" +
		"有公共语义的部分(Anthropic thinking 等)另经 ext.ReasoningConfig 承载,编码结果不变",

	"request.composite:prompt[].ext.MessageSource": "system 消息的来源角色与位置由桥接从旧 Canonical 写出,新引擎解码的 prompt 不带;" +
		"新引擎的编码器不读这一项,编码结果不变",

	"request.composite:prompt[].ext.SystemBlock": "system 消息的载体由桥接从旧 Canonical 写出,新引擎解码的 prompt 不带;" +
		"新引擎的编码器不读这一项,编码结果不变",

	"request.composite:reasoning": "Anthropic output_config.effort 由新引擎解码进 ext.ReasoningConfig.effort;旧 Canonical 只有一个 effort 字段," +
		"写回时属于 V4 档位的取值同时写进 reasoning,跨格式编码按它写目标格式的推理档位",

	"request.old:tools[].Type": "旧 Gemini 解码的函数工具类型为空,写回时是 function,两者同义",

	"request.old:messages[nativeBlock]": "旧适配器按原生类型名保留的未知块(Anthropic tool_addition、tool_removal、mcp_tool_listing 等)只有类型名与文本," +
		"组合类型没有对应的 part;只含这类块或内容为空的消息一并不保留;同格式请求走透传",

	"response.composite:content[providerExecuted]": "上游执行的工具调用与结果(托管搜索等)只回给同格式客户端;旧 Canonical 没有对应块," +
		"同格式响应走透传",

	"response.composite:content[].id": "来源 part 的 id 是解码时生成的随机值,旧引用没有 id,写回时用 url",

	"response.composite:ext.ResponseFacts": "旧 Response 没有服务等级等响应事实字段",

	"response.composite:finishReason.raw": "旧 Canonical 只保存统一后的停止原因,写回时 raw 是统一后的值",

	"response.composite:providerMetadata": "响应级 providerMetadata(上游 usage 原文、stop_details、safetyRatings 等)是来源格式私有的信息,旧 Response 没有对应字段",

	"response.composite:usage.outputTokens.text": "旧 usage 不区分未知与 0,写回时文本 token 数按 total - reasoning 补上",

	"response.composite:content[].providerMetadata.anthropic.caller": "旧 ToolCall 没有调用方(Anthropic tool_use.caller),旧适配器同样不保留",

	"response.composite:content[].providerMetadata.anthropic.toolsetName": "旧 ToolCall 没有工具集名(Anthropic tool_use.toolset_name),旧适配器同样不保留;同格式响应走透传",

	"response.composite:usage.raw": "usage.raw 是上游 usage 原文,只属于来源格式;旧 Usage 只有分项计数",

	"response.old:content[nativeBlock]": "旧适配器按原生类型名保留的未知块(Anthropic server_tool_use、web_search_tool_result 等)只有类型名与文本," +
		"旧编码器同样写不回原块;同格式响应走透传",

	"response.old:usage.TotalTokens": "V4 usage 没有总数字段,上游报告的总数与输入加输出不一致时写回值是输入加输出",

	"response.old:content[].Reasoning.Text": "组合类型不区分 Responses 的 summary 与 reasoning_text,Responses 推理写回时一律按摘要(VisibleText 不变)",

	"response.old:content[].Reasoning.Summary": "组合类型不区分 Responses 的 summary 与 reasoning_text,Responses 推理写回时一律按摘要(VisibleText 不变)",
}

func imageDetail(po map[string]json.RawMessage) string {
	return openaiOrXAIOption(po, "imageDetail").String()
}

var canonicalizedProviderOptions = map[string]map[string]bool{
	"anthropic": {"thinking": true, "effort": true, "disableParallelToolUse": true},
	"openai":    {"reasoningEffort": true, "reasoningSummary": true, "strictJsonSchema": true, "parallelToolCalls": true, "allowedTools": true, "toolChoiceNamespace": true},
	"xai":       {"reasoningEffort": true, "reasoningSummary": true, "strictJsonSchema": true, "parallelToolCalls": true, "allowedTools": true, "toolChoiceNamespace": true},
	"google":    {"thinkingConfig": true, "thinkingLevel": true, "thinkingSummaries": true, "previousInteractionId": true, "store": true, "serviceTier": true, "allowedFunctionNames": true},
}

func rawRequestProviderOptions(po map[string]json.RawMessage) map[string]json.RawMessage {
	if len(po) == 0 {
		return nil
	}
	var out map[string]json.RawMessage
	for ns, raw := range po {
		if len(raw) == 0 || !gjson.ParseBytes(raw).IsObject() {
			continue
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			continue
		}
		for k := range canonicalizedProviderOptions[ns] {
			delete(obj, k)
		}
		if len(obj) == 0 {
			continue
		}
		if out == nil {
			out = map[string]json.RawMessage{}
		}
		out[ns] = mustRaw(obj)
	}
	return out
}

func referenceID(reference map[string]string) string {
	for _, id := range reference {
		return id
	}
	return ""
}

func blockOfFile(data *v4.SharedFileData, mediaType string, filename *string) canonical.ContentBlock {
	if strings.HasPrefix(mediaType, "image/") {
		img := &canonical.ImageContent{MediaType: mediaType}
		switch data.Type {
		case v4.SharedFileDataTypeURL:
			img.URL = deref(data.URL)
		case v4.SharedFileDataTypeReference:
			img.FileID = referenceID(data.Reference)
		default:
			img.Data = data.Data
		}
		if img.MediaType == "image/*" {
			img.MediaType = ""
		}
		return canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: img}
	}
	doc := &canonical.DocumentContent{MediaType: mediaType, Name: deref(filename)}
	switch data.Type {
	case v4.SharedFileDataTypeURL:
		doc.URL = deref(data.URL)
	case v4.SharedFileDataTypeReference:
		doc.FileID = referenceID(data.Reference)
	case v4.SharedFileDataTypeText:
		doc.Data = base64.StdEncoding.EncodeToString([]byte(deref(data.Text)))
		if doc.MediaType == "" {
			doc.MediaType = "text/plain"
		}
	default:
		doc.Data = data.Data
	}
	return canonical.ContentBlock{Type: canonical.ContentTypeDocument, Document: doc}
}

func oldReasoningBlock(text string, po map[string]json.RawMessage) canonical.ContentBlock {
	r := &canonical.ReasoningContent{Text: text}
	for _, ns := range []string{"anthropic", "google", "mistral", "bedrock", structure.BedrockClaudeSignatureNamespace} {
		sig, redacted := option(po, ns, "signature").String(), option(po, ns, "redactedData").String()
		if ns == "google" {
			sig = googleSignature(po)
		}
		if sig != "" || redacted != "" {
			r.Signature, r.RedactedData, r.SignatureNamespace = sig, redacted, ns
		}
	}
	if s := openaiOrXAIOption(po, "reasoningEncryptedContent"); s.Type == gjson.String {
		r.EncryptedContent = s.Str
	}
	b := canonical.ContentBlock{Type: canonical.ContentTypeReasoning, Text: text, Reasoning: r}
	b.ItemID = openaiOrXAIOption(po, "itemId").String()
	if b.ItemID != "" {

		r.Text, r.Summary = "", nil
		if text != "" {
			r.Summary = []string{text}
		}
	}
	return b
}

func appendReasoning(content []canonical.ContentBlock, text string, po map[string]json.RawMessage) []canonical.ContentBlock {
	b := oldReasoningBlock(text, po)
	if n := len(content); n > 0 && b.ItemID != "" {
		last := &content[n-1]
		if last.Type == canonical.ContentTypeReasoning && last.ItemID == b.ItemID && last.Reasoning != nil {
			last.Reasoning.Summary = append(last.Reasoning.Summary, text)
			last.Text = last.Reasoning.VisibleText()
			return content
		}
	}
	return append(content, b)
}

func applyCacheControl(content []canonical.ContentBlock, from int, po map[string]json.RawMessage) {
	for i := from; i < len(content); i++ {
		content[i].ProviderScopedFields = scopedCacheControl(content[i].ProviderScopedFields, po)
	}
}

func googleSignature(po map[string]json.RawMessage) string {
	if s := option(po, "google", "thoughtSignature").String(); s != "" {
		return s
	}
	return option(po, "google", "signature").String()
}

func oldToolCallBlock(id, name string, input json.RawMessage, po map[string]json.RawMessage) canonical.ContentBlock {
	tc := &canonical.ToolCall{ID: id, Name: name, Namespace: openaiOrXAIOption(po, "namespace").String(), Signature: googleSignature(po)}
	if openaiOrXAIOption(po, "custom").Bool() {
		raw := gjson.ParseBytes(input)
		tc.Freeform, tc.Input = true, raw.String()
		tc.Arguments = canonical.FreeformToolArguments(tc.Input)
	} else {
		v := gjson.ParseBytes(input)
		if v.Type == gjson.String {
			tc.Arguments = v.Str
		} else {
			tc.Arguments = string(input)
		}
	}
	return canonical.ContentBlock{
		Type:                 canonical.ContentTypeToolCall,
		ToolCall:             tc,
		ItemID:               openaiOrXAIOption(po, "itemId").String(),
		ProviderScopedFields: scopedOpenAIItemFields(nil, po),
	}
}

func oldToolResult(id string, o *v4.LanguageModelToolResultOutput, freeform bool) (*canonical.ToolResult, error) {
	if o == nil {
		return &canonical.ToolResult{ToolCallID: id, Freeform: freeform}, nil
	}
	r := &canonical.ToolResult{ToolCallID: id, Freeform: freeform}
	switch o.Type {
	case v4.LanguageModelToolResultOutputTypeText, v4.LanguageModelToolResultOutputTypeErrorText:
		var s string
		if err := json.Unmarshal(o.Value, &s); err != nil {
			return nil, fmt.Errorf("tool result %s: %w", o.Type, err)
		}
		r.Content, r.IsError = s, o.Type == v4.LanguageModelToolResultOutputTypeErrorText
	case v4.LanguageModelToolResultOutputTypeJSON, v4.LanguageModelToolResultOutputTypeErrorJSON:
		r.Content, r.IsError = string(o.Value), o.Type == v4.LanguageModelToolResultOutputTypeErrorJSON
	case v4.LanguageModelToolResultOutputTypeExecutionDenied:
		r.Content, r.IsError = deref(o.Reason), true
		if r.Content == "" {
			r.Content = "Tool call execution denied."
		}
	case v4.LanguageModelToolResultOutputTypeContent:
		items, err := composite.ToolResultContent(o)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			switch item.Type {
			case v4.LanguageModelToolResultOutputContentValueTypeText:
				r.Parts = append(r.Parts, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: deref(item.Text)})
			case v4.LanguageModelToolResultOutputContentValueTypeFile:
				b := blockOfFile(item.Data, deref(item.MediaType), item.Filename)
				if b.Image != nil {
					b.Image.Detail = imageDetail(item.ProviderOptions)
				}
				r.Parts = append(r.Parts, b)
			default:
				if ref := gjson.ParseBytes(item.ProviderOptions["anthropic"]); ref.Get("type").String() == "tool-reference" {
					name := ref.Get("toolName").String()
					r.Parts = append(r.Parts, canonical.ContentBlock{
						Type:                 canonical.ContentTypeText,
						Text:                 "[tool_reference: " + name + "]",
						ProviderScopedFields: map[string]any{canonical.ToolReferenceField: name},
					})
					continue
				}

				raw, err := json.Marshal(item)
				if err != nil {
					return nil, err
				}
				r.Parts = append(r.Parts, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: string(raw)})
			}
		}
		keepParts := false
		for _, p := range r.Parts {
			if p.Type != canonical.ContentTypeText || p.ToolReference() != "" {
				keepParts = true
				break
			}
		}
		if keepParts {
			r.SyncContentFromParts()
		} else {
			r.Content = blockText(r.Parts)
			r.Parts = nil
		}
	default:
		return nil, fmt.Errorf("unsupported tool result output %q", o.Type)
	}
	return r, nil
}

func oldProviderItem(item gjson.Result) (canonical.ContentBlock, bool, error) {
	b := canonical.ContentBlock{ItemID: item.Get("id").String()}
	switch item.Get("type").String() {
	case "compaction", "compaction_summary", "context_compaction":
		b.Type, b.Compaction = canonical.ContentTypeCompaction, &canonical.CompactionContent{
			EncryptedContent: item.Get("encrypted_content").String(),
			Summary:          openairesponses.ExtractCompactionPlaintext(item),
		}
	case "compaction_trigger":
		b.Type = canonical.ContentTypeCompactionTrigger
	case "configuration_update":
		b.Type = canonical.ContentTypeConfigurationUpdate
		b.ConfigurationUpdate = &canonical.ConfigurationUpdateContent{Raw: append(json.RawMessage(nil), []byte(item.Raw)...)}
	case "agent_message":
		a := &canonical.AgentMessageContent{Author: item.Get("author").String(), Recipient: item.Get("recipient").String(), AgentName: item.Get("agent_name").String()}
		for _, p := range item.Get("content").Array() {
			switch p.Get("type").String() {
			case "input_text", "output_text", "text":
				a.Parts = append(a.Parts, canonical.AgentMessagePart{Type: canonical.AgentMessagePartText, Text: p.Get("text").String()})
			case "input_image":
				a.Parts = append(a.Parts, canonical.AgentMessagePart{Type: canonical.AgentMessagePartImage, ImageURL: p.Get("image_url").String(), FileID: p.Get("file_id").String(), Detail: p.Get("detail").String()})
			case "encrypted_content":
				a.Parts = append(a.Parts, canonical.AgentMessagePart{Type: canonical.AgentMessagePartEncrypted, EncryptedContent: p.Get("encrypted_content").String()})
			}
		}
		b.Type, b.AgentMessage = canonical.ContentTypeAgentMessage, a
	case "additional_tools":

		raws := make([]json.RawMessage, 0, len(item.Get("tools").Array()))
		for _, wt := range item.Get("tools").Array() {
			raws = append(raws, json.RawMessage(wt.Raw))
		}
		tools, err := openairesponses.DecodeToolDefinitions(raws)
		if err != nil {
			return canonical.ContentBlock{}, false, fmt.Errorf("additional_tools item: %w", err)
		}
		b.Type, b.ToolAddition = canonical.ContentTypeToolAddition, &canonical.ToolAdditionContent{Role: item.Get("role").String(), Tools: tools}
	case "item_reference":
		b.Type = canonical.ContentTypeItemReference
	case "web_search_call":

		return openairesponses.DecodeWebSearchCallInput(json.RawMessage(item.Raw)), true, nil
	case "image_generation_call":
		result := item.Get("result")
		if result.Type != gjson.String || result.Str == "" {
			return canonical.ContentBlock{}, false, nil
		}

		format := item.Get("output_format").String()
		b.Type, b.Image = canonical.ContentTypeImage, &canonical.ImageContent{
			Data: result.Str, MediaType: canonical.ImageMediaType(format, result.Str),
			RevisedPrompt: item.Get("revised_prompt").String(), Quality: item.Get("quality").String(), Size: item.Get("size").String(),
			Background: item.Get("background").String(), OutputFormat: format, Action: item.Get("action").String(),
		}
	default:
		return canonical.ContentBlock{}, false, nil
	}
	return b, true, nil
}

func hasAnthropicSystemOptions(po map[string]json.RawMessage) bool {
	if tc := option(po, "anthropic", "toolChanges"); tc.IsArray() && len(tc.Array()) > 0 {
		return true
	}
	if ca := option(po, "anthropic", "clearAt"); ca.Type == gjson.String && ca.Str != "" {
		return true
	}
	if ef := option(po, "anthropic", "effort"); ef.Type == gjson.String && ef.Str != "" {
		return true
	}
	return false
}

func withScopedField(fields map[string]any, key string, value any) map[string]any {
	out := make(map[string]any, len(fields)+1)
	maps.Copy(out, fields)
	out[key] = value
	return out
}

func compactJSONRaw(raw string) string {
	var buf bytes.Buffer
	if json.Compact(&buf, []byte(raw)) == nil {
		return buf.String()
	}
	return raw
}

func oldSystemBlocks(m composite.Message) []canonical.ContentBlock {
	tcRes := option(m.ProviderOptions, "anthropic", "toolChanges")
	caRes := option(m.ProviderOptions, "anthropic", "clearAt")
	efRes := option(m.ProviderOptions, "anthropic", "effort")
	var changes []gjson.Result
	if tcRes.IsArray() {
		changes = tcRes.Array()
	}
	clearAt := ""
	if caRes.Type == gjson.String {
		clearAt = caRes.Str
	}
	effort := ""
	if efRes.Type == gjson.String {
		effort = efRes.Str
	}
	if len(changes) == 0 && clearAt == "" && effort == "" {
		return []canonical.ContentBlock{{
			Type:                 canonical.ContentTypeText,
			Text:                 m.System,
			ItemID:               openaiOrXAIOption(m.ProviderOptions, "itemId").String(),
			ProviderScopedFields: scopedOpenAIItemFields(scopedCacheControl(nil, m.ProviderOptions), m.ProviderOptions),
		}}
	}
	blocks := make([]canonical.ContentBlock, 0, 1+len(changes))
	appendChange := func(tc gjson.Result) {
		typ := tc.Get("type").String()
		if typ != "tool_addition" && typ != "tool_removal" {
			return
		}
		var toolRaw string
		if t := tc.Get("tool"); t.IsObject() {
			toolRaw = compactJSONRaw(t.Raw)
		} else if tn := tc.Get("toolName"); tn.Type == gjson.String {
			toolRaw = string(mustRaw(struct {
				Type string `json:"type"`
				Name string `json:"name"`
			}{Type: "tool_reference", Name: tn.Str}))
		} else {
			return
		}
		fields := map[string]any{anthropic.BlockToolChangeField: toolRaw}
		if cc := tc.Get("cacheControl"); cc.Exists() && cc.Type != gjson.Null {
			fields[anthropic.BlockCacheControlField] = compactJSONRaw(cc.Raw)
		}
		blocks = append(blocks, canonical.ContentBlock{
			Type:                 canonical.ContentType(typ),
			ProviderScopedFields: fields,
		})
	}
	for _, tc := range changes {
		if tc.Get("beforeText").Bool() {
			appendChange(tc)
		}
	}
	if m.System != "" {
		blocks = append(blocks, canonical.ContentBlock{
			Type:                 canonical.ContentTypeText,
			Text:                 m.System,
			ItemID:               openaiOrXAIOption(m.ProviderOptions, "itemId").String(),
			ProviderScopedFields: scopedOpenAIItemFields(scopedCacheControl(nil, m.ProviderOptions), m.ProviderOptions),
		})
	}
	for _, tc := range changes {
		if !tc.Get("beforeText").Bool() {
			appendChange(tc)
		}
	}
	if len(blocks) == 0 {
		blocks = append(blocks, canonical.ContentBlock{Type: anthropic.ContentTypeSystemOptions})
	}
	if clearAt != "" {
		for i := range blocks {
			blocks[i].ProviderScopedFields = withScopedField(blocks[i].ProviderScopedFields, anthropic.MessageClearAtField, clearAt)
		}
	}
	if effort != "" {
		last := len(blocks) - 1
		blocks[last].ProviderScopedFields = withScopedField(blocks[last].ProviderScopedFields, anthropic.MessageOutputEffortField, effort)
	}
	return blocks
}

func systemTarget(m composite.Message, sawTurn bool) (top bool, role canonical.Role) {
	top, role = !sawTurn, canonical.RoleSystem
	if hasAnthropicSystemOptions(m.ProviderOptions) {
		top = false
	}
	if m.Ext == nil {
		return top, role
	}
	if src := m.Ext.MessageSource; src != nil {
		if !hasAnthropicSystemOptions(m.ProviderOptions) {
			top = deref(src.Placement) == topLevelPlacement
		}
		switch r := canonical.Role(src.SourceRole); r {
		case canonical.RoleSystem, canonical.RoleDeveloper, canonical.RoleSystemInstruction:
			role = r
		}
	}
	if blk := m.Ext.SystemBlock; blk != nil && blk.Carrier == ext.SystemBlockCarrierMessageDeveloper {
		top, role = false, canonical.RoleDeveloper
	}
	return top, role
}

// ApplyCompositeRequest handles apply composite request.
func ApplyCompositeRequest(dst *canonical.Request, req *composite.Request) error {
	lang := req.Language
	if lang == nil {
		return fmt.Errorf("convertbridge: request has no conversation payload")
	}
	var system []canonical.ContentBlock
	carrier := ""
	messages := make([]canonical.Message, 0, len(lang.Prompt))
	sawTurn := false

	var listSource *int64
	for _, m := range lang.Prompt {
		if m.Role != v4.LanguageModelMessageRoleSystem {
			sawTurn, listSource = true, nil
		}
		switch m.Role {
		case v4.LanguageModelMessageRoleSystem:
			blocks := oldSystemBlocks(m)
			top, role := systemTarget(m, sawTurn)
			if top {
				if m.Ext != nil && m.Ext.SystemBlock != nil && carrier == "" {
					carrier = string(m.Ext.SystemBlock.Carrier)
				}
				system = append(system, blocks...)
				listSource = nil
				continue
			}
			var source *int64
			if m.Ext != nil && m.Ext.SystemBlock != nil {
				source = m.Ext.SystemBlock.SourceIndex
			}
			if n := len(messages); n > 0 && source != nil && listSource != nil && *source == *listSource && messages[n-1].Role == role {
				messages[n-1].Content = append(messages[n-1].Content, blocks...)
				continue
			}
			messages = append(messages, canonical.Message{Role: role, Content: blocks})
			listSource = source
		case v4.LanguageModelMessageRoleUser:
			msg := canonical.Message{Role: canonical.RoleUser}
			for _, p := range m.User {
				n := len(msg.Content)
				switch p.Type {
				case v4.LanguageModelMessageUserContentTypeText:
					msg.Content = append(msg.Content, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: deref(p.Text)})
				case v4.LanguageModelMessageUserContentTypeFile:
					if p.Data != nil {
						b := blockOfFile(p.Data, deref(p.MediaType), p.Filename)
						if b.Image != nil {
							b.Image.Detail = imageDetail(p.ProviderOptions)
							if rt := option(p.ProviderOptions, "google", "imageMetadata.referenceType").String(); rt != "" {
								b.Image.ReferenceType = rt
							} else if rt := option(p.ProviderOptions, "google", "imageMetadata.reference_type").String(); rt != "" {
								b.Image.ReferenceType = rt
							}
						}
						if b.Document != nil && option(p.ProviderOptions, "anthropic", "containerUpload").Bool() {
							b.ProviderScopedFields = map[string]any{anthropic.BlockContainerUploadField: true}
						}
						msg.Content = append(msg.Content, b)
					}
				}
				applyCacheControl(msg.Content, n, p.ProviderOptions)
			}
			applyOpenAIMessageItemFields(msg.Content, m.ProviderOptions)
			messages = append(messages, msg)
		case v4.LanguageModelMessageRoleAssistant:
			msg := canonical.Message{Role: canonical.RoleAssistant}
			for _, p := range m.Assistant {
				n := len(msg.Content)
				switch p.Type {
				case v4.LanguageModelMessageAssistantContentTypeText:
					b := canonical.ContentBlock{Type: canonical.ContentTypeText, Text: deref(p.Text), ItemID: openaiOrXAIOption(p.ProviderOptions, "itemId").String(), ProviderScopedFields: textScoped(p.ProviderOptions)}
					msg.Content = append(msg.Content, b)
				case v4.LanguageModelMessageAssistantContentTypeReasoning:
					msg.Content = appendReasoning(msg.Content, deref(p.Text), p.ProviderOptions)
				case v4.LanguageModelMessageAssistantContentTypeToolCall:
					if deref(p.ProviderExecuted) {
						if b, ok := oldServerToolPart(p, dst.ClientFormat); ok {
							msg.Content = append(msg.Content, b)
						}
						continue
					}
					msg.Content = append(msg.Content, oldToolCallBlock(deref(p.ToolCallID), deref(p.ToolName), p.Input, p.ProviderOptions))
				case v4.LanguageModelMessageAssistantContentTypeToolResult:
					if b, ok := oldServerToolPart(p, dst.ClientFormat); ok {
						msg.Content = append(msg.Content, b)
					}
				case v4.LanguageModelMessageAssistantContentTypeFile:
					d, err := p.FileData()
					if err != nil {
						return err
					}
					msg.Content = append(msg.Content, blockOfFile(&d, deref(p.MediaType), p.Filename))
				case v4.LanguageModelMessageAssistantContentTypeCustom:
					if id := option(p.ProviderOptions, "openai", "audioId"); id.Type == gjson.String && deref(p.Kind) == chatAudioPartKind {

						msg.Content = append(msg.Content, canonical.ContentBlock{Type: canonical.ContentTypeText, ProviderScopedFields: map[string]any{canonical.AudioReferenceField: id.Str}})
					} else if item := openaiOrXAIOption(p.ProviderOptions, "item"); item.IsObject() {
						b, ok, err := oldProviderItem(item)
						if err != nil {
							return err
						}
						if ok {
							msg.Content = append(msg.Content, b)
						}
					}
				}
				applyCacheControl(msg.Content, n, p.ProviderOptions)
			}
			messages = append(messages, msg)
		case v4.LanguageModelMessageRoleTool:
			msg := canonical.Message{Role: canonical.RoleTool}
			if m.Ext != nil && m.Ext.MessageSource != nil {
				switch r := canonical.Role(m.Ext.MessageSource.SourceRole); r {
				case canonical.RoleUser, canonical.RoleToolResult, canonical.RoleFunction:
					msg.Role = r
				}
			}
			for _, p := range m.Tool {
				if p.Type != v4.LanguageModelMessageToolContentTypeToolResult {
					continue
				}
				r, err := oldToolResult(deref(p.ToolCallID), p.Output, openaiOrXAIOption(p.ProviderOptions, "custom").Bool())
				if err != nil {
					return err
				}
				scoped := scopedOpenAIItemFields(scopedCacheControl(nil, p.ProviderOptions), p.ProviderOptions)
				if name := openaiOrXAIOption(p.ProviderOptions, "name").String(); name != "" {
					if scoped == nil {
						scoped = map[string]any{}
					}
					scoped[itemToolNameKey] = name
				}
				if ns := openaiOrXAIOption(p.ProviderOptions, "namespace").String(); ns != "" {
					if scoped == nil {
						scoped = map[string]any{}
					}
					scoped[itemToolNamespaceKey] = ns
				}
				msg.Content = append(msg.Content, canonical.ContentBlock{
					Type:                 canonical.ContentTypeToolResult,
					ItemID:               openaiOrXAIOption(p.ProviderOptions, "itemId").String(),
					ToolResult:           r,
					ProviderScopedFields: scoped,
				})
			}
			messages = append(messages, msg)
		}
	}
	dst.Messages = messages
	prev := dst.SystemInstruction
	asBlocks, asPrompt := len(dst.SystemBlocks) > 0, dst.SystemPrompt != ""
	if !asBlocks && !asPrompt {

		asBlocks, asPrompt = true, true
	}
	dst.SystemBlocks, dst.SystemPrompt, dst.SystemInstruction = nil, "", canonical.SystemInstruction{}
	if len(system) > 0 {
		if asBlocks {
			dst.SystemBlocks = system
		}
		if asPrompt {
			dst.SystemPrompt = blockText(system)
		}
		if prev.NativeCarrier != "" {
			carrier = prev.NativeCarrier
		}
		dst.SystemInstruction = canonical.SystemInstruction{Blocks: system, NativeCarrier: carrier, SourceLocation: prev.SourceLocation}
		dst.ProjectSystemInstruction()
	}

	if dst.ClientFormat != canonical.FormatAnthropic {
		dst.MaxTokens = int(deref(lang.MaxOutputTokens))
	}
	dst.Temperature, dst.TopP = clonePtr(lang.Temperature), clonePtr(lang.TopP)
	dst.TopK, dst.Seed = clonePtr(lang.TopK), clonePtr(lang.Seed)
	dst.FrequencyPenalty, dst.PresencePenalty = clonePtr(lang.FrequencyPenalty), clonePtr(lang.PresencePenalty)
	dst.Stop = lang.StopSequences
	tools, err := compositeTools(lang.Tools)
	if err != nil {
		return err
	}
	dst.Tools = tools
	dst.ToolChoice = nil
	if tc := lang.ToolChoice; tc != nil {
		t := string(tc.Type)
		if tc.Type == v4.LanguageModelToolChoiceTypeTool {
			t = "tool"
		}
		dst.ToolChoice = &canonical.ToolChoice{
			Type:      t,
			Name:      deref(tc.ToolName),
			Namespace: openaiOrXAIOption(lang.ProviderOptions, "toolChoiceNamespace").String(),
		}
	}
	applyAllowedTools(dst, lang)
	dst.ParallelToolCalls = nil
	switch {
	case option(lang.ProviderOptions, "openai", "parallelToolCalls").IsBool():
		dst.ParallelToolCalls = ptr(option(lang.ProviderOptions, "openai", "parallelToolCalls").Bool())
	case option(lang.ProviderOptions, xaiNamespace, "parallelToolCalls").IsBool():
		dst.ParallelToolCalls = ptr(option(lang.ProviderOptions, xaiNamespace, "parallelToolCalls").Bool())
	case option(lang.ProviderOptions, "anthropic", "disableParallelToolUse").IsBool():
		dst.ParallelToolCalls = ptr(!option(lang.ProviderOptions, "anthropic", "disableParallelToolUse").Bool())
	}
	dst.RawProviderOptions = rawRequestProviderOptions(lang.ProviderOptions)
	dst.ResponseFormat = nil
	if rf := lang.ResponseFormat; rf != nil && rf.Type == v4.LanguageModelCallOptionsResponseFormatTypeJSON {
		if rf.Schema == nil {
			dst.ResponseFormat = &canonical.ResponseFormat{Type: "json_object", Name: deref(rf.Name), Description: deref(rf.Description)}
		} else {
			var schema map[string]any
			if err := json.Unmarshal(mustRaw(rf.Schema), &schema); err != nil {
				return err
			}

			strict := dst.ClientFormat != canonical.FormatOpenAI && dst.ClientFormat != canonical.FormatOpenAIResponses
			if s := openaiOrXAIOption(lang.ProviderOptions, "strictJsonSchema"); s.Exists() {
				strict = s.Bool()
			}
			dst.ResponseFormat = &canonical.ResponseFormat{Type: "json_schema", Name: deref(rf.Name), Description: deref(rf.Description), Strict: strict, Schema: schema}
		}
	}
	dst.Reasoning = nil
	if x := lang.Ext; x != nil && x.ReasoningConfig != nil {
		c := x.ReasoningConfig
		r := &canonical.ReasoningConfig{Mode: deref(c.Mode), Display: deref(c.Display), Enabled: c.Enabled, IncludeThoughts: c.IncludeThoughts, ThinkingLevel: deref(c.ThinkingLevel), Summary: deref(c.Summary)}
		if c.BudgetTokens != nil {
			r.BudgetTokens = ptr(int(*c.BudgetTokens))
		}
		if c.Effort != nil {
			r.Effort = string(*c.Effort)
		}
		dst.Reasoning = r
	}
	if lang.Reasoning != nil && *lang.Reasoning != v4.LanguageModelCallOptionsReasoningProviderDefault {
		if dst.Reasoning == nil {
			dst.Reasoning = &canonical.ReasoningConfig{}
		}
		if dst.Reasoning.Effort == "" {
			dst.Reasoning.Effort = string(*lang.Reasoning)
		}
	}
	dst.OutputAudio = nil
	if x := lang.Ext; x != nil && x.AudioOutputRequest != nil && slices.Contains(x.AudioOutputRequest.Modalities, ext.AudioOutputRequestModalitiesAudio) {
		dst.OutputAudio = &canonical.OutputAudioConfig{Voice: deref(x.AudioOutputRequest.Voice), Format: deref(x.AudioOutputRequest.Format)}
	}
	return nil
}

func applyAllowedTools(dst *canonical.Request, lang *composite.LanguageRequest) {
	mode := ""
	names := openaiOrXAIOption(lang.ProviderOptions, "allowedTools.toolNames")
	if names.IsArray() {
		mode = openaiOrXAIOption(lang.ProviderOptions, "allowedTools.mode").String()
	} else {
		names = option(lang.ProviderOptions, "google", "allowedFunctionNames")
	}
	list := names.Array()
	if len(list) == 0 {
		return
	}
	if dst.ToolChoice == nil {
		if mode != string(v4.LanguageModelToolChoiceTypeRequired) {
			mode = string(v4.LanguageModelToolChoiceTypeAuto)
		}
		dst.ToolChoice = &canonical.ToolChoice{Type: mode}
	}
	if t := dst.ToolChoice.Type; t != string(v4.LanguageModelToolChoiceTypeAuto) && t != string(v4.LanguageModelToolChoiceTypeRequired) {
		return
	}
	dst.ToolChoice.AllowedTools = make([]string, len(list))
	for i, n := range list {
		dst.ToolChoice.AllowedTools[i] = n.String()
	}
}

func compositeTools(tools []v4.LanguageModelCallOptionsTools) ([]canonical.Tool, error) {
	if len(tools) == 0 {
		return nil, nil
	}
	out := make([]canonical.Tool, 0, len(tools))
	namespaces := map[string]int{}
	appendTool := func(po map[string]json.RawMessage, tool canonical.Tool) {
		if ns := openaiOrXAIOption(po, "namespace"); ns.IsObject() {
			name := ns.Get("name").String()
			idx, ok := namespaces[name]
			if !ok {
				out = append(out, canonical.Tool{Type: "namespace", Name: name, Description: ns.Get("description").String()})
				idx = len(out) - 1
				namespaces[name] = idx
			}
			out[idx].Tools = append(out[idx].Tools, tool)
			return
		}
		out = append(out, tool)
	}
	for _, t := range tools {
		if t.Type == v4.LanguageModelCallOptionsToolsTypeProvider {
			id := deref(t.ID)
			typ := id[strings.IndexByte(id, '.')+1:]
			var cfg map[string]any
			if len(t.Args) > 0 {
				if err := json.Unmarshal(t.Args, &cfg); err != nil {
					return nil, fmt.Errorf("provider tool %s args: %w", id, err)
				}
			}
			tool := canonical.Tool{Type: typ, Name: t.Name, Config: cfg, ProviderScopedFields: scopedCacheControl(nil, t.ProviderOptions)}
			if name, ok := unnamedHostedTools[id]; ok {
				tool.Name = name
			}
			if typ == "custom" {
				if d, ok := cfg["description"].(string); ok {
					tool.Description = d
					delete(cfg, "description")
				}
			}
			appendTool(t.ProviderOptions, tool)
			continue
		}
		tool := canonical.Tool{Type: "function", Name: t.Name, Description: deref(t.Description), ProviderScopedFields: scopedCacheControl(nil, t.ProviderOptions)}
		if t.InputSchema != nil {
			var params map[string]any
			if err := json.Unmarshal(mustRaw(t.InputSchema), &params); err != nil {
				return nil, err
			}
			tool.Parameters = params
		}
		config := map[string]any{}
		if t.Strict != nil {
			config["strict"] = *t.Strict
		}

		if v := option(t.ProviderOptions, "anthropic", "deferLoading"); v.Exists() && v.Type != gjson.Null {
			config["defer_loading"] = v.Bool()
		}
		if v := option(t.ProviderOptions, "anthropic", "allowedCallers"); v.IsArray() {
			callers := []string{}
			for _, c := range v.Array() {
				callers = append(callers, c.String())
			}
			config["allowed_callers"] = callers
		}
		if len(config) > 0 {
			tool.Config = config
		}
		appendTool(t.ProviderOptions, tool)
	}
	return out, nil
}
