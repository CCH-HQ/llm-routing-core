// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	EndpointConversation = "conversation"
	EndpointEmbedding    = "embedding"
	EndpointImage        = "image"
	EndpointVideo        = "video"
	EndpointModel3D      = "model3d"
	EndpointTokenCount   = "token_count"
)

type ProjectionError struct {
	Reason string
}

func (e *ProjectionError) Error() string {
	return "unsupported cross-endpoint conversion: " + e.Reason
}

type projectionPair struct{ from, to string }

var projections = map[projectionPair]func(*composite.Request) (*composite.Request, error){
	{EndpointConversation, EndpointEmbedding}:  ConversationToEmbedding,
	{EndpointConversation, EndpointImage}:      ConversationToImage,
	{EndpointConversation, EndpointVideo}:      ConversationToVideo,
	{EndpointConversation, EndpointModel3D}:    ConversationToModel3D,
	{EndpointConversation, EndpointTokenCount}: ConversationToTokenCount,
	{EndpointEmbedding, EndpointConversation}:  EmbeddingToConversation,
	{EndpointImage, EndpointConversation}:      ImageToConversation,

	{EndpointConversation, EndpointSpeech}:        ConversationToSpeech,
	{EndpointSpeech, EndpointConversation}:        SpeechToConversation,
	{EndpointConversation, EndpointTranscription}: ConversationToTranscription,
	{EndpointTranscription, EndpointConversation}: TranscriptionToConversation,
}

func CanProject(from, to string) bool {
	if from == to {
		return true
	}
	_, ok := projections[projectionPair{from, to}]
	return ok
}

// ProjectionPairs handles projection pairs.
func ProjectionPairs() [][2]string {
	out := make([][2]string, 0, len(projections))
	for p := range projections {
		out = append(out, [2]string{p.from, p.to})
	}
	slices.SortFunc(out, func(a, b [2]string) int { return strings.Compare(a[0]+a[1], b[0]+b[1]) })
	return out
}

// Project handles project.
func Project(req *composite.Request, from, to string) (*composite.Request, error) {
	if from == to {
		return req, nil
	}
	f, ok := projections[projectionPair{from, to}]
	if !ok {
		return nil, &ProjectionError{Reason: fmt.Sprintf("no projection from %s to %s", from, to)}
	}
	return f(req.Clone())
}

func lossy(x *composite.RequestExt, wirePath, reason string) {
	if x.Audit == nil {
		x.Audit = &ext.Audit{}
	}
	x.Audit.FieldAudit = append(x.Audit.FieldAudit, ext.AuditFieldAudit{
		Direction: structure.Ptr("request"), Kind: structure.Ptr("lossy"), WirePath: wirePath, Reason: structure.Ptr(reason),
	})
}

func carriedExt(x *composite.RequestExt) *composite.RequestExt {
	if x == nil {
		return &composite.RequestExt{}
	}
	return &composite.RequestExt{SessionFacts: x.SessionFacts, GatewayFacts: x.GatewayFacts, CacheFacts: x.CacheFacts, Audit: x.Audit, ClientCallback: x.ClientCallback}
}

func userTexts(parts []composite.UserPart) []string {
	var out []string
	for _, p := range parts {
		if p.Type == v4.LanguageModelMessageUserContentTypeText && structure.Deref(p.Text) != "" {
			out = append(out, *p.Text)
		}
	}
	return out
}

func lastUserText(prompt []composite.Message) string {
	for i := len(prompt) - 1; i >= 0; i-- {
		if prompt[i].Role != v4.LanguageModelMessageRoleUser {
			continue
		}
		if texts := userTexts(prompt[i].User); len(texts) > 0 {
			return strings.Join(texts, "\n")
		}
	}
	return ""
}

func userImages(prompt []composite.Message) []composite.UserPart {
	var out []composite.UserPart
	for _, m := range prompt {
		if m.Role != v4.LanguageModelMessageRoleUser {
			continue
		}
		for _, p := range m.User {
			if p.Type == v4.LanguageModelMessageUserContentTypeFile && structure.TopLevelMediaType(structure.Deref(p.MediaType)) == "image" && p.Data != nil {
				out = append(out, p)
			}
		}
	}
	return out
}

func auditConversationLoss(lang *composite.LanguageRequest, x *composite.RequestExt, target string) {
	if len(lang.Tools) > 0 {
		lossy(x, "$.tools", target+" endpoint cannot consume tool definitions")
	}
	if lang.ToolChoice != nil {
		lossy(x, "$.tool_choice", target+" endpoint cannot consume tool_choice")
	}
	if lang.Reasoning != nil || (lang.Ext != nil && lang.Ext.ReasoningConfig != nil) {
		lossy(x, "$.reasoning", target+" endpoint cannot consume reasoning config")
	}
	if lang.ResponseFormat != nil {
		lossy(x, "$.response_format", target+" endpoint cannot consume response_format")
	}
	var system, others int
	for _, m := range lang.Prompt {
		if m.Role == v4.LanguageModelMessageRoleSystem {
			system++
		} else {
			others++
		}
	}
	if others > 1 {
		lossy(x, "$.messages", fmt.Sprintf("%s endpoint takes one input; dropped %d earlier messages", target, others-1))
	}
	if system > 0 {
		lossy(x, "$.system_instruction", target+" endpoint cannot consume system instruction")
	}
}

func language(req *composite.Request) (*composite.LanguageRequest, error) {
	if req.Kind != composite.KindLanguage || req.Language == nil {
		return nil, &ProjectionError{Reason: "conversation request has no conversation payload"}
	}
	return req.Language, nil
}

// ConversationToEmbedding handles conversation to embedding.
func ConversationToEmbedding(req *composite.Request) (*composite.Request, error) {
	lang, err := language(req)
	if err != nil {
		return nil, err
	}
	text := lastUserText(lang.Prompt)
	if text == "" {
		return nil, &ProjectionError{Reason: "conversation has no user text to embed"}
	}
	x := carriedExt(lang.Ext)
	auditConversationLoss(lang, x, EndpointEmbedding)
	return &composite.Request{Kind: composite.KindEmbedding, Model: req.Model, Embedding: &composite.EmbeddingRequest{
		EmbeddingModelCallOptions: v4.EmbeddingModelCallOptions{Values: []string{text}, Headers: lang.Headers},
		Ext:                       x,
	}}, nil
}

// ConversationToImage handles conversation to image.
func ConversationToImage(req *composite.Request) (*composite.Request, error) {
	lang, err := language(req)
	if err != nil {
		return nil, err
	}
	prompt := lastUserText(lang.Prompt)
	if prompt == "" {
		return nil, &ProjectionError{Reason: "conversation has no user text to use as image prompt"}
	}
	x := carriedExt(lang.Ext)
	auditConversationLoss(lang, x, EndpointImage)
	var files []v4.ImageModelFile
	for _, p := range userImages(lang.Prompt) {
		files = append(files, imageFile(p))
	}
	return &composite.Request{Kind: composite.KindImage, Model: req.Model, Image: &composite.ImageRequest{
		ImageModelCallOptions: v4.ImageModelCallOptions{Prompt: structure.Ptr(prompt), N: 1, Files: files, ProviderOptions: map[string]json.RawMessage{}, Headers: lang.Headers},
		Ext:                   x,
	}}, nil
}

func imageFile(p composite.UserPart) v4.ImageModelFile {
	if p.Data.Type == v4.SharedFileDataTypeURL {
		return v4.ImageModelFile{Type: v4.ImageModelFileTypeURL, URL: p.Data.URL, MediaType: p.MediaType}
	}
	return v4.ImageModelFile{Type: v4.ImageModelFileTypeFile, Data: p.Data.Data, DataRef: p.Data.DataRef, MediaType: p.MediaType}
}

func videoFile(p composite.UserPart) v4.VideoModelFile {
	if p.Data.Type == v4.SharedFileDataTypeURL {
		return v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: p.Data.URL, MediaType: p.MediaType}
	}
	return v4.VideoModelFile{Type: v4.VideoModelFileTypeFile, Data: p.Data.Data, DataRef: p.Data.DataRef, MediaType: p.MediaType}
}

func lastUserTurn(prompt []composite.Message) (string, []composite.UserPart) {
	for i := len(prompt) - 1; i >= 0; i-- {
		if prompt[i].Role != v4.LanguageModelMessageRoleUser {
			continue
		}
		texts := userTexts(prompt[i].User)
		images := userImages(prompt[i : i+1])
		if len(texts) > 0 || len(images) > 0 {
			return strings.Join(texts, "\n"), images
		}
	}
	return "", nil
}

// ConversationToVideo handles conversation to video.
func ConversationToVideo(req *composite.Request) (*composite.Request, error) {
	lang, err := language(req)
	if err != nil {
		return nil, err
	}
	prompt, images := lastUserTurn(lang.Prompt)
	if prompt == "" {
		return nil, &ProjectionError{Reason: "conversation has no user text to use as video prompt"}
	}
	x := carriedExt(lang.Ext)
	auditConversationLoss(lang, x, EndpointVideo)
	video := &composite.VideoRequest{
		VideoModelCallOptions: v4.VideoModelCallOptions{Prompt: structure.Ptr(prompt), N: 1, ProviderOptions: map[string]json.RawMessage{}, Headers: lang.Headers},
		Ext:                   x,
	}
	for i, p := range images {
		f := videoFile(p)
		if i == 0 {
			video.Image = &f
			continue
		}
		video.InputReferences = append(video.InputReferences, f)
	}
	return &composite.Request{Kind: composite.KindVideo, Model: req.Model, Video: video}, nil
}

// ConversationToModel3D handles conversation to model3d.
func ConversationToModel3D(req *composite.Request) (*composite.Request, error) {
	lang, err := language(req)
	if err != nil {
		return nil, err
	}
	prompt, images := lastUserTurn(lang.Prompt)
	if prompt == "" && len(images) == 0 {
		return nil, &ProjectionError{Reason: "conversation has no user text or image to generate a 3D model from"}
	}
	x := carriedExt(lang.Ext)
	auditConversationLoss(lang, x, EndpointModel3D)
	model := &composite.Model3DRequest{Model3DRequest: ext.Model3DRequest{Task: ext.Model3DRequestTaskTextToModel}, Ext: x}
	if prompt != "" {
		model.Prompt = structure.Ptr(prompt)
	}
	for _, p := range images {
		model.Images = append(model.Images, model3DImage(p))
	}
	switch {
	case len(images) == 1:
		model.Task = ext.Model3DRequestTaskImageToModel
	case len(images) > 1:
		model.Task = ext.Model3DRequestTaskMultiviewToModel
	}
	return &composite.Request{Kind: composite.KindModel3D, Model: req.Model, Model3D: model}, nil
}

func model3DImage(p composite.UserPart) ext.Model3DImage {
	img := ext.Model3DImage{MediaType: p.MediaType}
	if p.Data.Type == v4.SharedFileDataTypeURL {
		img.URL = p.Data.URL
		return img
	}
	img.Data, img.DataRef = p.Data.Data, p.Data.DataRef
	return img
}

// ConversationToTokenCount handles conversation to token count.
func ConversationToTokenCount(req *composite.Request) (*composite.Request, error) {
	lang, err := language(req)
	if err != nil {
		return nil, err
	}
	if len(lang.Prompt) == 0 {
		return nil, &ProjectionError{Reason: "conversation has no messages to count"}
	}
	out := lang
	if out.Ext == nil {
		out.Ext = &composite.RequestExt{}
	}
	prompt, err := json.Marshal(out.Prompt)
	if err != nil {
		return nil, err
	}
	tc := &ext.TokenCountRequest{Prompt: prompt, Model: structure.Ptr(req.Model)}
	if len(out.Tools) > 0 {
		tools, err := json.Marshal(out.Tools)
		if err != nil {
			return nil, err
		}
		tc.Tools = tools
	}
	out.Ext.TokenCountRequest = tc
	if out.Reasoning != nil || out.Ext.ReasoningConfig != nil {
		lossy(out.Ext, "$.reasoning", "token_count endpoint cannot consume reasoning config")
	}
	if out.ResponseFormat != nil {
		lossy(out.Ext, "$.response_format", "token_count endpoint cannot consume response_format")
	}
	return &composite.Request{Kind: composite.KindLanguage, Model: req.Model, Language: out}, nil
}

func paramsMessage(kind string, params map[string]any) (*composite.Message, error) {
	if len(params) == 0 {
		return nil, nil
	}
	body, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return &composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: "[" + kind + " params]\n```json\n" + string(body) + "\n```"}, nil
}

func providerParams(po map[string]json.RawMessage, into map[string]any) error {
	names := make([]string, 0, len(po))
	for ns := range po {
		names = append(names, ns)
	}
	slices.Sort(names)
	for _, ns := range names {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(po[ns], &m); err != nil {
			return fmt.Errorf("providerOptions.%s: %w", ns, err)
		}
		for k, v := range m {
			into[k] = v
		}
	}
	return nil
}

func conversation(req *composite.Request, system *composite.Message, user []composite.UserPart, x *composite.RequestExt, headers map[string]string) *composite.Request {
	var prompt []composite.Message
	if system != nil {
		prompt = append(prompt, *system)
	}
	prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleUser, User: user})
	return &composite.Request{Kind: composite.KindLanguage, Model: req.Model, Language: &composite.LanguageRequest{
		LanguageModelCallOptions: v4.LanguageModelCallOptions{Headers: headers},
		Prompt:                   prompt,
		Ext:                      x,
	}}
}

func textPart(s string) composite.UserPart {
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(s)}}
}

// EmbeddingToConversation handles embedding to conversation.
func EmbeddingToConversation(req *composite.Request) (*composite.Request, error) {
	emb := req.Embedding
	if req.Kind != composite.KindEmbedding || emb == nil {
		return nil, &ProjectionError{Reason: "embedding request has no embedding payload"}
	}
	var texts []string
	for _, v := range emb.Values {
		if v != "" {
			texts = append(texts, v)
		}
	}
	if len(texts) == 0 {
		return nil, &ProjectionError{Reason: "embedding input contains no projectable text"}
	}
	x := carriedExt(emb.Ext)
	if len(texts) > 1 {
		lossy(x, "$.input", fmt.Sprintf("embedding to conversation collapses %d inputs into one user message", len(texts)))
	}
	params := map[string]any{}
	if err := providerParams(emb.ProviderOptions, params); err != nil {
		return nil, err
	}
	system, err := paramsMessage(EndpointEmbedding, params)
	if err != nil {
		return nil, err
	}
	return conversation(req, system, []composite.UserPart{textPart(strings.Join(texts, "\n"))}, x, emb.Headers), nil
}

// ImageToConversation handles image to conversation.
func ImageToConversation(req *composite.Request) (*composite.Request, error) {
	img := req.Image
	if req.Kind != composite.KindImage || img == nil {
		return nil, &ProjectionError{Reason: "image request has no image payload"}
	}
	if strings.TrimSpace(structure.Deref(img.Prompt)) == "" {
		return nil, &ProjectionError{Reason: "image request has no prompt to project as conversation"}
	}
	params := map[string]any{}
	if img.N > 1 {
		params["n"] = img.N
	}
	if img.Size != nil {
		params["size"] = *img.Size
	}
	if img.AspectRatio != nil {
		params["aspect_ratio"] = *img.AspectRatio
	}
	if img.Seed != nil {
		params["seed"] = *img.Seed
	}
	if err := providerParams(img.ProviderOptions, params); err != nil {
		return nil, err
	}
	system, err := paramsMessage(EndpointImage, params)
	if err != nil {
		return nil, err
	}
	user := []composite.UserPart{textPart(*img.Prompt)}
	for _, f := range img.Files {
		user = append(user, filePart(f.Type == v4.ImageModelFileTypeURL, f.URL, f.Data, f.MediaType, "image/png"))
	}
	x := carriedExt(img.Ext)
	if img.Mask != nil {
		lossy(x, "$.mask", "conversation cannot express an edit mask")
	}
	return conversation(req, system, user, x, img.Headers), nil
}

func filePart(isURL bool, url *string, data string, mediaType *string, defaultType string) composite.UserPart {
	mt := structure.Deref(mediaType)
	if mt == "" {
		mt = defaultType
	}
	d := v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data}
	if isURL {
		d = v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: url}
	}
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr(mt), Data: &d}}
}
