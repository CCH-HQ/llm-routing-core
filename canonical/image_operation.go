package canonical

import "strings"

const (
	ImageOperationGenerate = "image.generate"
	ImageOperationEdit     = "image.edit"
)

const ImageGenerationToolType = "image_generation"

// ImageOperationForContent handles image operation for content.
func ImageOperationForContent(hasSourceImages, hasMask bool) string {
	if hasSourceImages || hasMask {
		return ImageOperationEdit
	}
	return ImageOperationGenerate
}

// IsFileID reports whether the condition for is file ID holds.
func (m MediaRef) IsFileID() bool {
	return len(m.Inline) == 0 && m.BodyRef == nil && strings.TrimSpace(m.SourcePath) != "" && !IsRemoteImageURL(m.SourcePath)
}

// IsRemoteURLOnly reports whether the condition for is remote URL only holds.
func (m MediaRef) IsRemoteURLOnly() bool {
	return len(m.Inline) == 0 && m.BodyRef == nil && IsRemoteImageURL(m.SourcePath)
}

// RemoteURLReferences reports whether remote URL references.
func (r *ImageRequest) RemoteURLReferences() (source, mask bool) {
	if r == nil {
		return false, false
	}
	for _, ref := range r.SourceImages {
		if ref.IsRemoteURLOnly() {
			source = true
			break
		}
	}
	return source, r.Mask != nil && r.Mask.IsRemoteURLOnly()
}

// ReferencesFileID reports whether references file ID.
func (r *ImageRequest) ReferencesFileID() bool {
	if r == nil {
		return false
	}
	if r.Mask != nil && r.Mask.IsFileID() {
		return true
	}
	for _, ref := range r.SourceImages {
		if ref.IsFileID() {
			return true
		}
	}
	return false
}

// ImageGenerationMask handles image generation mask.
func ImageGenerationMask(cfg map[string]any) (imageURL, fileID string) {
	mask, ok := cfg["input_image_mask"].(map[string]any)
	if !ok {
		return "", ""
	}
	imageURL, _ = mask["image_url"].(string)
	fileID, _ = mask["file_id"].(string)
	return strings.TrimSpace(imageURL), strings.TrimSpace(fileID)
}

// ConversationImageOperation handles conversation image operation.
func ConversationImageOperation(messages []Message, tools []Tool) string {
	return ImageOperationForContent(UserImageBlocks(messages) > 0, imageGenerationToolHasMask(tools))
}

// UserImageBlocks handles user image blocks.
func UserImageBlocks(messages []Message) int {
	n := 0
	for _, message := range messages {
		if message.Role != RoleUser {
			continue
		}
		for _, block := range message.Content {
			if block.Type == ContentTypeImage && block.Image != nil {
				n++
			}
		}
	}
	return n
}

func imageGenerationToolHasMask(tools []Tool) bool {
	for _, tool := range tools {
		if tool.Type != ImageGenerationToolType {
			continue
		}
		if imageURL, fileID := ImageGenerationMask(tool.Config); imageURL != "" || fileID != "" {
			return true
		}
	}
	return false
}
