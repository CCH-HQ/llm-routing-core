// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googlegeneratecontent provides googlegeneratecontent primitives.
package googlegeneratecontent

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath              = "pkg/convert/google_generate_content."
	codecID              = "google_generate_content"
	namespace            = "google"
	SkipThoughtSignature = "skip_thought_signature_validator"
	skipThoughtSignature = SkipThoughtSignature
)

func UsesGemini3Features(model string) bool {
	return modelCapabilities(model).usesGemini3Features
}

var (
	gemini1Pattern      = regexp.MustCompile(`(?i)(^|/)gemini-1(?:[.-]|$)`)
	gemini2Pattern      = regexp.MustCompile(`(?i)(^|/)gemini-2(?:[.-]|$)`)
	gemini25Pattern     = regexp.MustCompile(`(?i)(^|/)gemini-2\.5(?:[.-]|$)`)
	geminiPattern       = regexp.MustCompile(`(?i)(^|/)gemini-`)
	geminiProPattern    = regexp.MustCompile(`(?i)(^|/)gemini-pro(?:-vision)?$`)
	roboticsPattern     = regexp.MustCompile(`(?i)(^|/)gemini-robotics-er-1\.5(?:[.-]|$)`)
	flashVersionPattern = regexp.MustCompile(`^gemini-(\d+)\.(\d+)-flash(?:$|-(.*))`)
)

type capabilities struct {
	supportsGemini2Tools bool
	supportsFileSearch   bool
	usesGemini3Features  bool
}

func modelCapabilities(model string) capabilities {
	isGemini := geminiPattern.MatchString(model)
	isGemini2 := gemini2Pattern.MatchString(model)
	preGemini2 := gemini1Pattern.MatchString(model) || geminiProPattern.MatchString(model) || roboticsPattern.MatchString(model)
	uses3 := isGemini && !preGemini2 && !isGemini2
	return capabilities{
		supportsGemini2Tools: (isGemini && !preGemini2) || strings.Contains(strings.ToLower(model), "nano-banana"),
		supportsFileSearch:   gemini25Pattern.MatchString(model) || uses3,
		usesGemini3Features:  uses3,
	}
}

func isGemma(model string) bool {
	return strings.HasPrefix(strings.ToLower(model), "gemma-")
}

type part struct {
	mediaOptions
	Text                *string         `json:"text,omitempty"`
	Thought             *bool           `json:"thought,omitempty"`
	ThoughtSignature    string          `json:"thoughtSignature,omitempty"`
	InlineData          *blob           `json:"inlineData,omitempty"`
	FileData            *fileData       `json:"fileData,omitempty"`
	FunctionCall        any             `json:"functionCall,omitempty"`
	FunctionResponse    any             `json:"functionResponse,omitempty"`
	ExecutableCode      json.RawMessage `json:"executableCode,omitempty"`
	CodeExecutionResult json.RawMessage `json:"codeExecutionResult,omitempty"`
	ToolCall            json.RawMessage `json:"toolCall,omitempty"`
	ToolResponse        json.RawMessage `json:"toolResponse,omitempty"`
}

type mediaOptions struct {
	AudioMetadata       json.RawMessage `json:"audioMetadata,omitempty"`
	AudioTranscription  json.RawMessage `json:"audioTranscription,omitempty"`
	DocumentMetadata    json.RawMessage `json:"documentMetadata,omitempty"`
	ImageMetadata       json.RawMessage `json:"imageMetadata,omitempty"`
	MediaProcessing     json.RawMessage `json:"mediaProcessing,omitempty"`
	MediaResolution     json.RawMessage `json:"mediaResolution,omitempty"`
	SpreadsheetMetadata json.RawMessage `json:"spreadsheetMetadata,omitempty"`
	VideoMetadata       json.RawMessage `json:"videoMetadata,omitempty"`
}

func mediaFields(p gjson.Result) map[string]any {
	out := map[string]any{}
	for _, key := range []string{"audioMetadata", "audioTranscription", "documentMetadata", "imageMetadata", "mediaProcessing", "mediaResolution", "spreadsheetMetadata", "videoMetadata"} {
		if value := p.Get(key); value.Exists() {
			out[key] = json.RawMessage(value.Raw)
		}
	}
	if im := protoField(p, "imageMetadata", "image_metadata"); im.IsObject() {
		if refType := strings.TrimSpace(protoField(im, "referenceType", "reference_type").String()); refType != "" {
			out["imageMetadata"] = map[string]any{"referenceType": strings.ToUpper(refType)}
		}
	}
	return out
}

func displayName(p gjson.Result) *string {
	for _, key := range []string{"inlineData.displayName", "fileData.displayName"} {
		if value := p.Get(key); value.Type == gjson.String {
			return structure.Ptr(value.String())
		}
	}
	return nil
}

func (p *part) setMediaOptions(options map[string]json.RawMessage, filename *string, endpoint string, nested bool) {
	if !nested && strings.HasSuffix(endpoint, "~v1") {
		filename = nil
	}
	if p.InlineData != nil {
		p.InlineData.DisplayName = filename
	}
	if p.FileData != nil {
		p.FileData.DisplayName = filename
	}
	if raw := options[namespace]; len(raw) > 0 {
		// Provider options also contain unrelated Gemini fields (e.g. thoughtSignature).
		// Only the declared media members belong on the wire Part.
		_ = json.Unmarshal(raw, &p.mediaOptions)
	}
	if im := partOption(options, "imageMetadata"); im.IsObject() {
		if refType := strings.TrimSpace(protoField(im, "referenceType", "reference_type").String()); refType != "" {
			if raw, err := structure.MarshalRaw(map[string]any{"referenceType": strings.ToUpper(refType)}); err == nil {
				p.ImageMetadata = raw
			}
		}
	}
	p.projectMedia(endpoint, nested)
}

func (p *part) projectMedia(endpoint string, nested bool) {
	if nested || strings.HasSuffix(endpoint, "~v1") {
		p.ImageMetadata, p.AudioTranscription = nil, nil
	}
	if !IsVertexEndpoint(endpoint) {
		return
	}
	if nested {
		// Vertex FunctionResponsePart carries the file, without Part media options.
		p.mediaOptions = mediaOptions{}
		return
	}
	video := gjson.ParseBytes(p.VideoMetadata)
	p.mediaOptions = mediaOptions{MediaProcessing: p.MediaProcessing, MediaResolution: p.MediaResolution}
	if video.IsObject() {
		fields := map[string]json.RawMessage{}
		for _, key := range []string{"startOffset", "endOffset", "fps"} {
			if value := video.Get(key); value.Exists() {
				fields[key] = json.RawMessage(value.Raw)
			}
		}
		if len(fields) > 0 {
			p.VideoMetadata, _ = json.Marshal(fields)
		}
	}
}

type blob struct {
	DisplayName *string `json:"displayName,omitempty"`
	MimeType    string  `json:"mimeType"`
	Data        string  `json:"data"`
}

type fileData struct {
	DisplayName *string `json:"displayName,omitempty"`
	MimeType    string  `json:"mimeType,omitempty"`
	FileURI     string  `json:"fileUri"`
}

type content struct {
	Role  string `json:"role"`
	Parts []part `json:"parts"`
}

func textPart(s string) part {
	return part{Text: &s}
}

func canonicalPrompt(x *structure.Exchange) ([]composite.Message, error) {
	prompt, _, err := x.Canonical.Prompt()
	return prompt, err
}

func partOption(po map[string]json.RawMessage, key string) gjson.Result {
	return structure.ProviderOption(po, key, namespace, "vertex", "googleVertex")
}

func partSignature(po map[string]json.RawMessage) string {
	if s := partOption(po, "thoughtSignature").String(); s != "" {
		return s
	}
	return partOption(po, "signature").String()
}

// ConvertContents handles convert contents.
func ConvertContents(x *structure.Exchange) error {
	if err := transferDiscoveryOptions(x, false); err != nil {
		return err
	}
	prompt, err := canonicalPrompt(x)
	if err != nil {
		return err
	}
	caps := modelCapabilities(x.Call.Model)
	foreign := IsVertexEndpoint(x.Call.Endpoint) || (x.Call.ClientCodec != "" && x.Call.ClientCodec != codecID)
	var system []part
	var contents []content
	appendTurn := func(c content) {
		if foreign {
			contents = appendForeignTurn(contents, c)
			return
		}
		contents = append(contents, c)
	}
	conversationStarted := false
	midConversationSystem := 0
	var missingSignature []string
	for _, m := range prompt {
		switch m.Role {
		case v4.LanguageModelMessageRoleSystem:
			if conversationStarted {
				if m.System == "" {
					continue
				}
				midConversationSystem++
			}
			system = append(system, textPart(m.System))
		case v4.LanguageModelMessageRoleUser:
			conversationStarted = true
			parts, err := encodeUserParts(x, m.User)
			if err != nil {
				return err
			}
			appendTurn(content{Role: "user", Parts: parts})
		case v4.LanguageModelMessageRoleAssistant:
			conversationStarted = true
			parts, missing, err := encodeAssistantParts(x, m.Assistant, caps.usesGemini3Features)
			if err != nil {
				return err
			}
			missingSignature = append(missingSignature, missing...)
			appendTurn(content{Role: "model", Parts: parts})
		case v4.LanguageModelMessageRoleTool:
			conversationStarted = true
			parts, err := encodeToolParts(x, m.Tool, &contents, caps.usesGemini3Features)
			if err != nil {
				return err
			}
			appendTurn(content{Role: "user", Parts: parts})
		default:
			return fmt.Errorf("unsupported role %q", m.Role)
		}
	}
	if midConversationSystem > 0 {
		x.AuditTransformed("systemInstruction", fmt.Sprintf("%d system message(s) after the start of the conversation were merged into "+
			"systemInstruction in order; Gemini has no mid-conversation system messages, so their position is not kept", midConversationSystem))
	}
	gemma := isGemma(x.Call.Model)
	if gemma && len(system) > 0 && len(contents) > 0 && contents[0].Role == "user" {
		texts := make([]string, 0, len(system))
		for _, p := range system {
			texts = append(texts, structure.Deref(p.Text))
		}
		contents[0].Parts = append([]part{textPart(strings.Join(texts, "\n\n") + "\n\n")}, contents[0].Parts...)
	}
	if len(missingSignature) > 0 {
		x.Warn(structure.Warning{Type: "other", Feature: structure.FeatureThoughtSignaturePlaceholder, Details: strings.Join(uniq(missingSignature), ","),
			Message: fmt.Sprintf("Replayed %d `functionCall` part(s) for a Gemini 3 model without a `thoughtSignature` (tools: %s). "+
				"Injected the documented `%s` sentinel to keep the request from failing with HTTP 400. "+
				"The likely cause is application code that drops `providerOptions.google.thoughtSignature` when persisting or "+
				"serializing assistant tool-call messages. See https://ai.google.dev/gemini-api/docs/thought-signatures.",
				len(missingSignature), strings.Join(uniq(missingSignature), ", "), skipThoughtSignature)})
	}
	if contents == nil {
		contents = []content{}
	} else {
		contents = reconcileFunctionCallResponseIDs(contents, foreign, x.Call.ClientCodec)
	}

	raw, err := structure.MarshalPrompt(contents, x.Canonical.PromptBytes())
	if err != nil {
		return err
	}
	if err := x.Wire.SetRaw("contents", raw); err != nil {
		return err
	}
	if len(system) > 0 && !gemma {
		return x.Wire.Set("systemInstruction", map[string]any{"parts": system})
	}
	return nil
}

func appendForeignTurn(contents []content, c content) []content {
	parts := c.Parts
	for _, p := range c.Parts {
		if !emptyTextPart(p) {
			continue
		}

		parts = make([]part, 0, len(c.Parts)-1)
		for _, q := range c.Parts {
			if !emptyTextPart(q) {
				parts = append(parts, q)
			}
		}
		break
	}
	if len(parts) == 0 {
		return contents
	}
	if n := len(contents); n > 0 && contents[n-1].Role == c.Role {
		contents[n-1].Parts = append(contents[n-1].Parts, parts...)
		return contents
	}
	return append(contents, content{Role: c.Role, Parts: parts})
}

func emptyTextPart(p part) bool {
	return p.Text != nil && *p.Text == "" && p.ThoughtSignature == ""
}

func uniq(ss []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range ss {
		if !seen[s] {
			seen[s] = true
			out = append(out, "`"+s+"`")
		}
	}
	return out
}

func encodeUserParts(x *structure.Exchange, parts []composite.UserPart) ([]part, error) {
	vertex := IsVertexEndpoint(x.Call.Endpoint)
	out := make([]part, 0, len(parts))
	for _, p := range parts {
		switch p.Type {
		case v4.LanguageModelMessageUserContentTypeText:
			out = append(out, textPart(structure.Deref(p.Text)))
		case v4.LanguageModelMessageUserContentTypeFile:
			fp, err := encodeFile(dOrNil(p.Data), structure.Deref(p.MediaType), vertex)
			if err != nil {
				return nil, err
			}
			fp.setMediaOptions(p.ProviderOptions, p.Filename, x.Call.Endpoint, false)
			out = append(out, fp)
		}
	}
	return out, nil
}

func dOrNil(d *v4.SharedFileData) *v4.SharedFileData {
	return d
}

func fullMediaType(mediaType string) string {
	if mediaType == "" {
		return "application/octet-stream"
	}
	return mediaType
}

func uriMediaType(mediaType string) string {
	if strings.HasSuffix(mediaType, "/*") {
		return ""
	}
	return fullMediaType(mediaType)
}

func encodeFile(d *v4.SharedFileData, mediaType string, vertex bool) (part, error) {
	if d == nil {
		return part{}, fmt.Errorf("file part without data")
	}
	switch d.Type {
	case v4.SharedFileDataTypeURL:
		uri := structure.Deref(d.URL)
		if strings.HasPrefix(uri, "gs:") && d.OriginalURL != nil {
			uri = *d.OriginalURL
		}
		filesAPI, cloudStorage := structure.GoogleFileURI(uri)
		if !vertex && cloudStorage {
			return part{}, &structure.UnsupportedError{Field: "contents.parts.fileData.fileUri", Reason: "gs:// URIs are only supported on Vertex AI"}
		}
		if vertex && filesAPI {
			return part{}, &structure.UnsupportedError{Field: "contents.parts.fileData.fileUri", Reason: "Gemini Files API URIs are not supported on Vertex AI"}
		}
		mt := uriMediaType(mediaType)
		if vertex && (mt == "" || mediaType == "") {
			if inferred := inferURIMediaType(uri); inferred != "" && (mediaType == "" || strings.HasSuffix(mediaType, "/*")) {
				mt = inferred
			} else if mediaType == "" || strings.HasSuffix(mediaType, "/*") {
				return part{}, &structure.UnsupportedError{Field: "contents.parts.fileData.mimeType", Reason: "Vertex AI requires a concrete IANA mimeType for fileData"}
			}
		}
		return part{FileData: &fileData{MimeType: mt, FileURI: uri}}, nil
	case v4.SharedFileDataTypeReference:
		uri := d.Reference[namespace]
		if vertex {
			return part{}, &structure.UnsupportedError{Field: "contents.parts.fileData.fileUri", Reason: "Gemini Files API references are not supported on Vertex AI"}
		}
		return part{FileData: &fileData{MimeType: uriMediaType(mediaType), FileURI: uri}}, nil
	case v4.SharedFileDataTypeText:
		mt := mediaType
		if !strings.Contains(mt, "/") || strings.HasSuffix(mt, "/*") {
			mt = "text/plain"
		}
		return part{InlineData: &blob{MimeType: mt, Data: base64.StdEncoding.EncodeToString([]byte(structure.Deref(d.Text)))}}, nil
	case v4.SharedFileDataTypeData:
		return part{InlineData: &blob{MimeType: fullMediaType(mediaType), Data: d.Data}}, nil
	}
	return part{}, fmt.Errorf("unsupported file data %q", d.Type)
}

func encodeAssistantParts(x *structure.Exchange, parts []composite.AssistantPart, gemini3 bool) ([]part, []string, error) {
	out := make([]part, 0, len(parts))
	var missing []string
	signedCall := false
	pending := ""
	for _, p := range parts {
		sig := partSignature(p.ProviderOptions)
		if p.Type == v4.LanguageModelMessageAssistantContentTypeReasoning && structure.Deref(p.Text) == "" {
			if sig != "" && pending == "" {
				pending = sig
			}
			continue
		}
		if sig == "" && pending != "" && carriesSignature(p) {
			sig, pending = pending, ""
		}
		switch p.Type {
		case v4.LanguageModelMessageAssistantContentTypeText:
			if structure.Deref(p.Text) == "" {
				continue
			}
			tp := textPart(*p.Text)
			tp.ThoughtSignature = sig
			out = append(out, tp)
		case v4.LanguageModelMessageAssistantContentTypeReasoning:
			tp := textPart(*p.Text)
			tp.Thought, tp.ThoughtSignature = structure.Ptr(true), sig
			out = append(out, tp)
		case v4.LanguageModelMessageAssistantContentTypeFile, v4.LanguageModelMessageAssistantContentTypeReasoningFile:
			d, err := p.FileData()
			if err != nil {
				return nil, nil, err
			}
			fp, err := encodeFile(&d, structure.Deref(p.MediaType), IsVertexEndpoint(x.Call.Endpoint))
			if err != nil {
				return nil, nil, err
			}
			if p.Type == v4.LanguageModelMessageAssistantContentTypeReasoningFile || partOption(p.ProviderOptions, "thought").Bool() {
				fp.Thought = structure.Ptr(true)
			}
			fp.ThoughtSignature = sig
			fp.setMediaOptions(p.ProviderOptions, p.Filename, x.Call.Endpoint, false)
			out = append(out, fp)
		case v4.LanguageModelMessageAssistantContentTypeToolCall:
			toolName := structure.Deref(p.ToolName)
			if structure.Deref(p.ProviderExecuted) && toolName == "code_execution" {
				out = append(out, part{ExecutableCode: toolInput(p.Input)})
				continue
			}
			serverID := partOption(p.ProviderOptions, "serverToolCallId").String()
			serverType := partOption(p.ProviderOptions, "serverToolType").String()
			isServer := serverID != "" && serverType != ""
			if isServer {
				if IsVertexEndpoint(x.Call.Endpoint) {
					x.AuditLossy("contents.parts.toolCall", "Vertex AI Part has no toolCall field; server-side tool call omitted")
					continue
				}
				tc, err := structure.MarshalRaw(map[string]any{"toolType": serverType, "args": toolInput(p.Input), "id": serverID})
				if err != nil {
					return nil, nil, err
				}
				out = append(out, part{ToolCall: tc, ThoughtSignature: sig})
				continue
			}
			if structure.Deref(p.ProviderExecuted) {

				continue
			}
			effective := sig
			if sig == "" && gemini3 && !signedCall && !x.Call.KeepMissingThoughtSignatures {
				effective = skipThoughtSignature
				missing = append(missing, toolName)
			}
			if sig != "" {
				signedCall = true
			}

			args, wrapped := structure.ToolInputObject(p.Input)
			switch {
			case structure.IsFreeformToolCall(p.ProviderOptions):

				args = structure.FreeformToolArguments(p.Input)
			case wrapped:
				x.Warn(structure.Warning{Type: "compatibility", Feature: structure.FeatureToolArgumentsWrapped, Details: structure.Deref(p.ToolCallID)})
			}
			fc := map[string]any{"name": toolName, "args": args}
			if id := structure.Deref(p.ToolCallID); id != "" {
				fc["id"] = id
			}
			out = append(out, part{FunctionCall: fc, ThoughtSignature: effective})
		case v4.LanguageModelMessageAssistantContentTypeToolResult:
			if p.Output == nil {
				continue
			}
			if structure.Deref(p.ToolName) == "code_execution" && p.Output.Type == v4.LanguageModelToolResultOutputTypeJSON {
				out = append(out, part{CodeExecutionResult: json.RawMessage(p.Output.Value)})
				continue
			}
			serverID := partOption(p.ProviderOptions, "serverToolCallId").String()
			serverType := partOption(p.ProviderOptions, "serverToolType").String()
			if serverID == "" || serverType == "" {
				continue
			}
			if IsVertexEndpoint(x.Call.Endpoint) {
				x.AuditLossy("contents.parts.toolResponse", "Vertex AI Part has no toolResponse field; server-side tool response omitted")
				continue
			}
			resp := json.RawMessage("{}")
			if p.Output.Type == v4.LanguageModelToolResultOutputTypeJSON {
				resp = json.RawMessage(p.Output.Value)
			}
			tr, err := structure.MarshalRaw(map[string]any{"toolType": serverType, "response": resp, "id": serverID})
			if err != nil {
				return nil, nil, err
			}
			out = append(out, part{ToolResponse: tr, ThoughtSignature: sig})
		}
	}
	if pending != "" {
		for i := len(out) - 1; i >= 0; i-- {
			if out[i].ThoughtSignature == "" {
				out[i].ThoughtSignature = pending
				break
			}
		}
	}
	return out, missing, nil
}

func carriesSignature(p composite.AssistantPart) bool {
	switch p.Type {
	case v4.LanguageModelMessageAssistantContentTypeText, v4.LanguageModelMessageAssistantContentTypeReasoning:
		return structure.Deref(p.Text) != ""
	case v4.LanguageModelMessageAssistantContentTypeFile, v4.LanguageModelMessageAssistantContentTypeReasoningFile:
		return true
	case v4.LanguageModelMessageAssistantContentTypeToolCall:
		if partOption(p.ProviderOptions, "serverToolCallId").String() != "" && partOption(p.ProviderOptions, "serverToolType").String() != "" {
			return true
		}
		return !structure.Deref(p.ProviderExecuted)
	}
	return false
}

func toolInput(input json.RawMessage) json.RawMessage {
	v := gjson.ParseBytes(input)
	if v.Type == gjson.String && gjson.Valid(v.Str) {
		return json.RawMessage(v.Str)
	}
	if !v.Exists() {
		return json.RawMessage("{}")
	}
	return input
}

func containsSchemaRef(v gjson.Result) bool {
	found := false
	if v.IsObject() {
		v.ForEach(func(k, val gjson.Result) bool {
			if k.String() == "$ref" || containsSchemaRef(val) {
				found = true
				return false
			}
			return true
		})
	} else if v.IsArray() {
		for _, e := range v.Array() {
			if containsSchemaRef(e) {
				return true
			}
		}
	}
	return found
}

func encodeToolParts(x *structure.Exchange, parts []composite.ToolPart, contents *[]content, gemini3 bool) ([]part, error) {
	vertex := IsVertexEndpoint(x.Call.Endpoint)
	var out []part
	for _, p := range parts {
		if p.Type == v4.LanguageModelMessageToolContentTypeToolApprovalResponse || p.Output == nil {
			continue
		}
		serverID := partOption(p.ProviderOptions, "serverToolCallId").String()
		serverType := partOption(p.ProviderOptions, "serverToolType").String()
		if serverID != "" && serverType != "" && len(*contents) > 0 && (*contents)[len(*contents)-1].Role == "model" {
			if vertex {
				x.AuditLossy("contents.parts.toolResponse", "Vertex AI Part has no toolResponse field; server-side tool response omitted")
				continue
			}
			resp := json.RawMessage("{}")
			if p.Output.Type == v4.LanguageModelToolResultOutputTypeJSON {
				resp = json.RawMessage(p.Output.Value)
			}
			tr, err := structure.MarshalRaw(map[string]any{"toolType": serverType, "response": resp, "id": serverID})
			if err != nil {
				return nil, err
			}
			last := &(*contents)[len(*contents)-1]
			last.Parts = append(last.Parts, part{ToolResponse: tr, ThoughtSignature: partSignature(p.ProviderOptions)})
			continue
		}
		name := structure.Deref(p.ToolName)
		fr := map[string]any{"name": name}
		if id := structure.Deref(p.ToolCallID); id != "" {
			fr["id"] = id
		}
		var extraParts []part
		switch p.Output.Type {
		case v4.LanguageModelToolResultOutputTypeContent:
			var err error
			extraParts, err = populateContentResult(fr, p.Output, name, gemini3, x.Call.Endpoint)
			if err != nil {
				return nil, err
			}
		case v4.LanguageModelToolResultOutputTypeExecutionDenied:

			reason := "Tool call execution denied."
			if p.Output.Reason != nil {
				reason = *p.Output.Reason
			}
			fr["response"] = map[string]any{"name": name, "error": reason}
		default:
			key := "content"
			if p.Output.Type == v4.LanguageModelToolResultOutputTypeErrorText || p.Output.Type == v4.LanguageModelToolResultOutputTypeErrorJSON {
				key = "error"
			}
			v := gjson.ParseBytes(p.Output.Value)
			var c any = json.RawMessage(p.Output.Value)
			if containsSchemaRef(v) {
				c = string(p.Output.Value)
			}
			fr["response"] = map[string]any{"name": name, key: c}
		}
		out = append(out, part{FunctionResponse: fr})
		if len(extraParts) > 0 {
			out = append(out, extraParts...)
		}
	}
	return out, nil
}

func populateContentResult(fr map[string]any, o *v4.LanguageModelToolResultOutput, name string, gemini3 bool, endpoint string) ([]part, error) {
	items, err := composite.ToolResultContent(o)
	if err != nil {
		return nil, err
	}
	var texts []string
	var responseObject json.RawMessage
	var fileParts []part
	var extraParts []part
	for _, it := range items {
		raw, err := structure.MarshalRaw(it)
		if err != nil {
			return nil, err
		}
		isFile := it.Type == v4.LanguageModelToolResultOutputContentValueTypeFile
		switch {
		case it.Type == v4.LanguageModelToolResultOutputContentValueTypeText:
			text := structure.Deref(it.Text)
			texts = append(texts, text)
			if partOption(it.ProviderOptions, "functionResponseObject").Bool() && gjson.Valid(text) && gjson.Parse(text).IsObject() {
				responseObject = json.RawMessage(text)
			}
		case isFile && it.Data != nil && gemini3 && (it.Data.Type == v4.SharedFileDataTypeData || it.Data.Type == v4.SharedFileDataTypeURL):
			fp, err := encodeFile(it.Data, structure.Deref(it.MediaType), IsVertexEndpoint(endpoint))
			if err != nil {
				return nil, err
			}
			if fp.FileData != nil {
				if mime, data, ok := structure.ParseDataURL(fp.FileData.FileURI); ok {
					fp = part{InlineData: &blob{MimeType: mime, Data: data}}
				}
			}
			fp.setMediaOptions(it.ProviderOptions, it.Filename, endpoint, true)
			fileParts = append(fileParts, fp)
		case isFile && it.Data != nil && !gemini3 && it.Data.Type == v4.SharedFileDataTypeData:
			mt := fullMediaType(structure.Deref(it.MediaType))
			kind := "file"
			if structure.TopLevelMediaType(structure.Deref(it.MediaType)) == "image" {
				kind = "image"
			}
			extraParts = append(extraParts, part{InlineData: &blob{MimeType: mt, Data: it.Data.Data}}, textPart("Tool executed successfully and returned this "+kind+" as a response"))
		case isFile && it.Data != nil && !gemini3 && it.Data.Type == v4.SharedFileDataTypeURL:
			if mime, data, ok := structure.ParseDataURL(structure.Deref(it.Data.URL)); ok {
				mt := fullMediaType(mime)
				kind := "file"
				if structure.TopLevelMediaType(mt) == "image" {
					kind = "image"
				}
				extraParts = append(extraParts, part{InlineData: &blob{MimeType: mt, Data: data}}, textPart("Tool executed successfully and returned this "+kind+" as a response"))
			} else {
				texts = append(texts, string(raw))
			}
		default:
			texts = append(texts, string(raw))
		}
	}
	c := "Tool executed successfully."
	if len(texts) > 0 {
		c = strings.Join(texts, "\n")
	}
	fr["response"] = map[string]any{"name": name, "content": c}
	if len(texts) == 1 && responseObject != nil {
		fr["response"] = responseObject
	}
	if len(fileParts) > 0 {
		fr["parts"] = fileParts
	}
	return extraParts, nil
}

type pendingFunctionCall struct {
	id     string
	origID string
	name   string
}

func reconcileFunctionCallResponseIDs(contents []content, foreign bool, clientCodec string) []content {
	allIDs := map[string]bool{}
	hasFunc := false
	hasCall := false
	for _, c := range contents {
		for _, p := range c.Parts {
			if fc, ok := p.FunctionCall.(map[string]any); ok {
				hasFunc = true
				hasCall = true
				if id, _ := fc["id"].(string); id != "" {
					allIDs[id] = true
				}
			} else if _, ok := p.FunctionResponse.(map[string]any); ok {
				hasFunc = true
			}
		}
	}
	if !hasFunc {
		return contents
	}
	convertOrphanToText := foreign && (hasCall || clientCodec != "google_interactions")

	usedCallIDs := map[string]bool{}
	var pending []pendingFunctionCall

	for i := range contents {
		if contents[i].Role == "model" {
			for j := range contents[i].Parts {
				fc, ok := contents[i].Parts[j].FunctionCall.(map[string]any)
				if !ok {
					continue
				}
				origID, _ := fc["id"].(string)
				name, _ := fc["name"].(string)
				if origID == "" {
					delete(fc, "id")
					pending = append(pending, pendingFunctionCall{name: name})
					continue
				}
				assigned := origID
				if usedCallIDs[assigned] {
					assigned = nextUniqueCallID(origID, allIDs, usedCallIDs)
					fc["id"] = assigned
				}
				usedCallIDs[assigned] = true
				allIDs[assigned] = true
				pending = append(pending, pendingFunctionCall{id: assigned, origID: origID, name: name})
			}
			continue
		}

		turnFRByOrigID := map[string]int{}
		newParts := make([]part, 0, len(contents[i].Parts))
		for _, p := range contents[i].Parts {
			fr, ok := p.FunctionResponse.(map[string]any)
			if !ok {
				newParts = append(newParts, p)
				continue
			}
			origID, _ := fr["id"].(string)
			name, _ := fr["name"].(string)

			if origID != "" {
				if idx := findPendingByOrigID(pending, origID, name); idx >= 0 {
					pc := pending[idx]
					pending = slices.Delete(pending, idx, idx+1)
					fr["id"] = pc.id
					turnFRByOrigID[origID] = len(newParts)
					newParts = append(newParts, p)
					continue
				}
				if existingIdx, dup := turnFRByOrigID[origID]; dup {
					if dst, ok := newParts[existingIdx].FunctionResponse.(map[string]any); ok {
						mergeFunctionResponse(dst, fr)
						continue
					}
				}
				if idx := findPendingWithoutID(pending, name); idx >= 0 {
					pending = slices.Delete(pending, idx, idx+1)
					delete(fr, "id")
					newParts = append(newParts, p)
					continue
				}
				if convertOrphanToText {
					newParts = append(newParts, orphanFunctionResponseParts(fr)...)
					continue
				}
				delete(fr, "id")
				newParts = append(newParts, p)
				continue
			}

			delete(fr, "id")
			if idx := findPendingByName(pending, name); idx >= 0 {
				pc := pending[idx]
				pending = slices.Delete(pending, idx, idx+1)
				if pc.id != "" {
					fr["id"] = pc.id
					turnFRByOrigID[pc.origID] = len(newParts)
				}
			}
			newParts = append(newParts, p)
		}
		contents[i].Parts = newParts
	}
	return contents
}

func nextUniqueCallID(base string, allIDs, used map[string]bool) string {
	for n := 2; ; n++ {
		candidate := base + "__" + strconv.Itoa(n)
		if !allIDs[candidate] && !used[candidate] {
			return candidate
		}
	}
}

func findPendingByOrigID(pending []pendingFunctionCall, origID, name string) int {
	fallback := -1
	for i, pc := range pending {
		if pc.origID != origID {
			continue
		}
		if name == "" || pc.name == name {
			return i
		}
		if fallback < 0 {
			fallback = i
		}
	}
	return fallback
}

func findPendingWithoutID(pending []pendingFunctionCall, name string) int {
	for i, pc := range pending {
		if pc.id == "" && (name == "" || pc.name == name) {
			return i
		}
	}
	return -1
}

func findPendingByName(pending []pendingFunctionCall, name string) int {
	for i, pc := range pending {
		if name == "" || pc.name == name {
			return i
		}
	}
	return -1
}

func responseFieldText(v any) (string, bool) {
	switch tv := v.(type) {
	case string:
		return tv, true
	case json.RawMessage:
		parsed := gjson.ParseBytes(tv)
		if parsed.Type == gjson.String {
			return parsed.Str, true
		}
		return string(tv), false
	default:
		b, err := structure.MarshalRaw(v)
		if err != nil {
			return "", false
		}
		parsed := gjson.ParseBytes(b)
		if parsed.Type == gjson.String {
			return parsed.Str, true
		}
		return string(b), false
	}
}

func responseObjectMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	if raw, ok := v.(json.RawMessage); ok {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil && m != nil {
			return m
		}
	}
	return nil
}

func mergeFunctionResponse(dst, src map[string]any) {
	dstResp := responseObjectMap(dst["response"])
	srcResp := responseObjectMap(src["response"])
	switch {
	case dstResp != nil && srcResp != nil:
		keys := make([]string, 0, len(srcResp))
		for k := range srcResp {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			srcVal := srcResp[key]
			dstVal, hasDst := dstResp[key]
			if !hasDst {
				dstResp[key] = srcVal
				continue
			}
			switch key {
			case "name":
				if s, _ := responseFieldText(dstVal); s == "" {
					dstResp[key] = srcVal
				}
			case "content", "error":
				a, _ := responseFieldText(dstVal)
				b, _ := responseFieldText(srcVal)
				switch {
				case a == "":
					dstResp[key] = b
				case b == "":
					dstResp[key] = a
				default:
					dstResp[key] = a + "\n" + b
				}
			default:
				if list, ok := dstVal.([]any); ok {
					dstResp[key] = append(list, srcVal)
				} else {
					dstResp[key] = []any{dstVal, srcVal}
				}
			}
		}
		dst["response"] = dstResp
	case dstResp == nil && srcResp != nil:
		if dst["response"] != nil {
			a, _ := responseFieldText(dst["response"])
			if a != "" {
				if cur, ok := srcResp["content"]; ok {
					b, _ := responseFieldText(cur)
					srcResp["content"] = a + "\n" + b
				} else {
					srcResp["content"] = a
				}
			}
		}
		dst["response"] = srcResp
	case dstResp != nil && srcResp == nil && src["response"] != nil:
		b, _ := responseFieldText(src["response"])
		if b != "" {
			if cur, ok := dstResp["content"]; ok {
				a, _ := responseFieldText(cur)
				dstResp["content"] = a + "\n" + b
			} else {
				dstResp["content"] = b
			}
		}
		dst["response"] = dstResp
	case dst["response"] == nil && src["response"] != nil:
		dst["response"] = src["response"]
	case dst["response"] != nil && src["response"] != nil:
		a, _ := responseFieldText(dst["response"])
		b, _ := responseFieldText(src["response"])
		merged := map[string]any{"content": a + "\n" + b}
		if name, _ := dst["name"].(string); name != "" {
			merged["name"] = name
		}
		dst["response"] = merged
	}
	if srcParts, ok := src["parts"].([]part); ok && len(srcParts) > 0 {
		dstParts, _ := dst["parts"].([]part)
		dst["parts"] = append(dstParts, srcParts...)
	}
}

func orphanFunctionResponseParts(fr map[string]any) []part {
	var out []part
	name, _ := fr["name"].(string)
	var text string
	if resp := responseObjectMap(fr["response"]); resp != nil {
		if val, ok := resp["content"]; ok {
			text, _ = responseFieldText(val)
		} else if val, ok := resp["error"]; ok {
			text, _ = responseFieldText(val)
		} else if b, err := structure.MarshalRaw(resp); err == nil {
			text = string(b)
		}
	} else if b, err := structure.MarshalRaw(fr["response"]); err == nil {
		text = string(b)
	}
	if text == "" {
		text = "Tool executed successfully."
	}
	if name != "" {
		out = append(out, textPart(fmt.Sprintf("[tool %s result]\n%s", name, text)))
	} else {
		out = append(out, textPart(text))
	}
	if attached, ok := fr["parts"].([]part); ok && len(attached) > 0 {
		out = append(out, attached...)
	}
	return out
}

// DecodeContents decodes contents from wire format.
func DecodeContents(x *structure.Exchange) error {
	if err := transferDiscoveryOptions(x, true); err != nil {
		return err
	}
	var prompt []composite.Message
	for _, p := range x.Wire.Get("systemInstruction.parts").Array() {
		prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: p.Get("text").String()})
	}
	if s := x.Wire.Get("systemInstruction"); s.Type == gjson.String {
		prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: s.Str})
	}
	raw := x.Wire.Get("contents")
	if !raw.IsArray() && raw.Exists() && raw.Type != gjson.Null {
		x.Tolerate("contents", structure.TolerateDropped)
	}
	ids := &callIDs{pending: map[string][]string{}, generated: map[string]struct{}{}}
	for i, c := range raw.Array() {
		path := fmt.Sprintf("contents[%d]", i)
		if !c.IsObject() {
			x.Tolerate(path, structure.TolerateDropped)
			continue
		}
		role := c.Get("role").String()
		parts := c.Get("parts").Array()
		switch role {
		case "", "user", "model":
		default:
			x.Tolerate(path+".role", structure.TolerateRoleAsUser)
			role = "user"
		}
		switch role {
		case "", "user":
			msgs, err := decodeUser(x, path, parts, ids)
			if err != nil {
				return fmt.Errorf("contents[%d]: %w", i, err)
			}
			prompt = append(prompt, msgs...)
		case "model":
			ap, err := decodeModel(x, path, parts, ids)
			if err != nil {
				return fmt.Errorf("contents[%d]: %w", i, err)
			}
			prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: ap})
		}
	}
	return x.Canonical.SetPrompt(prompt)
}

type callIDs struct {
	n         int
	pending   map[string][]string
	generated map[string]struct{}
}

func (c *callIDs) call(id, name string) string {
	if id == "" {
		c.n++
		id = "call_" + strconv.Itoa(c.n)
		c.generated[id] = struct{}{}
	}
	c.pending[name] = append(c.pending[name], id)
	return id
}

func (c *callIDs) response(id, name string) string {
	q := c.pending[name]
	if id != "" {
		for i, v := range q {
			if v == id {
				c.pending[name] = append(q[:i:i], q[i+1:]...)
				return id
			}
		}
		for i, v := range q {
			if _, ok := c.generated[v]; ok {
				c.pending[name] = append(q[:i:i], q[i+1:]...)
				return v
			}
		}
		return id
	}
	if len(q) == 0 {
		c.n++
		return "call_" + strconv.Itoa(c.n)
	}
	c.pending[name] = q[1:]
	return q[0]
}

func optionsWith(kv map[string]any) (map[string]json.RawMessage, error) {
	if len(kv) == 0 {
		return nil, nil
	}
	raw, err := structure.MarshalRaw(kv)
	if err != nil {
		return nil, err
	}
	return map[string]json.RawMessage{namespace: raw}, nil
}

func protoField(obj gjson.Result, camel, snake string) gjson.Result {
	if v := obj.Get(camel); v.Exists() {
		return v
	}
	return obj.Get(snake)
}

func decodeFilePart(p gjson.Result) (v4.SharedFileData, string, bool, error) {
	if d := protoField(p, "inlineData", "inline_data"); d.Exists() {
		data := structure.StdBase64(d.Get("data").String())
		return v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, protoField(d, "mimeType", "mime_type").String(), true, nil
	}
	if f := protoField(p, "fileData", "file_data"); f.Exists() {
		mt := protoField(f, "mimeType", "mime_type").String()
		uri := protoField(f, "fileUri", "file_uri").String()
		if actual, data, inline, err := structure.ParseInlineURI(uri, mt, "", "contents.parts.fileData.fileUri"); inline {
			return v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}, actual, true, err
		}
		if mt == "" {
			mt = "application/octet-stream"
		}
		return v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(uri)}, mt, true, nil
	}
	return v4.SharedFileData{}, "", false, nil
}

func decodeUser(x *structure.Exchange, path string, parts []gjson.Result, ids *callIDs) ([]composite.Message, error) {
	var tools []composite.ToolPart
	var user []composite.UserPart
	for j, p := range parts {
		switch {
		case p.Get("functionResponse").Exists():
			fr := p.Get("functionResponse")
			name := fr.Get("name").String()
			id := ids.response(fr.Get("id").String(), name)
			output, err := decodeFunctionResponse(fr)
			if err != nil {
				return nil, err
			}
			tools = append(tools, composite.ToolPart{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
				Type: v4.LanguageModelMessageToolContentTypeToolResult, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Output: output,
			}})
		case p.Get("text").Exists():
			user = append(user, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(p.Get("text").String()),
			}})
		default:
			d, mt, ok, err := decodeFilePart(p)
			if err != nil {
				return nil, err
			}
			if !ok {
				x.Tolerate(fmt.Sprintf("%s.parts[%d]", path, j), structure.TolerateDropped)
				continue
			}
			po, err := optionsWith(mediaFields(p))
			if err != nil {
				return nil, err
			}
			user = append(user, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr(mt), Data: &d, ProviderOptions: po, Filename: displayName(p),
			}})
		}
	}
	var out []composite.Message
	if len(tools) > 0 {
		out = append(out, composite.Message{Role: v4.LanguageModelMessageRoleTool, Tool: tools})
	}
	if len(user) > 0 {
		out = append(out, composite.Message{Role: v4.LanguageModelMessageRoleUser, User: user})
	}
	return out, nil
}

func decodeFunctionResponse(fr gjson.Result) (*v4.LanguageModelToolResultOutput, error) {
	resp := fr.Get("response")
	c := resp.Get("content")
	if !c.Exists() {
		c = resp
	}
	files, err := functionResponseFiles(fr.Get("parts"))
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		values := make([]map[string]any, 0, len(files)+1)
		if resp.IsObject() {
			values = append(values, map[string]any{"type": "text", "text": resp.Raw, "providerOptions": map[string]any{namespace: map[string]bool{"functionResponseObject": true}}})
		}
		raw, err := structure.MarshalRaw(append(values, files...))
		if err != nil {
			return nil, err
		}
		return &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeContent, Value: raw}, nil
	}
	if c.Type == gjson.String {
		raw, err := structure.MarshalRaw(c.Str)
		if err != nil {
			return nil, err
		}
		return &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeText, Value: raw}, nil
	}
	if !c.Exists() {
		return &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeJSON, Value: json.RawMessage("{}")}, nil
	}
	return &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeJSON, Value: json.RawMessage(c.Raw)}, nil
}

func functionResponseFiles(parts gjson.Result) ([]map[string]any, error) {
	var out []map[string]any
	for _, p := range parts.Array() {
		d, mt, ok, err := decodeFilePart(p)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		data := map[string]string{"type": "data", "data": d.Data}
		if d.Type == v4.SharedFileDataTypeURL {
			data = map[string]string{"type": "url", "url": structure.Deref(d.URL)}
		}
		item := map[string]any{"type": "file", "mediaType": mt, "data": data}
		if name := displayName(p); name != nil {
			item["filename"] = name
		}
		if opts := mediaFields(p); len(opts) > 0 {
			item["providerOptions"] = map[string]any{namespace: opts}
		}
		out = append(out, item)
	}
	return out, nil
}

func decodeModel(x *structure.Exchange, path string, parts []gjson.Result, ids *callIDs) ([]composite.AssistantPart, error) {
	var out []composite.AssistantPart
	for j, p := range parts {
		sig := p.Get("thoughtSignature").String()
		opts := mediaFields(p)
		if sig != "" && sig != skipThoughtSignature {
			opts["thoughtSignature"] = sig
		}
		var ap v4.LanguageModelMessageAssistantContent
		switch {
		case p.Get("functionCall").Exists():
			fc := p.Get("functionCall")
			name := fc.Get("name").String()
			args := fc.Get("args").Raw
			if args == "" {
				args = "{}"
			}
			ap = v4.LanguageModelMessageAssistantContent{
				Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: structure.Ptr(ids.call(fc.Get("id").String(), name)),
				ToolName: structure.Ptr(name), Input: json.RawMessage(args),
			}
		case p.Get("text").Exists():
			typ := v4.LanguageModelMessageAssistantContentTypeText
			if p.Get("thought").Bool() {
				typ = v4.LanguageModelMessageAssistantContentTypeReasoning
			}
			ap = v4.LanguageModelMessageAssistantContent{Type: typ, Text: structure.Ptr(p.Get("text").String())}
		case p.Get("executableCode").Exists():
			ap = v4.LanguageModelMessageAssistantContent{
				Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: structure.Ptr(ids.call("", "code_execution")),
				ToolName: structure.Ptr("code_execution"), Input: json.RawMessage(p.Get("executableCode").Raw), ProviderExecuted: structure.Ptr(true),
			}
		case p.Get("codeExecutionResult").Exists():
			ap = v4.LanguageModelMessageAssistantContent{
				Type: v4.LanguageModelMessageAssistantContentTypeToolResult, ToolCallID: structure.Ptr(ids.response("", "code_execution")),
				ToolName: structure.Ptr("code_execution"),
				Output:   &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeJSON, Value: json.RawMessage(p.Get("codeExecutionResult").Raw)},
			}
		case p.Get("toolCall").Exists():
			tc := p.Get("toolCall")
			opts["serverToolCallId"], opts["serverToolType"] = tc.Get("id").String(), tc.Get("toolType").String()
			args := tc.Get("args").Raw
			if args == "" {
				args = "{}"
			}
			ap = v4.LanguageModelMessageAssistantContent{
				Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: structure.Ptr(tc.Get("id").String()),
				ToolName: structure.Ptr("server:" + tc.Get("toolType").String()), Input: json.RawMessage(args), ProviderExecuted: structure.Ptr(true),
			}
		case p.Get("toolResponse").Exists():
			tr := p.Get("toolResponse")
			opts["serverToolCallId"], opts["serverToolType"] = tr.Get("id").String(), tr.Get("toolType").String()
			resp := tr.Get("response").Raw
			if resp == "" {
				resp = "{}"
			}
			ap = v4.LanguageModelMessageAssistantContent{
				Type: v4.LanguageModelMessageAssistantContentTypeToolResult, ToolCallID: structure.Ptr(tr.Get("id").String()),
				ToolName: structure.Ptr("server:" + tr.Get("toolType").String()),
				Output:   &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeJSON, Value: json.RawMessage(resp)},
			}
		default:
			d, mt, ok, err := decodeFilePart(p)
			if err != nil {
				return nil, err
			}
			if !ok {
				x.Tolerate(fmt.Sprintf("%s.parts[%d]", path, j), structure.TolerateDropped)
				continue
			}
			typ := v4.LanguageModelMessageAssistantContentTypeFile
			if p.Get("thought").Bool() {
				typ = v4.LanguageModelMessageAssistantContentTypeReasoningFile
			}
			ap = v4.LanguageModelMessageAssistantContent{Type: typ, MediaType: structure.Ptr(mt), Filename: displayName(p)}
			c := composite.AssistantPart{LanguageModelMessageAssistantContent: ap}
			if err := c.SetFileData(d); err != nil {
				return nil, err
			}
			ap = c.LanguageModelMessageAssistantContent
		}
		po, err := optionsWith(opts)
		if err != nil {
			return nil, err
		}
		ap.ProviderOptions = po
		out = append(out, composite.AssistantPart{LanguageModelMessageAssistantContent: ap})
	}
	return out, nil
}
