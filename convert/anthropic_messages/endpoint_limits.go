// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	VertexAnthropicMessagesEndpoint    = "google.conversation.anthropic_messages.create~vertex"
	VertexAnthropicCountTokensEndpoint = "google.token_count.create~vertex_anthropic"
	DefaultVertexAnthropicVersion      = "vertex-2023-10-16"
)

func IsVertexEndpoint(endpoint string) bool {
	return endpoint == VertexAnthropicMessagesEndpoint || endpoint == VertexAnthropicCountTokensEndpoint
}

var claudeSnapshotHyphenRe = regexp.MustCompile(`^(claude-[a-z0-9.-]+)-(\d{8})$`)

// NormalizeVertexClaudeModelID handles normalize vertex claude model ID.
func NormalizeVertexClaudeModelID(model string, countTokens bool) string {
	m := strings.TrimSpace(model)
	if countTokens {
		m = strings.TrimSuffix(m, "@default")
		if base, snap, ok := strings.Cut(m, "@"); ok && len(snap) == 8 {
			allDigits := true
			for _, r := range snap {
				if !unicode.IsDigit(r) {
					allDigits = false
					break
				}
			}
			if allDigits {
				return base + "-" + snap
			}
		}
		if idx := strings.IndexByte(m, '@'); idx > 0 {
			return m[:idx]
		}
		return m
	}
	if sub := claudeSnapshotHyphenRe.FindStringSubmatch(m); sub != nil {
		return sub[1] + "@" + sub[2]
	}
	return m
}

type endpointLimits struct {
	source string

	contentBlocks []string

	toolResultBlocks []string

	// imageSourcesChecked 与 imageFormatsChecked 表示转换期按目录 x-cchp-imageInput 的 sources、formats 检查图片(§2.2)。
	// 只有原来在转换期检查图片来源或媒体类型的端点打开，数值改由目录提供；其他端点的图片限制只用于图片预处理，
	// 转换期不新增报错：预处理关闭或媒体处理不可用时图片原样发出，客户端收到的是上游的原始错误(§5.5)。
	imageSourcesChecked bool
	imageFormatsChecked bool

	documentSourceTypes []string

	unsupportedServerTools []string

	noStrictTools bool

	vertexEnvelope            bool
	vertexCountTokensEnvelope bool

	noMidTurnSystem bool

	noToolChoiceNone bool
	noToolChoiceAny  bool

	toolDescriptionRequired bool

	toolResultContentRequired bool
	toolPropertiesRequired    bool
	toolRequiredArray         bool
}

var narrowerEndpoints = map[string]*endpointLimits{
	"xai.conversation.anthropic_messages.create": {
		source:                    "https://api.x.ai/api-docs/openapi.json#/components/schemas/MessageRequest",
		contentBlocks:             []string{"text", "image", "tool_use", "tool_result", "redacted_thinking", "thinking"},
		toolResultBlocks:          []string{"text", "image"},
		imageSourcesChecked:       true,
		imageFormatsChecked:       true,
		noToolChoiceNone:          true,
		toolDescriptionRequired:   true,
		toolPropertiesRequired:    true,
		toolRequiredArray:         true,
		toolResultContentRequired: true,
	},
	"ollama.conversation.anthropic_messages.create": {
		source:              "https://docs.ollama.com/api/anthropic-compatibility",
		contentBlocks:       []string{"text", "image", "tool_use", "tool_result", "thinking"},
		toolResultBlocks:    []string{"text", "image"},
		imageSourcesChecked: true,
		imageFormatsChecked: true,
		noToolChoiceNone:    true,
	},
	VertexAnthropicMessagesEndpoint: {
		source: "https://platform.claude.com/docs/en/build-with-claude/claude-on-vertex-ai",
		contentBlocks: []string{
			"text", "image", "document", "tool_use", "tool_result", "redacted_thinking", "thinking",
			"server_tool_use", "web_search_tool_result", "bash_code_execution_tool_result",
			"text_editor_code_execution_tool_result", "compaction",
		},
		toolResultBlocks:       []string{"text", "image", "document", "tool_reference"},
		imageSourcesChecked:    true,
		documentSourceTypes:    []string{"base64", "text", "content"},
		unsupportedServerTools: []string{"code_execution", "web_fetch", "advisor"},
		noStrictTools:          true,
		vertexEnvelope:         true,
	},
	VertexAnthropicCountTokensEndpoint: {
		source: "https://platform.claude.com/docs/en/build-with-claude/claude-on-vertex-ai#count-tokens",
		contentBlocks: []string{
			"text", "image", "document", "tool_use", "tool_result", "redacted_thinking", "thinking",
			"server_tool_use", "web_search_tool_result", "bash_code_execution_tool_result",
			"text_editor_code_execution_tool_result", "compaction",
		},
		toolResultBlocks:          []string{"text", "image", "document", "tool_reference"},
		imageSourcesChecked:       true,
		documentSourceTypes:       []string{"base64", "text", "content"},
		unsupportedServerTools:    []string{"code_execution", "web_fetch", "advisor"},
		noStrictTools:             true,
		vertexCountTokensEnvelope: true,
	},
	"dashscope.conversation.anthropic_messages.create": {
		source:                 "https://help.aliyun.com/zh/model-studio/claude-code",
		contentBlocks:          []string{"text", "image", "tool_use", "tool_result", "thinking"},
		toolResultBlocks:       []string{"text", "image"},
		imageSourcesChecked:    true,
		unsupportedServerTools: []string{"web_search", "web_fetch", "code_execution", "bash", "text_editor", "computer", "advisor"},
		noStrictTools:          true,
		noMidTurnSystem:        true,
	},
	"deepseek.conversation.anthropic_messages.create": {
		source:                 "https://api-docs.deepseek.com/guides/anthropic_api",
		contentBlocks:          []string{"text", "tool_use", "tool_result", "thinking"},
		toolResultBlocks:       []string{"text"},
		unsupportedServerTools: []string{"web_search", "web_fetch", "code_execution", "bash", "text_editor", "computer", "advisor"},
		noStrictTools:          true,
		noMidTurnSystem:        true,
	},
	"minimax.conversation.anthropic_messages.create": {
		source:              "https://platform.minimaxi.com/docs/api-reference/text-chat-anthropic",
		contentBlocks:       []string{"text", "image", "tool_use", "tool_result", "thinking"},
		toolResultBlocks:    []string{"text", "image"},
		imageSourcesChecked: true,
		noToolChoiceNone:    true,
	},
	"hunyuan.conversation.anthropic_messages.create": {
		source:           "https://cloud.tencent.com/document/product/1729/127293",
		contentBlocks:    []string{"text", "thinking", "tool_use", "tool_result"},
		toolResultBlocks: []string{"text"},
	},
	"tokenhub.conversation.anthropic_messages.create": {
		source:           "https://cloud.tencent.com/document/product/1823/135874",
		contentBlocks:    []string{"text", "image", "document", "thinking", "redacted_thinking", "tool_use", "tool_result"},
		toolResultBlocks: []string{"text", "image", "document"},
	},
	"siliconflow.conversation.anthropic_messages.create": {
		source:              "https://docs.siliconflow.cn/docs/api/messages-post",
		contentBlocks:       []string{"text", "image", "thinking", "tool_use", "tool_result"},
		toolResultBlocks:    []string{"text", "image"},
		imageFormatsChecked: true,
		noToolChoiceAny:     true,
	},
}

func (l *endpointLimits) auditNoToolChoiceNone(x *structure.Exchange) {
	x.AuditLossy("$.tool_choice", "the endpoint has no tool_choice none ("+l.source+"); the tools called in the history stay declared, tool_choice is not sent and the model may still call a tool")
}

func (l *endpointLimits) unsupported(x *structure.Exchange, field, what string) error {
	return &structure.UnsupportedError{Field: field, Reason: what + " cannot be sent to " + x.Call.Endpoint + " (" + l.source + ")"}
}

func (l *endpointLimits) applyToMessages(x *structure.Exchange, messages []message) error {
	for i := range messages {
		blocks, ok := messages[i].Content.([]block)
		if !ok {
			continue
		}
		for j := range blocks {
			b := &blocks[j]
			path := fmt.Sprintf("$.messages[%d].content[%d]", i, j)
			switch {
			case b.Type == "document" && !slices.Contains(l.contentBlocks, "document"):
				text, ok := documentText(b.Source)
				if !ok || !slices.Contains(l.contentBlocks, "text") {
					return l.unsupported(x, "file", "a document that is not plain text")
				}
				titled := b.Title != nil && *b.Title != ""
				*b = block{Type: "text", Text: &text, CacheControl: b.CacheControl}
				if titled {
					x.AuditLossy(path, "the endpoint has no document block; the plain-text document is sent as a text block and its title is not sent")
				} else {
					x.AuditTransformed(path, "the endpoint has no document block; the plain-text document is sent as a text block")
				}
			case !slices.Contains(l.contentBlocks, b.Type):
				return l.unsupported(x, "messages", "a "+b.Type+" content block")
			}
			if b.Type == "image" {
				if err := l.checkImage(x, b.Source); err != nil {
					return err
				}
			}
			if b.Type == "document" && l.documentSourceTypes != nil {
				if typ, _ := sourceField(b.Source, "type"); !slices.Contains(l.documentSourceTypes, typ) {
					return l.unsupported(x, "file", "a document with a "+typ+" source")
				}
			}
			if b.Type != "tool_result" {
				continue
			}
			nested, ok := b.Content.([]block)
			if !ok {
				if b.Content == nil && l.toolResultContentRequired {
					b.Content = ""
				}
				continue
			}
			for k := range nested {
				if nested[k].Type == "tool_reference" && !slices.Contains(l.toolResultBlocks, "tool_reference") && slices.Contains(l.toolResultBlocks, "text") {
					text := "[tool_reference: " + nested[k].ToolName + "]"
					nested[k] = block{Type: "text", Text: &text, CacheControl: nested[k].CacheControl}
					x.AuditTransformed(fmt.Sprintf("%s.content[%d]", path, k), "the endpoint has no tool_reference block; the tool reference is sent as a text block")
					continue
				}
				if !slices.Contains(l.toolResultBlocks, nested[k].Type) {
					return l.unsupported(x, "tool_result", "a "+nested[k].Type+" block inside a tool result")
				}
				if nested[k].Type == "image" {
					if err := l.checkImage(x, nested[k].Source); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// endpointImageInput 从端点目录读取 x-cchp-imageInput；端点未登记或未声明图片限制时返回 nil。
func endpointImageInput(endpoint string) *catgen.ImageInputLimits {
	ep, ok := catalog.Endpoint(endpoint)
	if !ok {
		return nil
	}
	return ep.ImageInput
}

// checkImage 按目录的 sources 与 formats 校验单张图片，只检查端点原来在转换期检查的那一项，报错文案不变(§2.2)。
func (l *endpointLimits) checkImage(x *structure.Exchange, source any) error {
	img := endpointImageInput(x.Call.Endpoint)
	if img == nil {
		return nil
	}
	typ, _ := sourceField(source, "type")
	if l.imageSourcesChecked && len(img.Sources) > 0 && !slices.Contains(img.Sources, catgen.ImageInputSource(typ)) {
		return l.unsupported(x, "file", "an image with a "+typ+" source")
	}
	if !l.imageFormatsChecked || len(img.Formats) == 0 || typ != "base64" {
		return nil
	}
	if mediaType, _ := sourceField(source, "media_type"); !slices.Contains(img.Formats, mediaType) {
		return l.unsupported(x, "file", "an image of media type "+mediaType)
	}
	return nil
}

func sourceField(source any, name string) (string, bool) {
	switch s := source.(type) {
	case map[string]any:
		v, ok := s[name].(string)
		return v, ok
	case map[string]string:
		v, ok := s[name]
		return v, ok
	}
	return "", false
}

func documentText(source any) (string, bool) {
	if typ, _ := sourceField(source, "type"); typ != "text" {
		return "", false
	}
	return sourceField(source, "data")
}

func (l *endpointLimits) applyToTool(t tool) (tool, bool, error) {
	changed := false
	if l.toolDescriptionRequired && t.Description == nil {
		t.Description, changed = structure.Ptr(""), true
	}
	if l.toolPropertiesRequired && !gjson.GetBytes(t.InputSchema, "properties").Exists() {
		schema, err := sjson.SetRawBytes(t.InputSchema, "properties", []byte("{}"))
		if err != nil {
			return t, false, err
		}
		t.InputSchema, changed = schema, true
	}
	if l.toolRequiredArray {
		if reqField := gjson.GetBytes(t.InputSchema, "required"); reqField.Exists() && !reqField.IsArray() {
			schema, err := sjson.SetRawBytes(t.InputSchema, "required", []byte("[]"))
			if err != nil {
				return t, false, err
			}
			t.InputSchema, changed = schema, true
		}
	}
	return t, changed, nil
}

func (l *endpointLimits) auditTools(x *structure.Exchange, filled int) {
	if filled == 0 {
		return
	}
	var fields []string
	if l.toolDescriptionRequired {
		fields = append(fields, "description")
	}
	if l.toolPropertiesRequired {
		fields = append(fields, "input_schema.properties")
	}
	if l.toolRequiredArray {
		fields = append(fields, "input_schema.required")
	}
	x.AuditTransformed("$.tools", fmt.Sprintf("the endpoint requires %s on every tool; %d tool(s) got an empty value", strings.Join(fields, " and "), filled))
}

func FitsEndpoint(endpoint string, body []byte) bool {
	l := narrowerEndpoints[endpoint]
	if l == nil {
		return true
	}
	return fitsEndpointBytesFast(endpoint, l, body)
}

func fitsEndpointGJSON(endpoint string, doc gjson.Result) bool {
	l := narrowerEndpoints[endpoint]
	if l == nil {
		return true
	}
	img := endpointImageInput(endpoint)
	if l.vertexEnvelope {
		if doc.Get("model").Exists() || doc.Get("anthropic_version").String() == "" {
			return false
		}
	}
	if l.vertexCountTokensEnvelope {
		if doc.Get("anthropic_version").String() == "" || strings.Contains(doc.Get("model").String(), "@") {
			return false
		}
	}
	if l.noToolChoiceNone && doc.Get("tool_choice.type").String() == "none" {
		return false
	}
	if l.noToolChoiceAny && doc.Get("tool_choice.type").String() == "any" {
		return false
	}
	fits := true
	doc.Get("tools").ForEach(func(_, t gjson.Result) bool {
		custom := t.Get("type").String()
		if custom != "" && custom != "custom" {
			for _, prefix := range l.unsupportedServerTools {
				if custom == prefix || strings.HasPrefix(custom, prefix+"_") {
					fits = false
					return false
				}
			}
			return true
		}
		if l.noStrictTools && t.Get("strict").Exists() {
			fits = false
			return false
		}
		reqField := t.Get("input_schema.required")
		fits = (!l.toolDescriptionRequired || t.Get("description").Exists()) &&
			(!l.toolPropertiesRequired || t.Get("input_schema.properties").Exists()) &&
			(!l.toolRequiredArray || !reqField.Exists() || reqField.IsArray())
		return fits
	})
	if !fits {
		return false
	}
	doc.Get("messages").ForEach(func(_, m gjson.Result) bool {
		if l.noMidTurnSystem && m.Get("role").String() == "system" {
			fits = false
			return false
		}
		content := m.Get("content")
		if !content.IsArray() {
			return true
		}
		content.ForEach(func(_, b gjson.Result) bool {
			fits = l.fitsBlock(img, b)
			return fits
		})
		return fits
	})
	return fits
}

func (l *endpointLimits) fitsBlock(img *catgen.ImageInputLimits, b gjson.Result) bool {
	kind := b.Get("type").String()
	if !slices.Contains(l.contentBlocks, kind) {
		return false
	}
	switch kind {
	case "image":
		return l.fitsImageLimits(img, b.Get("source"))
	case "document":
		if l.documentSourceTypes != nil && !slices.Contains(l.documentSourceTypes, b.Get("source.type").String()) {
			return false
		}
	case "tool_result":
		content := b.Get("content")
		if !content.Exists() {
			return !l.toolResultContentRequired
		}
		fits := true
		if content.IsArray() {
			content.ForEach(func(_, nested gjson.Result) bool {
				nestedKind := nested.Get("type").String()
				fits = slices.Contains(l.toolResultBlocks, nestedKind) && (nestedKind != "image" || l.fitsImageLimits(img, nested.Get("source")))
				return fits
			})
		}
		return fits
	}
	return true
}

// fitsImageLimits 按端点目录的 x-cchp-imageInput 检查单张图片是否满足来源与媒体类型要求，与 checkImage 检查相同的项。
func (l *endpointLimits) fitsImageLimits(img *catgen.ImageInputLimits, source gjson.Result) bool {
	if img == nil {
		return true
	}
	typ := source.Get("type").String()
	if l.imageSourcesChecked && len(img.Sources) > 0 && !slices.Contains(img.Sources, catgen.ImageInputSource(typ)) {
		return false
	}
	return !l.imageFormatsChecked || len(img.Formats) == 0 || typ != "base64" || slices.Contains(img.Formats, source.Get("media_type").String())
}

var vertexRejectedBetaPrefixes = []string{
	"structured-outputs-",
	"effort-",
	"files-api-",
	"mcp-client-",
	"token-counting-",
}

// FilterEndpointBetas handles filter endpoint betas.
func FilterEndpointBetas(endpoint string, betas []string) []string {
	return filterEndpointBetas(endpoint, betas)
}

func filterEndpointBetas(endpoint string, betas []string) []string {
	if !IsVertexEndpoint(endpoint) {
		return betas
	}
	out := make([]string, 0, len(betas))
	for _, b := range betas {
		trimmed := strings.ToLower(strings.TrimSpace(b))
		if trimmed == "" {
			continue
		}
		rejected := false
		for _, prefix := range vertexRejectedBetaPrefixes {
			if strings.HasPrefix(trimmed, prefix) {
				rejected = true
				break
			}
		}
		if !rejected {
			out = append(out, b)
		}
	}
	return out
}

func applyVertexAnthropicEnvelope(x *structure.Exchange) error {
	ver := DefaultVertexAnthropicVersion
	for _, path := range []string{
		"providerOptions.googleVertex.anthropicVersion",
		"providerOptions.vertex.anthropicVersion",
		"providerOptions." + namespace + ".anthropicVersion",
		"providerOptions." + namespace + ".anthropic_version",
	} {
		if v := x.Canonical.Get(path); v.Type == gjson.String && strings.TrimSpace(v.Str) != "" {
			ver = strings.TrimSpace(v.Str)
			break
		}
	}
	if err := x.Wire.Set("anthropic_version", ver); err != nil {
		return err
	}
	if x.Call.Streaming {
		if err := x.Wire.Set("stream", true); err != nil {
			return err
		}
	}

	for _, path := range []string{
		"providerOptions.googleVertex.labels",
		"providerOptions.vertex.labels",
		"providerOptions." + namespace + ".labels",
	} {
		labels := x.Canonical.Get(path)
		if !labels.IsObject() {
			continue
		}
		encoded, dropped := encodeVertexAnthropicLabelsHeader(labels)
		if dropped > 0 {
			x.AuditLossy("labels", fmt.Sprintf("%d label entry/entries exceeded Vertex Claude X-Vertex-AI-Labels constraints (max 32) and were omitted", dropped))
		}
		if encoded != "" {
			x.Wire.Header.Set("X-Vertex-AI-Labels", encoded)
		}
		break
	}
	return nil
}

func encodeVertexAnthropicLabelsHeader(labels gjson.Result) (string, int) {
	out := map[string]string{}
	var keys []string
	labels.ForEach(func(k, _ gjson.Result) bool {
		keys = append(keys, k.String())
		return true
	})
	slices.Sort(keys)
	dropped := 0
	for _, k := range keys {
		v := labels.Get(k).String()
		if len(out) >= 32 || !validVertexAnthropicLabelKey(k) || !validVertexAnthropicLabelValue(v) {
			dropped++
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return "", dropped
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return "", dropped
	}
	return base64.StdEncoding.EncodeToString(raw), dropped
}

func validVertexAnthropicLabelKey(k string) bool {
	if k == "" || utf8.RuneCountInString(k) > 63 {
		return false
	}
	for i, r := range k {
		if (i == 0 && !unicode.IsLower(r)) || (i > 0 && !unicode.IsLower(r) && !unicode.IsDigit(r) && r != '_' && r != '-') {
			return false
		}
	}
	return true
}

func validVertexAnthropicLabelValue(v string) bool {
	if utf8.RuneCountInString(v) > 63 {
		return false
	}
	for _, r := range v {
		if !unicode.IsLower(r) && !unicode.IsDigit(r) && r != '_' && r != '-' {
			return false
		}
	}
	return true
}
