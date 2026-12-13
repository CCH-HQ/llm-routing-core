// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const googleProviderNamespace = "google"

const (
	googleMaxQuestions     = 1000
	googleMinOptions       = 2
	googleMaxOptions       = 255
	googleMaxOptionChars   = 128
	googleMaxOptionBytes   = 512
	googleMaxQuestionChars = 64
)

var googleQuestionKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

const generatedQuestionKeyPrefix = "cchp_q"

var googleMediaTypes = map[string]map[string]bool{
	"image":    setOf("image/png", "image/jpeg", "image/webp", "image/heic", "image/heif", "image/gif", "image/bmp", "image/tiff"),
	"audio":    setOf("audio/wav", "audio/mp3", "audio/mpeg", "audio/aiff", "audio/aac", "audio/ogg", "audio/flac", "audio/m4a", "audio/opus", "audio/webm", "audio/l16", "audio/alaw", "audio/mulaw"),
	"video":    setOf("video/mp4", "video/mpeg", "video/mov", "video/avi", "video/webm", "video/wmv", "video/x-flv", "video/3gpp"),
	"document": setOf("application/pdf"),
}

var imageExtensionTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".heic": "image/heic",
	".heif": "image/heif", ".gif": "image/gif", ".bmp": "image/bmp", ".tif": "image/tiff", ".tiff": "image/tiff",
}

func setOf(values ...string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		out[v] = true
	}
	return out
}

func decodeGoogleRequest(root gjson.Result) (*composite.DecisionRequest, error) {
	req := &composite.DecisionRequest{Ext: &composite.RequestExt{DecisionFacts: &ext.DecisionFacts{}}}
	input := root.Get("input")
	var blocks []gjson.Result
	switch {
	case input.Type == gjson.String:
		req.State = []v4.DecisionModelStatePart{textPart(input.Str)}
	case input.IsObject():
		blocks = []gjson.Result{input}
	case input.IsArray():
		blocks = input.Array()
	default:
		return nil, fmt.Errorf("evaluation decode request: input must be a string, a content block or an array of content blocks")
	}
	for i, block := range blocks {
		blockType := block.Get("type").Str
		if blockType == "text" {
			text := block.Get("text")
			if text.Type != gjson.String {
				return nil, fmt.Errorf("evaluation decode request: input[%d].text must be a string", i)
			}
			if n := len(req.State); n > 0 && req.State[n-1].Type == v4.DecisionModelStatePartTypeText {
				merged := *req.State[n-1].Text + text.Str
				req.State[n-1].Text = &merged
				continue
			}
			req.State = append(req.State, textPart(text.Str))
			continue
		}
		if _, ok := googleMediaTypes[blockType]; !ok {
			return nil, fmt.Errorf("evaluation decode request: input[%d] has unknown content type %q", i, blockType)
		}
		part, err := googleMediaPart(block)
		if err != nil {
			return nil, fmt.Errorf("evaluation decode request: input[%d]: %w", i, err)
		}
		req.State = append(req.State, part)
	}
	if req.State == nil {
		req.State = []v4.DecisionModelStatePart{}
	}
	questions := root.Get("questions")
	if !questions.IsObject() {
		return nil, fmt.Errorf("evaluation decode request: questions must be an object keyed by question key")
	}
	ordered := []composite.DecisionQuestion{}
	var decodeErr error
	questions.ForEach(func(key, q gjson.Result) bool {
		question := composite.DecisionQuestion{Name: key.Str, Facts: ext.DecisionQuestionFacts{Named: true}}
		instructions, err := googleInstructions(q.Get("instructions"))
		if err != nil {
			decodeErr = fmt.Errorf("evaluation decode request: question %q: %w", key.Str, err)
			return false
		}
		question.Instructions = composite.DecisionText(instructions)
		criteria := q.Get("criteria")
		switch q.Get("type").Str {
		case "noul":
			question.Type = v4.DecisionModelQuestionTypeBoolean
			if criteria.IsObject() {
				wire := &orderedObject{}
				if v := criteria.Get("true_description"); v.Type == gjson.String {
					wire.set("true", v.Str)
				}
				if v := criteria.Get("false_description"); v.Type == gjson.String {
					wire.set("false", v.Str)
				}
				if len(wire.keys) > 0 {
					question.Criteria = mustJSON(wire)
				}
			}
		case "choice":
			question.Type = v4.DecisionModelQuestionTypeChoice
			question.Criteria = rawOrNull(criteria)
		case "score":
			question.Type = v4.DecisionModelQuestionTypeScore
			question.Criteria = rawOrNull(criteria)
		default:
			decodeErr = fmt.Errorf("evaluation decode request: question %q has unknown type %q", key.Str, q.Get("type").Str)
			return false
		}
		ordered = append(ordered, question)
		return true
	})
	if decodeErr != nil {
		return nil, decodeErr
	}
	if err := req.SetQuestions(ordered); err != nil {
		return nil, fmt.Errorf("evaluation decode request: %w", err)
	}
	return req, nil
}

func googleInstructions(instructions gjson.Result) (string, error) {
	if instructions.Type == gjson.String {
		return instructions.Str, nil
	}
	var blocks []gjson.Result
	switch {
	case instructions.IsObject():
		blocks = []gjson.Result{instructions}
	case instructions.IsArray():
		blocks = instructions.Array()
	default:
		return "", fmt.Errorf("instructions must be a string, a text block or an array of text blocks")
	}
	var b strings.Builder
	for _, block := range blocks {
		if block.Get("type").Str != "text" || block.Get("text").Type != gjson.String {
			return "", fmt.Errorf("instructions accept text blocks only")
		}
		b.WriteString(block.Get("text").Str)
	}
	return b.String(), nil
}

func googleMediaPart(block gjson.Result) (v4.DecisionModelStatePart, error) {
	part := v4.DecisionModelStatePart{Type: v4.DecisionModelStatePartTypeFile}
	mediaType := block.Get("mime_type")
	if mediaType.Type != gjson.String || mediaType.Str == "" {
		return part, fmt.Errorf("mime_type is required")
	}
	part.MediaType = &mediaType.Str
	data, uri := block.Get("data"), block.Get("uri")
	switch {
	case data.Type == gjson.String && data.Str != "":
		part.Data = &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data.Str}
	case uri.Type == gjson.String && uri.Str != "":
		part.Data = &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: &uri.Str}
	default:
		return part, fmt.Errorf("the block has neither data nor uri")
	}
	block.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "type", "data", "uri", "mime_type":
		default:
			part.ProviderOptions = setProviderOption(part.ProviderOptions, googleProviderNamespace, key.Str, json.RawMessage(value.Raw))
		}
		return true
	})
	return part, nil
}

func googleQuestionKeys(questions []composite.DecisionQuestion) []string {
	keys := make([]string, len(questions))
	used := make(map[string]bool, len(questions))
	for i, question := range questions {
		if googleQuestionKey.MatchString(question.Name) {
			keys[i] = question.Name
			used[question.Name] = true
		}
	}
	for i := range questions {
		if keys[i] != "" {
			continue
		}
		key := generatedQuestionKeyPrefix + strconv.Itoa(i)
		for used[key] {
			key += "_"
		}
		keys[i] = key
		used[key] = true
	}
	return keys
}

func googleUnsupported(field, reason string) error {
	return &structure.UnsupportedError{Field: field, Reason: reason}
}

func encodeGoogleRequest(model string, req *composite.DecisionRequest) ([]byte, error) {
	facts, err := req.DecisionFactsOf()
	if err != nil {
		return nil, err
	}
	questions, err := req.OrderedQuestions()
	if err != nil {
		return nil, err
	}
	if len(questions) < 1 || len(questions) > googleMaxQuestions {
		return nil, googleUnsupported("questions", fmt.Sprintf("Gemini Decisions takes 1 to %d questions per request, and the request has %d", googleMaxQuestions, len(questions)))
	}
	if err := InstructionImageUnsupported(questions, "Gemini Decisions"); err != nil {
		return nil, err
	}
	input, err := googleInput(req.State, facts.InputItems, questions)
	if err != nil {
		return nil, err
	}
	out := &orderedObject{}
	out.set("model", model)
	out.set("input", input)
	wireQuestions := &orderedObject{}
	for i, key := range googleQuestionKeys(questions) {
		wire, err := googleQuestion(questions[i])
		if err != nil {
			return nil, err
		}
		wireQuestions.set(key, wire)
	}
	out.set("questions", wireQuestions)
	return json.Marshal(out)
}

func googleQuestion(question composite.DecisionQuestion) (*orderedObject, error) {
	instructions, err := composite.DecisionInputText(question.Instructions)
	if err != nil {
		return nil, err
	}
	wire := &orderedObject{}
	switch question.Type {
	case v4.DecisionModelQuestionTypeBoolean:
		wire.set("type", "noul")
		wire.set("instructions", instructions)
		whenTrue, whenFalse, err := question.BooleanCriteria()
		if err != nil {
			return nil, err
		}
		criteria := &orderedObject{}
		for _, c := range []struct {
			key string
			raw json.RawMessage
		}{{"true_description", whenTrue}, {"false_description", whenFalse}} {
			text, err := composite.DecisionInputText(c.raw)
			if err != nil {
				return nil, err
			}
			if text != "" {
				criteria.set(c.key, text)
			}
		}
		if len(criteria.keys) > 0 {
			wire.set("criteria", criteria)
		}
	case v4.DecisionModelQuestionTypeChoice:
		wire.set("type", "choice")
		wire.set("instructions", instructions)
		options, err := question.Options()
		if err != nil {
			return nil, err
		}
		if len(options) < googleMinOptions || len(options) > googleMaxOptions {
			return nil, googleUnsupported("questions", fmt.Sprintf("question %q has %d options, and a Gemini Decisions choice question takes %d to %d", question.Name, len(options), googleMinOptions, googleMaxOptions))
		}
		criteria := &orderedObject{}
		for _, option := range options {
			if reason := googleOptionKeyProblem(option.Value); reason != "" {
				return nil, googleUnsupported("questions", fmt.Sprintf("question %q has an option that %s, which Gemini Decisions does not accept as an option key", question.Name, reason))
			}
			description, err := composite.DecisionInputText(option.Description)
			if err != nil {
				return nil, err
			}
			criteria.set(option.Value, description)
		}
		wire.set("criteria", criteria)
	case v4.DecisionModelQuestionTypeScore:
		wire.set("type", "score")
		wire.set("instructions", instructions)
		levels, err := question.Levels()
		if err != nil {
			return nil, err
		}
		if len(levels) < googleMinOptions || len(levels) > googleMaxOptions {
			return nil, googleUnsupported("questions", fmt.Sprintf("question %q has %d levels, and a Gemini Decisions score question takes %d to %d", question.Name, len(levels), googleMinOptions, googleMaxOptions))
		}
		criteria := make([]string, 0, len(levels))
		for index, level := range levels {
			text, err := googleLevelText(level, question.Facts.LevelLabels != nil)
			if err != nil {
				return nil, err
			}
			if text == "" {
				return nil, googleUnsupported("questions", fmt.Sprintf("level %d of question %q has no text, and Gemini Decisions score levels are non-empty strings", index, question.Name))
			}
			criteria = append(criteria, text)
		}
		wire.set("criteria", criteria)
	default:
		return nil, fmt.Errorf("evaluation encode request: question %q has unknown type %q", question.Name, question.Type)
	}
	return wire, nil
}

func googleLevelText(level composite.DecisionLevel, labelled bool) (string, error) {
	description, err := composite.DecisionInputText(level.Description)
	if err != nil {
		return "", err
	}
	switch {
	case !labelled || level.Label == "":
		return description, nil
	case description == "":
		return level.Label, nil
	}
	return level.Label + ": " + description, nil
}

func googleOptionKeyProblem(key string) string {
	switch {
	case key == "":
		return "is empty"
	case utf8.RuneCountInString(key) > googleMaxOptionChars || len(key) > googleMaxOptionBytes:
		return fmt.Sprintf("is longer than %d characters or %d bytes", googleMaxOptionChars, googleMaxOptionBytes)
	case strings.TrimSpace(key) != key:
		return "has leading or trailing whitespace"
	}
	for _, r := range key {
		if unicode.IsControl(r) || (r != ' ' && unicode.IsSpace(r)) {
			return "has a control character or a space other than the ASCII space"
		}
	}
	return ""
}

type googleBlocks struct {
	blocks   []*orderedObject
	lastText int
	texts    []string
}

func (b *googleBlocks) text(s string) {
	if b.lastText > 0 {
		b.texts[b.lastText-1] += "\n" + s
		return
	}
	b.blocks = append(b.blocks, nil)
	b.texts = append(b.texts, s)
	b.lastText = len(b.blocks)
}

func (b *googleBlocks) media(part v4.DecisionModelStatePart) error {
	block, err := googleMediaBlock(part)
	if err != nil {
		return err
	}
	b.blocks = append(b.blocks, block)
	b.texts = append(b.texts, "")
	b.lastText = 0
	return nil
}

func (b *googleBlocks) value() any {
	if len(b.blocks) == 1 && b.blocks[0] == nil {
		return b.texts[0]
	}
	out := make([]*orderedObject, len(b.blocks))
	for i, block := range b.blocks {
		if block == nil {
			block = &orderedObject{}
			block.set("type", "text")
			block.set("text", b.texts[i])
		}
		out[i] = block
	}
	return out
}

func googleInput(state []v4.DecisionModelStatePart, items []ext.DecisionInputItem, questions []composite.DecisionQuestion) (any, error) {
	blocks := &googleBlocks{}
	if items == nil {
		for _, part := range state {
			if part.Type != v4.DecisionModelStatePartTypeFile {
				blocks.text(partText(part))
				continue
			}
			reference, err := stringProviderOption(part.ProviderOptions, typeSafeProviderNamespace, optionAssetReference)
			if err != nil {
				return nil, err
			}
			if reference != "" {
				if questionsMention(questions, reference) {
					return nil, googleUnsupported("questions", fmt.Sprintf("the TypeSafe SystemOne image %q is referenced from a question, and Gemini Decisions question instructions accept text only", reference))
				}
				blocks.text(reference + ":")
			}
			if err := blocks.media(part); err != nil {
				return nil, err
			}
		}
		return blocks.value(), nil
	}
	covered := 0
	for i, item := range items {
		if item.Parts < 0 || covered+int(item.Parts) > len(state) {
			return nil, fmt.Errorf("evaluation encode request: ext.DecisionFacts.inputItems[%d] covers more parts than state has", i)
		}
		covered += int(item.Parts)
	}
	if covered != len(state) {
		return nil, fmt.Errorf("evaluation encode request: ext.DecisionFacts.inputItems covers %d of %d state parts", covered, len(state))
	}
	if userMessagesOnly(items) {
		next := 0
		for _, item := range items {
			var text strings.Builder
			pending := false
			flush := func() {
				if pending {
					blocks.text(text.String())
					text.Reset()
					pending = false
				}
			}
			for _, part := range state[next : next+int(item.Parts)] {
				if part.Type == v4.DecisionModelStatePartTypeFile {
					flush()
					if err := blocks.media(part); err != nil {
						return nil, err
					}
					continue
				}
				text.WriteString(partText(part))
				pending = true
			}
			flush()
			next += int(item.Parts)
		}
		return blocks.value(), nil
	}
	references := map[int]string{}
	for i, part := range state {
		if part.Type != v4.DecisionModelStatePartTypeFile || part.Data == nil {
			continue
		}
		content := part.Data.Data
		if part.Data.URL != nil {
			content = *part.Data.URL
		}
		sum := sha256.Sum256([]byte(content))
		references[i] = generatedReferencePrefix + hex.EncodeToString(sum[:8]) + "-" + strconv.Itoa(i)
	}
	conversation, err := systemOneItemsState(state, items, references)
	if err != nil {
		return nil, err
	}
	blocks.text(string(mustJSON(conversation)))
	for i, part := range state {
		if part.Type != v4.DecisionModelStatePartTypeFile {
			continue
		}
		blocks.text(references[i] + ":")
		if err := blocks.media(part); err != nil {
			return nil, err
		}
	}
	return blocks.value(), nil
}

func userMessagesOnly(items []ext.DecisionInputItem) bool {
	for _, item := range items {
		if item.Type != ext.DecisionInputItemTypeMessage || item.Role == nil || *item.Role != ext.DecisionInputItemRoleUser {
			return false
		}
		for _, partType := range item.PartTypes {
			if partType == ext.DecisionInputItemPartTypesRefusal {
				return false
			}
		}
	}
	return true
}

func googleMediaBlock(part v4.DecisionModelStatePart) (*orderedObject, error) {
	if part.Data == nil || part.MediaType == nil {
		return nil, fmt.Errorf("evaluation encode request: the file part has no data or no media type")
	}
	mediaType := strings.ToLower(*part.MediaType)
	isURL := part.Data.Type == v4.SharedFileDataTypeURL && part.Data.URL != nil
	if isURL && !strings.HasPrefix(strings.ToLower(*part.Data.URL), "https://") {
		return nil, googleUnsupported("input", "Gemini Decisions takes media as inline base64 bytes, Files API URIs or HTTPS URLs, and the media address is none of these")
	}
	switch mediaType {
	case "image/jpg":
		mediaType = "image/jpeg"
	case "image":
		if !isURL {
			return nil, googleUnsupported("input", "Gemini Decisions needs the real MIME type of an image, and the image has none")
		}

		path, _, _ := strings.Cut(*part.Data.URL, "?")
		inferred, ok := "", false
		if dot := strings.LastIndex(path, "."); dot >= 0 {
			inferred, ok = imageExtensionTypes[strings.ToLower(path[dot:])]
		}
		if !ok {
			return nil, googleUnsupported("input", "Gemini Decisions needs the real MIME type of an image, and the image URL does not show its format: send the image as a base64 data URL")
		}
		mediaType = inferred
	}
	blockType := ""
	for candidate, accepted := range googleMediaTypes {
		if accepted[mediaType] {
			blockType = candidate
		}
	}
	if blockType == "" {
		return nil, googleUnsupported("input", fmt.Sprintf("Gemini Decisions does not accept %s media", mediaType))
	}
	block := &orderedObject{}
	block.set("type", blockType)
	if isURL {
		block.set("uri", *part.Data.URL)
	} else {
		block.set("data", part.Data.Data)
	}
	block.set("mime_type", mediaType)
	if raw, ok := part.ProviderOptions[googleProviderNamespace]; ok {
		if !gjson.ValidBytes(raw) {
			return nil, fmt.Errorf("evaluation: providerOptions.%s is not valid JSON", googleProviderNamespace)
		}
		gjson.ParseBytes(raw).ForEach(func(key, value gjson.Result) bool {
			block.set(key.Str, json.RawMessage(value.Raw))
			return true
		})
	}
	return block, nil
}
