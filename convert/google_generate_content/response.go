// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"encoding/json"
	"maps"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

func metadata(kv map[string]any) (map[string]json.RawMessage, error) {
	if len(kv) == 0 {
		return nil, nil
	}
	return optionsWith(kv)
}

type partDecoder struct {
	lastCodeExecution string
	lastServerCall    string
}

func (d *partDecoder) decode(p gjson.Result) (c *v4.LanguageModelContent, signatureOnly string, err error) {
	sig := p.Get("thoughtSignature").String()
	sigMeta := func(extra map[string]any) (map[string]json.RawMessage, error) {
		kv := mediaFields(p)
		maps.Copy(kv, extra)
		if sig != "" {
			kv["thoughtSignature"] = sig
		}
		return metadata(kv)
	}

	textPart := p.Get("text")
	switch {
	case p.Get("executableCode.code").String() != "":
		id := structure.GenerateID()
		d.lastCodeExecution = id
		return &v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr("code_execution"),
			Input: structure.Ptr(p.Get("executableCode").Raw), ProviderExecuted: structure.Ptr(true),
		}, "", nil
	case p.Get("codeExecutionResult").Exists():
		r := p.Get("codeExecutionResult")
		result, err := structure.MarshalRaw(map[string]any{"outcome": r.Get("outcome").String(), "output": r.Get("output").String()})
		if err != nil {
			return nil, "", err
		}
		return &v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(d.lastCodeExecution), ToolName: structure.Ptr("code_execution"), Result: result,
		}, "", nil
	case textPart.Exists():
		text := textPart.String()
		if text == "" {
			return nil, sig, nil
		}
		md, err := sigMeta(nil)
		if err != nil {
			return nil, "", err
		}
		typ := v4.LanguageModelContentTypeText
		if p.Get("thought").Bool() {
			typ = v4.LanguageModelContentTypeReasoning
		}
		return &v4.LanguageModelContent{Type: typ, Text: structure.Ptr(text), ProviderMetadata: md}, "", nil
	case p.Get("functionCall.name").Exists():
		fc := p.Get("functionCall")
		id := fc.Get("id").String()
		if id == "" {
			id = structure.GenerateID()
		}

		args := string(structure.JSValue(fc.Get("args")))
		if !fc.Get("args").Exists() || fc.Get("args").Type == gjson.Null {
			args = "{}"
		}
		md, err := sigMeta(nil)
		if err != nil {
			return nil, "", err
		}
		return &v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(fc.Get("name").String()),
			Input: structure.Ptr(args), ProviderMetadata: md,
		}, "", nil
	case p.Get("inlineData").Exists():
		md, err := sigMeta(nil)
		if err != nil {
			return nil, "", err
		}
		typ := v4.LanguageModelContentTypeFile
		if p.Get("thought").Bool() {
			typ = v4.LanguageModelContentTypeReasoningFile
		}
		return &v4.LanguageModelContent{
			Type: typ, MediaType: structure.Ptr(p.Get("inlineData.mimeType").String()), Filename: displayName(p), ProviderMetadata: md,
			Data: &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataTypeData, Data: p.Get("inlineData.data").String()},
		}, "", nil
	case p.Get("fileData.fileUri").Exists():
		md, err := sigMeta(nil)
		if err != nil {
			return nil, "", err
		}
		typ := v4.LanguageModelContentTypeFile
		if p.Get("thought").Bool() {
			typ = v4.LanguageModelContentTypeReasoningFile
		}
		return &v4.LanguageModelContent{
			Type: typ, MediaType: structure.Ptr(p.Get("fileData.mimeType").String()), Filename: displayName(p), ProviderMetadata: md,
			Data: &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataTypeURL, URL: structure.Ptr(p.Get("fileData.fileUri").String())},
		}, "", nil
	case p.Get("functionResponse").IsObject():
		fr := p.Get("functionResponse")
		id := fr.Get("id").String()
		if id == "" {
			id = structure.GenerateID()
		}
		// The portable result is caller-owned JSON. Keep Google's file attachments
		// separately so changing the result does not restore a stale response.
		extra := map[string]any{"functionResponse": true}
		for _, k := range []string{"parts", "scheduling", "willContinue"} {
			if v := fr.Get(k); v.Exists() {
				extra[k] = json.RawMessage(v.Raw)
			}
		}
		md, err := sigMeta(extra)
		if err != nil {
			return nil, "", err
		}
		result := fr.Get("response").Raw
		if result == "" {
			result = "{}"
		}
		return &v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolResult, ToolCallID: &id, ToolName: optString(fr.Get("name")), Result: json.RawMessage(result), ProviderMetadata: md}, "", nil
	case p.Get("toolCall").Exists():
		tc := p.Get("toolCall")
		id := tc.Get("id").String()
		if id == "" {
			id = structure.GenerateID()
		}
		d.lastServerCall = id
		md, err := sigMeta(map[string]any{"serverToolCallId": id, "serverToolType": tc.Get("toolType").String()})
		if err != nil {
			return nil, "", err
		}
		args := string(structure.JSValue(tc.Get("args")))
		if !tc.Get("args").Exists() {
			args = "{}"
		}
		return &v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr("server:" + tc.Get("toolType").String()),
			Input: structure.Ptr(args), ProviderExecuted: structure.Ptr(true), Dynamic: structure.Ptr(true), ProviderMetadata: md,
		}, "", nil
	case p.Get("toolResponse").Exists():
		tr := p.Get("toolResponse")
		id := d.lastServerCall
		if id == "" {
			id = tr.Get("id").String()
		}
		if id == "" {
			id = structure.GenerateID()
		}
		d.lastServerCall = ""
		md, err := sigMeta(map[string]any{"serverToolCallId": id, "serverToolType": tr.Get("toolType").String()})
		if err != nil {
			return nil, "", err
		}
		resp := tr.Get("response").Raw
		if resp == "" {
			resp = "{}"
		}
		return &v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr("server:" + tr.Get("toolType").String()),
			Result: json.RawMessage(resp), ProviderMetadata: md,
		}, "", nil
	}
	return nil, "", nil
}

func sources(gm gjson.Result) []v4.LanguageModelContent {
	var out []v4.LanguageModelContent
	for _, chunk := range gm.Get("groundingChunks").Array() {
		src := chunk.Get("web")
		if !src.Exists() {
			src = chunk.Get("retrievedContext")
		}
		if !src.Get("uri").Exists() {
			continue
		}
		out = append(out, v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL),
			ID: structure.Ptr(structure.GenerateID()), URL: structure.Ptr(src.Get("uri").String()), Title: optString(src.Get("title")),
		})
	}
	return out
}

func optString(v gjson.Result) *string {
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	return structure.Ptr(v.String())
}

func groundingSupportCitations(gm gjson.Result) map[int][]ext.Citation {
	chunks := gm.Get("groundingChunks").Array()
	supports := gm.Get("groundingSupports").Array()
	if len(chunks) == 0 || len(supports) == 0 {
		return nil
	}
	byPart := map[int][]ext.Citation{}
	for _, sup := range supports {
		seg := sup.Get("segment")
		partIdx := int(seg.Get("partIndex").Int())
		start := seg.Get("startIndex").Int()
		end := seg.Get("endIndex").Int()
		cited := optString(seg.Get("text"))
		for _, idxVal := range sup.Get("groundingChunkIndices").Array() {
			ci := int(idxVal.Int())
			if ci < 0 || ci >= len(chunks) {
				continue
			}
			src := chunks[ci].Get("web")
			if !src.Exists() {
				src = chunks[ci].Get("retrievedContext")
			}
			uri := src.Get("uri").String()
			if uri == "" {
				continue
			}
			byPart[partIdx] = append(byPart[partIdx], ext.Citation{
				Native:    json.RawMessage(sup.Raw),
				URL:       structure.Ptr(uri),
				Title:     optString(src.Get("title")),
				CitedText: cited,
				Location: &ext.CitationLocation{
					Type:       ext.CitationLocationTypeGroundingSupport,
					StartIndex: structure.Ptr(start),
					EndIndex:   structure.Ptr(end),
				},
			})
		}
	}
	return byPart
}

// DecodeCandidates decodes candidates from wire format.
func DecodeCandidates(x *structure.Exchange) error {
	cand := x.Wire.Get("candidates.0")
	if !cand.Exists() || cand.Type == gjson.Null {
		return x.Canonical.SetContent(structure.V4Content(nil))
	}
	d := &partDecoder{}
	content := []v4.LanguageModelContent{}
	partToContent := map[int]int{}
	firstText := -1
	var images int64
	for pi, p := range cand.Get("content.parts").Array() {
		c, sigOnly, err := d.decode(p)
		if err != nil {
			return err
		}
		if sigOnly != "" && len(content) > 0 {
			previous := &content[len(content)-1]
			fields := map[string]json.RawMessage{}
			if raw := previous.ProviderMetadata[namespace]; len(raw) > 0 {
				if err := json.Unmarshal(raw, &fields); err != nil {
					return err
				}
			}
			fields["thoughtSignature"], _ = json.Marshal(sigOnly)
			md, err := json.Marshal(fields)
			if err != nil {
				return err
			}
			if previous.ProviderMetadata == nil {
				previous.ProviderMetadata = map[string]json.RawMessage{}
			}
			previous.ProviderMetadata[namespace] = md
		}
		if c == nil {
			continue
		}
		if c.Type == v4.LanguageModelContentTypeFile {
			baseMT, _, _ := strings.Cut(structure.Deref(c.MediaType), ";")
			mt := strings.ToLower(strings.TrimSpace(baseMT))
			if structure.TopLevelMediaType(mt) == "image" && mt != "image/svg+xml" {
				images++
			}
		}
		idx := len(content)
		content = append(content, *c)
		if c.Type == v4.LanguageModelContentTypeText {
			partToContent[pi] = idx
			if firstText < 0 {
				firstText = idx
			}
		}
	}
	gm := cand.Get("groundingMetadata")
	content = append(content, sources(gm)...)
	out := structure.V4Content(content)
	for partIdx, cits := range groundingSupportCitations(gm) {
		target, ok := partToContent[partIdx]
		if !ok {
			target = firstText
		}
		if target >= 0 && target < len(out) {
			if out[target].Ext == nil {
				out[target].Ext = &composite.PartExt{}
			}
			out[target].Ext.Citation = append(out[target].Ext.Citation, cits...)
		}
	}
	if err := x.Canonical.SetContent(out); err != nil {
		return err
	}
	if images > 0 {
		return x.Canonical.Set("ext.UsageExtension.imageOutputCount", images)
	}
	return nil
}

func encodePart(c v4.LanguageModelContent, endpoint string) (any, error) {
	md := gjson.ParseBytes(c.ProviderMetadata[namespace])
	out := map[string]any{}
	if s := signature(c.ProviderMetadata); s != "" {
		out["thoughtSignature"] = s
	}
	switch c.Type {
	case v4.LanguageModelContentTypeText:
		out["text"] = structure.Deref(c.Text)
	case v4.LanguageModelContentTypeReasoning:
		out["text"] = structure.Deref(c.Text)
		out["thought"] = true
	case v4.LanguageModelContentTypeToolCall:
		args := json.RawMessage(structure.Deref(c.Input))
		if !gjson.ValidBytes(args) {
			args = json.RawMessage("{}")
		}
		if structure.Deref(c.ProviderExecuted) {
			if structure.Deref(c.ToolName) == "code_execution" {
				out["executableCode"] = args
				return out, nil
			}
			if t := md.Get("serverToolType").String(); t != "" {
				if IsVertexEndpoint(endpoint) && t == "MEDIA_PROCESSING" {
					return nil, nil
				}
				out["toolCall"] = map[string]any{"toolType": t, "args": args, "id": structure.Deref(c.ToolCallID)}
				return out, nil
			}
			return nil, nil
		}
		fc := map[string]any{"name": structure.Deref(c.ToolName), "args": args}
		if c.ToolCallID != nil {
			fc["id"] = *c.ToolCallID
		}
		out["functionCall"] = fc
	case v4.LanguageModelContentTypeToolResult:
		if md.Get("functionResponse").Bool() {
			fr := map[string]any{"id": c.ToolCallID, "name": c.ToolName, "response": c.Result}
			if attachments := md.Get("parts"); attachments.IsArray() {
				var files []part
				if err := json.Unmarshal([]byte(attachments.Raw), &files); err != nil {
					return nil, err
				}
				for i := range files {
					files[i].projectMedia(endpoint, true)
				}
				fr["parts"] = files
			}
			for _, k := range []string{"scheduling", "willContinue"} {
				if v := md.Get(k); v.Exists() && !(IsVertexEndpoint(endpoint) && k == "willContinue") {
					fr[k] = json.RawMessage(v.Raw)
				}
			}
			out["functionResponse"] = fr
			return out, nil
		}
		if structure.Deref(c.ToolName) == "code_execution" {
			out["codeExecutionResult"] = c.Result
			return out, nil
		}
		t := md.Get("serverToolType").String()
		if t == "" || IsVertexEndpoint(endpoint) && t == "MEDIA_PROCESSING" {
			return nil, nil
		}
		out["toolResponse"] = map[string]any{"toolType": t, "response": c.Result, "id": structure.Deref(c.ToolCallID)}
	case v4.LanguageModelContentTypeFile, v4.LanguageModelContentTypeReasoningFile:
		if c.Data == nil {
			return nil, nil
		}
		file := part{ThoughtSignature: signature(c.ProviderMetadata)}
		if c.Data.Type == v4.LanguageModelContentDataTypeURL {
			file.FileData = &fileData{MimeType: structure.Deref(c.MediaType), FileURI: structure.Deref(c.Data.URL)}
		} else {
			file.InlineData = &blob{MimeType: structure.Deref(c.MediaType), Data: c.Data.Data}
		}
		if c.Type == v4.LanguageModelContentTypeReasoningFile {
			file.Thought = structure.Ptr(true)
		}
		file.setMediaOptions(c.ProviderMetadata, c.Filename, endpoint, false)
		return file, nil
	default:
		return nil, nil
	}
	return out, nil
}

// EncodeCandidates encodes candidates into wire format.
func EncodeCandidates(x *structure.Exchange) error {
	content, _, err := x.Canonical.Content()
	if err != nil {
		return err
	}
	parts := []any{}
	var g grounding
	var text string
	var citedURLs map[string]bool
	hadDocCit := false
	for _, c := range content {
		if c.Type != v4.LanguageModelContentTypeSource {
			citedURLs = nil
			hadDocCit = false
		}
		if call := structure.GatewayCall(c.Ext); call != nil && c.Type == v4.LanguageModelContentTypeToolCall {
			g.addCall(call)
			continue
		}
		if result := structure.GatewayResult(c.Ext); result != nil && c.Type == v4.LanguageModelContentTypeToolResult {
			g.addResult(result)
			continue
		}
		if c.Type == v4.LanguageModelContentTypeText {
			t := structure.Deref(c.Text)
			offset := len(text)
			text += t
			var extCits []ext.Citation
			if c.Ext != nil {
				extCits = c.Ext.Citation
			}
			cits := structure.EffectiveCitations(extCits, c.ProviderMetadata)
			if len(cits) > 0 {
				citedURLs = make(map[string]bool, len(cits))
				for _, cit := range cits {
					if structure.Deref(cit.URL) == "" {
						hadDocCit = true
						x.AuditLossy("candidates[].groundingMetadata", "gemini groundingMetadata requires a source URI")
						continue
					}
					citedURLs[*cit.URL] = true
					sb, eb := structure.CitationByteSpan(cit, t)
					g.addSupport(cit, text, offset+sb, offset+eb)
				}
			}
		}
		if c.Type == v4.LanguageModelContentTypeSource {
			if c.URL == nil || *c.URL == "" {
				if !hadDocCit {
					x.AuditLossy("candidates[].groundingMetadata", "gemini groundingMetadata requires a source URI")
				}
				continue
			}
			if !citedURLs[*c.URL] {
				if citedURLs == nil {
					citedURLs = map[string]bool{}
				}
				citedURLs[*c.URL] = true
				g.addSource(*c.URL, structure.Deref(c.Title))
			}
			continue
		}
		p, err := encodePart(c.LanguageModelContent, x.Call.Endpoint)
		if err != nil {
			return err
		}
		if p != nil {
			parts = append(parts, p)
		}
	}
	if a := x.Canonical.Get("ext.AudioOutput"); a.IsObject() {

		if data := a.Get("data").String(); data != "" {
			parts = append(parts, map[string]any{"inlineData": map[string]string{"mimeType": a.Get("mediaType").String(), "data": data}})
		}
		if t := a.Get("transcript").String(); t != "" && text == "" {
			parts = append(parts, map[string]any{"text": t})
		}
	}
	if err := x.Wire.SetContent("candidates.0.content", map[string]any{"role": "model", "parts": parts}, x.Canonical.PromptBytes()); err != nil {
		return err
	}
	if md := g.metadata(); md != nil {
		if err := x.Wire.Set("candidates.0.groundingMetadata", md); err != nil {
			return err
		}
	}
	if err := x.Wire.Set("candidates.0.index", 0); err != nil {
		return err
	}
	return writeTotalTokens(x.Wire, x.Canonical.Get("usage"))
}

func writeTotalTokens(w *structure.Wire, usage gjson.Result) error {
	in, out := usage.Get("inputTokens.total"), usage.Get("outputTokens.total")
	if !in.Exists() && !out.Exists() {
		return nil
	}
	return w.Set("usageMetadata.totalTokenCount", in.Int()+out.Int())
}

var providerMetadataKeys = [][2]string{
	{"promptFeedback", "promptFeedback"},
	{"groundingMetadata", "candidates.0.groundingMetadata"},
	{"urlContextMetadata", "candidates.0.urlContextMetadata"},
	{"safetyRatings", "candidates.0.safetyRatings"},
	{"usageMetadata", "usageMetadata"},
	{"finishMessage", "candidates.0.finishMessage"},
	{"serviceTier", "usageMetadata.serviceTier"},
}

func providerMetadataOf(doc gjson.Result) map[string]json.RawMessage {
	md := map[string]json.RawMessage{}
	for _, kv := range providerMetadataKeys {
		v := doc.Get(kv[1])
		if v.Exists() && v.Type != gjson.Null {
			md[kv[0]] = json.RawMessage(v.Raw)
		} else {
			md[kv[0]] = json.RawMessage("null")
		}
	}

	if tt := doc.Get("usageMetadata.trafficType"); tt.Exists() && tt.Type != gjson.Null {
		md["trafficType"] = json.RawMessage(tt.Raw)
		if string(md["serviceTier"]) == "null" {
			if mapped := trafficTypeToServiceTier(tt.String()); mapped != "" {
				b, _ := json.Marshal(mapped)
				md["serviceTier"] = b
			}
		}
	}
	if ct := doc.Get("createTime"); ct.Exists() && ct.Type != gjson.Null {
		md["createTime"] = json.RawMessage(ct.Raw)
	}
	if attrs := doc.Get("candidates.0.groundingAttributions"); attrs.IsArray() {
		md["groundingAttributions"] = json.RawMessage(attrs.Raw)
	}
	if cm := doc.Get("candidates.0.citationMetadata"); cm.IsObject() {
		if norm, ok := normalizeCitationMetadata(cm, false); ok {
			md["citationMetadata"] = norm
		}
	}
	return md
}

func normalizeCitationMetadata(cm gjson.Result, vertex bool) (json.RawMessage, bool) {
	items := cm.Get("citationSources")
	if !items.IsArray() {
		items = cm.Get("citations")
	}
	if !items.IsArray() {
		return nil, false
	}
	key := "citationSources"
	if vertex {
		key = "citations"
	}
	b, err := json.Marshal(map[string]json.RawMessage{key: json.RawMessage(items.Raw)})
	if err != nil {
		return nil, false
	}
	return b, true
}

// DecodeProviderMetadata decodes provider metadata from wire format.
func DecodeProviderMetadata(x *structure.Exchange) error {
	return x.Canonical.Set("providerMetadata."+namespace, providerMetadataOf(gjson.Parse(jsonview.Of(x.Wire.Body))))
}

func writeProviderMetadata(w *structure.Wire, md gjson.Result, endpoint string) error {
	if attrs := md.Get("groundingAttributions"); attrs.IsArray() && !IsVertexEndpoint(endpoint) {
		if err := w.SetRaw("candidates.0.groundingAttributions", []byte(attrs.Raw)); err != nil {
			return err
		}
	}
	for _, kv := range providerMetadataKeys {
		if kv[0] == "usageMetadata" || kv[0] == "serviceTier" {
			continue
		}
		v := md.Get(kv[0])
		if !v.Exists() || v.Type == gjson.Null {
			continue
		}
		if err := w.SetRaw(kv[1], []byte(v.Raw)); err != nil {
			return err
		}
	}
	if cm := md.Get("citationMetadata"); cm.IsObject() {
		if norm, ok := normalizeCitationMetadata(cm, IsVertexEndpoint(endpoint)); ok {
			if err := w.SetRaw("candidates.0.citationMetadata", norm); err != nil {
				return err
			}
		}
	}
	return nil
}

// EncodeProviderMetadata encodes provider metadata into wire format.
func EncodeProviderMetadata(x *structure.Exchange) error {
	if IsVertexEndpoint(x.Call.Endpoint) && x.Canonical.Get("finishReason.raw").String() == "MODEL_ARMOR" {
		if err := x.Wire.Set("candidates.0.finishReason", "MODEL_ARMOR"); err != nil {
			return err
		}
	}
	return writeProviderMetadata(x.Wire, x.Canonical.Get("providerMetadata."+namespace), x.Call.Endpoint)
}
