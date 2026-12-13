// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	taskcodec "github.com/CCH-HQ/llm-routing-core/convert/mediatask"
)

func oldContentOf(c composite.Content) (canonical.ContentBlock, bool) {
	if b, ok := oldGatewayContent(c); ok {
		return b, true
	}
	md := c.ProviderMetadata
	switch c.Type {
	case v4.LanguageModelContentTypeText:
		itemID := openaiOrXAIOption(md, "itemId").String()
		if itemID == "" && c.Ext != nil && c.Ext.ItemIdentity != nil {
			itemID = c.Ext.ItemIdentity.ItemID
		}
		b := canonical.ContentBlock{Type: canonical.ContentTypeText, Text: deref(c.Text), ItemID: itemID, ProviderScopedFields: textScoped(md)}
		if c.Ext != nil && len(c.Ext.Citation) > 0 {
			b.Citations = oldCitations(c.Ext.Citation)
		} else {
			b.Citations = annotationCitations(md)
		}
		return b, true
	case v4.LanguageModelContentTypeToolCall:
		if deref(c.ProviderExecuted) {
			return canonical.ContentBlock{}, false
		}
		input := json.RawMessage(deref(c.Input))
		if !gjson.ValidBytes(input) {
			input = mustRaw(deref(c.Input))
		}
		if c.Ext != nil && customToolCall(c.Ext.ItemIdentity) {
			md = mergeOptions(md, "openai", map[string]any{"custom": true})
		}
		b := oldToolCallBlock(deref(c.ToolCallID), deref(c.ToolName), input, md)
		if b.ItemID == "" && c.Ext != nil && c.Ext.ItemIdentity != nil {
			b.ItemID = c.Ext.ItemIdentity.ItemID
		}
		return b, true
	case v4.LanguageModelContentTypeFile, v4.LanguageModelContentTypeReasoningFile:
		if c.Data == nil {
			return canonical.ContentBlock{}, false
		}
		d := v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: c.Data.Data}
		if c.Data.Type == v4.LanguageModelContentDataTypeURL {
			d = v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: c.Data.URL}
		}
		return outputFileBlock(&d, deref(c.MediaType), c.Filename), true
	case v4.LanguageModelContentTypeCustom:
		if b, ok := oldCompactionBlock(deref(c.Kind), md); ok {
			if b.ItemID == "" && c.Ext != nil && c.Ext.ItemIdentity != nil {
				b.ItemID = c.Ext.ItemIdentity.ItemID
			}
			return b, true
		}
	}
	return canonical.ContentBlock{}, false
}

func outputFileBlock(data *v4.SharedFileData, mediaType string, filename *string) canonical.ContentBlock {
	url, payload := "", ""
	switch data.Type {
	case v4.SharedFileDataTypeURL:
		url = deref(data.URL)
	case v4.SharedFileDataTypeData:
		payload = data.Data
	default:
		return blockOfFile(data, mediaType, filename)
	}
	switch {
	case canonical.IsVideoMediaType(mediaType):
		return canonical.ContentBlock{Type: canonical.ContentTypeVideo, Video: &canonical.VideoContent{URL: url, Data: payload, MediaType: mediaType}}
	case taskcodec.MeshFormat(mediaType) != "":
		return canonical.ContentBlock{Type: canonical.ContentTypeModel3D, Model3D: &canonical.Model3DContent{URL: url, Data: payload, MediaType: mediaType, Format: taskcodec.MeshFormat(mediaType)}}
	}
	return blockOfFile(data, mediaType, filename)
}

func outputFileContent(b canonical.ContentBlock) (v4.LanguageModelContent, bool) {
	var url, data, mediaType string
	switch {
	case b.Type == canonical.ContentTypeVideo && b.Video != nil:
		url, data, mediaType = b.Video.URL, b.Video.Data, b.Video.MediaType
		if mediaType == "" {
			mediaType = "video/mp4"
		}
	case b.Type == canonical.ContentTypeModel3D && b.Model3D != nil:
		url, data, mediaType = b.Model3D.URL, b.Model3D.Data, b.Model3D.MediaType
		if mediaType == "" {
			mediaType = "model/gltf-binary"
		}
	default:
		return v4.LanguageModelContent{}, false
	}
	c := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeFile, MediaType: ptr(mediaType)}
	if data != "" {
		c.Data = &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataTypeData, Data: data}
	} else {
		c.Data = &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataTypeURL, URL: ptr(url)}
	}
	return c, true
}

const customToolCallType = "custom_tool_call"

func customToolCall(id *ext.ItemIdentity) bool {
	return id != nil && deref(id.ItemType) == customToolCallType
}

func itemIdentity(b canonical.ContentBlock) *ext.ItemIdentity {
	freeform := b.Type == canonical.ContentTypeToolCall && b.ToolCall != nil && b.ToolCall.Freeform
	if b.ItemID == "" && !freeform {
		return nil
	}
	typ := ""
	switch b.Type {
	case canonical.ContentTypeText:
		typ = "message"
	case canonical.ContentTypeReasoning:
		typ = "reasoning"
	case canonical.ContentTypeToolCall:
		typ = "function_call"
		if b.ToolCall != nil && b.ToolCall.Freeform {
			typ = customToolCallType
		}
	default:
		return nil
	}
	return &ext.ItemIdentity{ItemID: b.ItemID, ItemType: ptr(typ)}
}

func withIdentity(c composite.Content, b canonical.ContentBlock) composite.Content {
	if id := itemIdentity(b); id != nil {
		if c.Ext == nil {
			c.Ext = &composite.PartExt{}
		}
		c.Ext.ItemIdentity = id
	}
	return c
}

// CompositeResponseToOld handles composite response to old.
func CompositeResponseToOld(resp *composite.Response) (*canonical.Response, error) {
	lang := resp.Language
	out := &canonical.Response{}
	if lang == nil {
		return out, nil
	}
	msg := canonical.Message{Role: canonical.RoleAssistant}
	lastText := -1
	var citedURLs map[string]bool
	var pendingSources []canonical.Citation
	for _, c := range lang.Content {
		switch c.Type {
		case v4.LanguageModelContentTypeSource:
			if c.URL != nil && *c.URL != "" {
				if lastText >= 0 {
					if citedURLs == nil {
						citedURLs = make(map[string]bool)
					}
					if !citedURLs[*c.URL] {
						citedURLs[*c.URL] = true
						msg.Content[lastText].Citations = append(msg.Content[lastText].Citations, canonical.Citation{URL: *c.URL, Title: deref(c.Title)})
					}
				} else {
					pendingSources = append(pendingSources, canonical.Citation{URL: *c.URL, Title: deref(c.Title)})
				}
			}
			continue
		case v4.LanguageModelContentTypeReasoning:
			msg.Content = appendReasoning(msg.Content, deref(c.Text), c.ProviderMetadata)
			continue
		case v4.LanguageModelContentTypeFile:
			if canonical.IsAudioMediaType(deref(c.MediaType)) {
				if err := appendResponseAudio(out, c); err != nil {
					return nil, err
				}
				continue
			}
		}
		b, ok := oldContentOf(c)
		if !ok {
			continue
		}
		msg.Content = append(msg.Content, b)
		if b.Type == canonical.ContentTypeText {
			lastText = len(msg.Content) - 1
			citedURLs = make(map[string]bool, len(b.Citations))
			for _, cit := range b.Citations {
				if cit.URL != "" {
					citedURLs[cit.URL] = true
				}
			}
			for _, ps := range pendingSources {
				if !citedURLs[ps.URL] {
					citedURLs[ps.URL] = true
					msg.Content[lastText].Citations = append(msg.Content[lastText].Citations, ps)
				}
			}
			pendingSources = nil
		}
	}
	out.Choices = []canonical.Choice{{Index: 0, Message: msg}}
	out.StopReason = oldStopReason(lang.FinishReason)
	if s := option(lang.ProviderMetadata, "anthropic", "stopSequence"); s.Type == gjson.String {
		out.StopSequence = ptr(s.Str)
	}
	if lp := option(lang.ProviderMetadata, "openai", "logprobs"); lp.Exists() && lp.Type != gjson.Null {
		out.LogprobsRawPayload = append([]byte(nil), lp.Raw...)
	}
	billing := composite.Usage{Tokens: lang.Usage}
	if lang.Ext != nil && lang.Ext.UsageExtension != nil {
		billing.Ext = *lang.Ext.UsageExtension
	}
	out.CompositeUsage = &billing
	out.Usage = OldUsage(&billing.Tokens, &billing.Ext)
	if r := lang.Response; r != nil {
		out.ID = deref(r.ID)
		out.ProviderResponseID = deref(r.ID)
		out.Model = deref(r.ModelID)
		out.FinalModel = deref(r.ModelID)
		if r.Timestamp != nil {

			out.Resource.Timestamp = r.Timestamp.UTC().Format(time.RFC3339Nano)
		}
	}
	if out.FinalModel == "" && lang.Ext != nil && lang.Ext.ResponseFacts != nil {
		out.FinalModel = deref(lang.Ext.ResponseFacts.FinalModel)
		out.Model = out.FinalModel
	}
	if lang.Ext != nil && lang.Ext.AudioOutput != nil {
		if err := applyExtAudioOutput(out, lang.Ext.AudioOutput); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func appendResponseAudio(out *canonical.Response, c composite.Content) error {
	if c.Data == nil || c.Data.Type != v4.LanguageModelContentDataTypeData {
		return fmt.Errorf("model audio output: only inline audio data is supported")
	}
	data, err := base64.StdEncoding.DecodeString(c.Data.Data)
	if err != nil {
		return fmt.Errorf("model audio output: %w", err)
	}
	mediaType := deref(c.MediaType)
	if out.AudioOutput == nil {
		out.AudioOutput = &canonical.AudioOutput{MediaType: mediaType, Data: base64.StdEncoding.EncodeToString(data)}
		return nil
	}
	if out.AudioOutput.MediaType != mediaType {
		return fmt.Errorf("model audio output: parts of different media types %q and %q", out.AudioOutput.MediaType, mediaType)
	}
	prev, err := base64.StdEncoding.DecodeString(out.AudioOutput.Data)
	if err != nil {
		return fmt.Errorf("model audio output: %w", err)
	}
	out.AudioOutput.Data = base64.StdEncoding.EncodeToString(append(prev, data...))
	return nil
}

func applyExtAudioOutput(out *canonical.Response, a *ext.AudioOutput) error {
	if a.DataRef != nil {
		return fmt.Errorf("model audio output: audio data by reference is not supported")
	}
	out.AudioOutput = &canonical.AudioOutput{
		ID: deref(a.ID), Data: a.Data, MediaType: deref(a.MediaType), Transcript: deref(a.Transcript), ExpiresAt: deref(a.ExpiresAt),
	}
	return nil
}

func compositeAudioOutput(a *canonical.AudioOutput) *ext.AudioOutput {
	x := &ext.AudioOutput{Data: a.Data}
	if a.ID != "" {
		x.ID = ptr(a.ID)
	}
	if a.MediaType != "" {
		x.MediaType = ptr(a.MediaType)
	}
	if a.Transcript != "" {
		x.Transcript = ptr(a.Transcript)
	}
	if a.ExpiresAt != 0 {
		x.ExpiresAt = ptr(a.ExpiresAt)
	}
	return x
}

// OldResponseToComposite handles old response to composite.
func OldResponseToComposite(resp *canonical.Response) *composite.Response {
	lang := &composite.LanguageResponse{}
	if len(resp.Choices) > 0 {
		for _, b := range resp.Choices[0].Message.Content {
			lang.Content = append(lang.Content, compositeContentOf(b)...)
		}
	}
	if lang.Content == nil {
		lang.Content = []composite.Content{}
	}
	lang.FinishReason = compositeFinishReason(resp.StopReason)
	if resp.StopSequence != nil {
		lang.ProviderMetadata = mergeOptions(lang.ProviderMetadata, "anthropic", map[string]any{"stopSequence": *resp.StopSequence})
	}
	if len(resp.LogprobsRawPayload) > 0 && gjson.ValidBytes(resp.LogprobsRawPayload) {
		lang.ProviderMetadata = mergeOptions(lang.ProviderMetadata, "openai", map[string]any{"logprobs": json.RawMessage(resp.LogprobsRawPayload)})
	}
	tokens, x := CompositeUsage(resp.Usage)
	lang.Usage = tokens
	if usageSet(x) {
		lang.Ext = &composite.ResponseExt{UsageExtension: &x}
	}
	if a := resp.AudioOutput; a != nil {
		if lang.Ext == nil {
			lang.Ext = &composite.ResponseExt{}
		}
		lang.Ext.AudioOutput = compositeAudioOutput(a)
	}
	id, model := resp.ID, resp.FinalModel
	if model == "" {
		model = resp.Model
	}
	ts, tsErr := time.Parse(time.RFC3339Nano, resp.Resource.Timestamp)
	if id != "" || model != "" || tsErr == nil {
		lang.Response = &v4.LanguageModelGenerateResultResponse{}
		if id != "" {
			lang.Response.ID = ptr(id)
		}
		if model != "" {
			lang.Response.ModelID = ptr(model)
		}
		if tsErr == nil {
			lang.Response.Timestamp = &ts
		}
	}
	return &composite.Response{Kind: composite.KindLanguage, Language: lang}
}

func annotationCitations(md map[string]json.RawMessage) []canonical.Citation {
	var out []canonical.Citation
	for _, a := range option(md, "openai", "annotations").Array() {
		c := canonical.Citation{Type: a.Get("type").String(), URL: a.Get("url").String(), Title: a.Get("title").String(), SourceProtocol: "openairesponses", Raw: json.RawMessage(a.Raw)}
		if s, e := a.Get("start_index"), a.Get("end_index"); s.Exists() && e.Exists() {
			c.StartIndex, c.EndIndex, c.HasRange = int(s.Int()), int(e.Int()), true
		}
		out = append(out, c)
	}
	return out
}

func splitCitations(cits []canonical.Citation) ([]json.RawMessage, []canonical.Citation) {
	var annotations []json.RawMessage
	for _, c := range cits {
		if c.SourceProtocol == "openairesponses" && len(c.Raw) > 0 {
			annotations = append(annotations, c.Raw)
		}
	}
	return annotations, cits
}

func richCitation(c canonical.Citation) bool {
	return c.HasRange || c.CitedText != "" || len(c.Raw) > 0 || c.Type != ""
}

func extCitation(c canonical.Citation) ext.Citation {
	e := ext.Citation{Native: c.Raw}
	if c.URL != "" {
		e.URL = ptr(c.URL)
	}
	if c.Title != "" {
		e.Title = ptr(c.Title)
	}
	if c.CitedText != "" {
		e.CitedText = ptr(c.CitedText)
	}
	typ := ext.CitationLocationType(c.Type)
	switch {
	case c.HasRange:
		if !typ.Valid() {
			typ = ext.CitationLocationTypeCharLocation
		}
		e.Location = &ext.CitationLocation{Type: typ, StartIndex: ptr(int64(c.StartIndex)), EndIndex: ptr(int64(c.EndIndex))}
	case typ.Valid():
		e.Location = &ext.CitationLocation{Type: typ}
	}
	return e
}

func extCitations(cits []canonical.Citation, force bool) []ext.Citation {
	rich := force
	for _, c := range cits {
		rich = rich || richCitation(c)
	}
	if !rich {
		return nil
	}
	out := make([]ext.Citation, 0, len(cits))
	for _, c := range cits {
		out = append(out, extCitation(c))
	}
	return out
}

func oldCitations(cits []ext.Citation) []canonical.Citation {
	var out []canonical.Citation
	for _, e := range cits {
		if isGatewayCitation(e) {
			out = append(out, oldGatewayCitation(e))
			continue
		}
		c := canonical.Citation{URL: deref(e.URL), Title: deref(e.Title), CitedText: deref(e.CitedText), Raw: e.Native}
		if l := e.Location; l != nil && l.Type == ext.CitationLocationTypeGroundingSupport {

			c.Type = string(ext.CitationLocationTypeGroundingSupport)
			c.SourceProtocol = "gemini"
			if l.StartIndex != nil && l.EndIndex != nil {
				c.StartIndex, c.EndIndex, c.HasRange = int(*l.StartIndex), int(*l.EndIndex), true
			}
			out = append(out, c)
			continue
		}
		if t := gjson.GetBytes(e.Native, "type"); t.Type == gjson.String {
			c.Type = t.Str
		}
		switch {
		case len(e.Native) > 0 && c.Type == "url_citation" && gjson.GetBytes(e.Native, "url_citation").IsObject():
			c.SourceProtocol = "openaicompat"
		case len(e.Native) > 0 && (c.Type == "web_search_result_location" || c.Type == "char_location" || c.Type == "page_location" || c.Type == "content_block_location" || c.Type == "search_result_location"):
			c.SourceProtocol = "anthropic"
		case len(e.Native) > 0 && (c.Type == "file_citation" || c.Type == "container_file_citation" || c.Type == "file_path" || (c.Type == "url_citation" && gjson.GetBytes(e.Native, "start_index").Exists())):
			c.SourceProtocol = "openairesponses"
		}
		if l := e.Location; l != nil {
			if c.Type == "" {
				c.Type = string(l.Type)
			}
			if l.StartIndex != nil && l.EndIndex != nil {
				c.StartIndex, c.EndIndex, c.HasRange = int(*l.StartIndex), int(*l.EndIndex), true
			}
		}
		out = append(out, c)
	}
	return out
}

func compositeContentOf(b canonical.ContentBlock) []composite.Content {
	if c, ok := gatewayContent(b); ok {
		return []composite.Content{c}
	}
	switch b.Type {
	case canonical.ContentTypeText:
		md := textOptions(b)
		annotations, rest := splitCitations(b.Citations)
		if len(annotations) > 0 {
			md = mergeOptions(md, "openai", map[string]any{"annotations": annotations})
		}
		text := composite.Content{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: ptr(b.Text), ProviderMetadata: md}}

		var cits []ext.Citation
		var others []canonical.Citation
		for _, c := range rest {
			if c.SourceProtocol == canonical.CitationSourceGateway {
				cits = append(cits, gatewayCitation(c))
				continue
			}
			others = append(others, c)
		}
		cits = append(cits, extCitations(others, len(cits) > 0)...)
		if len(cits) > 0 {
			text.Ext = &composite.PartExt{Citation: cits}
		}
		text = withIdentity(text, b)
		out := []composite.Content{text}
		for _, cit := range b.Citations {
			if cit.URL == "" {
				continue
			}
			src := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeSource, SourceType: ptr(v4.LanguageModelContentSourceTypeURL), ID: ptr(cit.URL), URL: ptr(cit.URL)}
			if cit.Title != "" {
				src.Title = ptr(cit.Title)
			}
			out = append(out, composite.Content{LanguageModelContent: src})
		}
		return out
	case canonical.ContentTypeReasoning:
		if b.Reasoning == nil {
			return nil
		}
		md := reasoningMetadata(b)
		var out []composite.Content
		for _, text := range reasoningTexts(b.Reasoning) {
			out = append(out, withIdentity(composite.Content{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: ptr(text), ProviderMetadata: md}}, b))
		}
		return out
	case canonical.ContentTypeToolCall:
		if b.ToolCall == nil {
			return nil
		}
		input := toolCallInput(b.ToolCall)
		c := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: ptr(b.ToolCall.ID), ToolName: ptr(b.ToolCall.Name), Input: ptr(string(input))}

		kv := map[string]any{}
		if b.ItemID != "" {
			kv["itemId"] = b.ItemID
		}
		if b.ToolCall.Namespace != "" {
			kv["namespace"] = b.ToolCall.Namespace
		}
		c.ProviderMetadata = options("openai", kv)
		if b.ToolCall.Signature != "" {
			c.ProviderMetadata = mergeOptions(c.ProviderMetadata, "google", map[string]any{"thoughtSignature": b.ToolCall.Signature})
		}
		return []composite.Content{withIdentity(composite.Content{LanguageModelContent: c}, b)}
	case canonical.ContentTypeVideo, canonical.ContentTypeModel3D:
		c, ok := outputFileContent(b)
		if !ok {
			return nil
		}
		return []composite.Content{{LanguageModelContent: c}}
	case canonical.ContentTypeImage:
		if b.Image == nil {
			return nil
		}
		mt, data, isURL := imageFileData(b.Image)
		c := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeFile, MediaType: ptr(mt)}
		if isURL {
			c.Data = &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataTypeURL, URL: ptr(data)}
		} else {
			c.Data = &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataTypeData, Data: data}
		}
		return []composite.Content{{LanguageModelContent: c}}
	}
	return nil
}

func imageFileData(img *canonical.ImageContent) (mediaType, data string, isURL bool) {
	if img.Data == "" {
		mt := img.MediaType
		if mt == "" {
			mt = "image/*"
		}
		return mt, img.URL, true
	}
	payload, mt := mediaData(img.Data, img.MediaType)
	if mt == "" {
		mt = canonical.ImageMediaType(img.OutputFormat, payload)
	}
	return mt, payload, false
}

func reasoningMetadata(b canonical.ContentBlock) map[string]json.RawMessage {
	var metadata map[string]json.RawMessage
	namespace := b.Reasoning.SignatureNamespace
	if namespace == "" {
		if bound, _ := b.ProviderScopedFields[canonical.ReasoningBoundProtocolField].(string); bound == "anthropic" {
			namespace = "anthropic"
		}
	}
	if namespace != "" {
		metadata = namespaceReasoningOptions(b, namespace)
	}
	openai := namespaceReasoningOptions(b, "openai")
	if len(openai) != 0 {
		if metadata == nil {
			return openai
		}
		metadata["openai"] = openai["openai"]
	}
	return metadata
}
