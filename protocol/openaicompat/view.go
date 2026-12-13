package openaicompat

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
	openAIChatViewRootSpec    = jsonfacts.Names("messages", "tools", "web_search_options")
	openAIChatWebSearchProbe  = jsonfacts.ExactNames("search_context_size", "user_location")
	openAIChatToolCallFnProbe = jsonfacts.Names("function")
	openAIChatMessageSpec     = jsonfacts.NewSpec(
		jsonfacts.F{Name: "role", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "content", Kind: jsonfacts.KindAny},
		jsonfacts.F{Name: "reasoning_content", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "tool_calls", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "tool_call_id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "annotations", Kind: jsonfacts.KindArray},
	)

	openAIChatMessageProbe = jsonfacts.ExactNames("reasoning_content", "tool_calls")
	openAIChatFunctionSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "name", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "arguments", Kind: jsonfacts.KindString})
	openAIChatToolSpec     = jsonfacts.NewSpec(jsonfacts.F{Name: "type", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "function", Kind: jsonfacts.KindObject})
	openAIChatToolFuncSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "description", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "parameters", Kind: jsonfacts.KindObject},
	)
	openAIChatContentPartSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "text", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "image_url", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "file", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "input_audio", Kind: jsonfacts.KindObject},
	)
	openAIChatImageURLSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "url", Kind: jsonfacts.KindString})
	openAIChatFileSpec     = jsonfacts.NewSpec(
		jsonfacts.F{Name: "file_data", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "file_id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "filename", Kind: jsonfacts.KindString},
	)
	openAIChatInputAudioSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "data", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "format", Kind: jsonfacts.KindString},
	)
)

// ReadRequestView handles read request view.
func (a *Adapter) ReadRequestView(body []byte, headers http.Header) *rawview.Request {
	return a.ReadRequestDocView(protocol.DocRoot(body), headers)
}

// ReadRequestDocView handles read request doc view.
func (a *Adapter) ReadRequestDocView(root jsondoc.Value, _ http.Header) *rawview.Request {
	f := jsonfacts.CollectDoc(root, openAIChatViewRootSpec)
	view := &rawview.Request{}
	rawview.ElementsOf(f.Get("messages"), func(message jsondoc.Value) bool {
		readOpenAIChatMessageView(view, message)
		return true
	})
	rawview.ElementsOf(f.Get("tools"), func(tool jsondoc.Value) bool {
		tf := jsonfacts.CollectDoc(tool, openAIChatToolSpec)
		fn := jsonfacts.CollectDoc(tf.Get("function"), openAIChatToolFuncSpec)
		view.Tools = append(view.Tools, rawview.Tool{
			Type:            rawview.StringOf(tf.Get("type")),
			Name:            rawview.StringOf(fn.Get("name")),
			Description:     rawview.StringOf(fn.Get("description")),
			Parameters:      rawview.ObjectFieldsOf(fn.Get("parameters")),
			ParametersChars: rawview.ObjectCharsOf(fn.Get("parameters")),
		})
		return true
	})
	if options := f.Get("web_search_options"); options.Exists() {
		view.Tools = append(view.Tools, rawview.Tool{
			Type:   "web_search_20250305",
			Name:   "web_search",
			Config: openAIChatWebSearchConfigView(options),
		})
	}
	view.ProjectSystemInstruction()
	return view
}

// UnknownRequestDocMembers handles unknown request doc members.
func (a *Adapter) UnknownRequestDocMembers(root jsondoc.Value) []string {
	return jsonfacts.UnknownMemberNamesDoc(root, knownOpenAIChatRequestKey)
}

func readOpenAIChatMessageView(view *rawview.Request, message jsondoc.Value) {
	mf := jsonfacts.CollectDoc(message, openAIChatMessageSpec)
	exact := jsonfacts.CollectDoc(message, openAIChatMessageProbe)
	role := rawview.StringOf(mf.Get("role"))
	contentKind := mf.Kind("content")
	msg := rawview.Message{Role: mapRole(role)}
	explicit := role != ""

	switch role {
	case "system":

		if contentKind == jsondoc.String || contentKind == jsondoc.Null {
			text := mf.Text("content")
			view.SystemPrompt = rawview.ConcatText(view.SystemPrompt, text)
			view.SystemInstruction = rawview.System{
				NativeCarrier: "messages[].role=system",
				Blocks:        []rawview.Block{{Type: canonical.ContentTypeText, Text: text}},
			}
		}
		view.ProjectSystemInstruction()
		return
	case "tool":
		msg.Blocks = []rawview.Block{{Type: canonical.ContentTypeToolResult, ToolResult: openAIToolMessageView(&mf)}}
		view.Messages = append(view.Messages, msg)
		return
	}

	if contentKind != jsondoc.Missing {
		explicit = true
		if contentKind == jsondoc.String {
			if text := mf.Text("content"); !text.IsEmpty() {
				msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeText, Text: text})
			}
		} else if parts, ok := openAIChatPartsView(mf.Get("content")); ok {
			msg.Blocks = append(msg.Blocks, parts...)
		}
	}
	if exact.Kind("reasoning_content") != jsondoc.Missing {
		explicit = true
		text := mf.Text("reasoning_content")
		msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeReasoning, Text: text, Reasoning: &rawview.Reasoning{Text: text}})
	}
	if exact.Kind("tool_calls") != jsondoc.Missing {
		explicit = true
	}
	rawview.ElementsOf(mf.Get("tool_calls"), func(call jsondoc.Value) bool {
		cf := jsonfacts.CollectDoc(call, openAIChatToolCallFnProbe)
		fn := jsonfacts.CollectDoc(cf.Get("function"), openAIChatFunctionSpec)
		msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeToolCall, ToolCall: &rawview.ToolCall{
			Name:      rawview.StringOf(fn.Get("name")),
			Arguments: fn.Text("arguments"),
		}})
		return true
	})
	if len(msg.Blocks) > 0 || explicit {
		view.Messages = append(view.Messages, msg)
	}
}

func openAIChatPartsView(content jsondoc.Value) ([]rawview.Block, bool) {
	if content.Kind() == jsondoc.Null {
		return nil, true
	}
	if !content.IsArray() {
		return nil, false
	}
	if validateOpenAIChatContentParts(content) != nil {
		return nil, false
	}
	var out []rawview.Block
	rawview.ElementsOf(content, func(part jsondoc.Value) bool {
		pf := jsonfacts.CollectDoc(part, openAIChatContentPartSpec)
		switch rawview.StringOf(pf.Get("type")) {
		case "text", "input_text", "output_text":
			out = append(out, rawview.Block{Type: canonical.ContentTypeText, Text: pf.Text("text")})
		case "image_url", "input_image":
			if image := pf.Get("image_url"); image.IsObject() {
				imageFields := jsonfacts.CollectDoc(image, openAIChatImageURLSpec)
				url := rawview.StringOf(imageFields.Get("url"))
				out = append(out, rawview.Block{Type: canonical.ContentTypeImage, Image: rawview.MediaFromData("", url, "")})
			}
		case "file", "input_file":
			if file := pf.Get("file"); file.IsObject() {
				fileFields := jsonfacts.CollectDoc(file, openAIChatFileSpec)
				data := fileFields.Text("file_data")
				out = append(out, rawview.Block{Type: canonical.ContentTypeDocument, Document: rawview.MediaFromText(rawview.DataURLMediaType(data), "", data)})
			}
		case "input_audio":
			if audio := pf.Get("input_audio"); audio.IsObject() {
				audioFields := jsonfacts.CollectDoc(audio, openAIChatInputAudioSpec)
				data := rawview.StringOf(audioFields.Get("data"))
				out = append(out, rawview.Block{Type: canonical.ContentTypeDocument, Document: rawview.MediaFromData(inputAudioMediaType(rawview.StringOf(audioFields.Get("format"))), "", data)})
			}
		}
		return true
	})
	return out, true
}

func validateOpenAIChatContentParts(content jsondoc.Value) error {
	_, err := jsonfacts.EachElementDoc(content, func(part jsondoc.Value) error {
		if err := jsonfacts.ObjectElementDoc(part); err != nil {
			return err
		}
		pf, err := jsonfacts.ValidateDoc(part, openAIChatContentPartSpec)
		if err != nil {
			return err
		}
		if _, err := jsonfacts.ValidateDoc(pf.Get("image_url"), openAIChatImageURLSpec); err != nil {
			return err
		}
		if _, err := jsonfacts.ValidateDoc(pf.Get("file"), openAIChatFileSpec); err != nil {
			return err
		}
		_, err = jsonfacts.ValidateDoc(pf.Get("input_audio"), openAIChatInputAudioSpec)
		return err
	})
	return err
}

func openAIToolMessageView(mf *jsonfacts.DocFields) *rawview.ToolResult {
	switch mf.Kind("content") {
	case jsondoc.Missing:
		return rawview.NewToolResult(nil, "")
	case jsondoc.Null, jsondoc.String:
		return rawview.NewToolResult([]rawview.Block{{Type: canonical.ContentTypeText, Text: mf.Text("content")}}, "")
	}
	parts, _ := openAIChatPartsView(mf.Get("content"))
	return rawview.NewToolResult(parts, "")
}

func openAIChatWebSearchConfigView(options jsondoc.Value) []rawview.Field {
	if options.Kind() != jsondoc.Null && !options.IsObject() {
		return nil
	}
	config := []rawview.Field{{Key: "source_type", Value: "openai_chat_web_search_options", IsString: true}}
	of := jsonfacts.CollectDoc(options, openAIChatWebSearchProbe)
	if size := of.Get("search_context_size"); size.Kind() == jsondoc.String && strings.TrimSpace(size.Str()) != "" {
		config = append(config, rawview.Field{Key: "search_context_size", Value: size.Str(), IsString: true})
	}
	if of.Get("user_location").IsObject() {
		config = append(config, rawview.Field{Key: "user_location"})
	}
	rawview.SortFields(config)
	return config
}
