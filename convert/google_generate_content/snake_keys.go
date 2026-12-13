// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"
)

var requestMessages = map[string]string{
	"GenerateContentRequest":    "cacheControl:RequestCacheControl cachedContent contents:Content continuationToken generationConfig:GenerationConfig labels model safetySettings:SafetySetting serviceTier store systemInstruction:Content toolConfig:ToolConfig tools:Tool",
	"RequestCacheControl":       "mode",
	"CountTokensRequest":        "contents:Content generateContentRequest:GenerateContentRequest",
	"EmbedContentRequest":       "content:Content embedContentConfig:EmbedContentConfig model outputDimensionality taskType title",
	"BatchEmbedContentsRequest": "requests:EmbedContentRequest",
	"EmbedContentConfig":        "audioTrackExtraction autoTruncate documentOcr outputDimensionality taskType title",
	"Content":                   "parts:Part role",
	"Part":                      "audioMetadata:AudioMetadata audioTranscription:AudioTranscription codeExecutionResult:CodeExecutionResult documentMetadata:DocumentMetadata executableCode:ExecutableCode fileData:FileData functionCall:FunctionCall functionResponse:FunctionResponse imageMetadata:ImageMetadata inlineData:Blob mediaProcessing mediaResolution:V1mainMediaResolution partMetadata speechMetadata:SpeechMetadata spreadsheetMetadata:SpreadsheetMetadata text thought thoughtSignature toolCall:ToolCall toolResponse:ToolResponse videoMetadata:VideoMetadata",
	"AudioMetadata":             "endOffset startOffset",
	"DocumentMetadata":          "contentLayers endPage startPage",
	"SpreadsheetMetadata":       "contentLayers sheetIndex visibleCells",
	"ImageMetadata":             "referenceType",
	"AudioTranscription":        "languageCode speakerLabel text words:WordInfo",
	"WordInfo":                  "endOffset startOffset word",
	"CodeExecutionResult":       "id outcome output",
	"ExecutableCode":            "code id language",
	"FileData":                  "displayName fileUri mimeType",
	"FunctionCall":              "args id name",
	"FunctionResponse":          "id name parts:FunctionResponsePart response scheduling willContinue",
	"FunctionResponsePart":      "audioMetadata:AudioMetadata documentMetadata:DocumentMetadata fileData:FunctionResponseFileData inlineData:FunctionResponseBlob mediaProcessing mediaResolution:V1mainMediaResolution spreadsheetMetadata:SpreadsheetMetadata videoMetadata:VideoMetadata",
	"FunctionResponseBlob":      "data displayName mimeType",
	"FunctionResponseFileData":  "displayName fileUri mimeType",
	"Blob":                      "data displayName mimeType",
	"V1mainMediaResolution":     "level",
	"SpeechMetadata":            "speaker style",
	"ToolCall":                  "args id toolName toolType",
	"ToolResponse":              "id response toolType",
	"VideoMetadata":             "contentLayers endOffset fps startOffset",
	"GenerationConfig":          "_responseJsonSchema audioTranscriptionConfig:AudioTranscriptionConfig candidateCount enableAffectiveDialog enableEnhancedCivicAnswers frequencyPenalty imageConfig:ImageConfig logprobs maxOutputTokens mediaResolution presencePenalty responseFormat:ResponseFormatConfig responseJsonSchema responseLogprobs responseMimeType responseModalities responseSchema seed speechConfig:SpeechConfig stopSequences temperature thinkingConfig:ThinkingConfig topK topP translationConfig:TranslationConfig",
	"AudioTranscriptionConfig":  "adaptationPhrases customVocabulary diarization languageAuto:LanguageAuto languageCodes languageHints:LanguageHints mode sourceText wordTimestamp",
	"LanguageAuto":              "",
	"LanguageHints":             "languageCodes",
	"ImageConfig":               "aspectRatio background imageSize task",
	"ResponseFormatConfig":      "audio:AudioResponseFormat image:ImageResponseFormat text:TextResponseFormat",
	"AudioResponseFormat":       "bitRate delivery mimeType sampleRate",
	"ImageResponseFormat":       "aspectRatio delivery imageSize mimeType",
	"TextResponseFormat":        "mimeType schema",
	"SpeechConfig":              "languageCode multiSpeakerVoiceConfig:MultiSpeakerVoiceConfig textNormalization voiceConfig:VoiceConfig",
	"MultiSpeakerVoiceConfig":   "speakerVoiceConfigs:SpeakerVoiceConfig",
	"SpeakerVoiceConfig":        "speaker voiceConfig:VoiceConfig",
	"VoiceConfig":               "prebuiltVoiceConfig:PrebuiltVoiceConfig voice",
	"PrebuiltVoiceConfig":       "voiceName",
	"ThinkingConfig":            "includeThoughts thinkingBudget thinkingLevel",
	"TranslationConfig":         "echoTargetLanguage targetLanguageCode",
	"SafetySetting":             "category threshold",
	"ToolConfig":                "functionCallingConfig:FunctionCallingConfig includeServerSideToolInvocations retrievalConfig:RetrievalConfig",
	"FunctionCallingConfig":     "allowedFunctionNames mode",
	"RetrievalConfig":           "languageCode latLng:LatLng",
	"LatLng":                    "latitude longitude",
	"Tool":                      "codeExecution:CodeExecution computerUse:ComputerUse fileSearch:FileSearch functionDeclarations:FunctionDeclaration googleMaps:GoogleMaps googleSearch:GoogleSearch googleSearchRetrieval:GoogleSearchRetrieval mcpServers:McpServer urlContext:UrlContext",
	"CodeExecution":             "",
	"ComputerUse":               "disabledSafetyPolicies enablePromptInjectionDetection environment excludedPredefinedFunctions",
	"FileSearch":                "fileSearchStoreNames metadataFilter topK",
	"FunctionDeclaration":       "behavior description name parameters parametersJsonSchema response responseJsonSchema",
	"GoogleMaps":                "enableWidget",
	"GoogleSearch":              "searchTypes:SearchTypes timeRangeFilter:Interval",
	"SearchTypes":               "imageSearch:ImageSearch webSearch:WebSearch",
	"ImageSearch":               "",
	"WebSearch":                 "",
	"Interval":                  "endTime startTime",
	"GoogleSearchRetrieval":     "dynamicRetrievalConfig:DynamicRetrievalConfig",
	"DynamicRetrievalConfig":    "dynamicThreshold mode",
	"McpServer":                 "name streamableHttpTransport:StreamableHttpTransport",
	"StreamableHttpTransport":   "headers sseReadTimeout terminateOnClose timeout url",
	"UrlContext":                "",

	"BidiGenerateContentSetup":       "contextWindowCompression:ContextWindowCompressionConfig generationConfig:GenerationConfig historyConfig:HistoryConfig inputAudioTranscription:AudioTranscriptionConfig labels model outputAudioTranscription:AudioTranscriptionConfig proactivity:ProactivityConfig realtimeInputConfig:RealtimeInputConfig sessionResumption:SessionResumptionConfig systemInstruction:Content tools:Tool",
	"ProactivityConfig":              "proactiveAudio proactiveVideo",
	"ContextWindowCompressionConfig": "slidingWindow:SlidingWindow triggerTokens",
	"SlidingWindow":                  "targetTokens",
	"HistoryConfig":                  "initialHistoryInClientContent",
	"RealtimeInputConfig":            "activityHandling automaticActivityDetection:AutomaticActivityDetection interimTranscriptTimestampEnabled turnCoverage",
	"AutomaticActivityDetection":     "disabled endOfSpeechSensitivity prefixPaddingMs silenceDurationMs startOfSpeechSensitivity",
	"SessionResumptionConfig":        "handle",
	"AuthToken":                      "bidiGenerateContentSetup:BidiGenerateContentSetup expireTime fieldMask name newSessionExpireTime uses",
}

var liveMessages = map[string]string{
	"BidiGenerateContentClientMessage": "setup:BidiGenerateContentSetup clientContent:BidiGenerateContentClientContent realtimeInput:BidiGenerateContentRealtimeInput toolResponse:BidiGenerateContentToolResponse",
	"BidiGenerateContentClientContent": "turns:Content turnComplete",
	"BidiGenerateContentRealtimeInput": "mediaChunks:Blob audio:Blob video:Blob activityStart activityEnd mediaResolution audioStreamEnd text",
	"BidiGenerateContentToolResponse":  "functionResponses:FunctionResponse",
}

// supplementalMessages holds Vertex AI v1beta1 ImageConfig extensions
// (imageOutputOptions, personGeneration, prominentPeople, outputMimeType,
// outputCompressionQuality) that are not in the pinned spec/vendor/google
// Discovery snapshot.
var supplementalMessages = map[string]string{
	"ImageConfig":        "imageOutputOptions:ImageOutputOptions outputCompressionQuality outputMimeType personGeneration prominentPeople",
	"ImageOutputOptions": "compressionQuality mimeType",
}

type keyField struct {
	camel string
	child *keyMessage
	bit   uint64
}

type keyMessage struct {
	fields map[string]*keyField
}

var (
	keyMessages                   = buildKeyMessages([]map[string]string{requestMessages, liveMessages}, supplementalMessages)
	generateContentRequestKeys    = keyMessages["GenerateContentRequest"]
	countTokensRequestKeys        = keyMessages["CountTokensRequest"]
	embedContentRequestKeys       = keyMessages["EmbedContentRequest"]
	batchEmbedContentsRequestKeys = keyMessages["BatchEmbedContentsRequest"]
	liveClientMessageKeys         = keyMessages["BidiGenerateContentClientMessage"]
	liveSetupKeys                 = keyMessages["BidiGenerateContentSetup"]
	authTokenKeys                 = keyMessages["AuthToken"]
)

func snakeName(camel string) string {
	if strings.HasPrefix(camel, "_") {
		return camel
	}
	var b strings.Builder
	for i := range len(camel) {
		c := camel[i]
		if c >= 'A' && c <= 'Z' {
			b.WriteByte('_')
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

func buildKeyMessages(specs []map[string]string, supplements ...map[string]string) map[string]*keyMessage {
	out := map[string]*keyMessage{}
	lists := map[string]string{}
	for _, spec := range specs {
		for name, list := range spec {
			if _, dup := out[name]; dup {
				panic("googlegeneratecontent: message " + name + " is listed twice")
			}
			out[name] = &keyMessage{fields: map[string]*keyField{}}
			lists[name] = list
		}
	}
	for _, sup := range supplements {
		for name, list := range sup {
			if _, exists := out[name]; !exists {
				out[name] = &keyMessage{fields: map[string]*keyField{}}
				lists[name] = list
				continue
			}
			if list != "" {
				if lists[name] != "" {
					lists[name] += " " + list
				} else {
					lists[name] = list
				}
			}
		}
	}
	for name, list := range lists {
		m := out[name]
		if m == nil || m.fields == nil {
			continue
		}
		entries := strings.Fields(list)
		if len(entries) > 64 {
			panic("googlegeneratecontent: message " + name + " has more than 64 fields")
		}
		for i, entry := range entries {
			camel, typ, _ := strings.Cut(entry, ":")
			f := &keyField{camel: camel, bit: 1 << uint(i)}
			if typ != "" {
				child, ok := out[typ]
				if !ok {
					panic("googlegeneratecontent: field " + name + "." + camel + " references unknown message " + typ)
				}
				f.child = child
			}
			for _, key := range []string{camel, snakeName(camel)} {
				if prev, ok := m.fields[key]; ok && prev != f {
					panic("googlegeneratecontent: message " + name + " has two fields spelled " + key)
				}
				m.fields[key] = f
			}
		}
	}
	return out
}

// CamelRequestKeys handles camel request keys.
func CamelRequestKeys(body []byte) []byte {
	return camelKeys(generateContentRequestKeys, body)
}

// CamelCountTokensRequestKeys handles camel count tokens request keys.
func CamelCountTokensRequestKeys(body []byte) []byte {
	return camelKeys(countTokensRequestKeys, body)
}

// CamelEmbedContentRequestKeys handles camel embed content request keys.
func CamelEmbedContentRequestKeys(body []byte) []byte {
	return camelKeys(embedContentRequestKeys, body)
}

// CamelBatchEmbedContentsRequestKeys handles camel batch embed contents request keys.
func CamelBatchEmbedContentsRequestKeys(body []byte) []byte {
	return camelKeys(batchEmbedContentsRequestKeys, body)
}

// CamelLiveClientMessageKeys handles camel live client message keys.
func CamelLiveClientMessageKeys(frame []byte) []byte {
	return camelKeys(liveClientMessageKeys, frame)
}

// CamelLiveSetupKeys handles camel live setup keys.
func CamelLiveSetupKeys(setup []byte) []byte {
	return camelKeys(liveSetupKeys, setup)
}

// CamelAuthTokenRequestKeys handles camel auth token request keys.
func CamelAuthTokenRequestKeys(body []byte) []byte {
	return camelKeys(authTokenKeys, body)
}

// CamelFieldMaskPath handles camel field mask path.
// See https://protobuf.dev/programming-guides/json/
func CamelFieldMaskPath(root, path string) string {
	m := keyMessages[root]
	if m == nil || strings.IndexByte(path, '_') < 0 {
		return path
	}
	var b strings.Builder
	b.Grow(len(path))
	rest := path
	for rest != "" {
		segment, tail, more := strings.Cut(rest, ".")
		var f *keyField
		if m != nil {
			f = m.fields[segment]
		}
		if f == nil {
			b.WriteString(rest)
			break
		}
		b.WriteString(f.camel)
		if more {
			b.WriteByte('.')
		}
		m, rest = f.child, tail
	}
	return b.String()
}

// CamelGenerationConfig handles camel generation config.
func CamelGenerationConfig(body []byte) []byte {
	values := gjson.GetManyBytes(body, "generationConfig", "generation_config")
	config, snake := values[0], values[1]
	if snake.Exists() && (!config.Exists() || config.Type == gjson.Null || (snake.Type != gjson.Null && snake.Index > config.Index)) {
		config = snake
	}
	if !config.Exists() {
		return nil
	}
	return camelKeys(keyMessages["GenerationConfig"], []byte(config.Raw))
}

// CamelGenerationConfigMember handles camel generation config member.
func CamelGenerationConfigMember(raw []byte) []byte {
	return camelKeys(keyMessages["GenerationConfig"], raw)
}

// CamelKeysForCodec handles camel keys for codec.
func CamelKeysForCodec(codecID string, body []byte) []byte {
	switch codecID {
	case "google_generate_content":
		return CamelRequestKeys(body)
	case "google_count_tokens":
		return CamelCountTokensRequestKeys(body)
	}
	return body
}

func camelKeys(root *keyMessage, body []byte) []byte {
	if bytes.IndexByte(body, '_') < 0 && !bytes.Contains(body, []byte(`\u005f`)) && !bytes.Contains(body, []byte(`\u005F`)) {
		return body
	}
	w := keyWalker{in: body}
	w.space()
	if w.pos >= len(body) || body[w.pos] != '{' {
		return body
	}
	w.object(root)
	if w.bad || w.out == nil {
		return body
	}
	return append(w.out, body[w.copied:]...)
}

type keyWalker struct {
	in     []byte
	pos    int
	out    []byte
	copied int
	bad    bool
}

type keyMark struct {
	n, copied int
}

func (w *keyWalker) mark() keyMark {
	if w.out == nil {
		return keyMark{n: -1}
	}
	return keyMark{n: len(w.out), copied: w.copied}
}

func (w *keyWalker) restore(m keyMark) {
	if m.n < 0 {
		w.out, w.copied = nil, 0
		return
	}
	w.out, w.copied = w.out[:m.n], m.copied
}

func (w *keyWalker) space() {
	for w.pos < len(w.in) {
		switch w.in[w.pos] {
		case ' ', '\t', '\n', '\r':
			w.pos++
		default:
			return
		}
	}
}

func (w *keyWalker) skipString() {
	i := w.pos + 1
	for {
		j := bytes.IndexByte(w.in[i:], '"')
		if j < 0 {
			w.bad, w.pos = true, len(w.in)
			return
		}
		i += j
		escapes := 0
		for k := i - 1; k > w.pos && w.in[k] == '\\'; k-- {
			escapes++
		}
		i++
		if escapes%2 == 0 {
			w.pos = i
			return
		}
	}
}

func (w *keyWalker) skipValue() {
	if w.pos >= len(w.in) {
		w.bad = true
		return
	}
	switch w.in[w.pos] {
	case '"':
		w.skipString()
		return
	case '{', '[':
	default:

		for w.pos < len(w.in) {
			switch w.in[w.pos] {
			case ',', '}', ']', ' ', '\t', '\n', '\r':
				return
			}
			w.pos++
		}
		return
	}
	depth := 0
	for w.pos < len(w.in) {
		switch w.in[w.pos] {
		case '"':
			w.skipString()
			if w.bad {
				return
			}
			continue
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				w.pos++
				return
			}
		}
		w.pos++
	}
	w.bad = true
}

func (w *keyWalker) rename(ks, ke int, camel string) {
	if w.out == nil {
		w.out = make([]byte, 0, len(w.in))
	}
	w.out = append(w.out, w.in[w.copied:ks]...)
	w.out = append(w.out, '"')
	w.out = append(w.out, camel...)
	w.out = append(w.out, '"')
	w.copied = ke
}

func decodeMemberKey(rawQuoted []byte) (name string, escaped bool, ok bool) {
	inner := rawQuoted[1 : len(rawQuoted)-1]
	if bytes.IndexByte(inner, '\\') < 0 {
		return string(inner), false, true
	}
	if err := json.Unmarshal(rawQuoted, &name); err != nil {
		return "", false, false
	}
	return name, true, true
}

func (w *keyWalker) object(m *keyMessage) {
	if m == nil || m.fields == nil {
		w.skipValue()
		return
	}
	start, mark := w.pos, w.mark()
	w.pos++
	var camel, snake uint64
	for {
		w.space()
		if w.pos >= len(w.in) {
			w.bad = true
			return
		}
		if w.in[w.pos] == '}' {
			w.pos++
			return
		}
		if w.in[w.pos] != '"' {
			w.bad = true
			return
		}
		ks := w.pos
		w.skipString()
		ke := w.pos
		w.space()
		if w.bad || w.pos >= len(w.in) || w.in[w.pos] != ':' {
			w.bad = true
			return
		}
		w.pos++
		w.space()
		var f *keyField
		var alias bool
		if bytes.IndexByte(w.in[ks+1:ke-1], '\\') < 0 {
			f = m.fields[string(w.in[ks+1:ke-1])]
			if f != nil {
				alias = ke-ks-2 != len(f.camel)
			}
		} else {
			keyName, _, keyOK := decodeMemberKey(w.in[ks:ke])
			if !keyOK {
				w.bad = true
				return
			}
			f = m.fields[keyName]
			if f != nil {
				alias = keyName != f.camel
			}
		}
		if f == nil {
			w.skipValue()
		} else {
			if (alias && (camel|snake)&f.bit != 0) || (!alias && snake&f.bit != 0) {
				w.restore(mark)
				w.pos = start
				w.mergedObject(m)
				return
			}
			if alias {
				snake |= f.bit
				w.rename(ks, ke, f.camel)
			} else {
				camel |= f.bit
			}
			w.fieldValue(f)
		}
		if w.bad {
			return
		}
		w.space()
		if w.pos >= len(w.in) {
			w.bad = true
			return
		}
		switch w.in[w.pos] {
		case ',':
			w.pos++
		case '}':
			w.pos++
			return
		default:
			w.bad = true
			return
		}
	}
}

func (w *keyWalker) fieldValue(f *keyField) {
	if f.child == nil || w.pos >= len(w.in) {
		w.skipValue()
		return
	}
	switch w.in[w.pos] {
	case '{':
		w.object(f.child)
		return
	case '[':
	default:
		w.skipValue()
		return
	}
	w.pos++
	for {
		w.space()
		if w.pos >= len(w.in) {
			w.bad = true
			return
		}
		switch w.in[w.pos] {
		case ']':
			w.pos++
			return
		case '{':
			w.object(f.child)
		default:
			w.skipValue()
		}
		if w.bad {
			return
		}
		w.space()
		if w.pos >= len(w.in) {
			w.bad = true
			return
		}
		switch w.in[w.pos] {
		case ',':
			w.pos++
		case ']':
			w.pos++
			return
		default:
			w.bad = true
			return
		}
	}
}

type keyMember struct {
	ks, ke, vs, ve int
	f              *keyField
	alias, null    bool
}

func (w *keyWalker) mergedObject(m *keyMessage) {
	if m == nil || m.fields == nil {
		w.skipValue()
		return
	}
	start := w.pos
	w.pos++
	var members []keyMember
	for closed := false; !closed; {
		w.space()
		if w.pos >= len(w.in) {
			w.bad = true
			return
		}
		if w.in[w.pos] == '}' {
			w.pos++
			break
		}
		if w.in[w.pos] != '"' {
			w.bad = true
			return
		}
		mem := keyMember{ks: w.pos}
		w.skipString()
		mem.ke = w.pos
		w.space()
		if w.bad || w.pos >= len(w.in) || w.in[w.pos] != ':' {
			w.bad = true
			return
		}
		w.pos++
		w.space()
		mem.vs = w.pos
		w.skipValue()
		if w.bad {
			return
		}
		mem.ve = w.pos
		keyName, _, keyOK := decodeMemberKey(w.in[mem.ks:mem.ke])
		if !keyOK {
			w.bad = true
			return
		}
		if mem.f = m.fields[keyName]; mem.f != nil {
			mem.alias = keyName != mem.f.camel
			mem.null = string(w.in[mem.vs:mem.ve]) == "null"
		}
		members = append(members, mem)
		w.space()
		if w.pos >= len(w.in) {
			w.bad = true
			return
		}
		switch w.in[w.pos] {
		case ',':
			w.pos++
		case '}':
			w.pos++
			closed = true
		default:
			w.bad = true
			return
		}
	}
	end := w.pos
	if w.out == nil {
		w.out = make([]byte, 0, len(w.in))
	}
	w.out = append(w.out, w.in[w.copied:start]...)
	w.out = append(w.out, '{')
	first := true
	for i := range members {
		mem := &members[i]
		if mem.f != nil && !keptMember(members, i) {
			continue
		}
		if !first {
			w.out = append(w.out, ',')
		}
		first = false
		if mem.f != nil {
			w.out = append(w.out, '"')
			w.out = append(w.out, mem.f.camel...)
			w.out = append(w.out, '"')
		} else {
			w.out = append(w.out, w.in[mem.ks:mem.ke]...)
		}
		w.out = append(w.out, ':')
		w.copied, w.pos = mem.vs, mem.vs
		if mem.f != nil {
			w.fieldValue(mem.f)
			if w.bad {
				return
			}
		}
		w.out = append(w.out, w.in[w.copied:mem.ve]...)
	}
	w.out = append(w.out, '}')
	w.pos, w.copied = end, end
}

func keptMember(members []keyMember, i int) bool {
	f := members[i].f
	alias, last := false, -1
	for j := range members {
		if members[j].f != f {
			continue
		}
		alias = alias || members[j].alias
		if last < 0 || !members[j].null || members[last].null {
			last = j
		}
	}
	return !alias || last == i
}
