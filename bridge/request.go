// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"encoding/json"
	"fmt"
	"maps"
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

func IsConversation(req *canonical.Request) bool {
	if req == nil {
		return false
	}
	if req.Embedding != nil || req.Image != nil || req.Video != nil || req.TokenCount != nil || req.Realtime != nil {
		return false
	}
	switch req.Operation {
	case "", canonical.OperationGenerate:
	default:
		return false
	}
	return req.InboundEndpointType == "" || req.InboundEndpointType == "conversation"
}

func projectedConversation(req *canonical.Request) bool {
	if req == nil || req.InboundEndpointType != "conversation" || len(req.Messages) == 0 {
		return false
	}
	if req.Embedding != nil || req.Video != nil || req.TokenCount != nil || req.Realtime != nil {
		return false
	}
	return req.Operation != canonical.OperationCountTokens
}

func ptr[T any](v T) *T { return &v }

func deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneProviderOptions(po map[string]json.RawMessage) map[string]json.RawMessage {
	if len(po) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(po))
	for k, v := range po {
		out[k] = append(json.RawMessage(nil), v...)
	}
	return out
}

func mustRaw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic("convertbridge: marshal " + err.Error())
	}
	return b
}

func options(namespace string, kv map[string]any) map[string]json.RawMessage {
	if len(kv) == 0 || namespace == "" {
		return nil
	}
	return map[string]json.RawMessage{namespace: mustRaw(kv)}
}

func mergeOptions(dst map[string]json.RawMessage, namespace string, kv map[string]any) map[string]json.RawMessage {
	if len(kv) == 0 || namespace == "" {
		return dst
	}
	obj := map[string]json.RawMessage{}
	if raw, ok := dst[namespace]; ok {
		if err := json.Unmarshal(raw, &obj); err != nil {
			panic("convertbridge: providerOptions." + namespace + " is not an object")
		}
	}
	for k, v := range kv {
		obj[k] = mustRaw(v)
	}
	if dst == nil {
		dst = map[string]json.RawMessage{}
	}
	dst[namespace] = mustRaw(obj)
	return dst
}

func option(po map[string]json.RawMessage, namespace, key string) gjson.Result {
	raw, ok := po[namespace]
	if !ok {
		return gjson.Result{}
	}
	return gjson.GetBytes(raw, key)
}

func openaiOrXAIOption(po map[string]json.RawMessage, key string) gjson.Result {
	if v := option(po, "openai", key); v.Exists() && v.Type != gjson.Null {
		return v
	}
	return option(po, xaiNamespace, key)
}

func systemBlocks(req *canonical.Request) []canonical.ContentBlock {
	if len(req.SystemInstruction.Blocks) > 0 {
		return req.SystemInstruction.Blocks
	}
	if len(req.SystemBlocks) > 0 {
		return req.SystemBlocks
	}
	if req.SystemPrompt != "" {
		return []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: req.SystemPrompt}}
	}
	return nil
}

const topLevelPlacement = "top_level_instruction"

func topLevelCarrier(format canonical.ClientFormat) ext.SystemBlockCarrier {
	switch format {
	case canonical.FormatAnthropic:
		return ext.SystemBlockCarrierAnthropicSystem
	case canonical.FormatGemini, canonical.FormatGoogleInteractions:
		return ext.SystemBlockCarrierGeminiSystemInstruction
	case canonical.FormatOpenAIResponses:
		return ext.SystemBlockCarrierOpenaiInstructions
	}
	return ext.SystemBlockCarrierMessageSystem
}

func systemMessage(text string, carrier ext.SystemBlockCarrier, role canonical.Role) composite.Message {
	return composite.Message{
		Role:   v4.LanguageModelMessageRoleSystem,
		System: text,
		Ext: &composite.MessageExt{
			MessageSource: &ext.MessageSource{SourceRole: ext.MessageSourceSourceRole(role)},
			SystemBlock:   &ext.SystemBlock{Carrier: carrier, Text: text},
		},
	}
}

func topSystemMessage(text string, format canonical.ClientFormat) composite.Message {
	m := systemMessage(text, topLevelCarrier(format), canonical.RoleSystemInstruction)
	m.Ext.MessageSource.Placement = ptr(topLevelPlacement)
	return m
}

type anthropicSystemToolChange struct {
	Type         string          `json:"type"`
	ToolName     *string         `json:"toolName,omitempty"`
	Tool         json.RawMessage `json:"tool,omitempty"`
	CacheControl json.RawMessage `json:"cacheControl,omitempty"`
	BeforeText   bool            `json:"beforeText,omitempty"`
}

func isPlainToolReference(ref gjson.Result) bool {
	if !ref.IsObject() || ref.Get("type").String() != "tool_reference" || ref.Get("name").Type != gjson.String {
		return false
	}
	keys := 0
	ref.ForEach(func(_, _ gjson.Result) bool {
		keys++
		return keys <= 2
	})
	return keys == 2
}

func listSystemMessages(m canonical.Message, index int, targetCodec string) []composite.Message {
	carrier := ext.SystemBlockCarrierMessageSystem
	if m.Role == canonical.RoleDeveloper {
		carrier = ext.SystemBlockCarrierMessageDeveloper
	}
	out := make([]composite.Message, 0, len(m.Content))
	var leadingChanges []anthropicSystemToolChange
	var perTextChanges [][]anthropicSystemToolChange
	clearAt := ""
	effort := ""
	for _, b := range m.Content {
		if ca, _ := b.ProviderScopedFields[anthropic.MessageClearAtField].(string); ca != "" && clearAt == "" {
			clearAt = ca
		}
		if ef, _ := b.ProviderScopedFields[anthropic.MessageOutputEffortField].(string); ef != "" {
			effort = ef
		}
		switch b.Type {
		case canonical.ContentTypeText:
			msg := systemMessage(b.Text, carrier, m.Role)
			msg.Ext.SystemBlock.SourceIndex = ptr(int64(index))
			msg.ProviderOptions = withCacheControl(msg.ProviderOptions, b.ProviderScopedFields)
			msg.ProviderOptions = withOpenAIItemOptions(msg.ProviderOptions, b.ItemID, b.ProviderScopedFields, targetCodec)
			out = append(out, msg)
			perTextChanges = append(perTextChanges, nil)
		case canonical.ContentTypeToolAddition, canonical.ContentTypeToolRemoval:
			raw, _ := b.ProviderScopedFields[anthropic.BlockToolChangeField].(string)
			if raw == "" {
				continue
			}
			parsed := gjson.Parse(raw)
			if !parsed.IsObject() {
				continue
			}
			var cc json.RawMessage
			if ccRaw, _ := b.ProviderScopedFields[anthropic.BlockCacheControlField].(string); ccRaw != "" {
				cc = json.RawMessage(ccRaw)
			}
			var tc anthropicSystemToolChange
			if isPlainToolReference(parsed) {
				tc = anthropicSystemToolChange{
					Type:         string(b.Type),
					ToolName:     ptr(parsed.Get("name").Str),
					CacheControl: cc,
					BeforeText:   len(out) == 0,
				}
			} else {
				tc = anthropicSystemToolChange{
					Type:         string(b.Type),
					Tool:         json.RawMessage(raw),
					CacheControl: cc,
					BeforeText:   len(out) == 0,
				}
			}
			if len(out) == 0 {
				leadingChanges = append(leadingChanges, tc)
			} else {
				perTextChanges[len(out)-1] = append(perTextChanges[len(out)-1], tc)
			}
		}
	}
	hasChanges := len(leadingChanges) > 0
	for _, cs := range perTextChanges {
		if len(cs) > 0 {
			hasChanges = true
			break
		}
	}
	if targetCodec == "anthropic_messages" && (hasChanges || clearAt != "" || effort != "") {
		if len(out) == 0 {
			for i := range leadingChanges {
				leadingChanges[i].BeforeText = false
			}
			msg := systemMessage("", carrier, m.Role)
			msg.Ext.SystemBlock.SourceIndex = ptr(int64(index))
			out = append(out, msg)
			perTextChanges = [][]anthropicSystemToolChange{leadingChanges}
		} else if len(leadingChanges) > 0 {
			perTextChanges[0] = append(leadingChanges, perTextChanges[0]...)
		}
		for i := range out {
			if len(perTextChanges[i]) > 0 {
				out[i].ProviderOptions = mergeOptions(out[i].ProviderOptions, "anthropic", map[string]any{"toolChanges": perTextChanges[i]})
			}
		}
		last := &out[len(out)-1]
		if effort != "" {
			last.ProviderOptions = mergeOptions(last.ProviderOptions, "anthropic", map[string]any{"effort": effort})
		}
		if clearAt != "" {
			for i := range out {
				out[i].ProviderOptions = mergeOptions(out[i].ProviderOptions, "anthropic", map[string]any{"clearAt": clearAt})
			}
		}
	}
	return out
}

func blockText(blocks []canonical.ContentBlock) string {
	var parts []string
	for _, b := range blocks {
		if b.Type == canonical.ContentTypeText {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func mediaData(data, mediaType string) (string, string) {
	if mt, payload, ok := structure.ParseDataURL(data); ok {
		if mediaType == "" {
			mediaType = mt
		}
		return payload, mediaType
	}
	return data, mediaType
}

func fileData(url, data, fileID, mediaType, namespace string) (*v4.SharedFileData, string) {
	switch {
	case data != "":
		payload, mt := mediaData(data, mediaType)
		return &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: payload}, mt
	case fileID != "":
		return &v4.SharedFileData{Type: v4.SharedFileDataTypeReference, Reference: map[string]string{namespace: fileID}}, mediaType
	default:
		return &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: ptr(url)}, mediaType
	}
}

func userPart(b canonical.ContentBlock, namespace, targetCodec string) (*composite.UserPart, error) {
	switch b.Type {
	case canonical.ContentTypeText:
		return &composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: ptr(b.Text)}}, nil
	case canonical.ContentTypeImage, canonical.ContentTypeDocument:
		p, err := fileContent(b, namespace, targetCodec)
		if err != nil {
			return nil, err
		}
		return &composite.UserPart{LanguageModelMessageUserContent: p}, nil
	}
	return nil, nil
}

func fileContent(b canonical.ContentBlock, namespace, targetCodec string) (v4.LanguageModelMessageUserContent, error) {
	switch b.Type {
	case canonical.ContentTypeImage:
		if b.Image == nil {
			return v4.LanguageModelMessageUserContent{}, fmt.Errorf("image block without image")
		}
		d, mt := fileData(b.Image.URL, b.Image.Data, b.Image.FileID, b.Image.MediaType, namespace)
		if mt == "" {
			mt = "image/*"
		}
		p := v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeFile, Data: d, MediaType: ptr(mt)}
		if b.Image.Detail != "" {
			imgNS := "openai"
			if targetCodec == xaiResponsesCodec || namespace == xaiNamespace {
				imgNS = xaiNamespace
			}
			p.ProviderOptions = options(imgNS, map[string]any{"imageDetail": b.Image.Detail})
		}
		if refType := strings.TrimSpace(b.Image.ReferenceType); refType != "" {
			p.ProviderOptions = mergeOptions(p.ProviderOptions, "google", map[string]any{
				"imageMetadata": map[string]any{"referenceType": strings.ToUpper(refType)},
			})
		}
		return p, nil
	case canonical.ContentTypeDocument:
		if b.Document == nil {
			return v4.LanguageModelMessageUserContent{}, fmt.Errorf("document block without document")
		}
		d, mt := fileData(b.Document.URL, b.Document.Data, b.Document.FileID, b.Document.MediaType, namespace)
		if mt == "" {
			mt = "application/pdf"
		}
		p := v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeFile, Data: d, MediaType: ptr(mt)}
		if b.Document.Name != "" {
			p.Filename = ptr(b.Document.Name)
		}
		if upload, _ := b.ProviderScopedFields[anthropic.BlockContainerUploadField].(bool); upload {
			p.ProviderOptions = options("anthropic", map[string]any{"containerUpload": true})
		}
		return p, nil
	}
	return v4.LanguageModelMessageUserContent{}, fmt.Errorf("content block %q is not a file", b.Type)
}

func reasoningOptions(b canonical.ContentBlock, namespace, targetCodec string) map[string]json.RawMessage {
	po := namespaceReasoningOptions(b, namespace)
	bound, _ := b.ProviderScopedFields[canonical.ReasoningBoundProtocolField].(string)
	if targetCodec == "anthropic_messages" || targetCodec == "bedrock_converse" {
		source := b.Reasoning.SignatureNamespace
		if source == "" && bound == "anthropic" {
			source = "anthropic"
		}
		if source == "anthropic" || source == structure.BedrockClaudeSignatureNamespace {
			po = namespaceReasoningOptions(b, source)
		}
	}
	if targetCodec == xaiResponsesCodec && namespace != xaiNamespace {
		if target := namespaceReasoningOptions(b, xaiNamespace); len(target) > 0 {
			if po == nil {
				po = map[string]json.RawMessage{}
			}
			maps.Copy(po, target)
		}
	}
	spec, ok := protocols[bound]
	if !ok || spec.codec != targetCodec || spec.namespace == namespace {
		return po
	}
	target := namespaceReasoningOptions(b, spec.namespace)
	if len(target) == 0 {
		return po
	}
	if po == nil {
		po = map[string]json.RawMessage{}
	}
	maps.Copy(po, target)
	return po
}

func nativeReasoningPart(b canonical.ContentBlock, raw, targetCodec string) ([]composite.AssistantPart, error) {
	bound, _ := b.ProviderScopedFields[canonical.ReasoningBoundProtocolField].(string)
	spec, ok := protocols[bound]
	if !ok {
		return nil, fmt.Errorf("native reasoning item is bound to unknown protocol %q", bound)
	}
	boundCodec, err := engine.Codec(spec.codec)
	if err != nil {
		return nil, err
	}
	target, err := engine.Codec(targetCodec)
	if err != nil {
		return nil, err
	}
	if boundCodec.Info().FormatKey != target.Info().FormatKey {
		return nil, nil
	}
	if !gjson.Valid(raw) || !gjson.Parse(raw).IsObject() {
		return nil, fmt.Errorf("native reasoning item is not a JSON object")
	}
	ns := target.Info().ProviderNamespace

	return []composite.AssistantPart{{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
		Type:            v4.LanguageModelMessageAssistantContentTypeCustom,
		Kind:            ptr(ns + "." + gjson.Get(raw, "type").String()),
		ProviderOptions: options(ns, map[string]any{"itemJSON": raw}),
	}}}, nil
}

func namespaceReasoningOptions(b canonical.ContentBlock, namespace string) map[string]json.RawMessage {
	r := b.Reasoning
	kv := map[string]any{}
	switch namespace {
	case "anthropic", "bedrock", structure.BedrockClaudeSignatureNamespace:
		if r.Signature != "" && signatureMatches(r, namespace) {
			kv["signature"] = r.Signature
		}
		if r.RedactedData != "" && signatureMatches(r, namespace) {
			kv["redactedData"] = r.RedactedData
		}
	case "google":
		if r.Signature != "" && signatureMatches(r, namespace) {
			kv["thoughtSignature"] = r.Signature
		}
	case "mistral":
		if r.Signature != "" && signatureMatches(r, namespace) {
			kv["signature"] = r.Signature
		}
	case "openai", xaiNamespace:
		if r.EncryptedContent != "" {
			kv["reasoningEncryptedContent"] = r.EncryptedContent
		}
		if b.ItemID != "" {
			kv["itemId"] = b.ItemID
		}
	}
	return options(namespace, kv)
}

func signatureMatches(reasoning *canonical.ReasoningContent, namespace string) bool {
	// Unmarked reasoning may be reconstructed from earlier stored data. Existing
	// request-side checks still require the appropriate bound protocol.
	return reasoning.SignatureNamespace == "" || reasoning.SignatureNamespace == namespace
}

func toolCallInput(tc *canonical.ToolCall) json.RawMessage {
	if tc.Freeform {
		return mustRaw(tc.Input)
	}
	if v := gjson.Parse(tc.Arguments); strings.TrimSpace(tc.Arguments) != "" && gjson.Valid(tc.Arguments) && v.IsObject() {
		return json.RawMessage(tc.Arguments)
	}
	if strings.TrimSpace(tc.Arguments) == "" {
		return json.RawMessage("{}")
	}

	return mustRaw(tc.Arguments)
}

const (
	phaseKey                     = "provider.openai.item.phase"
	itemMetadataPassthroughKey   = "provider.openai.item.internal_chat_message_metadata_passthrough"
	itemMetadataKey              = "provider.openai.item.metadata"
	itemEncryptedContentKey      = "provider.openai.item.encrypted_content"
	itemEncryptedFunctionArgsKey = "provider.openai.item.encrypted_function_args"
	itemToolNameKey              = "provider.openai.item.name"
	itemToolNamespaceKey         = "provider.openai.item.namespace"
)

func textOptions(b canonical.ContentBlock) map[string]json.RawMessage {
	kv := map[string]any{}
	if b.ItemID != "" {
		kv["itemId"] = b.ItemID
	}
	if ph, ok := b.ProviderScopedFields[phaseKey]; ok {
		kv["phase"] = ph
	}
	if md, ok := b.ProviderScopedFields[itemMetadataPassthroughKey]; ok {
		kv["internalChatMessageMetadataPassthrough"] = md
	}
	if md, ok := b.ProviderScopedFields[itemMetadataKey]; ok {
		kv["itemMetadata"] = md
	}
	if ec, ok := b.ProviderScopedFields[itemEncryptedContentKey].(string); ok && ec != "" {
		kv["itemEncryptedContent"] = ec
	}
	return options("openai", kv)
}

func textScoped(po map[string]json.RawMessage) map[string]any {
	var out map[string]any
	if ph := openaiOrXAIOption(po, "phase"); ph.Exists() {
		out = map[string]any{phaseKey: ph.Value()}
	}
	return scopedOpenAIItemFields(out, po)
}

func hasOpenAIItemMetadata(scoped map[string]any) bool {
	if len(scoped) == 0 {
		return false
	}
	if _, ok := scoped[itemMetadataPassthroughKey]; ok {
		return true
	}
	if _, ok := scoped[itemMetadataKey]; ok {
		return true
	}
	if ec, ok := scoped[itemEncryptedContentKey].(string); ok && ec != "" {
		return true
	}
	return false
}

func withOpenAIItemOptions(po map[string]json.RawMessage, itemID string, scoped map[string]any, targetCodec string) map[string]json.RawMessage {
	kv := map[string]any{}
	if itemID != "" {
		kv["itemId"] = itemID
	}
	if md, ok := scoped[itemMetadataPassthroughKey]; ok {
		kv["internalChatMessageMetadataPassthrough"] = md
	}
	if md, ok := scoped[itemMetadataKey]; ok {
		kv["itemMetadata"] = md
	}
	if ec, ok := scoped[itemEncryptedContentKey].(string); ok && ec != "" {
		kv["itemEncryptedContent"] = ec
	}
	if len(kv) == 0 {
		return po
	}
	po = mergeOptions(po, "openai", kv)
	if targetCodec == xaiResponsesCodec {
		po = mergeOptions(po, xaiNamespace, kv)
	}
	return po
}

func scopedOpenAIItemFields(scoped map[string]any, po map[string]json.RawMessage) map[string]any {
	passthrough := openaiOrXAIOption(po, "internalChatMessageMetadataPassthrough")
	meta := openaiOrXAIOption(po, "itemMetadata")
	encContent := openaiOrXAIOption(po, "itemEncryptedContent")
	encArgs := openaiOrXAIOption(po, "encryptedFunctionArgs")
	hasPassthrough := passthrough.Exists() && passthrough.Type != gjson.Null
	hasMeta := meta.Exists() && meta.Type != gjson.Null
	hasEncContent := encContent.Type == gjson.String && encContent.Str != ""
	hasEncArgs := encArgs.Exists() && encArgs.Type != gjson.Null
	if !hasPassthrough && !hasMeta && !hasEncContent && !hasEncArgs {
		return scoped
	}
	out := make(map[string]any, len(scoped)+4)
	maps.Copy(out, scoped)
	if hasPassthrough {
		out[itemMetadataPassthroughKey] = passthrough.Value()
	}
	if hasMeta {
		out[itemMetadataKey] = meta.Value()
	}
	if hasEncContent {
		out[itemEncryptedContentKey] = encContent.Str
	}
	if hasEncArgs {
		out[itemEncryptedFunctionArgsKey] = encArgs.Value()
	}
	return out
}

func applyOpenAIMessageItemFields(content []canonical.ContentBlock, po map[string]json.RawMessage) {
	if len(content) == 0 || len(po) == 0 {
		return
	}
	itemID := openaiOrXAIOption(po, "itemId").String()
	passthrough := openaiOrXAIOption(po, "internalChatMessageMetadataPassthrough")
	meta := openaiOrXAIOption(po, "itemMetadata")
	encContent := openaiOrXAIOption(po, "itemEncryptedContent")
	hasPassthrough := passthrough.Exists() && passthrough.Type != gjson.Null
	hasMeta := meta.Exists() && meta.Type != gjson.Null
	hasEncContent := encContent.Type == gjson.String && encContent.Str != ""
	if itemID == "" && !hasPassthrough && !hasMeta && !hasEncContent {
		return
	}
	for i := range content {
		if itemID != "" && content[i].ItemID == "" {
			content[i].ItemID = itemID
		}
		if hasPassthrough || hasMeta || hasEncContent {
			content[i].ProviderScopedFields = scopedOpenAIItemFields(content[i].ProviderScopedFields, po)
		}
	}
}

func withCacheControl(po map[string]json.RawMessage, scoped map[string]any) map[string]json.RawMessage {
	raw, _ := scoped[anthropic.BlockCacheControlField].(string)
	if raw == "" {
		return po
	}
	return mergeOptions(po, "anthropic", map[string]any{"cacheControl": json.RawMessage(raw)})
}

func functionToolOptions(config map[string]any) map[string]any {
	kv := map[string]any{}
	if v, ok := config["defer_loading"]; ok {
		kv["deferLoading"] = v
	}
	if v, ok := config["allowed_callers"]; ok {
		kv["allowedCallers"] = v
	}
	return kv
}

func scopedCacheControl(scoped map[string]any, po map[string]json.RawMessage) map[string]any {
	cc := option(po, "anthropic", "cacheControl")
	if !cc.Exists() {
		return scoped
	}
	out := make(map[string]any, len(scoped)+1)
	maps.Copy(out, scoped)
	out[anthropic.BlockCacheControlField] = cc.Raw
	return out
}

func reasoningTexts(r *canonical.ReasoningContent) []string {
	if r.Text == "" && len(r.Summary) > 0 {
		return r.Summary
	}
	return []string{r.VisibleText()}
}

func assistantPart(b canonical.ContentBlock, namespace, targetCodec string) ([]composite.AssistantPart, error) {
	var p v4.LanguageModelMessageAssistantContent
	switch b.Type {
	case canonical.ContentTypeText:
		if id := b.AudioReference(); id != "" {

			return []composite.AssistantPart{{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
				Type: v4.LanguageModelMessageAssistantContentTypeCustom, Kind: ptr(chatAudioPartKind), ProviderOptions: options("openai", map[string]any{"audioId": id}),
			}}}, nil
		}
		p = v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeText, Text: ptr(b.Text), ProviderOptions: textOptions(b)}
		if targetCodec == xaiResponsesCodec && b.ItemID != "" {
			p.ProviderOptions = mergeOptions(p.ProviderOptions, xaiNamespace, map[string]any{"itemId": b.ItemID})
		}
	case canonical.ContentTypeReasoning:
		if b.Reasoning == nil {
			return nil, fmt.Errorf("reasoning block without reasoning")
		}
		if raw, ok := b.ProviderScopedFields[canonical.ReasoningNativeItemField].(string); ok {
			return nativeReasoningPart(b, raw, targetCodec)
		}
		po := reasoningOptions(b, namespace, targetCodec)
		var out []composite.AssistantPart
		for _, text := range reasoningTexts(b.Reasoning) {
			out = append(out, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeReasoning, Text: ptr(text), ProviderOptions: po}})
		}
		return out, nil
	case canonical.ContentTypeToolCall:
		if b.ToolCall == nil {
			return nil, fmt.Errorf("tool call block without tool call")
		}
		tc := b.ToolCall
		p = v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: ptr(tc.ID), ToolName: ptr(tc.Name), Input: toolCallInput(tc)}
		kv := map[string]any{}
		if tc.Freeform {
			kv["custom"] = true
		}
		if tc.Namespace != "" {
			kv["namespace"] = tc.Namespace
		}
		if b.ItemID != "" {
			kv["itemId"] = b.ItemID
		}
		if md, ok := b.ProviderScopedFields[itemMetadataPassthroughKey]; ok {
			kv["internalChatMessageMetadataPassthrough"] = md
		}
		if md, ok := b.ProviderScopedFields[itemMetadataKey]; ok {
			kv["itemMetadata"] = md
		}
		if ec, ok := b.ProviderScopedFields[itemEncryptedContentKey].(string); ok && ec != "" {
			kv["itemEncryptedContent"] = ec
		}
		if efa, ok := b.ProviderScopedFields[itemEncryptedFunctionArgsKey]; ok {
			kv["encryptedFunctionArgs"] = efa
		}
		p.ProviderOptions = options("openai", kv)
		if targetCodec == xaiResponsesCodec {
			p.ProviderOptions = mergeOptions(p.ProviderOptions, xaiNamespace, kv)
		}
		if tc.Signature != "" {

			p.ProviderOptions = mergeOptions(p.ProviderOptions, "google", map[string]any{"thoughtSignature": tc.Signature})
		}
	case canonical.ContentTypeImage, canonical.ContentTypeDocument:
		if targetCodec == "openai_responses" && b.IsResponsesGeneratedImage() {
			item := imageGenerationCallItem(b)
			p = v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeCustom, Kind: ptr("openai.image_generation_call"), ProviderOptions: options("openai", map[string]any{"item": item})}
			break
		}
		up, err := userPart(b, namespace, targetCodec)
		if err != nil || up == nil {
			return nil, err
		}
		ap := composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeFile, MediaType: up.MediaType, Filename: up.Filename}}
		if err := ap.SetFileData(*up.Data); err != nil {
			return nil, err
		}
		return []composite.AssistantPart{ap}, nil
	case canonical.ContentTypeCompaction, canonical.ContentTypeCompactionTrigger, canonical.ContentTypeAgentMessage, canonical.ContentTypeToolAddition, canonical.ContentTypeConfigurationUpdate:
		if b.Type == canonical.ContentTypeToolAddition && b.ToolAddition == nil {

			return nil, nil
		}
		item, err := providerItem(b)
		if err != nil {
			return nil, err
		}
		p = v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeCustom, Kind: ptr("openai." + gjson.GetBytes(item, "type").String()), ProviderOptions: options("openai", map[string]any{"item": item})}
	case canonical.ContentTypeServerToolCall, canonical.ContentTypeServerToolResult:
		if call := b.ServerToolCall; call != nil && call.NativeProtocol == "openairesponses" && len(call.Native) > 0 {

			p = v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeCustom, Kind: ptr("openai." + gjson.GetBytes(call.Native, "type").String()), ProviderOptions: options("openai", map[string]any{"item": call.Native})}
			break
		}
		return serverToolAssistantPart(b), nil
	case canonical.ContentTypeItemReference:
		return nil, &structure.UnsupportedError{Field: "input[].item_reference", Reason: "item references need the upstream response store and cannot be converted to another format"}
	default:
		return nil, nil
	}
	return []composite.AssistantPart{{LanguageModelMessageAssistantContent: p}}, nil
}

func toolResultOutput(r *canonical.ToolResult, namespace, targetCodec string) (*v4.LanguageModelToolResultOutput, error) {
	if len(r.Parts) == 0 {
		t := v4.LanguageModelToolResultOutputTypeText
		if r.IsError {
			t = v4.LanguageModelToolResultOutputTypeErrorText
		}
		return &v4.LanguageModelToolResultOutput{Type: t, Value: mustRaw(r.Content)}, nil
	}
	if targetCodec != "anthropic_messages" {
		onlyText := true
		for _, part := range r.Parts {
			if part.Type != canonical.ContentTypeText {
				onlyText = false
				break
			}
		}
		if onlyText {
			t := v4.LanguageModelToolResultOutputTypeText
			if r.IsError {
				t = v4.LanguageModelToolResultOutputTypeErrorText
			}
			return &v4.LanguageModelToolResultOutput{Type: t, Value: mustRaw(blockText(r.Parts))}, nil
		}
	}
	values := []v4.LanguageModelToolResultOutputContentValue{}
	for _, part := range r.Parts {
		switch part.Type {
		case canonical.ContentTypeText:
			if name := part.ToolReference(); name != "" && targetCodec == "anthropic_messages" {
				values = append(values, v4.LanguageModelToolResultOutputContentValue{
					Type:            v4.LanguageModelToolResultOutputContentValueTypeCustom,
					ProviderOptions: options("anthropic", map[string]any{"type": "tool-reference", "toolName": name}),
				})
				continue
			}
			values = append(values, v4.LanguageModelToolResultOutputContentValue{Type: v4.LanguageModelToolResultOutputContentValueTypeText, Text: ptr(part.Text)})
		case canonical.ContentTypeImage, canonical.ContentTypeDocument:
			if (part.Type == canonical.ContentTypeImage && part.Image == nil) || (part.Type == canonical.ContentTypeDocument && part.Document == nil) {
				continue
			}

			up, err := fileContent(part, namespace, targetCodec)
			if err != nil {
				return nil, err
			}
			values = append(values, v4.LanguageModelToolResultOutputContentValue{
				Type: v4.LanguageModelToolResultOutputContentValueTypeFile, Data: up.Data, MediaType: up.MediaType, Filename: up.Filename, ProviderOptions: up.ProviderOptions,
			})
		}
	}
	return &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeContent, Value: mustRaw(values)}, nil
}

// OldRequestToComposite handles old request to composite.
func OldRequestToComposite(req *canonical.Request) (*composite.Request, error) {
	return oldRequestToComposite(req, codecOfFormat(req.ClientFormat))
}

func oldRequestToComposite(req *canonical.Request, targetCodec string) (*composite.Request, error) {
	hostedCodec := ""
	if targetCodec != codecOfFormat(req.ClientFormat) {
		hostedCodec = targetCodec
	}
	ns := namespaceOf(req.ClientFormat)
	if req.InboundSDKType == xaiNamespace && req.ClientFormat == canonical.FormatOpenAIResponses {
		ns = xaiNamespace
	}
	lang := &composite.LanguageRequest{}
	lang.ProviderOptions = cloneProviderOptions(req.RawProviderOptions)
	for _, b := range systemBlocks(req) {
		if b.Type == canonical.ContentTypeText {
			msg := topSystemMessage(b.Text, req.ClientFormat)
			msg.ProviderOptions = withCacheControl(msg.ProviderOptions, b.ProviderScopedFields)
			lang.Prompt = append(lang.Prompt, msg)
		}
	}
	var nsPlan *canonical.NamespaceToolPlan
	if targetCodec != "openai_responses" {
		nsPlan = buildBridgeNamespacePlan(req)
	}
	toolNames := map[string]string{}
	for i, m := range req.Messages {
		switch m.Role {
		case canonical.RoleSystemInstruction:
			if m.Synthetic {

				continue
			}
			lang.Prompt = append(lang.Prompt, listSystemMessages(m, i, targetCodec)...)
		case canonical.RoleSystem, canonical.RoleDeveloper:
			lang.Prompt = append(lang.Prompt, listSystemMessages(m, i, targetCodec)...)
		case canonical.RoleAssistant, canonical.RoleModel:
			msg := composite.Message{Role: v4.LanguageModelMessageRoleAssistant}
			var results []composite.ToolPart
			for _, b := range m.Content {
				if b.Type == canonical.ContentTypeToolResult && b.ToolResult != nil {
					out, err := toolResultOutput(b.ToolResult, ns, targetCodec)
					if err != nil {
						return nil, err
					}
					toolName := toolNames[b.ToolResult.ToolCallID]
					if toolName == "" {
						toolName, _ = b.ProviderScopedFields[itemToolNameKey].(string)
						rawNS, _ := b.ProviderScopedFields[itemToolNamespaceKey].(string)
						if wire, _, ok := nsPlan.Resolve(rawNS, toolName); ok {
							toolName = wire
						}
					}
					tp := composite.ToolPart{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
						Type: v4.LanguageModelMessageToolContentTypeToolResult, ToolCallID: ptr(b.ToolResult.ToolCallID), ToolName: ptr(toolName), Output: out,
						ProviderOptions: toolResultOptions(b),
					}}
					results = append(results, tp)
					continue
				}
				if b.Type == canonical.ContentTypeToolCall && b.ToolCall != nil && !nsPlan.Empty() {
					if wire, _, ok := nsPlan.Resolve(b.ToolCall.Namespace, b.ToolCall.Name); ok && (wire != b.ToolCall.Name || b.ToolCall.Namespace != "") {
						call := *b.ToolCall
						call.Name = wire
						call.Namespace = ""
						b.ToolCall = &call
					}
				}
				parts, err := assistantPart(b, ns, targetCodec)
				if err != nil {
					return nil, err
				}
				for _, p := range parts {
					p.ProviderOptions = withCacheControl(p.ProviderOptions, b.ProviderScopedFields)
					if p.Type == v4.LanguageModelMessageAssistantContentTypeToolCall {
						toolNames[deref(p.ToolCallID)] = deref(p.ToolName)
					}
					msg.Assistant = append(msg.Assistant, p)
				}
			}
			if len(msg.Assistant) > 0 {
				lang.Prompt = append(lang.Prompt, msg)
			}
			if len(results) > 0 {
				lang.Prompt = append(lang.Prompt, composite.Message{Role: v4.LanguageModelMessageRoleTool, Tool: results})
			}
		default:

			var tools []composite.ToolPart
			var user []composite.UserPart
			flushToolsAndUser := func() {
				if len(tools) > 0 {
					if n := len(lang.Prompt); n > 0 && lang.Prompt[n-1].Role == v4.LanguageModelMessageRoleTool {
						lang.Prompt[n-1].Tool = append(lang.Prompt[n-1].Tool, tools...)
					} else {
						msg := composite.Message{Role: v4.LanguageModelMessageRoleTool, Tool: tools}
						if m.Role != canonical.RoleTool {
							msg.Ext = &composite.MessageExt{MessageSource: &ext.MessageSource{SourceRole: ext.MessageSourceSourceRole(m.Role)}}
						}
						lang.Prompt = append(lang.Prompt, msg)
					}
					tools = nil
				}
				if len(user) > 0 {
					um := composite.Message{Role: v4.LanguageModelMessageRoleUser, User: user}
					for _, b := range m.Content {
						if b.Type == canonical.ContentTypeToolResult {
							continue
						}
						if b.ItemID != "" || hasOpenAIItemMetadata(b.ProviderScopedFields) {
							um.ProviderOptions = withOpenAIItemOptions(um.ProviderOptions, b.ItemID, b.ProviderScopedFields, targetCodec)
							break
						}
					}
					lang.Prompt = append(lang.Prompt, um)
					user = nil
				}
			}
			for _, b := range m.Content {
				switch b.Type {
				case canonical.ContentTypeToolResult:
					if b.ToolResult == nil {
						return nil, fmt.Errorf("tool result block without tool result")
					}
					out, err := toolResultOutput(b.ToolResult, ns, targetCodec)
					if err != nil {
						return nil, err
					}
					toolName := toolNames[b.ToolResult.ToolCallID]
					if toolName == "" {
						toolName, _ = b.ProviderScopedFields[itemToolNameKey].(string)
						rawNS, _ := b.ProviderScopedFields[itemToolNamespaceKey].(string)
						if wire, _, ok := nsPlan.Resolve(rawNS, toolName); ok {
							toolName = wire
						}
					}
					tp := composite.ToolPart{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
						Type: v4.LanguageModelMessageToolContentTypeToolResult, ToolCallID: ptr(b.ToolResult.ToolCallID), ToolName: ptr(toolName), Output: out,
						ProviderOptions: toolResultOptions(b),
					}}
					tools = append(tools, tp)
					continue
				case canonical.ContentTypeCompaction, canonical.ContentTypeCompactionTrigger, canonical.ContentTypeAgentMessage, canonical.ContentTypeToolAddition, canonical.ContentTypeConfigurationUpdate:
					flushToolsAndUser()
					parts, err := assistantPart(b, ns, targetCodec)
					if err != nil {
						return nil, err
					}
					if len(parts) > 0 {
						for idx := range parts {
							parts[idx].ProviderOptions = withCacheControl(parts[idx].ProviderOptions, b.ProviderScopedFields)
						}
						lang.Prompt = append(lang.Prompt, composite.Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: parts})
					}
					continue
				}
				p, err := userPart(b, ns, targetCodec)
				if err != nil {
					return nil, err
				}
				if p != nil {
					p.ProviderOptions = withCacheControl(p.ProviderOptions, b.ProviderScopedFields)
					user = append(user, *p)
				}
			}
			flushToolsAndUser()
		}
	}
	if lang.Prompt == nil {
		lang.Prompt = []composite.Message{}
	}
	var adjustedAnthropicBudget *int64
	if req.MaxTokens > 0 {
		limit, adj := outputLimitAndBudget(req, targetCodec)
		lang.MaxOutputTokens = ptr(limit)
		adjustedAnthropicBudget = adj
	}
	lang.Temperature, lang.TopP = clonePtr(req.Temperature), clonePtr(req.TopP)
	lang.TopK, lang.Seed = clonePtr(req.TopK), clonePtr(req.Seed)
	lang.FrequencyPenalty, lang.PresencePenalty = clonePtr(req.FrequencyPenalty), clonePtr(req.PresencePenalty)
	if len(req.Stop) > 0 {
		lang.StopSequences = append([]string(nil), req.Stop...)
	}
	tools, err := oldTools(req.Tools, ns, hostedCodec, nsPlan, "")
	if err != nil {
		return nil, err
	}
	lang.Tools = tools
	if tc := req.ToolChoice; tc != nil {
		choiceCopy := *tc
		if !nsPlan.Empty() {
			if choiceCopy.Name != "" {
				if wire, _, ok := nsPlan.Resolve(choiceCopy.Namespace, choiceCopy.Name); ok {
					choiceCopy.Name = wire
					choiceCopy.Namespace = ""
				}
			}
			if len(choiceCopy.AllowedTools) > 0 {
				allowed := make([]string, len(choiceCopy.AllowedTools))
				for idx, name := range choiceCopy.AllowedTools {
					if wire, _, ok := nsPlan.Resolve("", name); ok {
						allowed[idx] = wire
					} else {
						allowed[idx] = name
					}
				}
				choiceCopy.AllowedTools = allowed
			}
		}
		lang.ToolChoice = oldToolChoice(&choiceCopy)
		if choiceCopy.Namespace != "" && targetCodec == "openai_responses" {
			lang.ProviderOptions = mergeOptions(lang.ProviderOptions, "openai", map[string]any{"toolChoiceNamespace": choiceCopy.Namespace})
		}
		lang.ProviderOptions = allowedToolsOptions(lang.ProviderOptions, choiceCopy.AllowedTools, lang.ToolChoice.Type, targetCodec)
	}
	if req.ParallelToolCalls != nil {
		parallel := *req.ParallelToolCalls
		switch targetCodec {
		case "anthropic_messages":
			lang.ProviderOptions = mergeOptions(lang.ProviderOptions, "anthropic", map[string]any{"disableParallelToolUse": !parallel})
			if !parallel && lang.ToolChoice == nil && len(lang.Tools) > 0 {
				lang.ToolChoice = &v4.LanguageModelToolChoice{Type: v4.LanguageModelToolChoiceTypeAuto}
			}
		case xaiResponsesCodec:
			lang.ProviderOptions = mergeOptions(lang.ProviderOptions, xaiNamespace, map[string]any{"parallelToolCalls": parallel})
		default:
			lang.ProviderOptions = mergeOptions(lang.ProviderOptions, "openai", map[string]any{"parallelToolCalls": parallel})
		}
	}
	if rf := req.ResponseFormat; rf != nil && rf.Type != "" && rf.Type != "text" {
		lang.ResponseFormat = &v4.LanguageModelCallOptionsResponseFormat{Type: v4.LanguageModelCallOptionsResponseFormatTypeJSON}
		if rf.Name != "" {
			lang.ResponseFormat.Name = ptr(rf.Name)
		}
		if rf.Description != "" {
			lang.ResponseFormat.Description = ptr(rf.Description)
		}
		if rf.Type == "json_schema" {
			if rf.Schema != nil {
				var schema v4.JSONSchema7
				if err := json.Unmarshal(mustRaw(rf.Schema), &schema); err != nil {
					return nil, fmt.Errorf("response_format schema: %w", err)
				}
				lang.ResponseFormat.Schema = &schema
			}
			strictNS := "openai"
			if targetCodec == xaiResponsesCodec {
				strictNS = xaiNamespace
			}
			lang.ProviderOptions = mergeOptions(lang.ProviderOptions, strictNS, map[string]any{"strictJsonSchema": rf.Strict})
		}
	}
	x := &composite.RequestExt{}
	if r := req.Reasoning; r != nil {
		cfg := &ext.ReasoningConfig{Enabled: r.Enabled, IncludeThoughts: r.IncludeThoughts}
		if r.Mode != "" {
			cfg.Mode = ptr(r.Mode)
		}
		if r.Display != "" {
			cfg.Display = ptr(r.Display)
		}
		if adjustedAnthropicBudget != nil {
			cfg.BudgetTokens = ptr(*adjustedAnthropicBudget)
		} else if r.BudgetTokens != nil {
			cfg.BudgetTokens = ptr(int64(*r.BudgetTokens))
		}
		if r.Effort != "" {
			cfg.Effort = ptr(ext.ReasoningConfigEffort(r.Effort))
			switch v4.LanguageModelCallOptionsReasoning(r.Effort) {
			case v4.LanguageModelCallOptionsReasoningNone, v4.LanguageModelCallOptionsReasoningMinimal, v4.LanguageModelCallOptionsReasoningLow,
				v4.LanguageModelCallOptionsReasoningMedium, v4.LanguageModelCallOptionsReasoningHigh, v4.LanguageModelCallOptionsReasoningXhigh:
				lang.Reasoning = ptr(v4.LanguageModelCallOptionsReasoning(r.Effort))
			}
		}
		if r.ThinkingLevel != "" {
			cfg.ThinkingLevel = ptr(r.ThinkingLevel)
		}
		if r.Summary != "" {
			cfg.Summary = ptr(r.Summary)
		}
		x.ReasoningConfig = cfg
	}
	if req.Cache != (canonical.CanonicalCache{}) {
		x.CacheFacts = &ext.CacheFacts{}
		if req.Cache.PromptCacheKey != "" {
			x.CacheFacts.PromptCacheKey = ptr(req.Cache.PromptCacheKey)
		}
		if req.Cache.PromptCacheRetention != "" {
			x.CacheFacts.PromptCacheRetention = ptr(req.Cache.PromptCacheRetention)
		}
		if req.Cache.ResourceID != "" {
			x.CacheFacts.ResourceID = ptr(req.Cache.ResourceID)
		}
	}
	if s := req.Session; s.ConversationID != "" || s.PreviousResponseID != "" || s.Store != nil {
		x.SessionFacts = &ext.SessionFacts{Store: s.Store}
		if s.ConversationID != "" {
			x.SessionFacts.ID = ptr(s.ConversationID)
		}
		if s.PreviousResponseID != "" {
			x.SessionFacts.PreviousResponseID = ptr(s.PreviousResponseID)
		}
	}
	if len(req.Metadata) > 0 || req.ServiceTier != "" {
		x.GatewayFacts = &ext.GatewayFacts{Metadata: req.Metadata}
		if req.ServiceTier != "" {
			x.GatewayFacts.ServiceTier = ptr(req.ServiceTier)
		}
	}
	if a := req.OutputAudio; a != nil {

		x.AudioOutputRequest = &ext.AudioOutputRequest{
			Modalities: []ext.AudioOutputRequestModalities{ext.AudioOutputRequestModalitiesText, ext.AudioOutputRequestModalitiesAudio},
		}
		if a.Voice != "" {
			x.AudioOutputRequest.Voice = ptr(a.Voice)
		}
		if a.Format != "" {
			x.AudioOutputRequest.Format = ptr(a.Format)
		}
	}
	if adjustedAnthropicBudget != nil {
		lang.ProviderOptions = setAnthropicThinkingBudgetOption(lang.ProviderOptions, *adjustedAnthropicBudget)
	}
	if x.ReasoningConfig != nil || x.CacheFacts != nil || x.SessionFacts != nil || x.GatewayFacts != nil || x.AudioOutputRequest != nil {
		lang.Ext = x
	}
	return &composite.Request{Kind: composite.KindLanguage, Model: req.Model, Language: lang}, nil
}

const anthropicMinThinkingBudget int64 = 1024

// outputLimitAndBudget maps canonical total MaxTokens to Language.MaxOutputTokens.
// On Anthropic -> Anthropic with thinking enabled, max_tokens is total output (thinking + text):
// when limit > budget, subtract budget so ApplyMaxTokens reconstructs exact limit;
// when limit <= budget, shrink thinking.budget_tokens monotonically to max(1024, limit-1)
// and pass MaxOutputTokens = 1 so ApplyMaxTokens emits max_tokens = adj + 1 (always > budget).
func outputLimitAndBudget(req *canonical.Request, targetCodec string) (int64, *int64) {
	limit := int64(req.MaxTokens)
	if req.ClientFormat != canonical.FormatAnthropic || targetCodec != codecOfFormat(canonical.FormatAnthropic) {
		return limit, nil
	}
	if r := req.Reasoning; r != nil && r.BudgetTokens != nil {
		mode := strings.TrimSpace(r.Mode)
		enabled := strings.EqualFold(mode, "enabled") || (mode == "" && (r.Enabled == nil || *r.Enabled))
		if enabled {
			if b := int64(*r.BudgetTokens); b > 0 {
				if b < limit {
					return limit - b, nil
				}
				adj := max(anthropicMinThinkingBudget, limit-1)
				return 1, &adj
			}
		}
	}
	return limit, nil
}

func setAnthropicThinkingBudgetOption(po map[string]json.RawMessage, budget int64) map[string]json.RawMessage {
	if len(po) == 0 {
		return po
	}
	raw, ok := po["anthropic"]
	if !ok || !gjson.GetBytes(raw, "thinking").IsObject() {
		return po
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return po
	}
	thinking, ok := obj["thinking"].(map[string]any)
	if !ok {
		return po
	}
	thinking["budgetTokens"] = budget
	obj["thinking"] = thinking
	encoded, err := json.Marshal(obj)
	if err != nil {
		return po
	}
	out := maps.Clone(po)
	out["anthropic"] = encoded
	return out
}

func providerToolID(t canonical.Tool, namespace string) string {
	ns := namespace
	if ns == "" {
		ns = "openai"
	}
	return ns + "." + t.Type
}

func buildBridgeNamespacePlan(req *canonical.Request) *canonical.NamespaceToolPlan {
	if req == nil {
		return nil
	}
	var extra []canonical.ToolIdentity
	hasNS := false
	for i := range req.Tools {
		if req.Tools[i].Type == "namespace" {
			hasNS = true
			break
		}
	}
	for i := range req.Messages {
		for j := range req.Messages[i].Content {
			b := &req.Messages[i].Content[j]
			if b.Type == canonical.ContentTypeToolAddition && b.ToolAddition != nil {
				for _, t := range b.ToolAddition.Tools {
					if t.Type == "namespace" {
						hasNS = true
					}
				}
			}
			if b.Type == canonical.ContentTypeToolCall && b.ToolCall != nil && b.ToolCall.Namespace != "" {
				hasNS = true
				extra = append(extra, canonical.ToolIdentity{Name: b.ToolCall.Name, Namespace: b.ToolCall.Namespace})
			}
			if b.Type == canonical.ContentTypeToolResult && b.ToolResult != nil && strings.TrimSpace(b.ToolResult.ToolCallID) != "" && b.ProviderScopedFields != nil {
				rawNS, _ := b.ProviderScopedFields[itemToolNamespaceKey].(string)
				rawName, _ := b.ProviderScopedFields[itemToolNameKey].(string)
				if rawNS != "" && rawName != "" {
					hasNS = true
					extra = append(extra, canonical.ToolIdentity{Name: rawName, Namespace: rawNS})
				}
			}
		}
	}
	if req.ToolChoice != nil && req.ToolChoice.Namespace != "" && req.ToolChoice.Name != "" {
		hasNS = true
		extra = append(extra, canonical.ToolIdentity{Name: req.ToolChoice.Name, Namespace: req.ToolChoice.Namespace})
	}
	if !hasNS {
		return nil
	}
	return canonical.PlanNamespaceTools(canonical.DeclaredTools(req), extra...)
}

func oldTools(tools []canonical.Tool, namespace, hostedCodec string, nsPlan *canonical.NamespaceToolPlan, nsPrefix string) ([]v4.LanguageModelCallOptionsTools, error) {
	var out []v4.LanguageModelCallOptionsTools
	for _, t := range tools {
		if hostedCodec != "" && canonical.HostedToolKind(t) != "" {
			tool, err := hostedProviderTool(hostedCodec, t, withCacheControl(nil, t.ProviderScopedFields))
			if err != nil {
				return nil, err
			}
			out = append(out, tool)
			continue
		}
		switch t.Type {
		case "", "function":
			name := t.Name
			if nsPrefix != "" && !nsPlan.Empty() {
				if wire, ok := nsPlan.WireName(nsPrefix, name); ok {
					name = wire
				}
			}
			ft := v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeFunction, Name: name}
			if t.Description != "" {
				ft.Description = ptr(t.Description)
			}
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			var schema v4.JSONSchema7
			if err := json.Unmarshal(mustRaw(params), &schema); err != nil {
				return nil, fmt.Errorf("tool %s parameters: %w", t.Name, err)
			}
			ft.InputSchema = &schema
			if strict, ok := t.Config["strict"].(bool); ok {
				ft.Strict = ptr(strict)
			}
			ft.ProviderOptions = withCacheControl(nil, t.ProviderScopedFields)
			ft.ProviderOptions = mergeOptions(ft.ProviderOptions, "anthropic", functionToolOptions(t.Config))
			out = append(out, ft)
		case "namespace":
			nextPrefix := t.Name
			if nsPrefix != "" && nextPrefix != "" {
				nextPrefix = nsPrefix + canonical.NamespaceToolSeparator + nextPrefix
			} else if nsPrefix != "" {
				nextPrefix = nsPrefix
			}
			for _, inner := range t.Tools {
				sub, err := oldTools([]canonical.Tool{inner}, namespace, hostedCodec, nsPlan, nextPrefix)
				if err != nil {
					return nil, err
				}
				if nsPlan.Empty() {
					for i := range sub {
						sub[i].ProviderOptions = mergeOptions(sub[i].ProviderOptions, "openai", map[string]any{"namespace": map[string]string{"name": t.Name, "description": t.Description}})
					}
				}
				out = append(out, sub...)
			}
		default:
			args := map[string]any{}
			for k, v := range t.Config {
				args[k] = v
			}
			if t.Type == "custom" && t.Description != "" {
				args["description"] = t.Description
			}
			id := providerToolID(t, namespace)
			name := t.Name
			if nsPrefix != "" && !nsPlan.Empty() && t.Type == "custom" {
				if wire, ok := nsPlan.WireName(nsPrefix, name); ok {
					name = wire
				}
			}
			if _, unnamed := unnamedHostedTools[id]; unnamed || name == "" {

				name = t.Type
			}
			out = append(out, v4.LanguageModelCallOptionsTools{
				Type: v4.LanguageModelCallOptionsToolsTypeProvider, ID: ptr(id), Name: name, Args: mustRaw(args),
				ProviderOptions: withCacheControl(nil, t.ProviderScopedFields),
			})
		}
	}
	return out, nil
}

func oldToolChoice(tc *canonical.ToolChoice) *v4.LanguageModelToolChoice {
	switch tc.Type {
	case "auto", "":
		return &v4.LanguageModelToolChoice{Type: v4.LanguageModelToolChoiceTypeAuto}
	case "none":
		return &v4.LanguageModelToolChoice{Type: v4.LanguageModelToolChoiceTypeNone}
	case "any", "required":
		return &v4.LanguageModelToolChoice{Type: v4.LanguageModelToolChoiceTypeRequired}
	}
	return &v4.LanguageModelToolChoice{Type: v4.LanguageModelToolChoiceTypeTool, ToolName: ptr(tc.Name)}
}

func allowedToolsOptions(po map[string]json.RawMessage, names []string, mode v4.LanguageModelToolChoiceType, targetCodec string) map[string]json.RawMessage {
	if len(names) == 0 || (mode != v4.LanguageModelToolChoiceTypeAuto && mode != v4.LanguageModelToolChoiceTypeRequired) {
		return po
	}
	switch targetCodec {
	case "openai_chat", "openai_responses":
		return mergeOptions(po, "openai", map[string]any{"allowedTools": map[string]any{"mode": string(mode), "toolNames": names}})
	case "google_generate_content":
		return mergeOptions(po, "google", map[string]any{"allowedFunctionNames": names})
	}
	return po
}

func imageGenerationCallItem(b canonical.ContentBlock) json.RawMessage {
	img := b.Image
	data, _ := mediaData(img.Data, img.MediaType)
	item := map[string]any{"type": "image_generation_call", "id": b.ItemID, "status": "completed", "result": data}
	set := func(key, value string) {
		if value != "" {
			item[key] = value
		}
	}
	set("revised_prompt", img.RevisedPrompt)
	set("quality", img.Quality)
	set("size", img.Size)
	set("background", img.Background)
	set("output_format", img.OutputFormat)
	set("action", img.Action)
	return mustRaw(item)
}

func providerItem(b canonical.ContentBlock) (json.RawMessage, error) {
	item := map[string]any{}
	switch b.Type {
	case canonical.ContentTypeCompaction:
		item["type"] = "compaction"
		if b.Compaction != nil && b.Compaction.EncryptedContent != "" {
			item["encrypted_content"] = b.Compaction.EncryptedContent
		}
	case canonical.ContentTypeCompactionTrigger:
		item["type"] = "compaction_trigger"
	case canonical.ContentTypeAgentMessage:
		item["type"] = "agent_message"
		if a := b.AgentMessage; a != nil {
			item["author"], item["recipient"] = a.Author, a.Recipient
			if a.AgentName != "" {
				item["agent_name"] = a.AgentName
			}
			var parts []map[string]any
			for _, p := range a.Parts {
				switch p.Type {
				case canonical.AgentMessagePartText:
					parts = append(parts, map[string]any{"type": "input_text", "text": p.Text})
				case canonical.AgentMessagePartImage:
					img := map[string]any{"type": "input_image"}
					if p.ImageURL != "" {
						img["image_url"] = p.ImageURL
					}
					if p.FileID != "" {
						img["file_id"] = p.FileID
					}
					if p.Detail != "" {
						img["detail"] = p.Detail
					}
					parts = append(parts, img)
				case canonical.AgentMessagePartEncrypted:
					parts = append(parts, map[string]any{"type": "encrypted_content", "encrypted_content": p.EncryptedContent})
				}
			}
			item["content"] = parts
		}
	case canonical.ContentTypeToolAddition:
		item["type"] = "additional_tools"
		if a := b.ToolAddition; a != nil {
			if a.Role != "" {
				item["role"] = a.Role
			}

			wire := make([]map[string]any, 0, len(a.Tools))
			for _, t := range a.Tools {
				wire = append(wire, openairesponses.EncodeToolDefinition(t))
			}
			item["tools"] = wire
		}
	case canonical.ContentTypeConfigurationUpdate:
		if b.ConfigurationUpdate != nil && len(b.ConfigurationUpdate.Raw) > 0 {
			if err := json.Unmarshal(b.ConfigurationUpdate.Raw, &item); err != nil {
				return nil, fmt.Errorf("encode configuration_update item: %w", err)
			}
		}
		item["type"] = "configuration_update"
	}
	if b.ItemID != "" {
		item["id"] = b.ItemID
	}
	for k, v := range b.ProviderScopedFields {
		key := k[strings.LastIndexByte(k, '.')+1:]
		if _, exists := item[key]; !exists {
			item[key] = v
		}
	}
	return mustRaw(item), nil
}

func toolResultOptions(b canonical.ContentBlock) map[string]json.RawMessage {
	kv := map[string]any{}
	if b.ToolResult != nil && b.ToolResult.Freeform {
		kv["custom"] = true
	}
	if b.ItemID != "" && (b.ToolResult == nil || strings.TrimSpace(b.ToolResult.ToolCallID) == "") {
		kv["itemId"] = b.ItemID
	}
	if name, ok := b.ProviderScopedFields[itemToolNameKey].(string); ok && name != "" {
		kv["name"] = name
	}
	if ns, ok := b.ProviderScopedFields[itemToolNamespaceKey].(string); ok && ns != "" {
		kv["namespace"] = ns
	}
	if ec, ok := b.ProviderScopedFields[itemEncryptedContentKey].(string); ok && ec != "" {
		kv["itemEncryptedContent"] = ec
	}
	return withCacheControl(options("openai", kv), b.ProviderScopedFields)
}
