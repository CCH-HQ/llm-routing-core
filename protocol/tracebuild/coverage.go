// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"sort"
	"sync"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

var operationCoverage = map[string]Coverage{

	"conversation.anthropic_messages.create":      CoverageFull,
	"conversation.chat_completions.create":        CoverageFull,
	"conversation.gemini_generate_content.create": CoverageFull,
	"conversation.responses.create":               CoverageFull,
	"conversation.interactions.create":            CoverageFull,
	"conversation.interactions.get":               CoverageFull,
	"conversation.interactions.cancel":            CoverageRaw,
	"conversation.interactions.delete":            CoverageRaw,

	"embedding.create":                  CoverageStructured,
	"embedding.batch_create":            CoverageStructured,
	"rerank.create":                     CoverageStructured,
	"image.generate":                    CoverageStructured,
	"image.edit":                        CoverageStructured,
	"image.variation":                   CoverageStructured,
	"image.upscale":                     CoverageStructured,
	"image.get":                         CoverageStructured,
	"audio.speech":                      CoverageStructured,
	"audio.transcribe":                  CoverageStructured,
	"audio.translate":                   CoverageStructured,
	"video.generate":                    CoverageStructured,
	"video.get":                         CoverageStructured,
	"token_count.create":                CoverageStructured,
	"moderation.create":                 CoverageStructured,
	"evaluation.create":                 CoverageStructured,
	"realtime.connect":                  CoverageTimeline,
	"model.get":                         CoverageRaw,
	"model.list":                        CoverageRaw,
	"admin.audit.list":                  CoverageRaw,
	"admin.key.create":                  CoverageRaw,
	"admin.key.delete":                  CoverageRaw,
	"admin.usage.list":                  CoverageRaw,
	"assistant.create":                  CoverageRaw,
	"assistant.run.create":              CoverageRaw,
	"assistant.thread.create":           CoverageRaw,
	"batch.cancel":                      CoverageRaw,
	"batch.create":                      CoverageRaw,
	"batch.delete":                      CoverageRaw,
	"batch.get":                         CoverageRaw,
	"batch.list":                        CoverageRaw,
	"cache.create":                      CoverageRaw,
	"cache.delete":                      CoverageRaw,
	"cache.get":                         CoverageRaw,
	"container.create":                  CoverageRaw,
	"container.delete":                  CoverageRaw,
	"container.get":                     CoverageRaw,
	"container.list":                    CoverageRaw,
	"container.file.content":            CoverageRaw,
	"container.file.create":             CoverageRaw,
	"container.file.delete":             CoverageRaw,
	"container.file.get":                CoverageRaw,
	"container.file.list":               CoverageRaw,
	"file.content":                      CoverageRaw,
	"file.delete":                       CoverageRaw,
	"file.get":                          CoverageRaw,
	"file.list":                         CoverageRaw,
	"file.upload":                       CoverageRaw,
	"fine_tuning.job.create":            CoverageRaw,
	"fine_tuning.job.list":              CoverageRaw,
	"managed_agent.archive":             CoverageRaw,
	"managed_agent.create":              CoverageRaw,
	"managed_agent.get":                 CoverageRaw,
	"managed_agent.list":                CoverageRaw,
	"realtime.client_secret.create":     CoverageRaw,
	"skill.create":                      CoverageRaw,
	"skill.delete":                      CoverageRaw,
	"skill.get":                         CoverageRaw,
	"skill.list":                        CoverageRaw,
	"vector_store.create":               CoverageRaw,
	"vector_store.delete":               CoverageRaw,
	"vector_store.get":                  CoverageRaw,
	"vector_store.list":                 CoverageRaw,
	"vector_store.search":               CoverageRaw,
	"vector_store.update":               CoverageRaw,
	"vector_store.file.content":         CoverageRaw,
	"vector_store.file.create":          CoverageRaw,
	"vector_store.file.delete":          CoverageRaw,
	"vector_store.file.get":             CoverageRaw,
	"vector_store.file.list":            CoverageRaw,
	"vector_store.file.update":          CoverageRaw,
	"vector_store.file_batch.cancel":    CoverageRaw,
	"vector_store.file_batch.create":    CoverageRaw,
	"vector_store.file_batch.file.list": CoverageRaw,
	"vector_store.file_batch.get":       CoverageRaw,

	"web_search.alpha_search": CoverageRaw,

	"audio.get":                            CoverageRaw,
	"audio.music":                          CoverageRaw,
	"audio.voice.list":                     CoverageRaw,
	"batch.results":                        CoverageRaw,
	"conversation.cohere_chat.create":      CoverageRaw,
	"conversation.converse.create":         CoverageRaw,
	"conversation.deferred_completion.get": CoverageRaw,
	"conversation.ollama_chat.create":      CoverageRaw,
	"document.search":                      CoverageRaw,
	"model3d.cancel":                       CoverageRaw,
	"model3d.content":                      CoverageRaw,
	"model3d.delete":                       CoverageRaw,
	"model3d.list":                         CoverageRaw,

	"video.edit":            CoverageStructured,
	"video.extend":          CoverageStructured,
	"video.remix":           CoverageStructured,
	"video.prompt":          CoverageStructured,
	"model3d.generate":      CoverageStructured,
	"model3d.get":           CoverageStructured,
	"realtime.call.create":  CoverageRaw,
	"realtime.call.control": CoverageRaw,
	"realtime.live.create":  CoverageRaw,
	"realtime.live.control": CoverageRaw,

	"realtime.session.connect": CoverageTimeline,
	"realtime.live.connect":    CoverageTimeline,
	"realtime.live.attach":     CoverageTimeline,
	"token_count.tokenize":     CoverageRaw,
	"image.cancel":             CoverageRaw,
	"video.cancel":             CoverageRaw,
	"video.content":            CoverageRaw,
	"video.delete":             CoverageRaw,
	"video.list":               CoverageRaw,
}

var structuredKinds = map[string]string{
	"embedding.create":       kindEmbedding,
	"embedding.batch_create": kindEmbedding,
	"rerank.create":          kindRerank,
	"image.generate":         kindImage,
	"image.edit":             kindImage,
	"image.variation":        kindImage,
	"image.upscale":          kindImage,
	"image.get":              kindImage,
	"audio.speech":           kindSpeech,
	"audio.transcribe":       kindTranscription,
	"audio.translate":        kindTranscription,
	"video.generate":         kindVideo,
	"video.get":              kindVideo,
	"video.edit":             kindVideo,
	"video.extend":           kindVideo,
	"video.remix":            kindVideo,
	"video.prompt":           kindVideo,
	"model3d.generate":       kindModel3D,
	"model3d.get":            kindModel3D,
	"token_count.create":     kindTokenCount,
	"moderation.create":      kindModeration,
	"evaluation.create":      kindEvaluation,
}

var structuredEndpointKinds = map[string]string{
	"mistral.moderation.create~chat": kindModerationChat,
}

func structuredKindOf(operation, endpointKey string) string {
	if kind, ok := structuredEndpointKinds[endpointKey]; ok {
		return kind
	}
	return structuredKinds[operation]
}

const (
	kindEmbedding      = "embedding"
	kindRerank         = "rerank"
	kindImage          = "image"
	kindSpeech         = "speech"
	kindTranscription  = "transcription"
	kindVideo          = "video"
	kindModel3D        = "model3d"
	kindTokenCount     = "token_count"
	kindModeration     = "moderation"
	kindModerationChat = "moderation_chat"
	kindEvaluation     = "evaluation"
)

type OperationCoverage struct {
	OperationID       string   `json:"operationId"`
	EndpointType      string   `json:"endpointType"`
	Coverage          Coverage `json:"coverage"`
	RequestBodyKinds  []string `json:"requestBodyKinds,omitempty"`
	ResponseBodyKinds []string `json:"responseBodyKinds,omitempty"`
}

var coverageTable = sync.OnceValues(func() ([]OperationCoverage, map[string]OperationCoverage) {
	requestKinds := map[string]map[string]struct{}{}
	responseKinds := map[string]map[string]struct{}{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		addKind(requestKinds, ep.Operation, string(ep.RequestBodyKind))
		addKind(responseKinds, ep.Operation, string(ep.ResponseBodyKind))
	}
	rows := make([]OperationCoverage, 0, len(catgen.Operations))
	index := make(map[string]OperationCoverage, len(catgen.Operations))
	for i := range catgen.Operations {
		op := &catgen.Operations[i]
		coverage, ok := operationCoverage[op.ID]
		if !ok {
			continue
		}
		row := OperationCoverage{
			OperationID:       op.ID,
			EndpointType:      op.EndpointType,
			Coverage:          coverage,
			RequestBodyKinds:  sortedKeys(requestKinds[op.ID]),
			ResponseBodyKinds: sortedKeys(responseKinds[op.ID]),
		}
		rows = append(rows, row)
		index[op.ID] = row
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].OperationID < rows[j].OperationID })
	return rows, index
})

func addKind(index map[string]map[string]struct{}, operationID, kind string) {
	if kind == "" {
		return
	}
	if index[operationID] == nil {
		index[operationID] = map[string]struct{}{}
	}
	index[operationID][kind] = struct{}{}
}

func sortedKeys(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// CoverageFor handles coverage for.
func CoverageFor(operationID string) (Coverage, bool) {
	_, index := coverageTable()
	row, ok := index[operationID]
	return row.Coverage, ok
}

// Operations handles operations.
func Operations() []OperationCoverage {
	rows, _ := coverageTable()
	return append([]OperationCoverage(nil), rows...)
}
