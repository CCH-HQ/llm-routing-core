package canonical

import "strings"

func (r *Request) HasTools() bool {
	return r != nil && len(r.Tools) > 0
}

func (r *Request) HasToolChoice() bool {
	return r != nil && r.ToolChoice != nil
}

func (r *Request) HasResponseFormat() bool {
	return r != nil && r.ResponseFormat != nil
}

func (r *Request) HasImageInput() bool {
	if r == nil {
		return false
	}
	for _, message := range r.Messages {
		for _, block := range message.Content {
			if block.Image != nil {
				return true
			}
		}
	}
	return false
}

func (r *Request) HasDocumentInput() bool {
	if r == nil {
		return false
	}
	for _, message := range r.Messages {
		for _, block := range message.Content {
			if block.Document != nil {
				return true
			}
		}
	}
	return false
}

func (r *Request) HasAudioInput() bool {
	if r == nil {
		return false
	}
	for _, message := range r.Messages {
		for _, block := range message.Content {
			if block.Document != nil && IsAudioMediaType(block.Document.MediaType) {
				return true
			}
		}
	}
	return false
}

func IsAudioMediaType(mediaType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(mediaType)), "audio/")
}

func IsVideoMediaType(mediaType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(mediaType)), "video/")
}

func (r *Request) HasEncryptedHistory() bool {
	if r == nil {
		return false
	}
	for _, message := range r.Messages {
		for _, block := range message.Content {
			if block.CarriesEncryptedHistory() {
				return true
			}
		}
	}
	return false
}

func (r *Request) CompactionTrigger() bool {
	if r == nil || len(r.Messages) == 0 {
		return false
	}
	last := r.Messages[len(r.Messages)-1].Content
	return len(last) > 0 && last[len(last)-1].Type == ContentTypeCompactionTrigger
}

func (b ContentBlock) CarriesEncryptedHistory() bool {
	if b.Reasoning != nil && b.Reasoning.EncryptedContent != "" {
		return true
	}
	if b.Compaction != nil && b.Compaction.EncryptedContent != "" && !IsGatewayCompactionBlob(b.Compaction.EncryptedContent) {
		return true
	}
	if b.AgentMessage != nil {
		for _, part := range b.AgentMessage.Parts {
			if part.Type == AgentMessagePartEncrypted && part.EncryptedContent != "" {
				return true
			}
		}
	}
	if len(b.ProviderScopedFields) > 0 {
		if ec, ok := b.ProviderScopedFields["provider.openai.item.encrypted_content"].(string); ok && ec != "" {
			return true
		}
		switch args := b.ProviderScopedFields["provider.openai.item.encrypted_function_args"].(type) {
		case []any:
			for _, a := range args {
				if s, ok := a.(string); ok && s != "" {
					return true
				}
			}
		case []string:
			for _, s := range args {
				if s != "" {
					return true
				}
			}
		}
	}
	return false
}

func (r *Request) WantsImageOutput() bool {
	return r != nil && r.Image != nil
}
