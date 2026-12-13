package gemini

import (
	"net/http"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

var _ protocol.RequestViewReader = (*Adapter)(nil)

const geminiToolResultTextSeparator = "\n"

var (
	geminiViewRootSpec  = jsonfacts.Names("systemInstruction", "contents", "tools")
	geminiViewTextSpec  = jsonfacts.Names("text")
	geminiViewPartsSpec = jsonfacts.Names("parts")
)

func camelDocRoot(root jsondoc.Value) jsondoc.Value {
	if !root.Exists() {
		return root
	}
	raw := root.Raw()
	camel := googlegeneratecontent.CamelRequestKeys(raw)
	if len(camel) > 0 && len(raw) > 0 && &camel[0] == &raw[0] {
		return root
	}
	return protocol.DocRoot(camel)
}

// ReadRequestView handles read request view.
func (a *Adapter) ReadRequestView(body []byte, headers http.Header) *rawview.Request {
	return a.ReadRequestDocView(protocol.DocRoot(googlegeneratecontent.CamelRequestKeys(body)), headers)
}

// ReadRequestDocView handles read request doc view.
func (a *Adapter) ReadRequestDocView(root jsondoc.Value, _ http.Header) *rawview.Request {
	root = camelDocRoot(root)
	f := jsonfacts.CollectDoc(root, geminiViewRootSpec)
	view := &rawview.Request{}
	if instruction := f.Get("systemInstruction"); instruction.IsObject() {
		var texts []jsondoc.Text
		parts := jsonfacts.CollectDoc(instruction, geminiViewPartsSpec)
		rawview.ElementsOf(parts.Get("parts"), func(part jsondoc.Value) bool {
			textField := jsonfacts.CollectDoc(part, geminiViewTextSpec)
			if text := textField.Text("text"); !text.IsBlank() {
				texts = append(texts, text)
			}
			return true
		})
		view.SystemPrompt = jsondoc.Join(texts, "\n")
		view.SystemInstruction = rawview.System{
			NativeCarrier: "systemInstruction",
			Blocks:        []rawview.Block{{Type: canonical.ContentTypeText, Text: view.SystemPrompt}},
		}
	}
	rawview.ElementsOf(f.Get("contents"), func(content jsondoc.Value) bool {
		view.Messages = append(view.Messages, geminiContentView(content))
		return true
	})
	rawview.ElementsOf(f.Get("tools"), func(tool jsondoc.Value) bool {
		view.Tools = append(view.Tools, geminiToolViews(tool)...)
		return true
	})
	view.ProjectSystemInstruction()
	return view
}

// UnknownRequestDocMembers handles unknown request doc members.
func (a *Adapter) UnknownRequestDocMembers(root jsondoc.Value) []string {
	return jsonfacts.UnknownMemberNamesDoc(camelDocRoot(root), knownGeminiGenerateContentRequestKey)
}

func geminiContentView(content jsondoc.Value) rawview.Message {
	cf := jsonfacts.CollectDoc(content, geminiContentSpec)
	msg := rawview.Message{Role: decodeGeminiRole(rawview.StringOf(cf.Get("role")))}
	rawview.ElementsOf(cf.Get("parts"), func(part jsondoc.Value) bool {
		pf := jsonfacts.CollectDoc(part, geminiPartSpec)
		text := pf.Text("text")
		inline := firstObjectDoc(pf.Get("inlineData"), pf.Get("inline_data"))
		file := firstObjectDoc(pf.Get("fileData"), pf.Get("file_data"))
		call := firstObjectDoc(pf.Get("functionCall"), pf.Get("function_call"))
		response := firstObjectDoc(pf.Get("functionResponse"), pf.Get("function_response"))
		switch {
		case pf.Kind("thought") == jsondoc.True:
			msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeReasoning, Text: text, Reasoning: &rawview.Reasoning{Text: text}})
		case !text.IsEmpty():
			msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeText, Text: text})
		case inline.Exists():
			bf := jsonfacts.CollectDoc(inline, geminiBlobSpec)
			mime := firstNonEmpty(rawview.StringOf(bf.Get("mimeType")), rawview.StringOf(bf.Get("mime_type")))
			msg.Blocks = append(msg.Blocks, geminiMediaView(mime, bf.Text("data"), ""))
		case file.Exists():
			ff := jsonfacts.CollectDoc(file, geminiFileDataSpec)
			msg.Blocks = append(msg.Blocks, geminiMediaView(rawview.StringOf(ff.Get("mimeType")), jsondoc.Text{}, rawview.StringOf(ff.Get("fileUri"))))
		case call.Exists():
			callFields := jsonfacts.CollectDoc(call, geminiFunctionCallSpec)
			msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeToolCall, ToolCall: &rawview.ToolCall{
				Name:      rawview.StringOf(callFields.Get("name")),
				Arguments: jsondoc.Plain(geminiCanonicalMapJSONDoc(callFields.Get("args"))),
			}})
		case response.Exists():
			msg.Blocks = append(msg.Blocks, rawview.Block{Type: canonical.ContentTypeToolResult, ToolResult: geminiFunctionResponseView(response)})
		}
		return true
	})
	return msg
}

func geminiFunctionResponseView(response jsondoc.Value) *rawview.ToolResult {
	rf := jsonfacts.CollectDoc(response, geminiFunctionRespSpec)
	parts := []rawview.Block{{Type: canonical.ContentTypeText, Text: jsondoc.Plain(geminiCanonicalMapJSONDoc(rf.Get("response")))}}
	rawview.ElementsOf(rf.Get("parts"), func(part jsondoc.Value) bool {
		pf := jsonfacts.CollectDoc(part, geminiPartSpec)
		inline := firstObjectDoc(pf.Get("inlineData"), pf.Get("inline_data"))
		file := firstObjectDoc(pf.Get("fileData"), pf.Get("file_data"))
		switch {
		case inline.Exists():
			bf := jsonfacts.CollectDoc(inline, geminiBlobSpec)
			mime := firstNonEmpty(rawview.StringOf(bf.Get("mimeType")), rawview.StringOf(bf.Get("mime_type")))
			parts = append(parts, geminiMediaView(mime, bf.Text("data"), ""))
		case file.Exists():
			ff := jsonfacts.CollectDoc(file, geminiFileDataSpec)
			parts = append(parts, geminiMediaView(rawview.StringOf(ff.Get("mimeType")), jsondoc.Text{}, rawview.StringOf(ff.Get("fileUri"))))
		}
		return true
	})
	return rawview.NewToolResult(parts, geminiToolResultTextSeparator)
}

func firstObject(camel, snake gjson.Result) gjson.Result {
	if camel.IsObject() {
		return camel
	}
	if snake.IsObject() {
		return snake
	}
	return gjson.Result{}
}

func firstObjectDoc(camel, snake jsondoc.Value) jsondoc.Value {
	if camel.IsObject() {
		return camel
	}
	if snake.IsObject() {
		return snake
	}
	return jsondoc.Value{}
}

func geminiMediaView(mediaType string, data jsondoc.Text, uri string) rawview.Block {
	media := rawview.MediaFromText(mediaType, uri, data)
	if strings.HasPrefix(mediaType, "image/") {
		return rawview.Block{Type: canonical.ContentTypeImage, Image: media}
	}
	return rawview.Block{Type: canonical.ContentTypeDocument, Document: media}
}

var geminiSortedSonic = sonic.Config{SortMapKeys: true}.Froze()

func geminiCanonicalMapJSON(v gjson.Result) string {
	if !v.IsObject() {
		return "null"
	}
	return geminiCanonicalObjectJSON(v.Raw)
}

func geminiCanonicalMapJSONDoc(v jsondoc.Value) string {
	if !v.IsObject() {
		return "null"
	}
	return geminiCanonicalObjectJSON(jsonfacts.RawOf(v))
}

func geminiCanonicalObjectJSON(raw string) string {
	var decoded map[string]any
	if err := sonic.UnmarshalString(raw, &decoded); err != nil {
		return "null"
	}
	out, err := geminiSortedSonic.Marshal(decoded)
	if err != nil {
		return "null"
	}
	return string(out)
}

func geminiToolViews(tool jsondoc.Value) []rawview.Tool {
	tf := jsonfacts.CollectDoc(tool, geminiToolSpec)
	var out []rawview.Tool
	if search := firstObjectDoc(tf.Get("googleSearch"), tf.Get("google_search")); search.Exists() {
		sf := jsonfacts.CollectDoc(search, geminiGoogleSearchSpec)
		config := []rawview.Field{{Key: "source_type", Value: "gemini_google_search", IsString: true}}

		if rawview.NonEmptyContainerOf(sf.Get("excludeDomains")) || rawview.NonEmptyContainerOf(sf.Get("exclude_domains")) {
			config = append(config, rawview.Field{Key: "blocked_domains"})
		}
		if geminiAliasMapNonEmpty(sf.Get("searchTypes"), sf.Get("search_types")) {
			config = append(config, rawview.Field{Key: "search_types"})
		}
		if confidence := firstNonEmpty(rawview.StringOf(sf.Get("blockingConfidence")), rawview.StringOf(sf.Get("blocking_confidence"))); strings.TrimSpace(confidence) != "" {
			config = append(config, rawview.Field{Key: "blocking_confidence", Value: confidence, IsString: true})
		}
		if geminiAliasMapNonEmpty(sf.Get("timeRangeFilter"), sf.Get("time_range_filter")) {
			config = append(config, rawview.Field{Key: "time_range_filter"})
		}
		rawview.SortFields(config)
		out = append(out, rawview.Tool{Type: "web_search_20250305", Name: "web_search", Config: config})
	}
	if firstObjectDoc(tf.Get("googleSearchRetrieval"), tf.Get("google_search_retrieval")).Exists() {
		out = append(out, rawview.Tool{
			Type:   "web_search_20250305",
			Name:   "web_search",
			Config: []rawview.Field{{Key: "source_type", Value: "gemini_google_search_retrieval", IsString: true}},
		})
	}
	if firstObjectDoc(tf.Get("urlContext"), tf.Get("url_context")).Exists() {
		out = append(out, rawview.Tool{
			Type:   "web_fetch_20250910",
			Name:   "web_fetch",
			Config: []rawview.Field{{Key: "source_type", Value: "gemini_url_context", IsString: true}},
		})
	}
	decls := tf.Get("functionDeclarations")
	if !rawview.NonEmptyContainerOf(decls) {
		decls = tf.Get("function_declarations")
	}
	rawview.ElementsOf(decls, func(decl jsondoc.Value) bool {
		df := jsonfacts.CollectDoc(decl, geminiFunctionDeclSpec)
		out = append(out, rawview.Tool{
			Name:            rawview.StringOf(df.Get("name")),
			Description:     rawview.StringOf(df.Get("description")),
			Parameters:      rawview.SchemaFieldsOf(df.Get("parameters")),
			ParametersChars: rawview.SchemaCharsOf(df.Get("parameters")),
		})
		return true
	})
	return out
}

func geminiAliasMapNonEmpty(camel, snake jsondoc.Value) bool {
	if camel.IsObject() {
		return rawview.NonEmptyContainerOf(camel)
	}
	return rawview.NonEmptyContainerOf(snake)
}
