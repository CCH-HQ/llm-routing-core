// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

type ModelKind string

const (
	KindLanguage      ModelKind = "language"
	KindEmbedding     ModelKind = "embedding"
	KindImage         ModelKind = "image"
	KindSpeech        ModelKind = "speech"
	KindTranscription ModelKind = "transcription"
	KindVideo         ModelKind = "video"
	KindDecision      ModelKind = "decision"
	KindModel3D       ModelKind = "model3d"
	KindReranking     ModelKind = "reranking"
	KindModeration    ModelKind = "moderation"
)

func (k ModelKind) Valid() bool {
	switch k {
	case KindLanguage, KindEmbedding, KindImage, KindSpeech, KindTranscription, KindVideo, KindDecision, KindModel3D, KindReranking, KindModeration:
		return true
	}
	return false
}
