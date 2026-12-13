// Package rawview provides rawview primitives.
package rawview

import (
	"sort"
	"strings"
	"unicode"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

type Request struct {
	SystemPrompt jsondoc.Text

	SystemInstruction System

	SystemBlocks []Block

	Messages []Message

	Tools []Tool
}

type System struct {
	NativeCarrier string
	Blocks        []Block
}

type Message struct {
	Role      canonical.Role
	Synthetic bool
	Blocks    []Block
}

type Block struct {
	Type         canonical.ContentType
	Text         jsondoc.Text
	Reasoning    *Reasoning
	Image        *Media
	Document     *Media
	ToolCall     *ToolCall
	ToolResult   *ToolResult
	Compaction   *Compaction
	AgentMessage *AgentMessage
	ToolAddition *ToolAddition
}

type Compaction struct {
	EncryptedContent jsondoc.Text
}

type AgentMessage struct {
	Author    string
	Recipient string
	Parts     []AgentMessagePart
}

type AgentMessagePart struct {
	Type             canonical.AgentMessagePartType
	Text             jsondoc.Text
	ImageURL         string
	FileID           string
	EncryptedContent jsondoc.Text
}

type ToolAddition struct {
	Tools []Tool
}

type Reasoning struct {
	Text jsondoc.Text
}

type Media struct {
	MediaType string
	URL       string

	DataLen int

	PayloadLen int

	// URLPayload 只在 URL 是外置图片的 data URL(逗号之后是标记)时设置，是外置前的载荷。会话指纹写 URL 的前缀
	// (含逗号)与这段载荷，代替标记，结果与外置之前的完整 URL 相同。
	URLPayload []byte
}

type ToolCall struct {
	Name      string
	Arguments jsondoc.Text
	Freeform  bool
	Input     jsondoc.Text
}

// JSONArguments handles JSON arguments.
func (c *ToolCall) JSONArguments() jsondoc.Text {
	if c.Freeform && c.Arguments.IsEmpty() {
		return jsondoc.Plain(canonical.FreeformToolArguments(c.Input.String()))
	}
	return c.Arguments
}

type ToolResult struct {
	Content jsondoc.Text
	Parts   []Block
}

const toolResultPartsTextSeparator = "\n"

// NewToolResult constructs and initializes a tool result.
func NewToolResult(parts []Block, textSeparator string) *ToolResult {
	for _, part := range parts {
		if part.Type == canonical.ContentTypeImage || part.Type == canonical.ContentTypeDocument {
			return &ToolResult{Content: joinTextBlocks(parts, toolResultPartsTextSeparator), Parts: parts}
		}
	}
	return &ToolResult{Content: joinTextBlocks(parts, textSeparator)}
}

// DataURLMediaType handles data URL media type.
func DataURLMediaType(data jsondoc.Text) string {
	comma := data.IndexByte(',')
	if comma < 0 {
		return ""
	}
	head := strings.TrimLeftFunc(data.Head(comma+1), unicode.IsSpace)
	rest, ok := strings.CutPrefix(head, "data:")
	if !ok {
		return ""
	}
	mediaType, _, _ := strings.Cut(strings.TrimSuffix(rest, ","), ";")
	return mediaType
}

// ConcatText handles concat text.
func ConcatText(a, b jsondoc.Text) jsondoc.Text {
	switch {
	case a.IsEmpty():
		return b
	case b.IsEmpty():
		return a
	default:
		return jsondoc.Join([]jsondoc.Text{a, b}, "")
	}
}

// FirstText handles first text.
func FirstText(texts ...jsondoc.Text) jsondoc.Text {
	for _, text := range texts {
		if !text.IsEmpty() {
			return text
		}
	}
	return jsondoc.Text{}
}

func joinTextBlocks(blocks []Block, separator string) jsondoc.Text {
	texts := make([]jsondoc.Text, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == canonical.ContentTypeText {
			texts = append(texts, block.Text)
		}
	}
	return jsondoc.Join(texts, separator)
}

type Tool struct {
	Type        string
	Name        string
	Description string
	Parameters  []Field

	ParametersChars int64
	Config          []Field

	Tools []Tool

	FormatDefinition *string
}

func formatDefinition(config map[string]any) *string {
	format, ok := config["format"].(map[string]any)
	if !ok {
		return nil
	}
	definition, ok := format["definition"].(string)
	if !ok {
		return nil
	}
	return &definition
}

type Field struct {
	Key      string
	Value    string
	IsString bool
}

// MediaFromData handles media from data.
func MediaFromData(mediaType, url, data string) *Media {
	return MediaFromText(mediaType, url, jsondoc.Plain(data))
}

// MediaFromText handles media from text.
func MediaFromText(mediaType, url string, data jsondoc.Text) *Media {
	return MediaFromTextWithRef(mediaType, url, data, nil)
}

// MediaFromTextWithRef 构造媒体视图；当 ref 非 nil（转换路径外置图片，设计文档 §6.5）时，
// PayloadLen 沿用 ref.PayloadLen，确保会话指纹与外置前逐字节一致。
func MediaFromTextWithRef(mediaType, url string, data jsondoc.Text, ref *canonical.ImageRef) *Media {
	n := data.Len()
	payload := n
	prefixLen := 0
	if idx := data.IndexByte(','); idx >= 0 {
		prefixLen = idx + 1
		payload = n - prefixLen
	}
	// 外置标记在 data 字段里时，长度按外置前的载荷计算；标记在 URL 里(data URL 形式)时 data 为空，不改它。
	if ref != nil && n > 0 {
		payload = ref.PayloadLen
		if payload <= 0 {
			n = 0
			payload = 0
		} else {
			n = prefixLen + payload
		}
	}
	return &Media{MediaType: mediaType, URL: url, DataLen: n, PayloadLen: payload}
}

// MediaFromImage 从 canonical.ImageContent 构造媒体视图，外置图片（Ref != nil）时保留原始 PayloadLen。
// 外置图片的媒体类型取客户端声明的值(Ref.DeclaredMediaType)，不取外置时按识别结果填写的值，视图与未外置时相同。
func MediaFromImage(img *canonical.ImageContent) *Media {
	if img == nil {
		return nil
	}
	mediaType := img.MediaType
	if img.Ref != nil {
		mediaType = img.Ref.DeclaredMediaType
	}
	media := MediaFromTextWithRef(mediaType, img.URL, jsondoc.Plain(img.Data), img.Ref)
	if img.Ref != nil && strings.HasPrefix(img.URL, "data:") && strings.HasSuffix(img.URL, ","+img.Ref.Marker) {
		media.URLPayload = img.Ref.Payload
	}
	return media
}

// ProjectSystemInstruction handles project system instruction.
func (r *Request) ProjectSystemInstruction() {
	if r == nil {
		return
	}
	blocks := append([]Block(nil), r.SystemInstruction.Blocks...)
	if len(blocks) == 0 && len(r.SystemBlocks) > 0 {
		blocks = append(blocks, r.SystemBlocks...)
	}
	if len(blocks) == 0 && (!r.SystemPrompt.IsEmpty() || r.SystemInstruction.NativeCarrier != "") {
		blocks = []Block{{Type: canonical.ContentTypeText, Text: r.SystemPrompt}}
	}
	if len(blocks) == 0 {
		return
	}
	if r.SystemInstruction.NativeCarrier == "" {
		r.SystemInstruction.NativeCarrier = "synthetic"
	}
	for _, msg := range r.Messages {
		if msg.Role == canonical.RoleSystemInstruction && msg.Synthetic {
			return
		}
	}
	r.Messages = append([]Message{{Role: canonical.RoleSystemInstruction, Synthetic: true, Blocks: blocks}}, r.Messages...)
}

// FromCanonical handles from canonical.
func FromCanonical(req *canonical.Request) *Request {
	if req == nil {
		return &Request{}
	}
	out := &Request{
		SystemPrompt: jsondoc.Plain(req.SystemPrompt),
		SystemInstruction: System{
			NativeCarrier: req.SystemInstruction.NativeCarrier,
			Blocks:        blocksFromCanonical(req.SystemInstruction.Blocks),
		},
		SystemBlocks: blocksFromCanonical(req.SystemBlocks),
	}
	if len(req.Messages) > 0 {
		out.Messages = make([]Message, 0, len(req.Messages))
		for _, msg := range req.Messages {
			out.Messages = append(out.Messages, Message{Role: msg.Role, Synthetic: msg.Synthetic, Blocks: blocksFromCanonical(msg.Content)})
		}
	}
	out.Tools = toolsFromCanonical(req.Tools)
	return out
}

func toolsFromCanonical(tools []canonical.Tool) []Tool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]Tool, 0, len(tools))
	for _, tool := range tools {
		out = append(out, Tool{
			Type:             tool.Type,
			Name:             tool.Name,
			Description:      tool.Description,
			Parameters:       FieldsFromMap(tool.Parameters),
			ParametersChars:  MapChars(tool.Parameters),
			Config:           FieldsFromMap(tool.Config),
			Tools:            toolsFromCanonical(tool.Tools),
			FormatDefinition: formatDefinition(tool.Config),
		})
	}
	return out
}

func blocksFromCanonical(blocks []canonical.ContentBlock) []Block {
	if len(blocks) == 0 {
		return nil
	}
	out := make([]Block, 0, len(blocks))
	for _, block := range blocks {
		view := Block{Type: block.Type, Text: jsondoc.Plain(block.Text)}
		if block.Reasoning != nil {
			view.Reasoning = &Reasoning{Text: jsondoc.Plain(block.Reasoning.Text)}
		}
		if block.Image != nil {
			view.Image = MediaFromImage(block.Image)
		}
		if block.Document != nil {
			view.Document = MediaFromData(block.Document.MediaType, block.Document.URL, block.Document.Data)
		}
		if block.ToolCall != nil {
			view.ToolCall = &ToolCall{
				Name:      block.ToolCall.Name,
				Arguments: jsondoc.Plain(block.ToolCall.Arguments),
				Freeform:  block.ToolCall.Freeform,
				Input:     jsondoc.Plain(block.ToolCall.Input),
			}
		}
		if block.ToolResult != nil {
			view.ToolResult = &ToolResult{Content: jsondoc.Plain(block.ToolResult.Content), Parts: blocksFromCanonical(block.ToolResult.Parts)}
		}
		if block.Compaction != nil {
			view.Compaction = &Compaction{EncryptedContent: jsondoc.Plain(block.Compaction.EncryptedContent)}
		}
		if block.AgentMessage != nil {
			view.AgentMessage = agentMessageFromCanonical(block.AgentMessage)
		}
		if block.ToolAddition != nil {
			view.ToolAddition = &ToolAddition{Tools: toolsFromCanonical(block.ToolAddition.Tools)}
		}
		out = append(out, view)
	}
	return out
}

func agentMessageFromCanonical(message *canonical.AgentMessageContent) *AgentMessage {
	out := &AgentMessage{Author: message.Author, Recipient: message.Recipient}
	if len(message.Parts) > 0 {
		out.Parts = make([]AgentMessagePart, 0, len(message.Parts))
		for _, part := range message.Parts {
			out.Parts = append(out.Parts, AgentMessagePart{
				Type:             part.Type,
				Text:             jsondoc.Plain(part.Text),
				ImageURL:         part.ImageURL,
				FileID:           part.FileID,
				EncryptedContent: jsondoc.Plain(part.EncryptedContent),
			})
		}
	}
	return out
}

// FieldsFromMap handles fields from map.
func FieldsFromMap(m map[string]any) []Field {
	if len(m) == 0 {
		return nil
	}
	out := make([]Field, 0, len(m))
	for key, value := range m {
		s, isString := value.(string)
		out = append(out, Field{Key: key, Value: s, IsString: isString})
	}
	SortFields(out)
	return out
}

// SortFields handles sort fields.
func SortFields(fields []Field) {
	sort.Slice(fields, func(i, j int) bool { return fields[i].Key < fields[j].Key })
}

// UserText handles user text.
func (m Message) UserText() jsondoc.Text {
	for _, block := range m.Blocks {
		if block.Type == canonical.ContentTypeText && !block.Text.IsBlank() {
			return block.Text
		}
	}
	return jsondoc.Text{}
}
