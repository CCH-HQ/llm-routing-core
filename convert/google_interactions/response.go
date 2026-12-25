// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

func metadata(kv map[string]any) (map[string]json.RawMessage, error) {
	return googleOptions(kv)
}

func partMetadata(signature, interactionID string, extra map[string]any) (map[string]json.RawMessage, error) {
	kv := map[string]any{}
	for k, v := range extra {
		kv[k] = v
	}
	if signature != "" {
		kv["signature"] = signature
	}
	if interactionID != "" {
		kv["interactionId"] = interactionID
	}
	return metadata(kv)
}

func interactionIDOf(v gjson.Result) string {
	return v.Get("id").String()
}

func mediaContent(b gjson.Result, fallbackMIME string, md map[string]json.RawMessage) (v4.LanguageModelContent, bool) {
	mt := b.Get("mime_type").String()
	if mt == "" {
		mt = fallbackMIME
	}
	c := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeFile, MediaType: structure.Ptr(mt), ProviderMetadata: md}
	switch {
	case b.Get("data").String() != "":
		c.Data = &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataTypeData, Data: b.Get("data").String()}
	case b.Get("uri").String() != "":
		c.Data = &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataTypeURL, URL: structure.Ptr(b.Get("uri").String())}
	default:
		return c, false
	}
	return c, true
}

var defaultMIME = map[string]string{"image": "image/png", "video": "video/mp4", "audio": "audio/wav", "document": "application/pdf"}

func annotationSource(a gjson.Result) (v4.LanguageModelContent, bool) {
	urlSource := func(url, title string) (v4.LanguageModelContent, bool) {
		c := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL), ID: structure.Ptr(structure.GenerateID()), URL: structure.Ptr(url)}
		if title != "" {
			c.Title = structure.Ptr(title)
		}
		return c, true
	}
	switch a.Get("type").String() {
	case "url_citation":
		if u := a.Get("url").String(); u != "" {
			return urlSource(u, a.Get("title").String())
		}
	case "place_citation":
		if u := a.Get("url").String(); u != "" {
			return urlSource(u, a.Get("name").String())
		}
	case "file_citation":
		uri := firstNonEmpty(a.Get("url").String(), a.Get("document_uri").String(), a.Get("file_name").String())
		if uri == "" {
			return v4.LanguageModelContent{}, false
		}
		if strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") {
			return urlSource(uri, a.Get("file_name").String())
		}
		return documentSource(uri, a.Get("file_name").String(), "")
	}
	return v4.LanguageModelContent{}, false
}

func documentSource(uri, fileName, title string) (v4.LanguageModelContent, bool) {
	filename := fileName
	if filename == "" {
		filename = uri[strings.LastIndex(uri, "/")+1:]
	}
	if title == "" {
		title = firstNonEmpty(fileName, filename, uri)
	}
	c := v4.LanguageModelContent{
		Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeDocument), ID: structure.Ptr(structure.GenerateID()),
		MediaType: structure.Ptr(docMediaType(uri)), Title: structure.Ptr(title),
	}
	if filename != "" {
		c.Filename = structure.Ptr(filename)
	}
	return c, true
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func docMediaType(uri string) string {
	lower := strings.ToLower(uri)
	for _, kv := range [][2]string{
		{".pdf", "application/pdf"}, {".txt", "text/plain"}, {".md", "text/markdown"}, {".markdown", "text/markdown"},
		{".doc", "application/msword"}, {".docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
	} {
		if strings.HasSuffix(lower, kv[0]) {
			return kv[1]
		}
	}
	return "application/octet-stream"
}

func sourceKey(c v4.LanguageModelContent) string {
	if c.SourceType != nil && *c.SourceType == v4.LanguageModelContentSourceTypeURL {
		return "url:" + structure.Deref(c.URL)
	}
	return "doc:" + firstNonEmpty(structure.Deref(c.Filename), structure.Deref(c.Title))
}

func annotationSources(annotations gjson.Result) []v4.LanguageModelContent {
	var out []v4.LanguageModelContent
	seen := map[string]bool{}
	for _, a := range annotations.Array() {
		c, ok := annotationSource(a)
		if !ok || seen[sourceKey(c)] {
			continue
		}
		seen[sourceKey(c)] = true
		out = append(out, c)
	}
	return out
}

func interactionsAnnotationCitation(a gjson.Result) (ext.Citation, bool) {
	var url, title string
	switch a.Get("type").String() {
	case "url_citation":
		url, title = a.Get("url").String(), a.Get("title").String()
	case "place_citation":
		url, title = a.Get("url").String(), a.Get("name").String()
	case "file_citation":
		uri := firstNonEmpty(a.Get("url").String(), a.Get("document_uri").String(), a.Get("file_name").String())
		if uri == "" {
			return ext.Citation{}, false
		}
		if strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") {
			url, title = uri, a.Get("file_name").String()
		} else {
			title = firstNonEmpty(a.Get("file_name").String(), uri)
		}
	default:
		return ext.Citation{}, false
	}
	if url == "" && title == "" {
		return ext.Citation{}, false
	}
	c := ext.Citation{Native: json.RawMessage(a.Raw)}
	if url != "" {
		c.URL = structure.Ptr(url)
	}
	if title != "" {
		c.Title = structure.Ptr(title)
	}
	if s, e := a.Get("start_index"), a.Get("end_index"); s.Type == gjson.Number && e.Type == gjson.Number {
		c.Location = &ext.CitationLocation{Type: ext.CitationLocationTypeGroundingSupport, StartIndex: structure.Ptr(s.Int()), EndIndex: structure.Ptr(e.Int())}
	} else {
		c.Location = &ext.CitationLocation{Type: ext.CitationLocationTypeURLCitation}
	}
	return c, true
}

func interactionsAnnotations(annotations gjson.Result) []ext.Citation {
	var out []ext.Citation
	for _, a := range annotations.Array() {
		if c, ok := interactionsAnnotationCitation(a); ok {
			out = append(out, c)
		}
	}
	return out
}

func builtinResultSources(stepType string, result gjson.Result) []v4.LanguageModelContent {
	var out []v4.LanguageModelContent
	url := func(u, title string) {
		c := v4.LanguageModelContent{Type: v4.LanguageModelContentTypeSource, SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL), ID: structure.Ptr(structure.GenerateID()), URL: structure.Ptr(u)}
		if title != "" {
			c.Title = structure.Ptr(title)
		}
		out = append(out, c)
	}
	switch stepType {
	case "url_context_result":
		for _, e := range result.Array() {
			if u := e.Get("url").String(); u != "" && (!e.Get("status").Exists() || e.Get("status").String() == "success") {
				url(u, "")
			}
		}
	case "google_search_result":
		for _, e := range result.Array() {
			if u := e.Get("url").String(); u != "" {
				url(u, e.Get("title").String())
			}
		}
	case "google_maps_result":
		for _, e := range result.Array() {
			for _, place := range e.Get("places").Array() {
				if u := place.Get("url").String(); u != "" {
					url(u, place.Get("name").String())
				}
			}
		}
	case "file_search_result":
		for _, e := range result.Array() {
			if !e.IsObject() {
				continue
			}
			uri := firstNonEmpty(e.Get("url").String(), e.Get("document_uri").String(), e.Get("file_name").String())
			if uri == "" {
				continue
			}
			if strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") {
				url(uri, e.Get("title").String())
				continue
			}
			if c, ok := documentSource(uri, e.Get("file_name").String(), e.Get("title").String()); ok {
				out = append(out, c)
			}
		}
	}
	return out
}

func decodeSteps(steps gjson.Result, interactionID string) ([]composite.Content, bool, error) {
	content := []composite.Content{}
	add := func(c v4.LanguageModelContent, pe *composite.PartExt) {
		content = append(content, composite.Content{LanguageModelContent: c, Ext: pe})
	}
	addV4 := func(cs ...v4.LanguageModelContent) {
		for _, c := range cs {
			content = append(content, composite.Content{LanguageModelContent: c})
		}
	}
	hasFunction := false
	for _, s := range steps.Array() {
		t := s.Get("type").String()
		sig := s.Get("signature").String()
		switch {
		case t == stepModelOutput:
			md, err := partMetadata("", interactionID, nil)
			if err != nil {
				return nil, false, err
			}
			for _, b := range s.Get("content").Array() {
				switch bt := b.Get("type").String(); bt {
				case "text":
					var pe *composite.PartExt
					if cits := interactionsAnnotations(b.Get("annotations")); len(cits) > 0 {
						pe = &composite.PartExt{Citation: cits}
					}
					add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr(b.Get("text").String()), ProviderMetadata: md}, pe)
					addV4(annotationSources(b.Get("annotations"))...)
				case "image", "video", "audio", "document":
					mediaMD, err := partMetadata("", interactionID, mediaOptions(b))
					if err != nil {
						return nil, false, err
					}
					if c, ok := mediaContent(b, defaultMIME[bt], mediaMD); ok {
						add(c, nil)
					}
				}
			}
		case t == stepThought:
			var texts []string
			for _, item := range s.Get("summary").Array() {
				if item.Get("type").String() == "text" && item.Get("text").Type == gjson.String {
					texts = append(texts, item.Get("text").Str)
				}
			}
			md, err := partMetadata(sig, interactionID, nil)
			if err != nil {
				return nil, false, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(strings.Join(texts, "\n")), ProviderMetadata: md}, nil)
		case t == stepProcessingCall || t == stepProcessingResult:
			extra := map[string]any{}
			if t == stepProcessingCall {
				extra["processingId"] = firstNonEmpty(s.Get("id").String(), structure.GenerateID())
			} else {
				extra["processingCallId"] = firstNonEmpty(s.Get("call_id").String(), structure.GenerateID())
			}
			md, err := partMetadata(sig, interactionID, extra)
			if err != nil {
				return nil, false, err
			}
			add(v4.LanguageModelContent{Type: v4.LanguageModelContentTypeCustom, Kind: structure.Ptr("google." + t), ProviderMetadata: md}, nil)
		case t == stepFunctionCall:
			hasFunction = true
			md, err := partMetadata(sig, interactionID, nil)
			if err != nil {
				return nil, false, err
			}
			args := "{}"
			if a := s.Get("arguments"); a.Exists() && a.Type != gjson.Null {
				args = string(structure.JSValue(a))
			}
			add(v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(s.Get("id").String()), ToolName: structure.Ptr(s.Get("name").String()),
				Input: structure.Ptr(args), ProviderMetadata: md,
			}, nil)
		case builtinCallSteps[t]:
			args := "{}"
			if a := s.Get("arguments"); a.Exists() && a.Type != gjson.Null {
				args = string(structure.JSValue(a))
			}
			md, err := metadata(map[string]any{"builtinStep": json.RawMessage(s.Raw)})
			if err != nil {
				return nil, false, err
			}
			add(v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(firstNonEmpty(s.Get("id").String(), structure.GenerateID())),
				ToolName: structure.Ptr(builtinToolName(t, s)), Input: structure.Ptr(args), ProviderExecuted: structure.Ptr(true), ProviderMetadata: md,
			}, nil)
		case builtinResultSteps[t] || t == blockFunctionResult:
			result := s.Get("result").Raw
			if result == "" {
				result = "null"
			}
			md, err := metadata(map[string]any{"builtinStep": json.RawMessage(s.Raw)})
			if err != nil {
				return nil, false, err
			}
			content := v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeToolResult, ToolCallID: structure.Ptr(firstNonEmpty(s.Get("call_id").String(), structure.GenerateID())),
				ToolName: structure.Ptr(builtinToolName(t, s)), Result: json.RawMessage(result), ProviderMetadata: md,
			}
			if isError := s.Get("is_error"); isError.Exists() {
				content.IsError = structure.Ptr(isError.Bool())
			}
			add(content, nil)
			addV4(builtinResultSources(t, s.Get("result"))...)
		}
	}
	return content, hasFunction, nil
}

func isBillableRasterImageMIME(mt string) bool {
	baseMT, _, _ := strings.Cut(mt, ";")
	trimmed := strings.ToLower(strings.TrimSpace(baseMT))
	return structure.TopLevelMediaType(trimmed) == "image" && trimmed != "image/svg+xml"
}

// DecodeSteps decodes steps from wire format.
func DecodeSteps(x *structure.Exchange) error {
	content, _, err := decodeSteps(x.Wire.Get("steps"), interactionIDOf(gjson.Parse(jsonview.Of(x.Wire.Body))))
	if err != nil {
		return err
	}
	var images int64
	for _, c := range content {
		if c.Type == v4.LanguageModelContentTypeFile && isBillableRasterImageMIME(structure.Deref(c.MediaType)) {
			images++
		}
	}
	if err := x.Canonical.SetContent(content); err != nil {
		return err
	}
	if images > 0 {
		return x.Canonical.Set("ext.UsageExtension.imageOutputCount", images)
	}
	return nil
}

type stepsEncoder struct {
	x     *structure.Exchange
	steps []any

	output    []any
	lastText  int
	citedURLs map[string]bool
	hadDocCit bool

	outputSig string
}

func (e *stepsEncoder) flush() {
	if len(e.output) > 0 {
		if e.outputSig != "" {
			e.sign(e.outputSig)
			e.outputSig = ""
		}
		e.steps = append(e.steps, step{Type: stepModelOutput, Content: e.output})
		e.output, e.lastText = nil, -1
	}
}

func (e *stepsEncoder) sign(sig string) {
	if n := len(e.steps); n > 0 {
		if last, ok := e.steps[n-1].(step); ok && last.Type == stepThought && (last.Signature == "" || last.Signature == sig) {
			last.Signature = sig
			e.steps[n-1] = last
			return
		}
	}
	e.steps = append(e.steps, step{Type: stepThought, Signature: sig})
}

func (e *stepsEncoder) annotate(ann map[string]any) {
	if e.lastText < 0 {
		return
	}
	t := e.output[e.lastText].(textBlock)
	t.Annotations = append(t.Annotations, ann)
	e.output[e.lastText] = t
}

func (e *stepsEncoder) add(c composite.Content) error {
	md := gjson.ParseBytes(c.ProviderMetadata[namespace])
	sig := partSignature(c.ProviderMetadata)
	if c.Type != v4.LanguageModelContentTypeSource {
		e.citedURLs = nil
		e.hadDocCit = false
	}
	switch c.Type {
	case v4.LanguageModelContentTypeText:
		t := newText(structure.Deref(c.Text))
		e.output = append(e.output, t)
		e.lastText = len(e.output) - 1
		if e.outputSig == "" {
			e.outputSig = sig
		}
		var extCits []ext.Citation
		if c.Ext != nil {
			extCits = c.Ext.Citation
		}
		cits := structure.EffectiveCitations(extCits, c.ProviderMetadata)
		if len(cits) > 0 {
			e.citedURLs = make(map[string]bool, len(cits))
			for _, cit := range cits {
				if structure.Deref(cit.URL) == "" {
					e.hadDocCit = true
					if e.x != nil {
						e.x.AuditLossy("steps[].content[].annotations", "google interactions url_citation requires a URL")
					}
					continue
				}
				sb, eb := structure.CitationByteSpan(cit, t.Text)
				e.annotate(urlCitation(structure.Deref(cit.URL), structure.Deref(cit.Title), sb, eb))
				e.citedURLs[*cit.URL] = true
			}
		}
	case v4.LanguageModelContentTypeSource:
		if c.URL == nil || *c.URL == "" {
			if !e.hadDocCit && e.x != nil {
				e.x.AuditLossy("steps[].content[].annotations", "google interactions url_citation requires a URL")
			}
			return nil
		}
		if e.citedURLs[*c.URL] || e.lastText < 0 {
			return nil
		}
		if e.citedURLs == nil {
			e.citedURLs = map[string]bool{}
		}
		e.citedURLs[*c.URL] = true
		pos := len(e.output[e.lastText].(textBlock).Text)
		e.annotate(urlCitation(*c.URL, structure.Deref(c.Title), pos, pos))
	case v4.LanguageModelContentTypeFile, v4.LanguageModelContentTypeReasoningFile:
		if c.Data == nil {
			return nil
		}
		mt := structure.Deref(c.MediaType)
		kind := structure.TopLevelMediaType(mt)
		switch kind {
		case "image", "video", "audio":
		default:
			kind = "document"
		}
		b := mediaBlock{Type: kind, MimeType: mt}
		b.Resolution = interactionsResolution(md.Get("mediaResolution"))
		if p := md.Get("processing"); p.Exists() {
			b.Processing = json.RawMessage(p.Raw)
		} else {
			b.Processing = processingFromGenerateContent(kind, md)
		}
		if c.Data.Type == v4.LanguageModelContentDataTypeURL {
			b.URI = structure.Deref(c.Data.URL)
		} else {
			b.Data = c.Data.Data
		}
		e.output = append(e.output, b)
		if e.outputSig == "" {
			e.outputSig = sig
		}
	case v4.LanguageModelContentTypeReasoning:
		e.flush()
		s := step{Type: stepThought, Signature: sig}
		if text := structure.Deref(c.Text); text != "" {
			s.Summary = []any{newText(text)}
		}
		e.steps = append(e.steps, s)
	case v4.LanguageModelContentTypeCustom:
		e.flush()
		switch structure.Deref(c.Kind) {
		case "google.processing_call":
			e.steps = append(e.steps, step{Type: stepProcessingCall, ID: md.Get("processingId").String(), Signature: sig})
		case "google.processing_result":
			e.steps = append(e.steps, step{Type: stepProcessingResult, CallID: md.Get("processingCallId").String(), Signature: sig})
		}
	case v4.LanguageModelContentTypeToolCall:
		e.flush()
		if call := structure.GatewayCall(c.Ext); call != nil {
			e.steps = append(e.steps, searchCallStep(call))
			return nil
		}
		if native := md.Get("builtinStep"); native.IsObject() {
			e.steps = append(e.steps, step{Type: "raw", Arguments: json.RawMessage(native.Raw)})
			return nil
		}
		if structure.Deref(c.ProviderExecuted) {
			return nil
		}
		if sig != "" {
			e.sign(sig)
		}
		e.steps = append(e.steps, step{Type: stepFunctionCall, ID: structure.Deref(c.ToolCallID), Name: structure.Deref(c.ToolName), Arguments: toolArgs(inputRaw(c.Input))})
	case v4.LanguageModelContentTypeToolResult:
		e.flush()
		if result := structure.GatewayResult(c.Ext); result != nil {
			e.steps = append(e.steps, searchResultStep(result))
			return nil
		}
		if native := md.Get("builtinStep"); native.IsObject() {
			e.steps = append(e.steps, step{Type: "raw", Arguments: json.RawMessage(native.Raw)})
		}
	}
	return nil
}

func inputRaw(input *string) json.RawMessage {
	s := structure.Deref(input)
	if gjson.Valid(s) {
		return json.RawMessage(s)
	}
	raw, err := structure.MarshalRaw(s)
	if err != nil {
		return json.RawMessage("{}")
	}
	return raw
}

func urlCitation(url, title string, start, end int) map[string]any {
	ann := map[string]any{"type": "url_citation", "url": url, "start_index": start, "end_index": end}
	if title != "" {
		ann["title"] = title
	}
	return ann
}

func searchCallStep(call *ext.ServerToolCall) step {
	var queries []string
	if q := structure.CallInput(call, "query"); q != "" {
		queries = append(queries, q)
	}
	args, err := structure.MarshalRaw(map[string]any{"queries": queries})
	if err != nil {
		args = json.RawMessage("{}")
	}
	return step{Type: "google_search_call", ID: call.ID, Arguments: args}
}

func searchResultStep(result *ext.ServerToolResult) any {
	entries := []map[string]any{}
	for _, r := range result.Results {
		entry := map[string]any{"url": r.URL}
		if r.Title != nil {
			entry["title"] = *r.Title
		}
		entries = append(entries, entry)
	}
	return map[string]any{"type": "google_search_result", "call_id": result.CallID, "result": entries}
}

func (e *stepsEncoder) encode(content []composite.Content) ([]any, error) {
	e.lastText = -1
	for _, c := range content {
		if err := e.add(c); err != nil {
			return nil, err
		}
	}
	e.flush()
	if e.steps == nil {
		e.steps = []any{}
	}
	return e.steps, nil
}

// EncodeSteps encodes steps into wire format.
func EncodeSteps(x *structure.Exchange) error {
	content, _, err := x.Canonical.Content()
	if err != nil {
		return err
	}
	steps, err := (&stepsEncoder{x: x}).encode(content)
	if err != nil {
		return err
	}
	if err := x.Wire.SetContent("steps", steps, x.Canonical.PromptBytes()); err != nil {
		return err
	}
	if err := x.Wire.Set("object", "interaction"); err != nil {
		return err
	}
	if !x.Wire.Get("id").Exists() {
		if err := x.Wire.Set("id", "v1_"+structure.GenerateID()); err != nil {
			return err
		}
	}
	created := x.Wire.Get("created").String()
	if created == "" {
		created = time.Now().UTC().Format(time.RFC3339)
		if err := x.Wire.Set("created", created); err != nil {
			return err
		}
	}
	return x.Wire.Set("updated", created)
}

// DecodeResponseTimestamp decodes response timestamp from wire format.
func DecodeResponseTimestamp(x *structure.Exchange) error {
	created := x.Wire.Get("created")
	if created.Type != gjson.String {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, created.Str)
	if err != nil {
		return nil
	}
	return x.Canonical.Set("response.timestamp", t.UTC().Format(time.RFC3339Nano))
}

// EncodeResponseTimestamp encodes response timestamp into wire format.
func EncodeResponseTimestamp(x *structure.Exchange) error {
	ts := x.Canonical.Get("response.timestamp")
	if ts.Type != gjson.String {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, ts.Str)
	if err != nil {
		return nil
	}
	formatted := t.UTC().Format(time.RFC3339)
	if err := x.Wire.Set("created", formatted); err != nil {
		return err
	}
	return x.Wire.Set("updated", formatted)
}

// MapFinishReason handles map finish reason.
func MapFinishReason(status string, hasFunctionCall bool) v4.LanguageModelFinishReasonUnified {
	switch status {
	case "completed":
		if hasFunctionCall {
			return v4.LanguageModelFinishReasonUnifiedToolCalls
		}
		return v4.LanguageModelFinishReasonUnifiedStop
	case "requires_action":
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	case "failed":
		return v4.LanguageModelFinishReasonUnifiedError
	case "incomplete":
		return v4.LanguageModelFinishReasonUnifiedLength
	}
	return v4.LanguageModelFinishReasonUnifiedOther
}

var statuses = map[string]bool{
	"in_progress": true, "requires_action": true, "completed": true, "failed": true, "cancelled": true, "incomplete": true, "requires_continuation": true,
}

// WireStatus handles wire status.
// See https://ai.google.dev/gemini-api/docs/streaming
func WireStatus(fr *v4.LanguageModelFinishReason) string {
	if fr == nil {
		return "completed"
	}
	if fr.Unified == v4.LanguageModelFinishReasonUnifiedToolCalls {
		return "requires_action"
	}
	if fr.Raw != nil && statuses[*fr.Raw] {
		return *fr.Raw
	}
	switch fr.Unified {
	case v4.LanguageModelFinishReasonUnifiedLength, v4.LanguageModelFinishReasonUnifiedContentFilter:
		return "incomplete"
	case v4.LanguageModelFinishReasonUnifiedError:
		return "failed"
	}
	return "completed"
}

func isBetaEndpoint(endpoint string) bool {
	return strings.HasPrefix(endpoint, "google.conversation.interactions.") && !strings.HasSuffix(endpoint, "~v1")
}

func statusForEndpoint(endpoint string, fr *v4.LanguageModelFinishReason) string {
	status := WireStatus(fr)
	if status == "requires_continuation" && isBetaEndpoint(endpoint) {
		return "incomplete"
	}
	return status
}

// DecodeFinishReason decodes finish reason from wire format.
func DecodeFinishReason(x *structure.Exchange) error {
	status := x.Wire.Get("status").String()
	_, hasFunction, err := decodeSteps(x.Wire.Get("steps"), "")
	if err != nil {
		return err
	}
	fr := v4.LanguageModelFinishReason{Unified: MapFinishReason(status, hasFunction)}
	if status != "" {
		fr.Raw = structure.Ptr(status)
	}
	return x.Canonical.Set("finishReason", fr)
}

// EncodeFinishReason encodes finish reason into wire format.
func EncodeFinishReason(x *structure.Exchange) error {
	var fr *v4.LanguageModelFinishReason
	if raw := x.Canonical.Get("finishReason"); raw.IsObject() {
		fr = &v4.LanguageModelFinishReason{}
		if err := json.Unmarshal([]byte(raw.Raw), fr); err != nil {
			return err
		}
	}
	return x.Wire.Set("status", statusForEndpoint(x.Call.Endpoint, fr))
}

func outputTokensByModality(usage gjson.Result) map[string]int64 {
	out := map[string]int64{}
	for _, e := range usage.Get("output_tokens_by_modality").Array() {
		if m, n := e.Get("modality"), e.Get("tokens"); m.Exists() && n.Exists() {
			out[m.String()] = n.Int()
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func providerMetadataOf(doc gjson.Result, headerTier string) map[string]any {
	md := map[string]any{}
	if id := interactionIDOf(doc); id != "" {
		md["interactionId"] = id
	}
	if tier := firstNonEmpty(doc.Get("service_tier").String(), headerTier); tier != "" {
		md["serviceTier"] = tier
	}
	if token := doc.Get("continuation_token"); token.Exists() {
		md["continuationToken"] = token.String()
	}
	if by := outputTokensByModality(doc.Get("usage")); by != nil {
		md["outputTokensByModality"] = by
	}
	return md
}

// DecodeProviderMetadata decodes provider metadata from wire format.
func DecodeProviderMetadata(x *structure.Exchange) error {
	tier := ""
	if x.Wire.Header != nil {
		tier = x.Wire.Header.Get("x-gemini-service-tier")
	}
	return x.Canonical.Set("providerMetadata."+namespace, providerMetadataOf(gjson.Parse(jsonview.Of(x.Wire.Body)), tier))
}

// EncodeProviderMetadata encodes provider metadata into wire format.
func EncodeProviderMetadata(x *structure.Exchange) error {
	if tier := x.Canonical.Get("providerMetadata." + namespace + ".serviceTier"); tier.Type == gjson.String {
		if err := x.Wire.Set("service_tier", tier.Str); err != nil {
			return err
		}
	}
	if token := x.Canonical.Get("providerMetadata." + namespace + ".continuationToken"); token.Type == gjson.String && !isBetaEndpoint(x.Call.Endpoint) {
		return x.Wire.Set("continuation_token", token.Str)
	}
	return nil
}
