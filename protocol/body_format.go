package protocol

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

type BodyFormatMatch struct {
	RequestPath string

	PathEndpointID string

	Format string

	Evidence string
}

const (
	bodyFormatChat      = "openai_compatible"
	bodyFormatAnthropic = "anthropic_messages"
	bodyFormatResponses = "openai_responses"
)

var bodyFormatPaths = map[string]string{
	bodyFormatChat:      "/v1/chat/completions",
	bodyFormatAnthropic: "/v1/messages",
	bodyFormatResponses: "/v1/responses",
}

const (
	carrierMessages = "messages"
	carrierInput    = "input"
	carrierContents = "contents"
)

var bodyFormatCarriers = map[string]string{
	bodyFormatChat:        carrierMessages,
	bodyFormatAnthropic:   carrierMessages,
	bodyFormatResponses:   carrierInput,
	"google_gemini":       carrierContents,
	"google_interactions": carrierInput,
}

const (
	anthropicVersionHeader = "Anthropic-Version"
	anthropicBetaHeader    = "Anthropic-Beta"
)

const (
	nestedMessageLimit = 8
	nestedPartLimit    = 8
)

var versionedToolType = regexp.MustCompile(`_20[0-9]{6}$`)

func rematchByBody(in catalog.DetectInput, ep *catgen.Endpoint, probe *bodyProbeFlags) (catalog.Detection, BodyFormatMatch, bool) {
	if ep.EndpointType != catgen.EndpointTypeIDConversation || ep.Method != catgen.EndpointMethodPost ||
		ep.RequestBodyKind != catgen.EndpointRequestBodyKindJSON {
		return catalog.Detection{}, BodyFormatMatch{}, false
	}
	format, evidence, ok := matchBodyFormat(probe, in.Header, ep.Format)
	if !ok || format == ep.Format {
		return catalog.Detection{}, BodyFormatMatch{}, false
	}
	path := in.Path
	in.Path = bodyFormatPaths[format]
	detection, err := catalog.Detect(in)
	if err != nil || detection.Endpoint.Format != format {
		return catalog.Detection{}, BodyFormatMatch{}, false
	}

	return detection, BodyFormatMatch{RequestPath: path, PathEndpointID: ep.Key, Format: format, Evidence: strings.Clone(evidence)}, true
}

func matchBodyFormat(probe *bodyProbeFlags, headers http.Header, pathFormat string) (format, evidence string, ok bool) {
	carrier, known := bodyFormatCarriers[pathFormat]
	if !known {
		return "", "", false
	}
	switch {
	case probe.messages.IsArray() && !probe.hasInput && !probe.hasContents:
		if carrier == carrierMessages {
			return rematchMessages(probe, headers, pathFormat)
		}
		return foreignMessages(probe, headers)
	case probe.hasInput && !probe.hasMessages && !probe.hasContents:
		if carrier == carrierInput {
			return "", "", false
		}
		return foreignInput(probe)
	}
	return "", "", false
}

func rematchMessages(probe *bodyProbeFlags, headers http.Header, pathFormat string) (format, evidence string, ok bool) {
	switch pathFormat {
	case bodyFormatAnthropic:

		if anthropicClientHeader(headers) != "" || probe.anthropicMark != "" {
			return "", "", false
		}
		chat, anthropic := nestedMarks(probe)
		if probe.chatMark != "" {
			chat = probe.chatMark
		}
		if chat == "" || anthropic != "" {
			return "", "", false
		}
		return bodyFormatChat, chat, true
	case bodyFormatChat:

		if !probe.hasMaxTokens || probe.chatMark != "" {
			return "", "", false
		}
		chat, anthropic := toolMarks(probe)
		if probe.anthropicMark != "" {
			anthropic = probe.anthropicMark
		}
		if anthropic == "" || chat != "" {
			return "", "", false
		}
		if chat, _ = messagesMark(gjsonOf(probe.messages)); chat != "" {
			return "", "", false
		}
		return bodyFormatAnthropic, anthropic, true
	}
	return "", "", false
}

func foreignMessages(probe *bodyProbeFlags, headers http.Header) (format, evidence string, ok bool) {
	if probe.responsesMark != "" || probe.interactionsMark != "" {
		return "", "", false
	}
	chat, anthropic := nestedMarks(probe)
	if probe.chatMark != "" {
		chat = probe.chatMark
	}
	if probe.anthropicMark != "" {
		anthropic = probe.anthropicMark
	}
	switch {
	case chat != "" && anthropic != "":
		return "", "", false
	case anthropic != "":
		return bodyFormatAnthropic, anthropic, true
	case chat != "":
		return bodyFormatChat, chat, true
	}
	if header := anthropicClientHeader(headers); header != "" && probe.hasMaxTokens {
		return bodyFormatAnthropic, header, true
	}
	return bodyFormatChat, carrierMessages, true
}

func foreignInput(probe *bodyProbeFlags) (format, evidence string, ok bool) {
	if probe.hasEmbeddingMarker || probe.hasSpeechMarker || probe.interactionsMark != "" {
		return "", "", false
	}
	if probe.responsesMark != "" {
		return bodyFormatResponses, probe.responsesMark, true
	}
	if item := responsesInputItem(gjsonOf(probe.input)); item != "" {
		return bodyFormatResponses, item, true
	}
	return "", "", false
}

func anthropicClientHeader(headers http.Header) string {
	switch {
	case headers == nil:
		return ""
	case headers.Get(anthropicVersionHeader) != "":
		return "header:anthropic-version"
	case headers.Get(anthropicBetaHeader) != "":
		return "header:anthropic-beta"
	}
	return ""
}

func responsesInputItem(input gjson.Result) string {
	if !input.IsArray() {
		return ""
	}
	detail := ""
	input.ForEach(func(_, item gjson.Result) bool {
		if !item.IsObject() {
			return false
		}
		item.ForEach(func(key, value gjson.Result) bool {
			switch key.Str {
			case "role":
				detail = "input[0].role"
			case "type":
				switch value.Str {
				case "message", "function_call", "function_call_output", "reasoning", "item_reference",
					"custom_tool_call", "custom_tool_call_output", "compaction":
					detail = "input[0].type=" + value.Str
				}
			}
			return detail == ""
		})
		return false
	})
	return detail
}

func gjsonOf(v jsondoc.Value) gjson.Result {
	if !v.Exists() {
		return gjson.Result{}
	}
	return gjson.Parse(jsonfacts.RawOf(v))
}

func nestedMarks(probe *bodyProbeFlags) (chat, anthropic string) {
	chat, anthropic = toolMarks(probe)
	if chat != "" && anthropic != "" {
		return chat, anthropic
	}
	messageChat, messageAnthropic := messagesMark(gjsonOf(probe.messages))
	if chat == "" {
		chat = messageChat
	}
	if anthropic == "" {
		anthropic = messageAnthropic
	}
	return chat, anthropic
}

func toolMarks(probe *bodyProbeFlags) (chat, anthropic string) {
	chat, anthropic = toolChoiceMark(gjsonOf(probe.toolChoice))
	toolChat, toolAnthropic := toolMark(gjsonOf(probe.tools))
	if chat == "" {
		chat = toolChat
	}
	if anthropic == "" {
		anthropic = toolAnthropic
	}
	return chat, anthropic
}

func toolChoiceMark(choice gjson.Result) (chat, anthropic string) {
	switch {
	case choice.Type == gjson.String:
		return "tool_choice:string", ""
	case choice.IsObject():
		switch choice.Get("type").Str {
		case "function", "allowed_tools", "custom":
			return "tool_choice.type", ""
		case "auto", "any", "tool", "none":
			return "", "tool_choice.type"
		}
	}
	return "", ""
}

func toolMark(tools gjson.Result) (chat, anthropic string) {
	if !tools.IsArray() {
		return "", ""
	}
	tools.ForEach(func(_, tool gjson.Result) bool {
		if !tool.IsObject() {
			return false
		}
		tool.ForEach(func(key, value gjson.Result) bool {
			switch key.Str {
			case "function":
				chat = "tools[0].function"
			case "input_schema":
				anthropic = "tools[0].input_schema"
			case "type":
				if value.Type == gjson.String && versionedToolType.MatchString(value.Str) {
					anthropic = "tools[0].type"
				}
			}
			return chat == "" || anthropic == ""
		})
		return false
	})
	return chat, anthropic
}

func messagesMark(messages gjson.Result) (chat, anthropic string) {
	if !messages.IsArray() {
		return "", ""
	}
	seen := 0
	messages.ForEach(func(_, message gjson.Result) bool {
		seen++
		if message.IsObject() {
			message.ForEach(func(key, value gjson.Result) bool {
				switch key.Str {
				case "role":
					switch value.Str {
					case "system", "developer", "tool", "function":
						if chat == "" {
							chat = "messages[].role=" + value.Str
						}
					}
				case "tool_calls", "tool_call_id", "function_call":
					if chat == "" {
						chat = "messages[]." + key.Str
					}
				case "content":
					partChat, partAnthropic := contentPartMark(value)
					if chat == "" {
						chat = partChat
					}
					if anthropic == "" {
						anthropic = partAnthropic
					}
				}
				return chat == "" || anthropic == ""
			})
		}
		return (chat == "" || anthropic == "") && seen < nestedMessageLimit
	})
	return chat, anthropic
}

func contentPartMark(content gjson.Result) (chat, anthropic string) {
	if !content.IsArray() {
		return "", ""
	}
	seen := 0
	content.ForEach(func(_, part gjson.Result) bool {
		seen++
		switch kind := part.Get("type").Str; kind {
		case "image_url", "input_audio", "file", "refusal":
			if chat == "" {
				chat = "messages[].content[].type=" + kind
			}
		case "tool_use", "tool_result", "image", "document", "thinking", "redacted_thinking",
			"server_tool_use", "search_result":
			if anthropic == "" {
				anthropic = "messages[].content[].type=" + kind
			}
		}
		return (chat == "" || anthropic == "") && seen < nestedPartLimit
	})
	return chat, anthropic
}
