package openairesponses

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

var (
	responsesViewRootSpec   = jsonfacts.Names("instructions", "input", "tools")
	responsesAllowedDomains = jsonfacts.ExactNames("allowed_domains")

	responsesFormatDefinitionProbe = jsonfacts.ExactNames("definition")
	responsesToolSpec              = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "description", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "parameters", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "search_context_size", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "search_content_types", Kind: jsonfacts.KindStringSlice},
		jsonfacts.F{Name: "user_location", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "filters", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "function", Kind: jsonfacts.KindObject},
	)
	responsesToolFunctionSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "description", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "parameters", Kind: jsonfacts.KindObject},
	)
	responsesContentItemSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "text", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "refusal", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "image_url", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "file_data", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "file_id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "filename", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "input_audio", Kind: jsonfacts.KindObject},
	)
	responsesInputAudioSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "data", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "format", Kind: jsonfacts.KindString},
	)
	responsesTextPartSpec     = jsonfacts.NewSpec(jsonfacts.F{Name: "type", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "text", Kind: jsonfacts.KindString})
	responsesToolOutputsSpec  = jsonfacts.NewSpec(jsonfacts.F{Name: "type", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "outputs", Kind: jsonfacts.KindArray})
	responsesToolOutputSpec   = jsonfacts.NewSpec(jsonfacts.F{Name: "call_id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "output", Kind: jsonfacts.KindString})
	responsesCallOutputSpec   = jsonfacts.NewSpec(jsonfacts.F{Name: "type", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "call_id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "output", Kind: jsonfacts.KindAny})
	responsesFunctionCallSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "type", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "call_id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "name", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "namespace", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "arguments", Kind: jsonfacts.KindString})

	responsesCustomToolCallSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "type", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "call_id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "name", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "namespace", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "input", Kind: jsonfacts.KindString})

	responsesAdditionalToolsSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "role", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "tools", Kind: jsonfacts.KindArray})
	responsesAgentMessageSpec    = jsonfacts.NewSpec(jsonfacts.F{Name: "id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "author", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "recipient", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "content", Kind: jsonfacts.KindArray}, jsonfacts.F{Name: "agent", Kind: jsonfacts.KindObject})
	responsesAgentPartSpec       = jsonfacts.NewSpec(jsonfacts.F{Name: "type", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "text", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "image_url", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "file_id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "detail", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "encrypted_content", Kind: jsonfacts.KindString})
	responsesCompactionSpec      = jsonfacts.NewSpec(jsonfacts.F{Name: "id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "encrypted_content", Kind: jsonfacts.KindString})

	responsesTopLevelProbe     = jsonfacts.ExactNames("max_completion_tokens", "messages", "tools")
	responsesReasoningItemSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "type", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "summary", Kind: jsonfacts.KindArray}, jsonfacts.F{Name: "content", Kind: jsonfacts.KindArray}, jsonfacts.F{Name: "encrypted_content", Kind: jsonfacts.KindString})
	responsesMessageSpec       = jsonfacts.NewSpec(jsonfacts.F{Name: "id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "role", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "content", Kind: jsonfacts.KindAny})

	responsesItemTypeProbe    = jsonfacts.ExactNames("type")
	responsesInstructionProbe = jsonfacts.ExactNames("instructions")
)

// ReadRequestView handles read request view.
func (a *Adapter) ReadRequestView(body []byte, headers http.Header) *rawview.Request {
	return a.ReadRequestDocView(protocol.DocRoot(body), headers)
}

// ReadRequestDocView handles read request doc view.
func (a *Adapter) ReadRequestDocView(root jsondoc.Value, _ http.Header) *rawview.Request {
	f := jsonfacts.CollectDoc(root, responsesViewRootSpec)
	view := &rawview.Request{SystemPrompt: f.Text("instructions")}
	instructions := jsonfacts.CollectDoc(root, responsesInstructionProbe)
	if !view.SystemPrompt.IsEmpty() || instructions.Kind("instructions") != jsondoc.Missing {
		view.SystemInstruction = rawview.System{
			NativeCarrier: "instructions",
			Blocks:        []rawview.Block{{Type: canonical.ContentTypeText, Text: view.SystemPrompt}},
		}
	}
	switch kind := f.Kind("input"); {
	case kind == jsondoc.String:
		view.Messages = []rawview.Message{{Role: canonical.RoleUser, Blocks: []rawview.Block{{Type: canonical.ContentTypeText, Text: f.Text("input")}}}}
	case kind != jsondoc.Missing:
		view.Messages = responsesInputView(f.Get("input"))
	default:

		probe := jsonfacts.CollectDoc(root, responsesTopLevelProbe)
		if probe.Kind("messages") == jsondoc.String {
			view.Messages = []rawview.Message{{Role: canonical.RoleUser, Blocks: []rawview.Block{{Type: canonical.ContentTypeText, Text: probe.Text("messages")}}}}
		} else {
			view.Messages = responsesInputView(probe.Get("messages"))
		}
	}
	rawview.ElementsOf(f.Get("tools"), func(tool jsondoc.Value) bool {
		if viewTool, ok := responsesToolView(tool); ok {
			view.Tools = append(view.Tools, viewTool)
		}
		return true
	})
	view.ProjectSystemInstruction()
	return view
}

// UnknownRequestDocMembers handles unknown request doc members.
func (a *Adapter) UnknownRequestDocMembers(root jsondoc.Value) []string {
	input := jsonfacts.CollectDoc(root, responsesInputField)
	inputPresent := input.Kind("input") != jsondoc.Missing
	return jsonfacts.UnknownMemberNamesDoc(root, func(key string) bool {
		return knownResponsesRequestKey(key) || (key == "messages" && !inputPresent)
	})
}

func responsesInputView(input jsondoc.Value) []rawview.Message {
	switch {
	case jsonfacts.IsNullOrMissingDoc(input):
		return nil
	case input.IsArray():
		var out []rawview.Message
		rawview.ElementsOf(input, func(item jsondoc.Value) bool {
			out = append(out, responsesInputItemView(item))
			return true
		})
		return out
	default:
		return []rawview.Message{responsesInputItemView(input)}
	}
}

func responsesInputItemView(item jsondoc.Value) rawview.Message {
	typeProbe := jsonfacts.CollectDoc(item, responsesItemTypeProbe)
	switch rawview.StringOf(typeProbe.Get("type")) {
	case webSearchCallItemType:

		return rawview.Message{Role: canonical.RoleAssistant, Blocks: []rawview.Block{{Type: canonical.ContentTypeServerToolCall}}}
	case itemTypeAdditionalTools:
		f := jsonfacts.CollectDoc(item, responsesAdditionalToolsSpec)
		var tools []rawview.Tool
		rawview.ElementsOf(f.Get("tools"), func(tool jsondoc.Value) bool {
			tools = append(tools, responsesToolDefinitionView(tool))
			return true
		})
		return rawview.Message{Role: canonical.RoleUser, Blocks: []rawview.Block{{
			Type:         canonical.ContentTypeToolAddition,
			ToolAddition: &rawview.ToolAddition{Tools: tools},
		}}}
	case itemTypeAgentMessage:
		return rawview.Message{Role: canonical.RoleUser, Blocks: []rawview.Block{{
			Type:         canonical.ContentTypeAgentMessage,
			AgentMessage: responsesAgentMessageView(item),
		}}}
	case itemTypeCompaction, itemTypeCompactionSummary, itemTypeContextCompaction:
		f := jsonfacts.CollectDoc(item, responsesCompactionSpec)
		return rawview.Message{Role: canonical.RoleAssistant, Blocks: []rawview.Block{{
			Type:       canonical.ContentTypeCompaction,
			Compaction: &rawview.Compaction{EncryptedContent: f.Text("encrypted_content")},
		}}}
	case itemTypeCompactionTrigger:
		return rawview.Message{Role: canonical.RoleUser, Blocks: []rawview.Block{{Type: canonical.ContentTypeCompactionTrigger}}}
	case itemTypeConfigurationUpdate:
		return rawview.Message{Role: canonical.RoleUser, Blocks: []rawview.Block{{Type: canonical.ContentTypeConfigurationUpdate}}}
	case "custom_tool_call":
		f := jsonfacts.CollectDoc(item, responsesCustomToolCallSpec)

		return rawview.Message{Role: canonical.RoleAssistant, Blocks: []rawview.Block{{
			Type: canonical.ContentTypeToolCall,
			ToolCall: &rawview.ToolCall{
				Name:     rawview.StringOf(f.Get("name")),
				Freeform: true,
				Input:    f.Text("input"),
			},
		}}}
	case "tool_outputs":
		msg := rawview.Message{Role: canonical.RoleTool}
		f := jsonfacts.CollectDoc(item, responsesToolOutputsSpec)
		rawview.ElementsOf(f.Get("outputs"), func(output jsondoc.Value) bool {
			of := jsonfacts.CollectDoc(output, responsesToolOutputSpec)
			msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeToolResult, ToolResult: &rawview.ToolResult{Content: of.Text("output")}})
			return true
		})
		return msg
	case "function_call_output", "custom_tool_call_output":
		f := jsonfacts.CollectDoc(item, responsesCallOutputSpec)
		return rawview.Message{Role: canonical.RoleTool, Blocks: []rawview.Block{{
			Type:       canonical.ContentTypeToolResult,
			ToolResult: responsesFunctionCallOutputView(&f),
		}}}
	case "function_call":
		f := jsonfacts.CollectDoc(item, responsesFunctionCallSpec)
		return rawview.Message{Role: canonical.RoleAssistant, Blocks: []rawview.Block{{
			Type:     canonical.ContentTypeToolCall,
			ToolCall: &rawview.ToolCall{Name: rawview.StringOf(f.Get("name")), Arguments: f.Text("arguments")},
		}}}
	case "reasoning":
		return responsesReasoningView(item)
	case "item_reference":
		return rawview.Message{Role: canonical.RoleUser, Blocks: []rawview.Block{{Type: canonical.ContentTypeItemReference}}}
	}
	f := jsonfacts.CollectDoc(item, responsesMessageSpec)
	msg := rawview.Message{Role: decodeRole(rawview.StringOf(f.Get("role")))}
	switch f.Kind("content") {
	case jsondoc.Missing, jsondoc.Null:
	case jsondoc.String:
		if text := f.Text("content"); !text.IsEmpty() {
			msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeText, Text: text})
		}
	default:
		rawview.ElementsOf(f.Get("content"), func(part jsondoc.Value) bool {
			if block, ok := responsesMessageContentPartView(part); ok {
				msg.Blocks = append(msg.Blocks, block)
				return true
			}
			if block, ok := responsesInputAudioView(part); ok {
				msg.Blocks = append(msg.Blocks, block)
			}
			return true
		})
	}
	return msg
}

func responsesMessageContentPartView(part jsondoc.Value) (rawview.Block, bool) {
	pf := jsonfacts.CollectDoc(part, responsesContentItemSpec)
	switch rawview.StringOf(pf.Get("type")) {
	case "input_text", "output_text", "text":
		return rawview.Block{Type: canonical.ContentTypeText, Text: pf.Text("text")}, true
	case "refusal":
		text := pf.Text("refusal")
		if text.IsEmpty() {
			text = pf.Text("text")
		}
		return rawview.Block{Type: canonical.ContentTypeText, Text: text}, true
	case "input_image":
		return rawview.Block{Type: canonical.ContentTypeImage, Image: rawview.MediaFromData("", rawview.StringOf(pf.Get("image_url")), "")}, true
	case "input_file":
		data := pf.Text("file_data")
		return rawview.Block{Type: canonical.ContentTypeDocument, Document: rawview.MediaFromText(rawview.DataURLMediaType(data), "", data)}, true
	}
	return rawview.Block{}, false
}

func responsesContentPartView(part jsondoc.Value) (rawview.Block, bool) {
	pf := jsonfacts.CollectDoc(part, responsesContentItemSpec)
	switch rawview.StringOf(pf.Get("type")) {
	case "input_text", "output_text":
		return rawview.Block{Type: canonical.ContentTypeText, Text: pf.Text("text")}, true
	case "input_image":
		return rawview.Block{Type: canonical.ContentTypeImage, Image: rawview.MediaFromData("", rawview.StringOf(pf.Get("image_url")), "")}, true
	case "input_file":
		data := pf.Text("file_data")
		return rawview.Block{Type: canonical.ContentTypeDocument, Document: rawview.MediaFromText(rawview.DataURLMediaType(data), "", data)}, true
	}
	return rawview.Block{}, false
}

func responsesInputAudioView(part jsondoc.Value) (rawview.Block, bool) {
	pf := jsonfacts.CollectDoc(part, responsesContentItemSpec)
	if rawview.StringOf(pf.Get("type")) != "input_audio" {
		return rawview.Block{}, false
	}
	audio := pf.Get("input_audio")
	if !audio.IsObject() {
		return rawview.Block{}, false
	}
	af := jsonfacts.CollectDoc(audio, responsesInputAudioSpec)
	mediaType := responsesInputAudioMediaType(rawview.StringOf(af.Get("format")))
	return rawview.Block{Type: canonical.ContentTypeDocument, Document: rawview.MediaFromText(mediaType, "", af.Text("data"))}, true
}

func responsesFunctionCallOutputView(f *jsonfacts.DocFields) *rawview.ToolResult {
	switch f.Kind("output") {
	case jsondoc.Missing, jsondoc.Null:
		return rawview.NewToolResult(nil, "")
	case jsondoc.String:
		return rawview.NewToolResult([]rawview.Block{{Type: canonical.ContentTypeText, Text: f.Text("output")}}, "")
	}
	var parts []rawview.Block
	encrypted := false
	rawview.ElementsOf(f.Get("output"), func(part jsondoc.Value) bool {
		if block, ok := responsesContentPartView(part); ok {
			parts = append(parts, block)
			return true
		}
		pf := jsonfacts.CollectDoc(part, responsesContentItemSpec)
		if rawview.StringOf(pf.Get("type")) == "encrypted_content" {
			encrypted = true
		}
		return true
	})
	if encrypted && len(parts) == 0 {
		parts = append(parts, rawview.Block{Type: canonical.ContentTypeText, Text: jsondoc.Plain(canonical.UnavailableToolOutputText)})
	}
	return rawview.NewToolResult(parts, "")
}

func responsesReasoningView(item jsondoc.Value) rawview.Message {
	f := jsonfacts.CollectDoc(item, responsesReasoningItemSpec)
	var summary []jsondoc.Text
	rawview.ElementsOf(f.Get("summary"), func(part jsondoc.Value) bool {
		pf := jsonfacts.CollectDoc(part, responsesTextPartSpec)
		summary = append(summary, pf.Text("text"))
		return true
	})
	var reasoning []jsondoc.Text
	rawview.ElementsOf(f.Get("content"), func(part jsondoc.Value) bool {
		pf := jsonfacts.CollectDoc(part, responsesTextPartSpec)
		partText := pf.Text("text")
		if partText.IsEmpty() {
			return true
		}
		switch rawview.StringOf(pf.Get("type")) {
		case "reasoning_text", "text":
			reasoning = append(reasoning, partText)
		}
		return true
	})
	text := jsondoc.Join(reasoning, "")
	if text.IsEmpty() && len(summary) == 0 && f.Text("encrypted_content").IsEmpty() {
		return rawview.Message{Role: canonical.RoleAssistant}
	}
	visible := text
	if text.IsEmpty() {
		parts := make([]jsondoc.Text, 0, len(summary))
		for _, part := range summary {
			if !part.IsBlank() {
				parts = append(parts, part)
			}
		}
		visible = jsondoc.Join(parts, "\n")
	}
	return rawview.Message{Role: canonical.RoleAssistant, Blocks: []rawview.Block{{
		Type:      canonical.ContentTypeReasoning,
		Text:      visible,
		Reasoning: &rawview.Reasoning{Text: text},
	}}}
}

func responsesToolView(tool jsondoc.Value) (rawview.Tool, bool) {
	tf := jsonfacts.CollectDoc(tool, responsesToolSpec)
	toolType := rawview.StringOf(tf.Get("type"))
	if isOpenAIResponsesWebSearchTool(toolType) {
		config := []rawview.Field{{Key: "source_type", Value: toolType, IsString: true}}
		if size := rawview.StringOf(tf.Get("search_context_size")); strings.TrimSpace(size) != "" {
			config = append(config, rawview.Field{Key: "search_context_size", Value: size, IsString: true})
		}
		if rawview.NonEmptyContainerOf(tf.Get("search_content_types")) {
			config = append(config, rawview.Field{Key: "search_content_types"})
		}
		if rawview.NonEmptyContainerOf(tf.Get("user_location")) {
			config = append(config, rawview.Field{Key: "user_location"})
		}
		if responsesAllowedDomainsPresent(tf.Get("filters")) {
			config = append(config, rawview.Field{Key: "allowed_domains"})
		}
		rawview.SortFields(config)
		return rawview.Tool{Type: "web_search_20250305", Name: "web_search", Config: config}, true
	}
	if isResponsesStructuredToolType(toolType) {
		return responsesToolDefinitionView(tool), true
	}
	if toolType != "function" {
		return rawview.Tool{}, false
	}
	fn := jsonfacts.CollectDoc(tf.Get("function"), responsesToolFunctionSpec)
	parameters := tf.Get("parameters")
	if !parameters.IsObject() {
		parameters = fn.Get("parameters")
	}
	return rawview.Tool{
		Name:            firstString(rawview.StringOf(tf.Get("name")), rawview.StringOf(fn.Get("name"))),
		Description:     firstString(rawview.StringOf(tf.Get("description")), rawview.StringOf(fn.Get("description"))),
		Parameters:      rawview.ObjectFieldsOf(parameters),
		ParametersChars: rawview.ObjectCharsOf(parameters),
	}, true
}

func responsesToolDefinitionView(tool jsondoc.Value) rawview.Tool {
	var out rawview.Tool
	if !tool.IsObject() {
		return out
	}
	for name, value := range tool.Members() {
		switch name {
		case "type":
			out.Type = rawview.StringOf(value)
		case "name":
			out.Name = rawview.StringOf(value)
		case "description":
			out.Description = rawview.StringOf(value)
		case "parameters":
			if value.Kind() == jsondoc.Null {
				out.Config = append(out.Config, rawview.Field{Key: name})
			} else {
				out.Parameters = rawview.ObjectFieldsOf(value)
				out.ParametersChars = rawview.ObjectCharsOf(value)
			}
		case "tools":
			rawview.ElementsOf(value, func(child jsondoc.Value) bool {
				out.Tools = append(out.Tools, responsesToolDefinitionView(child))
				return true
			})
		default:
			field := rawview.Field{Key: strings.Clone(name)}
			if value.Kind() == jsondoc.String {
				field.Value, field.IsString = rawview.StringOf(value), true
			}
			out.Config = append(out.Config, field)
			if name == "format" && value.IsObject() {
				format := jsonfacts.CollectDoc(value, responsesFormatDefinitionProbe)
				if definition := format.Get("definition"); definition.Kind() == jsondoc.String {
					text := rawview.StringOf(definition)
					out.FormatDefinition = &text
				}
			}
		}
	}
	rawview.SortFields(out.Config)
	return out
}

func responsesAgentMessageView(item jsondoc.Value) *rawview.AgentMessage {
	f := jsonfacts.CollectDoc(item, responsesAgentMessageSpec)
	out := &rawview.AgentMessage{Author: rawview.StringOf(f.Get("author")), Recipient: rawview.StringOf(f.Get("recipient"))}
	rawview.ElementsOf(f.Get("content"), func(part jsondoc.Value) bool {
		pf := jsonfacts.CollectDoc(part, responsesAgentPartSpec)
		switch rawview.StringOf(pf.Get("type")) {
		case "input_text":
			out.Parts = append(out.Parts, rawview.AgentMessagePart{Type: canonical.AgentMessagePartText, Text: pf.Text("text")})
		case "input_image":
			out.Parts = append(out.Parts, rawview.AgentMessagePart{Type: canonical.AgentMessagePartImage, ImageURL: rawview.StringOf(pf.Get("image_url")), FileID: rawview.StringOf(pf.Get("file_id"))})
		case "encrypted_content":
			out.Parts = append(out.Parts, rawview.AgentMessagePart{Type: canonical.AgentMessagePartEncrypted, EncryptedContent: pf.Text("encrypted_content")})
		}
		return true
	})
	return out
}

func responsesAllowedDomainsPresent(filters jsondoc.Value) bool {
	ff := jsonfacts.CollectDoc(filters, responsesAllowedDomains)
	present := false
	rawview.ElementsOf(ff.Get("allowed_domains"), func(item jsondoc.Value) bool {
		if item.Kind() == jsondoc.String && strings.TrimSpace(item.Str()) != "" {
			present = true
			return false
		}
		return true
	})
	return present
}
