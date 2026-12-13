package canonical

import "testing"

func TestConversationImageOperation(t *testing.T) {
	text := ContentBlock{Type: ContentTypeText, Text: "a red cube"}
	image := ContentBlock{Type: ContentTypeImage, Image: &ImageContent{Data: "data:image/png;base64,AAAA"}}
	cases := []struct {
		name     string
		messages []Message
		tools    []Tool
		want     string
	}{
		{"text only", []Message{{Role: RoleUser, Content: []ContentBlock{text}}}, nil, ImageOperationGenerate},
		{"user image", []Message{{Role: RoleUser, Content: []ContentBlock{text, image}}}, nil, ImageOperationEdit},
		{"image only in an assistant message", []Message{
			{Role: RoleUser, Content: []ContentBlock{text}},
			{Role: RoleAssistant, Content: []ContentBlock{image}},
		}, nil, ImageOperationGenerate},
		{"image_generation mask by url", []Message{{Role: RoleUser, Content: []ContentBlock{text}}},
			[]Tool{{Type: ImageGenerationToolType, Config: map[string]any{"input_image_mask": map[string]any{"image_url": " data:image/png;base64,AAAA "}}}}, ImageOperationEdit},
		{"image_generation mask by file id", []Message{{Role: RoleUser, Content: []ContentBlock{text}}},
			[]Tool{{Type: ImageGenerationToolType, Config: map[string]any{"input_image_mask": map[string]any{"file_id": "file-1"}}}}, ImageOperationEdit},
		{"empty mask", []Message{{Role: RoleUser, Content: []ContentBlock{text}}},
			[]Tool{{Type: ImageGenerationToolType, Config: map[string]any{"input_image_mask": map[string]any{"image_url": "  "}}}}, ImageOperationGenerate},
		{"mask on another tool", []Message{{Role: RoleUser, Content: []ContentBlock{text}}},
			[]Tool{{Type: "function", Config: map[string]any{"input_image_mask": map[string]any{"file_id": "file-1"}}}}, ImageOperationGenerate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ConversationImageOperation(tc.messages, tc.tools); got != tc.want {
				t.Fatalf("ConversationImageOperation = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestImageGenerationMaskTrims(t *testing.T) {
	url, id := ImageGenerationMask(map[string]any{"input_image_mask": map[string]any{"image_url": " u ", "file_id": " f "}})
	if url != "u" || id != "f" {
		t.Fatalf("mask = %q / %q, want trimmed values", url, id)
	}
	if url, id := ImageGenerationMask(map[string]any{"input_image_mask": "not an object"}); url != "" || id != "" {
		t.Fatalf("mask = %q / %q, want none", url, id)
	}
}
