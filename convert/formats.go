// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	aliyunyikeimage "github.com/CCH-HQ/llm-routing-core/convert/aliyun_yike_image"
	aliyunyikevideo "github.com/CCH-HQ/llm-routing-core/convert/aliyun_yike_video"
	anthropiccounttokens "github.com/CCH-HQ/llm-routing-core/convert/anthropic_count_tokens"
	anthropicmessages "github.com/CCH-HQ/llm-routing-core/convert/anthropic_messages"
	arkembedding "github.com/CCH-HQ/llm-routing-core/convert/ark_embedding"
	arkimage "github.com/CCH-HQ/llm-routing-core/convert/ark_image"
	arkvideo "github.com/CCH-HQ/llm-routing-core/convert/ark_video"
	assemblyaitranscription "github.com/CCH-HQ/llm-routing-core/convert/assemblyai_transcription"
	azurecontentsafety "github.com/CCH-HQ/llm-routing-core/convert/azure_content_safety"
	azureinferenceembedding "github.com/CCH-HQ/llm-routing-core/convert/azure_inference_embedding"
	bedrockconverse "github.com/CCH-HQ/llm-routing-core/convert/bedrock_converse"
	bedrockcounttokens "github.com/CCH-HQ/llm-routing-core/convert/bedrock_count_tokens"
	cloudflareclef "github.com/CCH-HQ/llm-routing-core/convert/cloudflare_clef"
	coherechat "github.com/CCH-HQ/llm-routing-core/convert/cohere_chat"
	cohereembedding "github.com/CCH-HQ/llm-routing-core/convert/cohere_embedding"
	coherererank "github.com/CCH-HQ/llm-routing-core/convert/cohere_rerank"
	dashscopeembedding "github.com/CCH-HQ/llm-routing-core/convert/dashscope_embedding"
	dashscopegeneration "github.com/CCH-HQ/llm-routing-core/convert/dashscope_generation"
	dashscopeimage "github.com/CCH-HQ/llm-routing-core/convert/dashscope_image"
	dashscopererank "github.com/CCH-HQ/llm-routing-core/convert/dashscope_rerank"
	dashscopespeech "github.com/CCH-HQ/llm-routing-core/convert/dashscope_speech"
	dashscopetranscription "github.com/CCH-HQ/llm-routing-core/convert/dashscope_transcription"
	dashscopevideo "github.com/CCH-HQ/llm-routing-core/convert/dashscope_video"
	deepgramspeech "github.com/CCH-HQ/llm-routing-core/convert/deepgram_speech"
	deepgramtranscription "github.com/CCH-HQ/llm-routing-core/convert/deepgram_transcription"
	elevenlabsspeech "github.com/CCH-HQ/llm-routing-core/convert/elevenlabs_speech"
	elevenlabstranscription "github.com/CCH-HQ/llm-routing-core/convert/elevenlabs_transcription"
	falimage "github.com/CCH-HQ/llm-routing-core/convert/fal_image"
	falmodel3d "github.com/CCH-HQ/llm-routing-core/convert/fal_model3d"
	falvideo "github.com/CCH-HQ/llm-routing-core/convert/fal_video"
	googlecloudstt "github.com/CCH-HQ/llm-routing-core/convert/google_cloud_stt"
	googlecloudtts "github.com/CCH-HQ/llm-routing-core/convert/google_cloud_tts"
	googlecounttokens "github.com/CCH-HQ/llm-routing-core/convert/google_count_tokens"
	googledecisions "github.com/CCH-HQ/llm-routing-core/convert/google_decisions"
	googleembedding "github.com/CCH-HQ/llm-routing-core/convert/google_embedding"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	googleimage "github.com/CCH-HQ/llm-routing-core/convert/google_image"
	googleinteractions "github.com/CCH-HQ/llm-routing-core/convert/google_interactions"
	googleinteractionsvideo "github.com/CCH-HQ/llm-routing-core/convert/google_interactions_video"
	googlemodelarmor "github.com/CCH-HQ/llm-routing-core/convert/google_model_armor"
	googlerank "github.com/CCH-HQ/llm-routing-core/convert/google_rank"
	googlevideo "github.com/CCH-HQ/llm-routing-core/convert/google_video"
	"github.com/CCH-HQ/llm-routing-core/convert/hunyuan3d"
	hunyuanchat "github.com/CCH-HQ/llm-routing-core/convert/hunyuan_chat"
	infiniairerank "github.com/CCH-HQ/llm-routing-core/convert/infiniai_rerank"
	jinaembedding "github.com/CCH-HQ/llm-routing-core/convert/jina_embedding"
	jinarerank "github.com/CCH-HQ/llm-routing-core/convert/jina_rerank"
	klingimage "github.com/CCH-HQ/llm-routing-core/convert/kling_image"
	klingvideo "github.com/CCH-HQ/llm-routing-core/convert/kling_video"
	lumavideo "github.com/CCH-HQ/llm-routing-core/convert/luma_video"
	meshymodel3d "github.com/CCH-HQ/llm-routing-core/convert/meshy_model3d"
	minimaximage "github.com/CCH-HQ/llm-routing-core/convert/minimax_image"
	minimaxspeech "github.com/CCH-HQ/llm-routing-core/convert/minimax_speech"
	minimaxvideo "github.com/CCH-HQ/llm-routing-core/convert/minimax_video"
	minimaxvideov2 "github.com/CCH-HQ/llm-routing-core/convert/minimax_video_v2"
	mistralchat "github.com/CCH-HQ/llm-routing-core/convert/mistral_chat"
	mistralchatmoderation "github.com/CCH-HQ/llm-routing-core/convert/mistral_chat_moderation"
	mistralembedding "github.com/CCH-HQ/llm-routing-core/convert/mistral_embedding"
	mistralmoderation "github.com/CCH-HQ/llm-routing-core/convert/mistral_moderation"
	mistralspeech "github.com/CCH-HQ/llm-routing-core/convert/mistral_speech"
	mistraltranscription "github.com/CCH-HQ/llm-routing-core/convert/mistral_transcription"
	ollamachat "github.com/CCH-HQ/llm-routing-core/convert/ollama_chat"
	ollamaembedding "github.com/CCH-HQ/llm-routing-core/convert/ollama_embedding"
	openaichat "github.com/CCH-HQ/llm-routing-core/convert/openai_chat"
	openaidecisions "github.com/CCH-HQ/llm-routing-core/convert/openai_decisions"
	openaiembedding "github.com/CCH-HQ/llm-routing-core/convert/openai_embedding"
	openaiimage "github.com/CCH-HQ/llm-routing-core/convert/openai_image"
	openaimoderation "github.com/CCH-HQ/llm-routing-core/convert/openai_moderation"
	openairesponses "github.com/CCH-HQ/llm-routing-core/convert/openai_responses"
	openairesponsescounttokens "github.com/CCH-HQ/llm-routing-core/convert/openai_responses_count_tokens"
	openaispeech "github.com/CCH-HQ/llm-routing-core/convert/openai_speech"
	openaitranscription "github.com/CCH-HQ/llm-routing-core/convert/openai_transcription"
	openaivideo "github.com/CCH-HQ/llm-routing-core/convert/openai_video"
	pollyspeech "github.com/CCH-HQ/llm-routing-core/convert/polly_speech"
	qianfanrerank "github.com/CCH-HQ/llm-routing-core/convert/qianfan_rerank"
	replicateimage "github.com/CCH-HQ/llm-routing-core/convert/replicate_image"
	replicatemodel3d "github.com/CCH-HQ/llm-routing-core/convert/replicate_model3d"
	replicatevideo "github.com/CCH-HQ/llm-routing-core/convert/replicate_video"
	"github.com/CCH-HQ/llm-routing-core/convert/rodin"
	runwayimage "github.com/CCH-HQ/llm-routing-core/convert/runway_image"
	runwayvideo "github.com/CCH-HQ/llm-routing-core/convert/runway_video"
	siliconflowimage "github.com/CCH-HQ/llm-routing-core/convert/siliconflow_image"
	siliconflowrerank "github.com/CCH-HQ/llm-routing-core/convert/siliconflow_rerank"
	siliconflowspeech "github.com/CCH-HQ/llm-routing-core/convert/siliconflow_speech"
	siliconflowtranscription "github.com/CCH-HQ/llm-routing-core/convert/siliconflow_transcription"
	stabilityimage "github.com/CCH-HQ/llm-routing-core/convert/stability_image"
	stabilitymodel3d "github.com/CCH-HQ/llm-routing-core/convert/stability_model3d"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	teirerank "github.com/CCH-HQ/llm-routing-core/convert/tei_rerank"
	tripomodel3d "github.com/CCH-HQ/llm-routing-core/convert/tripo_model3d"
	typesafesystemone "github.com/CCH-HQ/llm-routing-core/convert/typesafe_systemone"
	volcspeechspeech "github.com/CCH-HQ/llm-routing-core/convert/volcspeech_speech"
	volcspeechtranscription "github.com/CCH-HQ/llm-routing-core/convert/volcspeech_transcription"
	voyageembedding "github.com/CCH-HQ/llm-routing-core/convert/voyage_embedding"
	voyagererank "github.com/CCH-HQ/llm-routing-core/convert/voyage_rerank"
	xaiimage "github.com/CCH-HQ/llm-routing-core/convert/xai_image"
	xairesponses "github.com/CCH-HQ/llm-routing-core/convert/xai_responses"
	xaispeech "github.com/CCH-HQ/llm-routing-core/convert/xai_speech"
	xaitranscription "github.com/CCH-HQ/llm-routing-core/convert/xai_transcription"
	xaivideo "github.com/CCH-HQ/llm-routing-core/convert/xai_video"
	zhipurerank "github.com/CCH-HQ/llm-routing-core/convert/zhipu_rerank"
)

// Registry handles registry.
func Registry() *structure.Registry {
	r := structure.NewRegistry()
	for _, register := range []func(*structure.Registry){
		aliyunyikeimage.Register,
		aliyunyikevideo.Register,
		anthropiccounttokens.Register,
		anthropicmessages.Register,
		arkembedding.Register,
		arkimage.Register,
		arkvideo.Register,
		assemblyaitranscription.Register,
		azurecontentsafety.Register,
		azureinferenceembedding.Register,
		bedrockconverse.Register,
		bedrockcounttokens.Register,
		cloudflareclef.Register,
		coherechat.Register,
		mistralchat.Register,
		ollamachat.Register,
		ollamaembedding.Register,
		cohereembedding.Register,
		coherererank.Register,
		dashscopeembedding.Register,
		dashscopegeneration.Register,
		dashscopeimage.Register,
		dashscopererank.Register,
		dashscopespeech.Register,
		dashscopetranscription.Register,
		dashscopevideo.Register,
		deepgramspeech.Register,
		deepgramtranscription.Register,
		elevenlabsspeech.Register,
		elevenlabstranscription.Register,
		falimage.Register,
		falmodel3d.Register,
		falvideo.Register,
		googlecloudstt.Register,
		googlecloudtts.Register,
		googlecounttokens.Register,
		googledecisions.Register,
		googleembedding.Register,
		googlegeneratecontent.Register,
		googleimage.Register,
		hunyuanchat.Register,
		googleinteractions.Register,
		googleinteractionsvideo.Register,
		googlemodelarmor.Register,
		googlerank.Register,
		googlevideo.Register,
		hunyuan3d.Register,
		infiniairerank.Register,
		jinaembedding.Register,
		jinarerank.Register,
		klingimage.Register,
		klingvideo.Register,
		lumavideo.Register,
		meshymodel3d.Register,
		minimaximage.Register,
		minimaxspeech.Register,
		minimaxvideo.Register,
		minimaxvideov2.Register,
		mistralchatmoderation.Register,
		mistralembedding.Register,
		mistralmoderation.Register,
		mistralspeech.Register,
		mistraltranscription.Register,
		openaichat.Register,
		openaidecisions.Register,
		openaiembedding.Register,
		openaiimage.Register,
		openaimoderation.Register,
		openairesponses.Register,
		openairesponsescounttokens.Register,
		openaispeech.Register,
		pollyspeech.Register,
		qianfanrerank.Register,
		openaitranscription.Register,
		openaivideo.Register,
		replicateimage.Register,
		replicatemodel3d.Register,
		replicatevideo.Register,
		rodin.Register,
		runwayimage.Register,
		runwayvideo.Register,
		siliconflowimage.Register,
		siliconflowrerank.Register,
		siliconflowspeech.Register,
		siliconflowtranscription.Register,
		stabilityimage.Register,
		stabilitymodel3d.Register,
		teirerank.Register,
		tripomodel3d.Register,
		typesafesystemone.Register,
		volcspeechspeech.Register,
		volcspeechtranscription.Register,
		voyageembedding.Register,
		voyagererank.Register,
		xaiimage.Register,
		xairesponses.Register,
		xaispeech.Register,
		xaitranscription.Register,
		xaivideo.Register,
		zhipurerank.Register,
	} {
		register(r)
	}
	return r
}

var streamOptions = map[string]func(*structure.Wire) error{
	"minimax_speech": minimaxspeech.ApplyStreamOptions,
	"openai_chat":    openaichat.ApplyStreamOptions,
}

// NewDefault constructs and initializes a default.
func NewDefault() *Engine {
	return New(Registry())
}
