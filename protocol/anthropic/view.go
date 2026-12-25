package anthropic

import (
	"net/http"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

var _ protocol.RequestViewReader = (*Adapter)(nil)

var anthropicViewRootSpec = jsonfacts.Names("system", "messages", "tools")

// ReadRequestView handles read request view.
func (a *Adapter) ReadRequestView(body []byte, headers http.Header) *rawview.Request {
	return a.ReadRequestDocView(protocol.DocRoot(body), headers)
}

// ReadRequestDocView handles read request doc view.
func (a *Adapter) ReadRequestDocView(root jsondoc.Value, _ http.Header) *rawview.Request {
	f := jsonfacts.CollectDoc(root, anthropicViewRootSpec)
	view := &rawview.Request{}
	readAnthropicSystemView(view, &f)
	rawview.ElementsOf(f.Get("messages"), func(message jsondoc.Value) bool {
		view.Messages = append(view.Messages, anthropicMessageView(message))
		return true
	})
	rawview.ElementsOf(f.Get("tools"), func(tool jsondoc.Value) bool {
		view.Tools = append(view.Tools, anthropicToolView(tool))
		return true
	})
	view.ProjectSystemInstruction()
	return view
}

// UnknownRequestDocMembers handles unknown request doc members.
func (a *Adapter) UnknownRequestDocMembers(root jsondoc.Value) []string {
	return jsonfacts.UnknownMemberNamesDoc(root, knownAnthropicMessagesRequestKey)
}

func readAnthropicSystemView(view *rawview.Request, f *jsonfacts.DocFields) {
	switch f.Kind("system") {
	case jsondoc.Missing:
		return
	case jsondoc.String, jsondoc.Null:

		text := f.Text("system")
		view.SystemPrompt = text
		view.SystemInstruction = rawview.System{
			NativeCarrier: "system",
			Blocks:        []rawview.Block{{Type: canonical.ContentTypeText, Text: text}},
		}
		return
	}
	system := f.Get("system")
	if !anthropicBlocksDecodable(system) {
		return
	}
	rawview.ElementsOf(system, func(block jsondoc.Value) bool {
		bf := jsonfacts.CollectDoc(block, anthropicContentBlockSpec)
		if rawview.StringOf(bf.Get("type")) != "text" {
			return true
		}
		text := rawview.Block{Type: canonical.ContentTypeText, Text: bf.Text("text")}
		view.SystemBlocks = append(view.SystemBlocks, text)
		view.SystemInstruction.Blocks = append(view.SystemInstruction.Blocks, text)
		view.SystemInstruction.NativeCarrier = "system"
		return true
	})
}

func anthropicBlocksDecodable(v jsondoc.Value) bool {
	if v.Kind() == jsondoc.Null {
		return true
	}
	if !v.IsArray() {
		return false
	}
	_, err := jsonfacts.EachElementDoc(v, validateAnthropicBlockDoc)
	return err == nil
}

func validateAnthropicBlockDoc(block jsondoc.Value) error {
	if err := jsonfacts.ObjectElementDoc(block); err != nil {
		return err
	}
	bf, err := jsonfacts.ValidateDoc(block, anthropicContentBlockSpec)
	if err != nil {
		return err
	}
	_, err = jsonfacts.ValidateDoc(bf.Get("source"), anthropicSourceSpec)
	return err
}

func anthropicMessageView(message jsondoc.Value) rawview.Message {
	mf := jsonfacts.CollectDoc(message, anthropicMessageSpec)
	msg := rawview.Message{Role: canonical.Role(rawview.StringOf(mf.Get("role")))}
	if kind := mf.Kind("content"); kind == jsondoc.String || kind == jsondoc.Null {
		msg.Blocks = []rawview.Block{{Type: canonical.ContentTypeText, Text: mf.Text("content")}}
		return msg
	}
	rawview.ElementsOf(mf.Get("content"), func(block jsondoc.Value) bool {
		msg.Blocks = append(msg.Blocks, anthropicBlockView(block))
		return true
	})
	if msg.Role == canonical.RoleSystem && len(msg.Blocks) == 0 {
		clearAt := strings.TrimSpace(rawview.StringOf(mf.Get("clear_at")))
		effort := ""
		if oc := mf.Get("output_config"); oc.Kind() == jsondoc.Object {
			ocf := jsonfacts.CollectDoc(oc, anthropicOutputConfigSpec)
			effort = strings.TrimSpace(rawview.StringOf(ocf.Get("effort")))
		}
		if clearAt != "" || effort != "" {
			msg.Blocks = []rawview.Block{{Type: ContentTypeSystemOptions}}
		}
	}
	return msg
}

func anthropicBlockView(block jsondoc.Value) rawview.Block {
	bf := jsonfacts.CollectDoc(block, anthropicContentBlockSpec)
	blockType := rawview.StringOf(bf.Get("type"))
	switch blockType {
	case "text":
		return rawview.Block{Type: canonical.ContentTypeText, Text: bf.Text("text")}
	case "thinking":
		text := rawview.FirstText(bf.Text("thinking"), bf.Text("text"))
		return rawview.Block{Type: canonical.ContentTypeReasoning, Text: text, Reasoning: &rawview.Reasoning{Text: text}}
	case "redacted_thinking":
		return rawview.Block{Type: canonical.ContentTypeReasoning, Reasoning: &rawview.Reasoning{}}
	case "image":
		return rawview.Block{Type: canonical.ContentTypeImage, Image: anthropicSourceView(bf.Get("source"))}
	case "document":
		return rawview.Block{Type: canonical.ContentTypeDocument, Document: anthropicSourceView(bf.Get("source"))}
	case "tool_use":
		return rawview.Block{Type: canonical.ContentTypeToolCall, ToolCall: &rawview.ToolCall{
			Name:      rawview.StringOf(bf.Get("name")),
			Arguments: jsondoc.Plain(rawview.RawTextOf(bf.Get("input"))),
		}}
	case "tool_result":
		return rawview.Block{Type: canonical.ContentTypeToolResult, ToolResult: anthropicToolResultView(&bf)}
	case blockWebSearchToolResult, blockWebFetchToolResult:

		return rawview.Block{Type: canonical.ContentTypeServerToolResult}
	case blockServerToolUse:
		if serverToolKindOfName(rawview.StringOf(bf.Get("name"))) != "" {
			return rawview.Block{Type: canonical.ContentTypeServerToolCall}
		}
		return rawview.Block{Type: canonical.ContentType(blockType), Text: bf.Text("text")}
	default:
		return rawview.Block{Type: canonical.ContentType(blockType), Text: bf.Text("text")}
	}
}

func anthropicSourceView(source jsondoc.Value) *rawview.Media {
	sf := jsonfacts.CollectDoc(source, anthropicSourceSpec)
	sourceType := rawview.StringOf(sf.Get("type"))
	url := ""
	var data jsondoc.Text
	if sourceType == "url" {
		url = rawview.StringOf(sf.Get("url"))
	}
	if sourceType == "base64" {
		data = sf.Text("data")
	}
	return rawview.MediaFromText(rawview.StringOf(sf.Get("media_type")), url, data)
}

func anthropicToolResultView(bf *jsonfacts.DocFields) *rawview.ToolResult {
	switch bf.Kind("content") {
	case jsondoc.Missing:
		return rawview.NewToolResult(nil, "\n")
	case jsondoc.String, jsondoc.Null:
		return rawview.NewToolResult([]rawview.Block{{Type: canonical.ContentTypeText, Text: bf.Text("content")}}, "\n")
	}
	content := bf.Get("content")
	if !anthropicBlocksDecodable(content) {
		return rawview.NewToolResult(nil, "\n")
	}
	var parts []rawview.Block
	rawview.ElementsOf(content, func(inner jsondoc.Value) bool {
		inf := jsonfacts.CollectDoc(inner, anthropicContentBlockSpec)
		switch rawview.StringOf(inf.Get("type")) {
		case "text", "image", "document":
			parts = append(parts, anthropicBlockView(inner))
		}
		return true
	})
	return rawview.NewToolResult(parts, "\n")
}

func anthropicToolView(tool jsondoc.Value) rawview.Tool {
	tf := jsonfacts.CollectDoc(tool, anthropicToolSpec)
	toolType := strings.TrimSpace(rawview.StringOf(tf.Get("type")))
	schema := tf.Get("input_schema")
	if toolType == "" && schema.IsObject() {
		toolType = "function"
	}
	var config []rawview.Field
	if !jsonfacts.IsNullOrMissingDoc(tf.Get("max_uses")) {
		config = append(config, rawview.Field{Key: "max_uses"})
	}
	for _, key := range []string{"allowed_domains", "blocked_domains", "allowed_callers", "user_location"} {
		if rawview.NonEmptyContainerOf(tf.Get(key)) {
			config = append(config, rawview.Field{Key: key})
		}
	}
	for _, key := range []string{"defer_loading", "strict"} {
		if !jsonfacts.IsNullOrMissingDoc(tf.Get(key)) {
			config = append(config, rawview.Field{Key: key})
		}
	}
	rawview.SortFields(config)
	return rawview.Tool{
		Type:            toolType,
		Name:            rawview.StringOf(tf.Get("name")),
		Description:     rawview.StringOf(tf.Get("description")),
		Parameters:      rawview.SchemaFieldsOf(schema),
		ParametersChars: rawview.SchemaCharsOf(schema),
		Config:          config,
	}
}
