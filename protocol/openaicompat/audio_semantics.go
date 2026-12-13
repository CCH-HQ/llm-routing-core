package openaicompat

import (
	"encoding/json"
	"fmt"
	"mime"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func decodeOpenAISpeechSemantics(raw []byte) (*canonical.SpeechRequest, error) {
	var body struct {
		Input          string          `json:"input"`
		Voice          json.RawMessage `json:"voice"`
		Instructions   string          `json:"instructions"`
		ResponseFormat string          `json:"response_format"`
		Speed          *float64        `json:"speed"`
	}
	if err := sonic.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("openai audio speech decode: %w", err)
	}
	voice, err := speechVoice(body.Voice)
	if err != nil {
		return nil, err
	}
	return &canonical.SpeechRequest{
		Input: body.Input, Voice: voice, Instructions: body.Instructions, ResponseFormat: body.ResponseFormat, Speed: body.Speed,
	}, nil
}

func speechVoice(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	if raw[0] == '"' {
		var name string
		if err := sonic.Unmarshal(raw, &name); err != nil {
			return "", fmt.Errorf("openai audio speech voice: %w", err)
		}
		return name, nil
	}
	var custom struct {
		ID string `json:"id"`
	}
	if err := sonic.Unmarshal(raw, &custom); err != nil {
		return "", fmt.Errorf("openai audio speech voice: %w", err)
	}
	return custom.ID, nil
}

func encodeOpenAISpeechSemantics(sp *canonical.SpeechRequest) (map[string]json.RawMessage, error) {
	if strings.TrimSpace(sp.Voice) == "" {
		return nil, fmt.Errorf("openai encode speech request: voice is required")
	}
	fields := map[string]any{"input": sp.Input, "voice": sp.Voice}
	if strings.HasPrefix(sp.Voice, "voice_") {
		fields["voice"] = map[string]string{"id": sp.Voice}
	}
	if sp.Instructions != "" {
		fields["instructions"] = sp.Instructions
	}
	if sp.ResponseFormat != "" {
		fields["response_format"] = sp.ResponseFormat
	}
	if sp.Speed != nil {
		fields["speed"] = *sp.Speed
	}
	body := make(map[string]json.RawMessage, len(fields))
	for key, value := range fields {
		raw, err := sonic.Marshal(value)
		if err != nil {
			return nil, err
		}
		body[key] = raw
	}
	return body, nil
}

func transcriptionSemantics(operationID string, parts openAIAudioMultipartParts) *canonical.TranscriptionRequest {
	out := &canonical.TranscriptionRequest{Task: canonical.TranscriptionTaskTranscribe}
	if operationID == operationAudioTranslate {
		out.Task = canonical.TranscriptionTaskTranslate
	}
	for _, part := range parts {
		if part.FileName != "" {
			if out.Audio == nil {
				out.Audio, out.FileName, out.MediaType = part.Data, part.FileName, part.ContentType
			}
			continue
		}
		value := strings.TrimSpace(string(part.Data))
		switch part.Name {
		case "language":
			out.Language = value
		case "prompt":
			out.Prompt = value
		case "response_format":
			out.ResponseFormat = value
		}
	}
	return out
}

func transcriptionParts(tr *canonical.TranscriptionRequest) openAIAudioMultipartParts {
	name := tr.FileName
	if name == "" {
		name = "audio" + audioFileExtension(tr.MediaType)
	}
	parts := openAIAudioMultipartParts{{Name: "file", FileName: name, ContentType: tr.MediaType, Data: tr.Audio}}
	for _, field := range []struct{ name, value string }{
		{"language", tr.Language}, {"prompt", tr.Prompt}, {"response_format", tr.ResponseFormat},
	} {
		if field.value != "" {
			parts = append(parts, openAIAudioMultipartPart{Name: field.name, Data: []byte(field.value)})
		}
	}
	return parts
}

func audioFileExtension(mediaType string) string {
	mt, _, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return ".wav"
	}
	switch strings.ToLower(mt) {
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		return ".m4a"
	case "audio/ogg":
		return ".ogg"
	case "audio/webm":
		return ".webm"
	case "audio/flac", "audio/x-flac":
		return ".flac"
	}
	if exts, err := mime.ExtensionsByType(mt); err == nil && len(exts) > 0 {
		return filepath.Ext("x" + exts[0])
	}
	return ".wav"
}

func applyChatAudioOutputIntent(req *canonical.Request, probe map[string]json.RawMessage) error {
	var modalities []string
	if raw, ok := probe["modalities"]; ok {
		if err := sonic.Unmarshal(raw, &modalities); err != nil {
			return fmt.Errorf("openai decode modalities: %w", err)
		}
	}
	if !slices.Contains(modalities, "audio") {
		return nil
	}
	out := &canonical.OutputAudioConfig{}
	if raw, ok := probe["audio"]; ok && string(raw) != "null" {
		var cfg struct {
			Voice  json.RawMessage `json:"voice"`
			Format string          `json:"format"`
		}
		if err := sonic.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("openai decode audio: %w", err)
		}
		voice, err := speechVoice(cfg.Voice)
		if err != nil {
			return err
		}
		out.Voice, out.Format = voice, cfg.Format
	}
	req.OutputAudio = out
	return nil
}
