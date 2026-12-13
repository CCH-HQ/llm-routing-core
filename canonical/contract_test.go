package canonical

import "testing"

func TestCanonicalRequestAndResponseContainProtocolFamilies(t *testing.T) {
	req := &Request{
		OperationID:          "conversation.responses.create",
		InboundSDKType:       "openai",
		InboundRequestFormat: "OpenAI Responses",
		InboundEndpointType:  "conversation",
		InboundOperation:     "conversation.responses.create",
		Transport:            "http",
		Model:                "gpt-5",
		Stream:               true,
		SystemInstruction: SystemInstruction{
			Blocks:         []ContentBlock{{Type: ContentTypeText, Text: "be exact"}},
			NativeCarrier:  "instructions",
			SourceLocation: "$.instructions",
		},
		Messages: []Message{{
			Role:           RoleSystemInstruction,
			Channel:        "instruction",
			Placement:      "top_level_instruction",
			SourceLocation: "$.instructions",
			Synthetic:      true,
			Content:        []ContentBlock{{Type: ContentTypeText, Text: "be exact"}},
		}},
		Reasoning: &ReasoningConfig{BudgetTokens: intPtr(0)},
		Session: CanonicalSession{
			ID:                 "prompt-cache-key",
			PreviousResponseID: "resp_prev",
			Store:              boolPtr(false),
		},
		Cache: CanonicalCache{PromptCacheRetention: "24h", ResourceID: "cachedContents/1"},
		Files: []FileRef{{ID: "file_123", Name: "input.txt", MIMEType: "text/plain", Bytes: 12}},
		Resource: CanonicalResource{
			ID:        "res_123",
			Status:    "queued",
			Timestamp: "2026-05-11T00:00:00Z",
		},
		HeaderHints: HeaderHints{CustomHeaders: map[string]string{"x-client-request-id": "req-client"}},
	}
	req.MarkExtracted("request.model.name", "$.model")
	req.MarkExtracted("reasoning.budget_tokens", "$.reasoning.budget_tokens")
	req.AddFieldAudit(FieldAuditEntry{
		Direction:    "request",
		WireLocation: "json_body",
		WirePath:     "$.store",
		WireName:     "store",
		FieldClass:   FieldClassPublic,
		MappingName:  "session.store",
		Redacted:     false,
	})

	if req.SystemInstruction.Blocks[0].Text != "be exact" {
		t.Fatalf("SystemInstruction = %+v, want first-class instruction", req.SystemInstruction)
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != RoleSystemInstruction || !req.Messages[0].Synthetic {
		t.Fatalf("Messages = %+v, want synthetic system_instruction projection", req.Messages)
	}
	if !req.ExtractedMappings.Contains("request.model.name") || !req.ExtractedMappings.Contains("reasoning.budget_tokens") {
		t.Fatalf("ExtractedMappings = %+v, want model and reasoning extracted", req.ExtractedMappings)
	}
	if req.Session.Store == nil || *req.Session.Store {
		t.Fatalf("Session.Store = %v, want explicit false preserved", req.Session.Store)
	}
	if len(req.FieldAudit) != 1 || req.FieldAudit[0].FieldClass != FieldClassPublic {
		t.Fatalf("FieldAudit = %+v, want common semantic audit", req.FieldAudit)
	}

	resp := &Response{
		ID:                 "resp_123",
		Model:              "gpt-5",
		FinalModel:         "gpt-5-2026",
		ProviderResponseID: "provider_resp_123",
		ReasoningContent:   []ContentBlock{{Type: ContentTypeReasoning, Text: "hidden reasoning"}},
		LogprobsRawPayload: []byte(`{"top_logprobs":[]}`),
		Session:            CanonicalSession{PreviousResponseID: "resp_123"},
		Cache:              CanonicalCache{ResourceID: "cache_1"},
		Resource:           CanonicalResource{ID: "res_1", Status: "completed"},
		ProviderScopedFields: map[string]any{
			"observed.latency_checkpoint": 0,
		},
	}
	resp.MarkExtracted("usage.input_tokens", "$.usage.input_tokens")
	if !resp.ExtractedMappings.Contains("usage.input_tokens") {
		t.Fatalf("response extracted mappings = %+v, want usage", resp.ExtractedMappings)
	}
	if resp.ProviderScopedFields["observed.latency_checkpoint"] != 0 {
		t.Fatalf("response provider scoped = %+v, want explicit zero", resp.ProviderScopedFields)
	}
}

func boolPtr(v bool) *bool { return &v }

func TestProjectSystemInstructionCreatesSyntheticMessage(t *testing.T) {
	req := &Request{
		InboundSDKType:       "google",
		InboundRequestFormat: "Google Gemini",
		SystemPrompt:         "be exact",
		SystemInstruction: SystemInstruction{
			Blocks:         []ContentBlock{{Type: ContentTypeText, Text: "be exact"}},
			NativeCarrier:  "systemInstruction",
			SourceLocation: "$.systemInstruction",
		},
		Messages: []Message{{Role: RoleUser, Content: []ContentBlock{{Type: ContentTypeText, Text: "hi"}}}},
	}
	req.ProjectSystemInstruction()
	req.ProjectSystemInstruction()

	if len(req.Messages) != 2 {
		t.Fatalf("Messages = %+v, want one synthetic projection plus original user message", req.Messages)
	}
	projected := req.Messages[0]
	if projected.Role != RoleSystemInstruction ||
		projected.Channel != "instruction" ||
		projected.Placement != "top_level_instruction" ||
		projected.SourceSDKType != "google" ||
		projected.SourceLocation != "$.systemInstruction" ||
		!projected.Synthetic ||
		len(projected.Content) != 1 ||
		projected.Content[0].Text != "be exact" {
		t.Fatalf("projected message = %+v, want annotated synthetic system_instruction", projected)
	}
}

func TestCanonicalStreamEventIndexesReasoningAndSubEvents(t *testing.T) {
	evt := &StreamEvent{
		Type:               StreamEventDelta,
		SourceSDKType:      "anthropic",
		SourceEventName:    "content_block_delta",
		ResponseID:         "msg_123",
		ProviderResponseID: "msg_123",
		ItemID:             "content_0",
		ContentIndex:       2,
		OutputIndex:        1,
		SequenceNumber:     7,
		Role:               string(RoleAssistant),
		ReasoningDelta:     []ContentBlock{{Type: ContentTypeReasoning, Text: "thinking"}},
		ToolCallDelta:      []ToolCallDelta{{ID: "call_1", Name: "search", Arguments: `{"q":"x"}`}},
		UsageDelta:         Usage{InputTokens: 0, OutputTokens: 1},
		ProviderScopedFields: map[string]any{
			"anthropic.signature_delta": "",
		},
		SubEvents: []StreamSubEvent{
			{Type: "reasoning_delta", Index: 2},
			{Type: "tool_call_delta", Index: 2},
		},
	}
	evt.MarkExtracted("reasoning.delta", "$.delta.thinking")
	evt.MarkExtracted("tool.call.delta", "$.delta.partial_json")

	if evt.ContentIndex != 2 || evt.OutputIndex != 1 || evt.SequenceNumber != 7 {
		t.Fatalf("indexes = content:%d output:%d seq:%d, want 2/1/7", evt.ContentIndex, evt.OutputIndex, evt.SequenceNumber)
	}
	if len(evt.ReasoningDelta) != 1 || evt.ReasoningDelta[0].Type != ContentTypeReasoning {
		t.Fatalf("ReasoningDelta = %+v, want reasoning block", evt.ReasoningDelta)
	}
	if len(evt.SubEvents) != 2 {
		t.Fatalf("SubEvents = %+v, want multi-sub-event expansion", evt.SubEvents)
	}
	if !evt.ExtractedMappings.Contains("reasoning.delta") || !evt.ExtractedMappings.Contains("tool.call.delta") {
		t.Fatalf("ExtractedMappings = %+v, want reasoning/tool deltas", evt.ExtractedMappings)
	}
}

func intPtr(v int) *int { return &v }
